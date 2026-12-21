package server

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"common/chain"
	"common/queryapi"
	"common/queryapi/docs"
)

const (
	committedHeight   = int64(500)
	committedHeightID = "500"
	epochIndex        = uint64(7)
	blockHeightHeader = docs.HeaderBlockHeight
)

// epochInfoConn answers EpochInfo with an epoch clock and keeps the height header of each call.
type epochInfoConn struct {
	mu     sync.Mutex
	pinned []string
}

func (c *epochInfoConn) Invoke(ctx context.Context, _ string, _ any, reply any, _ ...grpc.CallOption) error {
	response, ok := reply.(*inferencetypes.QueryEpochInfoResponse)
	if !ok {
		return nil
	}
	pinned := ""
	if heights := metadata.ValueFromOutgoingContext(ctx, grpctypes.GRPCBlockHeightHeader); len(heights) > 0 {
		pinned = heights[0]
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pinned = append(c.pinned, pinned)
	response.LatestEpoch = inferencetypes.Epoch{Index: epochIndex}
	response.Params = inferencetypes.Params{EpochParams: &inferencetypes.EpochParams{EpochLength: 100, EpochMultiplier: 1, PocStageDuration: 10}}
	return nil
}

func (*epochInfoConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, nil
}

func (c *epochInfoConn) reads() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.pinned...)
}

// Test flow:
//  1. Build the server with a commit channel and ask for /v1/epochs/latest before any height is committed.
//  2. Expect a read of the node with no pinned height and no X-Block-Height header.
//  3. Commit a height and ask twice more.
//  4. Expect one more read, pinned to that height, and the height in X-Block-Height on both answers.
func TestNew_ServesStoredDocumentsOnceAHeightIsCommitted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := &epochInfoConn{}
		commits := make(chan docs.CommitEvent)
		srv := newServer(chain.NewFromConn(conn), commits, time.Now)
		defer close(commits)

		before := serve(srv, http.MethodGet, "/v1/epochs/latest", "")
		require.Equal(t, http.StatusOK, before.Code, before.Body.String())
		assert.Empty(t, before.Header().Get(blockHeightHeader))
		assert.Equal(t, []string{""}, conn.reads())

		commits <- docs.CommitEvent{Height: committedHeight}
		synctest.Wait()
		first := serve(srv, http.MethodGet, "/v1/epochs/latest", "")
		second := serve(srv, http.MethodGet, "/v1/epochs/latest", "")

		require.Equal(t, http.StatusOK, first.Code, first.Body.String())
		assert.Equal(t, committedHeightID, first.Header().Get(blockHeightHeader))
		assert.Equal(t, committedHeightID, second.Header().Get(blockHeightHeader))
		assert.Equal(t, []string{"", committedHeightID}, conn.reads())
	})
}

// Test flow:
//  1. Build the server with no commit channel, as EDGE_API_COMMIT_SOURCE=none does.
//  2. Ask for /v1/epochs/latest twice.
//  3. Expect a read of the node for each request and no X-Block-Height header.
func TestNew_WithoutACommitSourceReadsTheChainPerRequest(t *testing.T) {
	conn := &epochInfoConn{}
	srv := newServer(chain.NewFromConn(conn), nil, time.Now)

	first := serve(srv, http.MethodGet, "/v1/epochs/latest", "")
	second := serve(srv, http.MethodGet, "/v1/epochs/latest", "")

	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, http.StatusOK, second.Code)
	assert.Empty(t, first.Header().Get(blockHeightHeader))
	assert.Equal(t, []string{"", ""}, conn.reads())
}

// Test flow:
//  1. Build one server with the default commit source and one with the readd stream source, commit a height on each.
//  2. Ask /v2/status of both and scrape /metrics.
//  3. Expect the stream server to name readd as its source and export the shadow series at zero, and the default server to export neither the stream gauge nor claim readd.
func TestNew_StreamSourceNamesReaddAndExportsTheShadowSeries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plain := make(chan docs.CommitEvent)
		streamed := make(chan docs.CommitEvent)
		defer close(plain)
		defer close(streamed)
		plainServer := newServer(chain.NewFromConn(&epochInfoConn{}), plain, time.Now)
		streamServer := newServer(chain.NewFromConn(&epochInfoConn{}), streamed, time.Now, WithStreamSource(queryapi.StreamOptions{ShadowRate: 0}))
		plain <- docs.CommitEvent{Height: committedHeight}
		streamed <- docs.CommitEvent{Height: committedHeight, Written: []docs.Dep{}}
		synctest.Wait()

		assert.Contains(t, serve(plainServer, http.MethodGet, "/v2/status", "").Body.String(), `"source":"comet-ws"`)
		assert.Contains(t, serve(streamServer, http.MethodGet, "/v2/status", "").Body.String(), `"source":"readd"`)
		streamMetrics := serve(streamServer, http.MethodGet, "/metrics", "").Body.String()
		for _, series := range []string{"edgeapi_shadow_checks_total 0", "edgeapi_shadow_mismatches_total 0", "edgeapi_stream_kinds_disabled 0"} {
			assert.Contains(t, streamMetrics, series)
		}
		assert.NotContains(t, serve(plainServer, http.MethodGet, "/metrics", "").Body.String(), "edgeapi_stream_kinds_disabled")
	})
}

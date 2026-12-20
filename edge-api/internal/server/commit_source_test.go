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

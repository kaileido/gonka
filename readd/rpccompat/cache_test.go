package rpccompat_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/stretchr/testify/require"

	"readd/internal/testframes"
	"readd/rpccompat"
)

const nodeAnswer = `{"jsonrpc":"2.0","id":-1,"result":"from the node"}`

func newCache(t *testing.T) (*rpccompat.Cache, *atomic.Int32, *httptest.Server) {
	t.Helper()
	heldStore := testframes.OpenStore(t, 100, 100)
	block, commit := testframes.Block(3, [][]abci.Event{{testframes.EscrowCreated(1, "100")}})
	require.NoError(t, heldStore.WriteBlock(block, commit))
	var nodeCalls atomic.Int32
	node := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		nodeCalls.Add(1)
		_, _ = io.WriteString(writer, nodeAnswer+request.URL.RequestURI())
	}))
	t.Cleanup(node.Close)
	upstream, err := url.Parse(node.URL)
	require.NoError(t, err)
	return rpccompat.NewCache(heldStore, upstream), &nodeCalls, node
}

func get(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
	return recorder
}

// Test flow:
// 1. Hold height 3 and put a fake node behind the cache.
// 2. block_results at the held height is a hit: the headers name the height, the JSON-RPC envelope carries the events of the block, and the node is not called.
// 3. block_results at a height that is not held is a miss, and a path readd never answers is a pass; both are forwarded unchanged with the request path and query, and a pass has no height header.
func TestCacheServesHeldHeightsAndForwardsTheRest(t *testing.T) {
	cache, nodeCalls, _ := newCache(t)

	hit := get(t, cache, "/block_results?height=3")
	require.Equal(t, http.StatusOK, hit.Code)
	require.Equal(t, rpccompat.CacheHit, hit.Header().Get(rpccompat.CacheHeader))
	require.Equal(t, "3", hit.Header().Get(rpccompat.HeightHeader))
	require.Contains(t, hit.Body.String(), `"jsonrpc":"2.0"`)
	require.Contains(t, hit.Body.String(), `"height":"3"`)
	require.Contains(t, hit.Body.String(), "devshard_escrow_created")
	require.Zero(t, nodeCalls.Load())

	for _, forwarded := range []struct{ target, cache string }{
		{"/block_results?height=4", rpccompat.CacheMiss},
		{"/block_results", rpccompat.CachePass},
		{"/block?height=3", rpccompat.CachePass},
		{"/status", rpccompat.CachePass},
	} {
		response := get(t, cache, forwarded.target)
		require.Equal(t, http.StatusOK, response.Code, forwarded.target)
		require.Equal(t, forwarded.cache, response.Header().Get(rpccompat.CacheHeader), forwarded.target)
		require.Empty(t, response.Header().Get(rpccompat.HeightHeader), forwarded.target)
		require.Equal(t, nodeAnswer+forwarded.target, response.Body.String())
	}
	require.EqualValues(t, 4, nodeCalls.Load())
}

// Test flow:
// 1. Stop the node behind the cache.
// 2. A request for a held height is still answered from the store.
// 3. A request that needs the node gets 502 and the miss or pass header of its path, and nothing stale is served.
func TestCacheAnswers502WhenTheNodeIsDownAndNeverServesStaleData(t *testing.T) {
	cache, _, node := newCache(t)
	node.Close()

	require.Equal(t, rpccompat.CacheHit, get(t, cache, "/block_results?height=3").Header().Get(rpccompat.CacheHeader))

	unavailable := get(t, cache, "/block_results?height=4")
	require.Equal(t, http.StatusBadGateway, unavailable.Code)
	require.Equal(t, rpccompat.CacheMiss, unavailable.Header().Get(rpccompat.CacheHeader))
	require.Equal(t, rpccompat.CachePass, get(t, cache, "/status").Header().Get(rpccompat.CacheHeader))
	require.True(t, strings.Contains(unavailable.Body.String(), "node RPC is unreachable"))
}

// Test flow:
// 1. Hold heights 3 and 4 in a store that keeps the changeset of the last height only, behind a node that fails the test when called.
// 2. block_results at height 3, whose changeset is pruned, is still a hit, because the cache needs the block and not its changeset.
func TestCacheServesAHeightWhoseChangesetIsPruned(t *testing.T) {
	heldStore := testframes.OpenStore(t, 100, 1)
	for height := int64(3); height <= 4; height++ {
		block, commit := testframes.Block(height, [][]abci.Event{{testframes.EscrowCreated(1, "100")}})
		require.NoError(t, heldStore.WriteBlock(block, commit))
	}
	entry, err := heldStore.Read(3)
	require.NoError(t, err)
	require.Nil(t, entry.Commit)
	node := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the node was called") }))
	t.Cleanup(node.Close)
	upstream, err := url.Parse(node.URL)
	require.NoError(t, err)

	hit := get(t, rpccompat.NewCache(heldStore, upstream), "/block_results?height=3")
	require.Equal(t, rpccompat.CacheHit, hit.Header().Get(rpccompat.CacheHeader))
	require.Contains(t, hit.Body.String(), "devshard_escrow_created")
}

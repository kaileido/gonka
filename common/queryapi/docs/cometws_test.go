package docs_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/libs/log"
	ctypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/cometbft/cometbft/rpc/jsonrpc/server"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/queryapi/docs"
)

const (
	// adapterWaitLimit only turns a hang into a failure; the test never waits for it to pass.
	adapterWaitLimit = 10 * time.Second
	// polledAppHeight is the height the fake node's abci_info reports.
	polledAppHeight = int64(7)
	// subscriptionBuffer is how many subscriptions the fake node can record before the handler drops one.
	subscriptionBuffer = 8
)

// fakeComet is an in-process CometBFT RPC node: a websocket that accepts the header subscription and serves abci_info over HTTP.
type fakeComet struct {
	server *httptest.Server
	// subscriptions delivers the websocket connection of each subscribe call.
	subscriptions chan rpctypes.WSRPCConnection
	// requestIDs delivers the JSON-RPC id of each subscribe call, which the node's events answer to.
	requestIDs chan rpctypes.JSONRPCIntID

	mu      sync.Mutex
	sockets []net.Conn
}

func newFakeComet(t *testing.T) *fakeComet {
	t.Helper()
	node := &fakeComet{
		subscriptions: make(chan rpctypes.WSRPCConnection, subscriptionBuffer),
		requestIDs:    make(chan rpctypes.JSONRPCIntID, subscriptionBuffer),
	}
	routes := map[string]*server.RPCFunc{
		"subscribe": server.NewWSRPCFunc(func(ctx *rpctypes.Context, query string) (*ctypes.ResultSubscribe, error) {
			if id, ok := ctx.JSONReq.ID.(rpctypes.JSONRPCIntID); ok {
				node.requestIDs <- id
			}
			node.subscriptions <- ctx.WSConn
			return &ctypes.ResultSubscribe{}, nil
		}, "query"),
		"abci_info": server.NewRPCFunc(func(ctx *rpctypes.Context) (*ctypes.ResultABCIInfo, error) {
			return &ctypes.ResultABCIInfo{Response: abci.ResponseInfo{LastBlockHeight: polledAppHeight}}, nil
		}, ""),
	}
	mux := http.NewServeMux()
	server.RegisterRPCFuncs(mux, routes, log.NewNopLogger())
	sockets := server.NewWebsocketManager(routes)
	sockets.SetLogger(log.NewNopLogger())
	mux.HandleFunc("/websocket", sockets.WebsocketHandler)

	node.server = httptest.NewUnstartedServer(mux)
	node.server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateHijacked {
			node.mu.Lock()
			node.sockets = append(node.sockets, conn)
			node.mu.Unlock()
		}
	}
	node.server.Start()
	t.Cleanup(func() {
		node.dropSockets()
		node.server.Close()
	})
	return node
}

// dropSockets closes every websocket the node accepted, as a node restart or a network cut does.
func (n *fakeComet) dropSockets() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, socket := range n.sockets {
		_ = socket.Close()
	}
	n.sockets = nil
}

// awaitSubscription returns the connection and request id of the next subscribe call.
func (n *fakeComet) awaitSubscription(t *testing.T) (rpctypes.WSRPCConnection, rpctypes.JSONRPCIntID) {
	t.Helper()
	select {
	case connection := <-n.subscriptions:
		return connection, <-n.requestIDs
	case <-time.After(adapterWaitLimit):
		require.FailNow(t, "the node never received a subscribe call")
		return nil, 0
	}
}

// pushHeader sends a NewBlockHeader event for height on connection.
func pushHeader(t *testing.T, connection rpctypes.WSRPCConnection, id rpctypes.JSONRPCIntID, height int64) {
	t.Helper()
	event := ctypes.ResultEvent{
		Query: "tm.event='NewBlockHeader'",
		Data:  cmttypes.EventDataNewBlockHeader{Header: cmttypes.Header{Height: height, Time: time.Unix(height, 0).UTC()}},
	}
	require.True(t, connection.TryWriteRPCResponse(rpctypes.NewRPCSuccessResponse(id, event)), "the node could not queue the event")
}

func awaitHeader(t *testing.T, headers <-chan docs.Header) docs.Header {
	t.Helper()
	select {
	case header, open := <-headers:
		require.True(t, open, "the header channel closed before an event arrived")
		return header
	case <-time.After(adapterWaitLimit):
		require.FailNow(t, "no header arrived from the node")
		return docs.Header{}
	}
}

// Test flow:
//  1. Subscribe to headers on an in-process CometBFT node and push a NewBlockHeader for height 5.
//  2. Expect the header with height 5, then cut every websocket and expect LatestHeader to poll the node's app height over HTTP while the socket is down.
//  3. Wait for the node to see the client's own reconnect and resubscribe, which the client library paces with a backoff of at least one second that cannot be injected.
//  4. Push height 8 on the new connection and expect it on the channel the first subscription returned.
func TestCometFeed_ReceivesHeadersPollsWhileDisconnectedAndFollowsTheReconnect(t *testing.T) {
	node := newFakeComet(t)
	feed, err := docs.NewCometFeed(node.server.URL)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	headers, err := feed.SubscribeHeaders(ctx)
	require.NoError(t, err)
	firstConnection, firstID := node.awaitSubscription(t)
	pushHeader(t, firstConnection, firstID, 5)
	received := awaitHeader(t, headers)
	assert.Equal(t, int64(5), received.Height)
	assert.True(t, received.Time.Equal(time.Unix(5, 0)))

	node.dropSockets()
	polled, err := feed.LatestHeader(ctx)
	require.NoError(t, err)
	assert.Equal(t, polledAppHeight, polled.Height)

	secondConnection, secondID := node.awaitSubscription(t)
	assert.False(t, firstConnection == secondConnection, "a reconnect must open a new websocket")
	pushHeader(t, secondConnection, secondID, 8)
	assert.Equal(t, int64(8), awaitHeader(t, headers).Height)
}

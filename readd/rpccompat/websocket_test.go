package rpccompat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtcfg "github.com/cometbft/cometbft/config"
	"github.com/cometbft/cometbft/libs/log"
	rpcclient "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cometbft/cometbft/rpc/core"
	rpcserver "github.com/cometbft/cometbft/rpc/jsonrpc/server"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"readd/internal/testframes"
	"readd/rpccompat"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files from the stock CometBFT server")

const (
	eventsMarker     = `,"events":{`
	envelopeCloseLen = 2
	testHeight       = 5
	maxAwaitSpins    = 1_000_000
	createdQuery     = "tm.event='Tx' AND devshard_escrow_created.escrow_id EXISTS"
	settledQuery     = "tm.event='Tx' AND devshard_escrow_settled.escrow_id EXISTS"
)

type goldenCase struct {
	name   string
	query  string
	events func(amount string) []abci.Event
}

var goldenCases = []goldenCase{
	{"escrow_created", createdQuery, func(amount string) []abci.Event { return []abci.Event{testframes.EscrowCreated(11, amount)} }},
	{"escrow_settled", settledQuery, func(string) []abci.Event { return []abci.Event{testframes.EscrowSettled(11)} }},
}

// subscribeRaw opens a websocket to the server, subscribes with the JSON-RPC message devshard's client sends and returns the connection after the acknowledgement.
func subscribeRaw(t *testing.T, server *httptest.Server, query string) *websocket.Conn {
	t.Helper()
	address := "ws" + strings.TrimPrefix(server.URL, "http") + rpccompat.WebsocketPath
	connection, _, err := websocket.DefaultDialer.DialContext(t.Context(), address, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	require.NoError(t, connection.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "subscribe", "params": map[string]string{"query": query}}))
	_, acknowledgement, err := connection.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(acknowledgement), `"result":{}`)
	return connection
}

func nextMessage(t *testing.T, connection *websocket.Conn) []byte {
	t.Helper()
	_, message, err := connection.ReadMessage()
	require.NoError(t, err)
	return message
}

// sortEventKeys sorts the keys of result.events, the one object whose key order CometBFT leaves to Go's map iteration; every other byte is kept.
func sortEventKeys(t *testing.T, message []byte) []byte {
	t.Helper()
	start := bytes.Index(message, []byte(eventsMarker))
	require.Positive(t, start, "message has no result.events object: %s", message)
	object := message[start+len(`,"events":`) : len(message)-envelopeCloseLen]
	var events map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(object, &events))
	keys := make([]string, 0, len(events))
	for key := range events {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var sorted bytes.Buffer
	sorted.Write(message[:start+len(`,"events":`)])
	sorted.WriteByte('{')
	for index, key := range keys {
		if index > 0 {
			sorted.WriteByte(',')
		}
		quoted, err := json.Marshal(key)
		require.NoError(t, err)
		sorted.Write(quoted)
		sorted.WriteByte(':')
		sorted.Write(events[key])
	}
	sorted.WriteByte('}')
	sorted.Write(message[len(message)-envelopeCloseLen:])
	return sorted.Bytes()
}

// stockServer serves /websocket with CometBFT's own subscribe, as a node does, and returns the bus the node would publish into.
func stockServer(t *testing.T) (*httptest.Server, *cmttypes.EventBus) {
	t.Helper()
	bus := cmttypes.NewEventBus()
	require.NoError(t, bus.Start())
	t.Cleanup(func() { _ = bus.Stop() })
	environment := &core.Environment{EventBus: bus, Logger: log.NewNopLogger(), Config: *cmtcfg.DefaultConfig().RPC}
	manager := rpcserver.NewWebsocketManager(map[string]*rpcserver.RPCFunc{"subscribe": rpcserver.NewWSRPCFunc(environment.Subscribe, "query")})
	mux := http.NewServeMux()
	mux.HandleFunc(rpccompat.WebsocketPath, manager.WebsocketHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, bus
}

// bridgeServer serves the bridge and sends the remote address of each websocket client, the id CometBFT's event bus files its subscriptions under.
func bridgeServer(t *testing.T) (*httptest.Server, *rpccompat.Bridge, <-chan string) {
	t.Helper()
	bridge, err := rpccompat.NewBridge(rpccompat.DefaultEventTypes)
	require.NoError(t, err)
	t.Cleanup(func() { _ = bridge.Close() })
	clients := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc(rpccompat.WebsocketPath, func(writer http.ResponseWriter, request *http.Request) {
		clients <- request.RemoteAddr
		bridge.Handler().ServeHTTP(writer, request)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, bridge, clients
}

// awaitSubscriptions waits until the server filed want subscriptions for client; CometBFT's client returns from Subscribe before the server has handled the request.
func awaitSubscriptions(t *testing.T, bridge *rpccompat.Bridge, client string, want int) {
	t.Helper()
	for range maxAwaitSpins {
		if bridge.EventBus().NumClientSubscriptions(client) == want {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("the server did not register %d subscriptions for %s", want, client)
}

// stockMessage is what a CometBFT node sends for the transaction of the golden block, built the way state/execution.go publishes it.
func stockMessage(t *testing.T, golden goldenCase) []byte {
	t.Helper()
	server, bus := stockServer(t)
	connection := subscribeRaw(t, server, golden.query)
	data := cmttypes.EventDataTx{TxResult: abci.TxResult{Height: testHeight, Index: 0, Tx: []byte(fmt.Sprintf("tx-%d-0", testHeight)), Result: abci.ExecTxResult{GasUsed: 10, Events: golden.events("100")}}}
	require.NoError(t, bus.PublishEventTx(data))
	return sortEventKeys(t, nextMessage(t, connection))
}

// bridgeMessage is what readd sends for the same block after it went through the frames and the store.
func bridgeMessage(t *testing.T, golden goldenCase, amount string) []byte {
	t.Helper()
	server, bridge, _ := bridgeServer(t)
	connection := subscribeRaw(t, server, golden.query)
	block, _ := testframes.Block(testHeight, [][]abci.Event{golden.events(amount)})
	require.NoError(t, bridge.Publish(block))
	return sortEventKeys(t, nextMessage(t, connection))
}

func goldenPath(golden goldenCase) string {
	return filepath.Join("testdata", golden.name+".json")
}

// Test flow:
// 1. For each devshard event, a stock CometBFT websocket server publishes the transaction event in the shape state/execution.go produces; with -update its message is written to testdata.
// 2. The stock message must equal the golden file, so the golden file is what CometBFT sends.
// 3. readd publishes the same block from frames and its message must equal the golden file byte for byte, after sorting only the keys of result.events.
// 4. The same block with one attribute value changed by one byte must differ from the golden file.
func TestWebsocketMessageEqualsWhatCometBFTSends(t *testing.T) {
	for _, golden := range goldenCases {
		t.Run(golden.name, func(t *testing.T) {
			stock := stockMessage(t, golden)
			if *updateGolden {
				require.NoError(t, os.WriteFile(goldenPath(golden), append(stock, '\n'), 0o600))
			}
			want, err := os.ReadFile(goldenPath(golden))
			require.NoError(t, err)
			want = bytes.TrimSuffix(want, []byte("\n"))

			require.Equal(t, string(want), string(stock))
			require.Equal(t, string(want), string(bridgeMessage(t, golden, "100")))
			if golden.name == "escrow_created" {
				require.NotEqual(t, string(want), string(bridgeMessage(t, golden, "101")))
			}
		})
	}
}

// Test flow:
// 1. Run the client devshard uses (rpchttp with the /websocket endpoint) against readd with devshard's two queries.
// 2. Publish a block with a created and a settled escrow in two transactions.
// 3. Each subscription receives a cmttypes.EventDataTx whose first event of the wanted type carries the attributes devshard reads by key, with the height and the transaction bytes.
func TestDevshardClientReceivesTheEscrowEvents(t *testing.T) {
	server, bridge, clients := bridgeServer(t)
	client, err := rpcclient.New(server.URL, rpccompat.WebsocketPath)
	require.NoError(t, err)
	require.NoError(t, client.Start())
	t.Cleanup(func() { _ = client.Stop() })
	created, err := client.Subscribe(context.Background(), "devshard", createdQuery, 4)
	require.NoError(t, err)
	settled, err := client.Subscribe(context.Background(), "devshard", settledQuery, 4)
	require.NoError(t, err)

	awaitSubscriptions(t, bridge, <-clients, 2)

	block, _ := testframes.Block(testHeight, [][]abci.Event{{testframes.EscrowCreated(11, "100")}, {testframes.EscrowSettled(11)}})
	require.NoError(t, bridge.Publish(block))

	createdData := (<-created).Data.(cmttypes.EventDataTx)
	require.Equal(t, int64(testHeight), createdData.Height)
	require.Equal(t, block.Txs[0], createdData.Tx)
	require.Equal(t, "devshard_escrow_created", createdData.Result.Events[0].Type)
	require.Equal(t, abci.EventAttribute{Key: "amount", Value: "100", Index: true}, createdData.Result.Events[0].Attributes[2])
	settledData := (<-settled).Data.(cmttypes.EventDataTx)
	require.Equal(t, uint32(1), settledData.Index)
	require.Equal(t, "devshard_escrow_settled", settledData.Result.Events[0].Type)
}

// Test flow:
// 1. Subscribe through the bridge with a NewBlock query, a Tx query with no allowed event type and a Tx query on another event type.
// 2. Each gets a JSON-RPC error that names the queries readd serves, and none becomes a subscription that never fires.
func TestQueriesReaddCannotAnswerGetAJSONRPCError(t *testing.T) {
	server, _, _ := bridgeServer(t)
	address := "ws" + strings.TrimPrefix(server.URL, "http") + rpccompat.WebsocketPath
	connection, _, err := websocket.DefaultDialer.DialContext(t.Context(), address, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })

	for index, query := range []string{"tm.event='NewBlock'", "tm.event='Tx' AND tx.height=5", "tm.event='Tx' AND transfer.amount EXISTS"} {
		require.NoError(t, connection.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": index + 1, "method": "subscribe", "params": map[string]string{"query": query}}))
		message := string(nextMessage(t, connection))
		require.Contains(t, message, `"error"`, query)
		require.Contains(t, message, "readd serves only Tx queries", query)
	}
}

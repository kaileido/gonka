package event_listener

import (
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"
	"unsafe"

	"decentralized-api/apiconfig"
	"decentralized-api/broker"
	"decentralized-api/chainphase"
	"decentralized-api/cosmosclient"
	"decentralized-api/cosmosclient/tx_manager"
	"decentralized-api/internal/event_listener/chainevents"
	"decentralized-api/mlnodeclient"
	"decentralized-api/participant"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	cmtlog "github.com/cometbft/cometbft/libs/log"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	rpcserver "github.com/cometbft/cometbft/rpc/jsonrpc/server"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/gorilla/websocket"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

const (
	countedChainID = "counted-chain"
	countedModel   = "model-a"
	countedEpoch   = 3
	epochStart     = 100
	warmHeight     = int64(1000)
	quietBlocks    = 20
)

type protoAnswer interface{ Marshal() ([]byte, error) }

type countedNode struct {
	url        string
	websocket  chan *chainevents.JSONRPCResponse
	catchingUp bool

	mu     sync.Mutex
	height int64
	asked  []string
}

func startCountedNode(t *testing.T) *countedNode {
	t.Helper()
	node := &countedNode{websocket: make(chan *chainevents.JSONRPCResponse)}
	mux := http.NewServeMux()
	mux.HandleFunc("/websocket", node.serveWebsocket)
	rpcserver.RegisterRPCFuncs(mux, map[string]*rpcserver.RPCFunc{
		"status":        rpcserver.NewRPCFunc(node.status, ""),
		"header":        rpcserver.NewRPCFunc(node.header, "height"),
		"block_results": rpcserver.NewRPCFunc(node.blockResults, "height"),
		"abci_query":    rpcserver.NewRPCFunc(node.query, "path,data,height,prove"),
	}, cmtlog.NewNopLogger())
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	node.url = server.URL
	return node
}

func (n *countedNode) serveWebsocket(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	for {
		select {
		case message := <-n.websocket:
			if conn.WriteJSON(message) != nil {
				return
			}
		case <-closed:
			return
		}
	}
}

func (n *countedNode) note(request string) int64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.asked = append(n.asked, request)
	return n.height
}

func (n *countedNode) commit(height int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.height = height
}

func (n *countedNode) takeAsked() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	asked := n.asked
	n.asked = nil
	return asked
}

func (n *countedNode) status(*rpctypes.Context) (*coretypes.ResultStatus, error) {
	height := n.note("status")
	return &coretypes.ResultStatus{SyncInfo: coretypes.SyncInfo{LatestBlockHeight: height, EarliestBlockHeight: 1, CatchingUp: n.catchingUp}}, nil
}

func (n *countedNode) header(_ *rpctypes.Context, height *int64) (*coretypes.ResultHeader, error) {
	n.note("header")
	return &coretypes.ResultHeader{Header: &cmttypes.Header{ChainID: countedChainID, Height: *height, ValidatorsHash: make([]byte, 32)}}, nil
}

func (n *countedNode) blockResults(_ *rpctypes.Context, height *int64) (*coretypes.ResultBlockResults, error) {
	n.note("block_results")
	return &coretypes.ResultBlockResults{Height: *height}, nil
}

func (n *countedNode) query(_ *rpctypes.Context, method string, data cmtbytes.HexBytes, _ int64, _ bool) (*coretypes.ResultABCIQuery, error) {
	name := path.Base(method)
	height := n.note(name)
	params := types.DefaultParams()
	var answer protoAnswer
	switch name {
	case "EpochInfo":
		answer = &types.QueryEpochInfoResponse{BlockHeight: height, Params: params, LatestEpoch: types.Epoch{Index: countedEpoch, PocStartBlockHeight: epochStart}}
	case "Params":
		answer = &types.QueryParamsResponse{Params: params}
	case "DevshardApprovedVersions":
		answer = &types.QueryDevshardApprovedVersionsResponse{}
	case "OpenPoCChallenges":
		answer = &types.QueryOpenPoCChallengesResponse{}
	case "PreservedNodesSnapshot":
		answer = &types.QueryPreservedNodesSnapshotResponse{}
	case "PartialUpgradeAll":
		answer = &types.QueryAllPartialUpgradeResponse{}
	case "CurrentPlan":
		answer = &upgradetypes.QueryCurrentPlanResponse{}
	case "EpochGroupData":
		var request types.QueryGetEpochGroupDataRequest
		if err := request.Unmarshal(data); err != nil {
			return nil, err
		}
		if request.EpochIndex > countedEpoch {
			return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Height: height, Codespace: sdkerrors.RootCodespace, Code: sdkerrors.ErrKeyNotFound.ABCICode()}}, nil
		}
		group := types.EpochGroupData{EpochIndex: countedEpoch, PocStartBlockHeight: epochStart, TotalWeight: 1, SubGroupModels: []string{countedModel}}
		if request.ModelId != "" {
			group = types.EpochGroupData{EpochIndex: countedEpoch, ModelId: countedModel, ModelSnapshot: &types.Model{Id: countedModel}}
		}
		answer = &types.QueryGetEpochGroupDataResponse{EpochGroupData: group}
	default:
		return nil, sdkerrors.ErrUnknownRequest
	}
	value, err := answer.Marshal()
	return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Height: height, Value: value}}, err
}

type nodeTxManager struct {
	stubTxManager
	context client.Context
}

func (m nodeTxManager) GetClientContext() client.Context { return m.context }

type countedBridge struct{ broker.BrokerChainBridge }

func (countedBridge) GetHardwareNodes() (*types.QueryHardwareNodesResponse, error) {
	return &types.QueryHardwareNodesResponse{Nodes: &types.HardwareNodes{}}, nil
}

func recorderFor(t *testing.T, node *countedNode) *cosmosclient.InferenceCosmosClient {
	t.Helper()
	rpc, err := rpchttp.New(node.url, "/websocket")
	require.NoError(t, err)
	recorder := &cosmosclient.InferenceCosmosClient{Address: "gonka1self"}
	set := func(name string, value any) {
		field := reflect.ValueOf(recorder).Elem().FieldByName(name)
		reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Set(reflect.ValueOf(value))
	}
	set("ctx", t.Context())
	set("manager", tx_manager.TxManager(nodeTxManager{context: client.Context{}.WithCodec(codec.NewProtoCodec(cdctypes.NewInterfaceRegistry())).WithClient(rpc)}))
	return recorder
}

func listenerFor(t *testing.T, node *countedNode, recorder *cosmosclient.InferenceCosmosClient, opts ...EventListenerOption) *EventListener {
	t.Helper()
	config := configManagerWithNodeURL(t, node.url)
	tracker := &chainphase.ChainPhaseTracker{}
	self := participant.CosmosInfo{Address: "gonka1self"}
	bridge := countedBridge{broker.NewBrokerChainBridgeImpl(recorder, node.url)}
	nodeBroker := broker.NewBroker(bridge, tracker, &self, "", mlnodeclient.NewMockClientFactory(), config)
	opts = append(opts, WithHostEventRing(apiconfig.NewHostEventRing(0, 1)))
	listener := NewEventListener(config, &MockOffChainValidator{}, nodeBroker, *recorder, tracker, func() {}, nil, opts...)
	listener.updateNodeSyncStatus(true)
	return listener
}

func websocketBlock(height int64, hash string) *chainevents.JSONRPCResponse {
	return &chainevents.JSONRPCResponse{Result: chainevents.Result{Data: chainevents.Data{Type: newBlockEventType, Value: map[string]any{
		"block_id": map[string]any{"hash": hash},
		"block": map[string]any{"header": map[string]any{
			"height": strconv.FormatInt(height, 10), "chain_id": countedChainID, "time": time.Unix(height, 0).UTC().Format(time.RFC3339Nano),
		}},
	}}}}
}

func consumeBlock(t *testing.T, listener *EventListener, message *chainevents.JSONRPCResponse, height int64) {
	t.Helper()
	listener.processEvent(message, "test")
	require.True(t, listener.blockObserver.processBlock(t.Context(), height))
	require.True(t, listener.feed.emitHeight(t.Context(), height))
}

func askStatus(t *testing.T, node *countedNode) *coretypes.ResultStatus {
	t.Helper()
	status, err := getStatus(node.url)
	require.NoError(t, err)
	return status
}

var requestsPerQuietBlock = []string{
	"status", "EpochInfo", "Params", "DevshardApprovedVersions", "OpenPoCChallenges", "PreservedNodesSnapshot",
	"PartialUpgradeAll", "CurrentPlan", "block_results", "header", "EpochGroupData", "status",
}

// Test flow:
//  1. Build the listener without readd over a node that records its requests, and process one block to fill dapi's own caches.
//  2. Process 20 quiet blocks, with one status request of the timer loop per block.
//  3. Expect the same 12 requests in the same order for each block.
func TestRequestsPerBlockWithoutReadd(t *testing.T) {
	node := startCountedNode(t)
	listener := listenerFor(t, node, recorderFor(t, node))
	node.commit(warmHeight)
	consumeBlock(t, listener, websocketBlock(warmHeight, "AA"), warmHeight)
	node.takeAsked()

	for height := warmHeight + 1; height <= warmHeight+quietBlocks; height++ {
		node.commit(height)
		consumeBlock(t, listener, websocketBlock(height, "AA"), height)
		askStatus(t, node)
		require.Equal(t, requestsPerQuietBlock, node.takeAsked(), "height %d", height)
	}
}

package testframes

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/stream"
)

// RingBlocks is the ring size the node side of the tests uses.
const RingBlocks = 3

// NodeSide is the node-side publisher the tests drive: the real listener, ring and socket server.
type NodeSide struct {
	Listener *stream.Listener
	Ring     *stream.Ring
	Path     string
}

// StartNode starts a stream server on a socket in a fresh temporary directory and stops it when the test ends.
func StartNode(t testing.TB) *NodeSide {
	t.Helper()
	directory, err := os.MkdirTemp("", "rd")
	if err != nil {
		t.Fatalf("make socket directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	path := filepath.Join(directory, stream.SocketFileName)
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen on %s: %v", path, err)
	}
	ring, err := stream.NewRing(RingBlocks)
	if err != nil {
		t.Fatalf("make the ring: %v", err)
	}
	server := stream.NewServer(ring, path, log.NewNopLogger())
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Close)
	return &NodeSide{Listener: stream.NewListener(ring, "v0.2.18"), Ring: ring, Path: path}
}

// Commit finalizes and commits one block through the real listener, the way baseapp does.
func (node *NodeSide) Commit(height int64, txEvents [][]abci.Event, pairs ...*storetypes.StoreKVPair) error {
	request := abci.RequestFinalizeBlock{Height: height, Hash: []byte{0xb0, byte(height)}, Time: time.Unix(firstBlockUnixTime+height, 0).UTC()}
	response := abci.ResponseFinalizeBlock{AppHash: []byte{0xa0, byte(height)}}
	for index, events := range txEvents {
		request.Txs = append(request.Txs, []byte(fmt.Sprintf("tx-%d-%d", height, index)))
		response.TxResults = append(response.TxResults, &abci.ExecTxResult{GasUsed: txGasUsed, Events: events})
	}
	ctx := sdk.Context{}.WithContext(context.Background()).WithBlockHeight(height)
	if err := node.Listener.ListenFinalizeBlock(ctx, request, response); err != nil {
		return err
	}
	return node.Listener.ListenCommit(ctx, abci.ResponseCommit{}, pairs)
}

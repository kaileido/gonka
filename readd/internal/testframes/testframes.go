// Package testframes builds the frames the tests of readd feed in: a block with the escrow events the keeper emits.
package testframes

import (
	"fmt"
	"testing"
	"time"

	"github.com/cockroachdb/pebble/vfs"
	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"

	"github.com/productscience/inference/stream/streamv1"

	"readd/store"
)

// StoreName is the store the helper writes under.
const StoreName = "inference"

// firstBlockUnixTime is the time of height zero; a test block's time is this plus its height in seconds.
const firstBlockUnixTime = 1_700_000_000

// txGasUsed is the gas every test transaction result reports.
const txGasUsed = 10

// EscrowCreated is the event of the keeper's CreateDevshardEscrow with the attribute the SDK appends to every message event.
func EscrowCreated(escrowID uint64, amount string) abci.Event {
	return abci.Event{Type: "devshard_escrow_created", Attributes: []abci.EventAttribute{
		{Key: "escrow_id", Value: fmt.Sprint(escrowID), Index: true},
		{Key: "creator", Value: "gonka1creator", Index: true},
		{Key: "amount", Value: amount, Index: true},
		{Key: "epoch_index", Value: "7", Index: true},
		{Key: "model_id", Value: "Qwen/Qwen3-235B", Index: true},
		{Key: "msg_index", Value: "0", Index: true},
	}}
}

// EscrowSettled is the event of the keeper's SettleDevshardEscrow.
func EscrowSettled(escrowID uint64) abci.Event {
	return abci.Event{Type: "devshard_escrow_settled", Attributes: []abci.EventAttribute{
		{Key: "escrow_id", Value: fmt.Sprint(escrowID), Index: true},
		{Key: "state_root_and_protocol_version", Value: "0xabc", Index: true},
		{Key: "settler", Value: "gonka1settler", Index: true},
		{Key: "total_payout", Value: "90", Index: true},
		{Key: "fees", Value: "5", Index: true},
		{Key: "remainder", Value: "5", Index: true},
		{Key: "msg_index", Value: "0", Index: true},
	}}
}

// Block returns the block and commit frames of height with one transaction per event list in txEvents.
func Block(height int64, txEvents [][]abci.Event, writes ...*streamv1.StoreWrite) (*streamv1.BlockFrame, *streamv1.CommitFrame) {
	response := &abci.ResponseFinalizeBlock{AppHash: []byte{0xa0, byte(height)}, Events: []abci.Event{{Type: "block_marker"}}}
	frame := &streamv1.BlockFrame{Height: height, BlockHash: []byte{0xb0, byte(height)}, Time: time.Unix(firstBlockUnixTime+height, 0).UTC(), AppHash: response.AppHash, AppVersion: "v0.2.18"}
	for index, events := range txEvents {
		transaction := []byte(fmt.Sprintf("tx-%d-%d", height, index))
		response.TxResults = append(response.TxResults, &abci.ExecTxResult{Code: 0, GasUsed: txGasUsed, Events: events})
		frame.Txs = append(frame.Txs, transaction)
		frame.TxHashes = append(frame.TxHashes, cmttypes.Tx(transaction).Hash())
	}
	frame.FinalizeResponse, _ = response.Marshal()
	return frame, &streamv1.CommitFrame{Height: height, Writes: writes}
}

// OpenStore opens an in-memory store with the given retentions and closes it when the test ends.
func OpenStore(t testing.TB, retentionHeights, changesetRetentionHeights int64) *store.Store {
	t.Helper()
	heldStore, err := store.Open("memory", store.Options{FS: vfs.NewMem(), RetentionHeights: retentionHeights, ChangesetRetentionHeights: changesetRetentionHeights})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = heldStore.Close() })
	return heldStore
}

// Each adapts a per-event callback to the batch callback of Broker.Subscribe.
func Each(callback func(*streamv1.StreamEvent) error) func([]*streamv1.StreamEvent) error {
	return func(events []*streamv1.StreamEvent) error {
		for _, event := range events {
			if err := callback(event); err != nil {
				return err
			}
		}
		return nil
	}
}

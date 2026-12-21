package stream

import (
	"bytes"
	"context"

	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/stream/streamv1"
)

// ReasonBlockNotCaptured is the reason of a gap for a block whose block frame could not be built, so its writes are dropped.
const ReasonBlockNotCaptured = "the block frame was not captured, its writes were dropped"

// Listener implements storetypes.ABCIListener: it copies what a block produced into frames and pushes them into a ring.
// It reads its arguments and never writes to them, does no I/O, always returns nil and never waits, so baseapp cannot be slowed or failed by it.
// Its pending field is the block frame of the block being committed; baseapp calls ListenFinalizeBlock and ListenCommit one after the other from the consensus connection.
type Listener struct {
	ring       *Ring
	appVersion string
	pending    *streamv1.BlockFrame
}

var _ storetypes.ABCIListener = (*Listener)(nil)

// NewListener returns a listener that pushes into ring and stamps frames with appVersion.
func NewListener(ring *Ring, appVersion string) *Listener {
	return &Listener{ring: ring, appVersion: appVersion}
}

// ListenFinalizeBlock keeps the block frame until the block commits.
func (listener *Listener) ListenFinalizeBlock(_ context.Context, request abci.RequestFinalizeBlock, response abci.ResponseFinalizeBlock) error {
	listener.pending = nil
	finalizeResponse, err := response.Marshal()
	if err != nil {
		return nil
	}
	txHashes := make([][]byte, 0, len(request.Txs))
	txs := make([][]byte, 0, len(request.Txs))
	for _, transaction := range request.Txs {
		txHashes = append(txHashes, cmttypes.Tx(transaction).Hash())
		txs = append(txs, bytes.Clone(transaction))
	}
	listener.pending = &streamv1.BlockFrame{
		Height:           request.Height,
		BlockHash:        bytes.Clone(request.Hash),
		Time:             request.Time,
		AppHash:          bytes.Clone(response.AppHash),
		FinalizeResponse: finalizeResponse,
		TxHashes:         txHashes,
		Txs:              txs,
		AppVersion:       listener.appVersion,
	}
	return nil
}

// ListenCommit pushes the block frame and the writes of the committed block.
func (listener *Listener) ListenCommit(ctx context.Context, _ abci.ResponseCommit, pairs []*storetypes.StoreKVPair) error {
	block := listener.pending
	listener.pending = nil
	height := committedHeight(ctx)
	if block == nil || block.Height != height {
		listener.ring.Push(height, newGap(height, height, ReasonBlockNotCaptured))
		return nil
	}
	writes := copyWrites(pairs)
	listener.ring.Push(height,
		&streamv1.Frame{Body: &streamv1.Frame_Block{Block: block}},
		&streamv1.Frame{Body: &streamv1.Frame_Commit{Commit: &streamv1.CommitFrame{Height: height, Writes: writes}}},
	)
	return nil
}

// committedHeight is the height baseapp commits; baseapp always passes an sdk.Context, and 0 marks a context without one.
func committedHeight(ctx context.Context) int64 {
	if sdkContext, ok := ctx.(sdk.Context); ok {
		return sdkContext.BlockHeight()
	}
	return 0
}

// copyWrites copies the pairs into three allocations instead of three per pair, because a block can write thousands of keys inside Commit.
func copyWrites(pairs []*storetypes.StoreKVPair) []*streamv1.StoreWrite {
	byteCount := 0
	for _, pair := range pairs {
		byteCount += len(pair.Key) + len(pair.Value)
	}
	arena := make([]byte, 0, byteCount)
	copyInto := func(source []byte) []byte {
		if source == nil {
			return nil
		}
		start := len(arena)
		arena = append(arena, source...)
		return arena[start:len(arena):len(arena)]
	}
	storage := make([]streamv1.StoreWrite, len(pairs))
	writes := make([]*streamv1.StoreWrite, len(pairs))
	for index, pair := range pairs {
		storage[index] = streamv1.StoreWrite{Store: pair.StoreKey, Key: copyInto(pair.Key), Value: copyInto(pair.Value), Delete: pair.Delete}
		writes[index] = &storage[index]
	}
	return writes
}

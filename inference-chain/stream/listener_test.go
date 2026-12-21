package stream

import (
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/stream/streamv1"
)

const (
	testAppVersion = "v-test"
	testRingBlocks = 4
)

type testBlock struct {
	request  abci.RequestFinalizeBlock
	response abci.ResponseFinalizeBlock
	pairs    []*storetypes.StoreKVPair
}

func newTestBlock(height int64) testBlock {
	return testBlock{
		request: abci.RequestFinalizeBlock{
			Height: height,
			Hash:   []byte{0xb1, byte(height)},
			Time:   time.Unix(1_700_000_000+height, 0).UTC(),
			Txs:    [][]byte{{0x01, byte(height)}, {0x02, byte(height)}},
		},
		response: abci.ResponseFinalizeBlock{
			AppHash: []byte{0xa1, byte(height)},
			TxResults: []*abci.ExecTxResult{
				{Code: 0, GasWanted: 200, GasUsed: 150, Events: []abci.Event{{Type: "sent", Attributes: []abci.EventAttribute{{Key: "amount", Value: "5"}}}}},
				{Code: 7, GasWanted: 300, GasUsed: 300, Log: "failed"},
			},
		},
		pairs: []*storetypes.StoreKVPair{
			{StoreKey: "bank", Key: []byte("balance/a"), Value: []byte{9, byte(height)}},
			{StoreKey: "inference", Key: []byte("params"), Delete: true},
		},
	}
}

func commitContext(height int64) sdk.Context {
	return sdk.Context{}.WithBlockHeight(height)
}

func (block testBlock) run(t *testing.T, listener *Listener) {
	t.Helper()
	require.NoError(t, listener.ListenFinalizeBlock(commitContext(block.request.Height), block.request, block.response))
	require.NoError(t, listener.ListenCommit(commitContext(block.request.Height), abci.ResponseCommit{}, block.pairs))
}

func nextFrames(t *testing.T, ring *Ring, cursor int64) []*streamv1.Frame {
	t.Helper()
	frames, _, found := ring.Next(cursor)
	require.True(t, found, "ring has no block at or above %d", cursor)
	return frames
}

// Test flow:
// 1. Feed the listener one block: a finalize request and response with two transactions, and a commit with a write and a delete.
// 2. Read the frames back from the ring and compare the block frame with the request and response, including the marshalled finalize response, the transaction hashes and the raw transactions.
// 3. The commit frame carries every write in order with its store, key, value and delete flag.
func TestListenerFramesEqualWhatTheBlockProduced(t *testing.T) {
	ring := newTestRing(t, testRingBlocks)
	listener := NewListener(ring, testAppVersion)
	block := newTestBlock(7)
	block.run(t, listener)

	frames := nextFrames(t, ring, 7)
	require.Len(t, frames, 2)
	blockFrame := frames[0].GetBlock()
	require.NotNil(t, blockFrame)
	wantResponse, err := block.response.Marshal()
	require.NoError(t, err)
	require.Equal(t, int64(7), blockFrame.Height)
	require.Equal(t, block.request.Hash, blockFrame.BlockHash)
	require.True(t, block.request.Time.Equal(blockFrame.Time))
	require.Equal(t, block.response.AppHash, blockFrame.AppHash)
	require.Equal(t, wantResponse, blockFrame.FinalizeResponse)
	require.Equal(t, [][]byte{cmttypes.Tx(block.request.Txs[0]).Hash(), cmttypes.Tx(block.request.Txs[1]).Hash()}, blockFrame.TxHashes)
	require.Equal(t, testAppVersion, blockFrame.AppVersion)
	require.Equal(t, block.request.Txs, blockFrame.Txs)

	commitFrame := frames[1].GetCommit()
	require.NotNil(t, commitFrame)
	require.Equal(t, int64(7), commitFrame.Height)
	require.Len(t, commitFrame.Writes, 2)
	for index, pair := range block.pairs {
		write := commitFrame.Writes[index]
		require.Equal(t, pair.StoreKey, write.Store)
		require.Equal(t, pair.Key, write.Key)
		require.Equal(t, pair.Value, write.Value)
		require.Equal(t, pair.Delete, write.Delete)
	}
}

// Test flow:
// 1. Feed the listener a block, then overwrite the request hash, the response app hash and the pair bytes the way a reused buffer would be.
// 2. The frames in the ring still hold the original bytes, the transaction bytes included.
// 3. Marshalling the arguments before and after the calls gives the same bytes, so the listener did not write to them.
func TestListenerCopiesItsInputsAndLeavesThemUntouched(t *testing.T) {
	ring := newTestRing(t, testRingBlocks)
	listener := NewListener(ring, testAppVersion)
	block := newTestBlock(3)
	requestBefore, err := block.request.Marshal()
	require.NoError(t, err)
	responseBefore, err := block.response.Marshal()
	require.NoError(t, err)
	pairsBefore := make([]storetypes.StoreKVPair, 0, len(block.pairs))
	for _, pair := range block.pairs {
		pairsBefore = append(pairsBefore, storetypes.StoreKVPair{StoreKey: pair.StoreKey, Key: append([]byte(nil), pair.Key...), Value: append([]byte(nil), pair.Value...), Delete: pair.Delete})
	}

	block.run(t, listener)

	requestAfter, err := block.request.Marshal()
	require.NoError(t, err)
	responseAfter, err := block.response.Marshal()
	require.NoError(t, err)
	require.Equal(t, requestBefore, requestAfter)
	require.Equal(t, responseBefore, responseAfter)
	for index, pair := range block.pairs {
		require.Equal(t, pairsBefore[index], *pair)
	}

	block.request.Hash[0] = 0xff
	block.response.AppHash[0] = 0xff
	block.pairs[0].Key[0] = 0xff
	block.pairs[0].Value[0] = 0xff
	block.request.Txs[0][0] = 0xff
	frames := nextFrames(t, ring, 3)
	require.Equal(t, byte(0xb1), frames[0].GetBlock().BlockHash[0])
	require.Equal(t, byte(0xa1), frames[0].GetBlock().AppHash[0])
	require.Equal(t, pairsBefore[0].Key, frames[1].GetCommit().Writes[0].Key)
	require.Equal(t, pairsBefore[0].Value, frames[1].GetCommit().Writes[0].Value)
	require.NotEqual(t, byte(0xff), frames[0].GetBlock().Txs[0][0])
}

// Test flow:
// 1. Commit a height that had no finalize call, and then a height whose finalize call was for another height.
// 2. Each leaves one gap frame for its own height, with the reason, and no writes.
// 3. A normal block after them is framed as usual: a stale block frame is never reused.
func TestListenerRecordsAGapWhenTheBlockFrameIsMissing(t *testing.T) {
	ring := newTestRing(t, testRingBlocks)
	listener := NewListener(ring, testAppVersion)

	require.NoError(t, listener.ListenCommit(commitContext(5), abci.ResponseCommit{}, newTestBlock(5).pairs))
	stale := newTestBlock(6)
	require.NoError(t, listener.ListenFinalizeBlock(commitContext(6), stale.request, stale.response))
	require.NoError(t, listener.ListenCommit(commitContext(7), abci.ResponseCommit{}, stale.pairs))
	newTestBlock(8).run(t, listener)

	for _, height := range []int64{5, 7} {
		frames := nextFrames(t, ring, height)
		require.Len(t, frames, 1)
		require.Equal(t, &streamv1.GapFrame{FromHeight: height, ToHeight: height, Reason: ReasonBlockNotCaptured}, frames[0].GetGap())
	}
	require.Len(t, nextFrames(t, ring, 8), 2)
}

// Test flow:
// 1. Run three times the ring capacity in blocks through the listener with no reader attached.
// 2. Every call returns, which is the proof that nothing waits for a reader.
// 3. The ring holds the newest blocks only; a reader at height 1 gets one gap that covers every dropped height and then the oldest held block.
func TestListenerOverflowWithoutAReaderDropsAndNeverBlocks(t *testing.T) {
	ring := newTestRing(t, testRingBlocks)
	listener := NewListener(ring, testAppVersion)
	total := int64(3 * testRingBlocks)
	for height := int64(1); height <= total; height++ {
		newTestBlock(height).run(t, listener)
	}

	oldestHeld := total - testRingBlocks + 1
	frames, next, found := ring.Next(1)
	require.True(t, found)
	require.Equal(t, []*streamv1.Frame{newGap(1, oldestHeld-1, ReasonNotHeld)}, frames)
	require.Equal(t, oldestHeld, next)
	require.Equal(t, oldestHeld, nextFrames(t, ring, next)[0].GetBlock().Height)
}

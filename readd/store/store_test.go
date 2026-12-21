package store

import (
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/stream/streamv1"
)

const (
	testRetention          = 5
	testChangesetRetention = 2
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	heldStore, err := Open("memory", Options{FS: vfs.NewMem(), RetentionHeights: testRetention, ChangesetRetentionHeights: testChangesetRetention})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, heldStore.Close()) })
	return heldStore
}

func writeHeights(t *testing.T, heldStore *Store, from, to int64) {
	t.Helper()
	for height := from; height <= to; height++ {
		block := &streamv1.BlockFrame{Height: height, FinalizeResponse: []byte{byte(height)}, Txs: [][]byte{{byte(height)}}, AppHash: []byte{0xa0}}
		require.NoError(t, heldStore.WriteBlock(block, &streamv1.CommitFrame{Height: height}))
	}
}

// Test flow:
// 1. Write ten heights into a store that keeps five heights and two changesets.
// 2. The oldest held height is 6 and the oldest changeset is 9.
// 3. Reading a pruned height returns ErrNotHeld; reading a held one returns the header joined with the finalize record and the changeset.
func TestRetentionPrunesHeightsAndChangesetsSeparately(t *testing.T) {
	heldStore := openTestStore(t)
	writeHeights(t, heldStore, 1, 10)

	oldest, found, err := heldStore.Oldest()
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(6), oldest)
	oldestChangeset, _, err := heldStore.OldestChangeset()
	require.NoError(t, err)
	require.Equal(t, int64(9), oldestChangeset)

	_, err = heldStore.Read(5)
	require.ErrorIs(t, err, ErrNotHeld)
	entry, err := heldStore.Read(7)
	require.NoError(t, err)
	require.Equal(t, []byte{7}, entry.Block.FinalizeResponse)
	require.Equal(t, [][]byte{{7}}, entry.Block.Txs)
	require.Nil(t, entry.Commit)
	entry, err = heldStore.Read(10)
	require.NoError(t, err)
	require.NotNil(t, entry.Commit)
}

// Test flow:
// 1. An empty store has cursor 0.
// 2. After a block at 3 and a gap 4-8 the cursor is 8, and a read at 6 returns the gap.
// 3. A read at 9 is not held.
func TestCursorCoversGapsAndReadReturnsTheCoveringGap(t *testing.T) {
	heldStore := openTestStore(t)
	cursor, err := heldStore.Cursor()
	require.NoError(t, err)
	require.Zero(t, cursor)

	writeHeights(t, heldStore, 3, 3)
	require.NoError(t, heldStore.WriteGap(&streamv1.GapFrame{FromHeight: 4, ToHeight: 8, Reason: "dropped"}))

	cursor, err = heldStore.Cursor()
	require.NoError(t, err)
	require.Equal(t, int64(8), cursor)
	entry, err := heldStore.Read(6)
	require.NoError(t, err)
	require.Equal(t, int64(8), entry.Gap.ToHeight)
	_, err = heldStore.Read(9)
	require.ErrorIs(t, err, ErrNotHeld)
}

// Test flow:
// 1. Store a gap for heights 2 to 8 and then a block at height 10 in a store that keeps five heights, so heights below 6 are pruned.
// 2. The gap is kept for the heights that are still held: reading 7 returns it, reading 5 is not held.
// 3. A negative retention is refused when the store opens.
func TestPruningKeepsTheHeldPartOfAGapAndNegativeRetentionIsRefused(t *testing.T) {
	heldStore := openTestStore(t)
	require.NoError(t, heldStore.WriteGap(&streamv1.GapFrame{FromHeight: 2, ToHeight: 8, Reason: "dropped"}))
	writeHeights(t, heldStore, 10, 10)

	entry, err := heldStore.Read(7)
	require.NoError(t, err)
	require.Equal(t, int64(8), entry.Gap.ToHeight)
	_, err = heldStore.Read(5)
	require.ErrorIs(t, err, ErrNotHeld)

	_, err = Open("memory", Options{FS: vfs.NewMem(), RetentionHeights: -1})
	require.Error(t, err)
}

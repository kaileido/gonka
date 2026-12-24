package store_test

import (
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/stretchr/testify/require"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"

	"github.com/productscience/inference/stream/streamv1"

	"readd/index"
	"readd/internal/nodefixtures"
	"readd/store"
)

func openIndexed(t *testing.T, fs vfs.FS) *store.Store {
	t.Helper()
	held, err := store.Open("db", store.Options{FS: fs, RetentionHeights: 3, ChangesetRetentionHeights: 3, Indexes: []index.Definition{index.Feegrant}})
	require.NoError(t, err)
	return held
}

func writeHeight(t *testing.T, held *store.Store, height int64, writes ...*streamv1.StoreWrite) {
	t.Helper()
	require.NoError(t, held.WriteBlock(&streamv1.BlockFrame{Height: height}, &streamv1.CommitFrame{Height: height, Writes: writes}))
}

func deletion(write *streamv1.StoreWrite) *streamv1.StoreWrite {
	return &streamv1.StoreWrite{Store: write.Store, Key: write.Key, Delete: true}
}

// readyAt seeds the feegrant index with nothing and completes it at height.
func readyAt(t *testing.T, held *store.Store, height int64) {
	t.Helper()
	require.NoError(t, held.ResetIndex(index.Feegrant))
	require.NoError(t, held.CompleteIndex(index.Feegrant, height, store.DialectCollections))
}

// indexed returns the marker height and the stored values by granter entry key.
func indexed(t *testing.T, held *store.Store) (int64, map[string]string) {
	t.Helper()
	view, err := held.View(index.Feegrant.Name)
	require.NoError(t, err)
	defer func() { require.NoError(t, view.Close()) }()
	iterator, err := view.Iterator(index.FeegrantGranterPrefix, storetypes.PrefixEndBytes(index.FeegrantGranterPrefix))
	require.NoError(t, err)
	defer func() { require.NoError(t, iterator.Close()) }()
	entries := map[string]string{}
	for valid := iterator.First(); valid; valid = iterator.Next() {
		entries[string(iterator.Key())] = string(iterator.Value())
	}
	return view.Height, entries
}

func requireStale(t *testing.T, held *store.Store) {
	t.Helper()
	_, err := held.View(index.Feegrant.Name)
	require.ErrorIs(t, err, store.ErrIndexNotReady)
}

// Test flow:
// 1. Complete an empty index at height 10, then write sampled grants, an overwrite and a delete in later heights.
// 2. Read the index after each height.
// 3. Expect the marker to follow the height, the overwrite to replace the value and the delete to remove the entry.
func TestIndexFollowsWrittenHeights(t *testing.T) {
	held := openIndexed(t, vfs.NewMem())
	defer func() { require.NoError(t, held.Close()) }()
	sample := nodefixtures.Feegrants(t)
	readyAt(t, held, 10)

	writeHeight(t, held, 11, sample[0], sample[1])
	height, entries := indexed(t, held)
	require.EqualValues(t, 11, height)
	require.Len(t, entries, 2)

	overwrite := &streamv1.StoreWrite{Store: sample[0].Store, Key: sample[0].Key, Value: sample[2].Value}
	writeHeight(t, held, 12, overwrite, deletion(sample[1]))
	height, entries = indexed(t, held)
	require.EqualValues(t, 12, height)
	require.Len(t, entries, 1)
	for _, value := range entries {
		require.Equal(t, string(sample[2].Value), value)
	}
}

// Test flow:
// 1. Index one height on a filesystem that keeps only synced data, then stop syncing and write another height.
// 2. Crash by dropping the unsynced data and reopen the store.
// 3. Expect the marker, the cursor and the entries all to be at the first height.
func TestCrashKeepsIndexAndHeightTogether(t *testing.T) {
	fs := vfs.NewStrictMem()
	require.NoError(t, fs.MkdirAll("db", 0o755))
	root, err := fs.OpenDir("")
	require.NoError(t, err)
	require.NoError(t, root.Sync())
	require.NoError(t, root.Close())
	held := openIndexed(t, fs)
	sample := nodefixtures.Feegrants(t)
	readyAt(t, held, 10)
	writeHeight(t, held, 11, sample[0])

	fs.SetIgnoreSyncs(true)
	writeHeight(t, held, 12, sample[1])
	require.NoError(t, held.Close())
	fs.ResetToSyncedState()
	fs.SetIgnoreSyncs(false)

	reopened := openIndexed(t, fs)
	defer func() { require.NoError(t, reopened.Close()) }()
	cursor, err := reopened.Cursor()
	require.NoError(t, err)
	require.EqualValues(t, 11, cursor)
	height, entries := indexed(t, reopened)
	require.EqualValues(t, 11, height)
	require.Len(t, entries, 1)
}

// Test flow:
// 1. Complete the index, then either skip a height, write a gap past the marker or write a key that does not decode.
// 2. Expect the index not to be ready and the invalidation signal, while the block is still stored.
// 3. Expect a frame and a gap at or below the marker to change nothing.
func TestIndexTurnsStale(t *testing.T) {
	sample := nodefixtures.Feegrants(t)
	broken := &streamv1.StoreWrite{Store: sample[0].Store, Key: []byte{0, 200}, Value: []byte{1}}
	for name, cause := range map[string]func(*store.Store){
		"skipped height": func(held *store.Store) { writeHeight(t, held, 12) },
		"gap": func(held *store.Store) {
			require.NoError(t, held.WriteGap(&streamv1.GapFrame{FromHeight: 11, ToHeight: 11}))
		},
		"bad key": func(held *store.Store) { writeHeight(t, held, 11, sample[1], broken) },
	} {
		t.Run(name, func(t *testing.T) {
			held := openIndexed(t, vfs.NewMem())
			defer func() { require.NoError(t, held.Close()) }()
			readyAt(t, held, 10)
			writeHeight(t, held, 9, sample[0])
			require.NoError(t, held.WriteGap(&streamv1.GapFrame{FromHeight: 8, ToHeight: 10}))
			height, entries := indexed(t, held)
			require.EqualValues(t, 10, height)
			require.Empty(t, entries)

			cause(held)

			requireStale(t, held)
			require.Len(t, held.Invalidated(), 1)
			cursor, err := held.Cursor()
			require.NoError(t, err)
			require.GreaterOrEqual(t, cursor, int64(11))
		})
	}
}

// Test flow:
// 1. Store heights 11 and 12 with grants, seed an index as of height 10 and complete it.
// 2. Expect the held changesets replayed and the marker at the cursor.
// 3. Complete an index at a height whose next changeset was pruned and expect ErrNotHeld.
func TestCompleteIndexReplaysHeldChangesets(t *testing.T) {
	held := openIndexed(t, vfs.NewMem())
	defer func() { require.NoError(t, held.Close()) }()
	sample := nodefixtures.Feegrants(t)
	writeHeight(t, held, 11, sample[0], sample[1])
	writeHeight(t, held, 12, deletion(sample[0]))

	readyAt(t, held, 10)
	height, entries := indexed(t, held)
	require.EqualValues(t, 12, height)
	require.Len(t, entries, 1)

	for next := int64(13); next <= 16; next++ {
		writeHeight(t, held, next)
	}
	_, entries = indexed(t, held)
	require.Len(t, entries, 1, "pruning must keep the index entries")
	require.NoError(t, held.ResetIndex(index.Feegrant))
	require.ErrorIs(t, held.CompleteIndex(index.Feegrant, 10, store.DialectCollections), store.ErrNotHeld)
	requireStale(t, held)
}

// Test flow:
// 1. Complete the index at height 10, then write height 11 with a store opened without the index.
// 2. Reopen with the index.
// 3. Expect it not to be ready, and an index completed ahead of the cursor to stay ready.
func TestOpenMarksAnIndexBehindTheCursorStale(t *testing.T) {
	fs := vfs.NewMem()
	held := openIndexed(t, fs)
	readyAt(t, held, 10)
	require.NoError(t, held.Close())
	reopened := openIndexed(t, fs)
	height, _ := indexed(t, reopened)
	require.EqualValues(t, 10, height)
	require.NoError(t, reopened.Close())

	plain, err := store.Open("db", store.Options{FS: fs})
	require.NoError(t, err)
	writeHeight(t, plain, 11)
	require.NoError(t, plain.Close())

	stale := openIndexed(t, fs)
	defer func() { require.NoError(t, stale.Close()) }()
	requireStale(t, stale)
}

package store

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/cockroachdb/pebble"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"

	"github.com/productscience/inference/stream/streamv1"

	"readd/index"
)

var indexMetaPrefix = []byte("ix/meta/")

// ErrIndexNotReady is returned for an index that is empty, stale or being bootstrapped.
var ErrIndexNotReady = errors.New("index is not ready")

// Dialect names the pagination behaviour of the node an index was bootstrapped from.
type Dialect byte

const (
	DialectCollections Dialect = iota + 1
	DialectFiltered
)

// indexMarker is the height an index is complete at; an index with no marker is not ready.
type indexMarker struct {
	height  int64
	dialect Dialect
}

func metaKey(name string) []byte {
	return append(append([]byte{}, indexMetaPrefix...), name...)
}

func (marker indexMarker) encode() []byte {
	return append(binary.BigEndian.AppendUint64(nil, uint64(marker.height)), byte(marker.dialect)) //nolint:gosec // heights are positive
}

func readMarker(reader pebble.Reader, name string) (indexMarker, bool, error) {
	value, closer, err := reader.Get(metaKey(name))
	if errors.Is(err, pebble.ErrNotFound) {
		return indexMarker{}, false, nil
	}
	if err != nil {
		return indexMarker{}, false, fmt.Errorf("read the marker of index %s: %w", name, err)
	}
	defer func() { _ = closer.Close() }()
	if len(value) != heightBytes+1 {
		return indexMarker{}, false, fmt.Errorf("marker of index %s has %d bytes", name, len(value))
	}
	return indexMarker{height: int64(binary.BigEndian.Uint64(value)), dialect: Dialect(value[heightBytes])}, true, nil //nolint:gosec // written by encode
}

func applyOps(batch *pebble.Batch, ops []index.Op) error {
	for _, op := range ops {
		var err error
		if op.Delete {
			err = batch.Delete(op.Key, nil)
		} else {
			err = batch.Set(op.Key, op.Value, nil)
		}
		if err != nil {
			return fmt.Errorf("write index entry %x: %w", op.Key, err)
		}
	}
	return nil
}

// Invalidated receives after an index lost its marker.
func (store *Store) Invalidated() <-chan struct{} {
	return store.invalidated
}

func (store *Store) invalidate(batch *pebble.Batch, name string, reason error) error {
	store.logger.Warn("index is stale", "index", name, "reason", reason)
	select {
	case store.invalidated <- struct{}{}:
	default:
	}
	return batch.Delete(metaKey(name), nil)
}

// indexCommit adds to batch what commit changes in every ready index; the caller holds store.mu.
func (store *Store) indexCommit(batch *pebble.Batch, commit *streamv1.CommitFrame) error {
	for _, definition := range store.indexes {
		marker, ready, err := readMarker(store.db, definition.Name)
		if err != nil {
			return err
		}
		if !ready || commit.Height <= marker.height {
			continue
		}
		if commit.Height != marker.height+1 {
			if err := store.invalidate(batch, definition.Name, fmt.Errorf("height %d follows %d", commit.Height, marker.height)); err != nil {
				return err
			}
			continue
		}
		ops, err := definition.Apply(commit)
		if err != nil {
			if err := store.invalidate(batch, definition.Name, err); err != nil {
				return err
			}
			continue
		}
		if err := applyOps(batch, ops); err != nil {
			return err
		}
		marker.height = commit.Height
		if err := batch.Set(metaKey(definition.Name), marker.encode(), nil); err != nil {
			return err
		}
	}
	return nil
}

// indexGap marks stale every index the gap reaches past; the caller holds store.mu.
func (store *Store) indexGap(batch *pebble.Batch, gap *streamv1.GapFrame) error {
	for _, definition := range store.indexes {
		marker, ready, err := readMarker(store.db, definition.Name)
		if err != nil {
			return err
		}
		if ready && gap.ToHeight > marker.height {
			if err := store.invalidate(batch, definition.Name, fmt.Errorf("gap to height %d after %d", gap.ToHeight, marker.height)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkIndexes marks stale every index whose marker is behind the cursor, which happens when frames were written without it.
func (store *Store) checkIndexes() error {
	cursor, err := store.Cursor()
	if err != nil {
		return err
	}
	batch := store.db.NewBatch()
	defer func() { _ = batch.Close() }()
	for _, definition := range store.indexes {
		marker, ready, err := readMarker(store.db, definition.Name)
		if err != nil {
			return err
		}
		if ready && marker.height < cursor {
			if err := store.invalidate(batch, definition.Name, fmt.Errorf("marker %d is behind the cursor %d", marker.height, cursor)); err != nil {
				return err
			}
		}
	}
	return batch.Commit(pebble.Sync)
}

// IndexReady reports whether the named index has a marker.
func (store *Store) IndexReady(name string) (bool, error) {
	_, ready, err := readMarker(store.db, name)
	return ready, err
}

// ResetIndex removes the marker and every entry of the index in one batch, so a bootstrap can seed it.
func (store *Store) ResetIndex(definition index.Definition) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	batch := store.db.NewBatch()
	defer func() { _ = batch.Close() }()
	if err := batch.Delete(metaKey(definition.Name), nil); err != nil {
		return err
	}
	for _, prefix := range definition.Prefixes {
		if err := batch.DeleteRange(prefix, storetypes.PrefixEndBytes(prefix), nil); err != nil {
			return fmt.Errorf("clear index %s: %w", definition.Name, err)
		}
	}
	return batch.Commit(pebble.Sync)
}

// SeedIndex writes entries of an index that has no marker yet.
func (store *Store) SeedIndex(ops []index.Op) error {
	batch := store.db.NewBatch()
	defer func() { _ = batch.Close() }()
	if err := applyOps(batch, ops); err != nil {
		return err
	}
	return batch.Commit(pebble.NoSync)
}

// CompleteIndex replays the held changesets above height into a seeded index and sets its marker; ErrNotHeld when one of them is missing.
func (store *Store) CompleteIndex(definition index.Definition, height int64, dialect Dialect) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	cursor, err := store.Cursor()
	if err != nil {
		return err
	}
	batch := store.db.NewBatch()
	defer func() { _ = batch.Close() }()
	marker := indexMarker{height: height, dialect: dialect}
	for next := height + 1; next <= cursor; next++ {
		commit := &streamv1.CommitFrame{}
		found, err := store.get(heightKey(changesetPrefix, next), commit)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("replay index %s from %d to %d: changeset %d: %w", definition.Name, height+1, cursor, next, ErrNotHeld)
		}
		ops, err := definition.Apply(commit)
		if err != nil {
			return err
		}
		if err := applyOps(batch, ops); err != nil {
			return err
		}
		marker.height = next
	}
	if err := batch.Set(metaKey(definition.Name), marker.encode(), nil); err != nil {
		return err
	}
	return batch.Commit(pebble.Sync)
}

// View reads one index and its marker height from one snapshot.
type View struct {
	Height   int64
	Dialect  Dialect
	snapshot *pebble.Snapshot
}

// View returns the named index as it is now, or ErrIndexNotReady; the caller closes it.
func (store *Store) View(name string) (*View, error) {
	snapshot := store.db.NewSnapshot()
	marker, ready, err := readMarker(snapshot, name)
	if err == nil && !ready {
		err = ErrIndexNotReady
	}
	if err != nil {
		return nil, errors.Join(err, snapshot.Close())
	}
	return &View{Height: marker.height, Dialect: marker.dialect, snapshot: snapshot}, nil
}

// Iterator returns an iterator over the keys from lower up to but not including upper.
func (view *View) Iterator(lower, upper []byte) (*pebble.Iterator, error) {
	return view.snapshot.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
}

// Close releases the snapshot.
func (view *View) Close() error {
	return view.snapshot.Close()
}

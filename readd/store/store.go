// Package store keeps the frames readd ingested in its own Pebble database.
package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"

	"github.com/productscience/inference/stream/streamv1"

	"readd/index"
)

// DefaultRetentionHeights is how many heights keep their header and finalize record.
const DefaultRetentionHeights = 200_000

// DefaultChangesetRetentionHeights is how many heights keep their store writes.
const DefaultChangesetRetentionHeights = 20_000

const heightBytes = 8

var (
	headerPrefix    = []byte("h/")
	bodyPrefix      = []byte("fb/")
	changesetPrefix = []byte("cs/")
	gapPrefix       = []byte("gp/")
)

// ErrNotHeld is returned when a requested height has been pruned or was never held.
var ErrNotHeld = errors.New("height is not held")

// Options configure a Store; zero retentions select the defaults and a nil FS the disk.
type Options struct {
	FS                        vfs.FS
	RetentionHeights          int64
	ChangesetRetentionHeights int64
	// Indexes are the secondary indexes kept up with the written frames.
	Indexes []index.Definition
	Logger  *slog.Logger
}

// Entry is what the store holds for one height: a block with its changeset, or a gap that covers the height.
type Entry struct {
	Block  *streamv1.BlockFrame
	Commit *streamv1.CommitFrame
	Gap    *streamv1.GapFrame
}

// Store is the Pebble database of readd.
type Store struct {
	db                        *pebble.DB
	retentionHeights          int64
	changesetRetentionHeights int64
	indexes                   []index.Definition
	logger                    *slog.Logger
	invalidated               chan struct{}
	// mu orders the frame writes against the completion of an index bootstrap.
	mu sync.Mutex
}

// Open opens or creates the database at path.
func Open(path string, options Options) (*Store, error) {
	if options.RetentionHeights < 0 || options.ChangesetRetentionHeights < 0 {
		return nil, fmt.Errorf("retention must not be negative, got %d and %d", options.RetentionHeights, options.ChangesetRetentionHeights)
	}
	db, err := pebble.Open(path, &pebble.Options{FS: options.FS})
	if err != nil {
		return nil, fmt.Errorf("open pebble at %s: %w", path, err)
	}
	store := &Store{db: db, retentionHeights: options.RetentionHeights, changesetRetentionHeights: options.ChangesetRetentionHeights, indexes: options.Indexes, logger: options.Logger, invalidated: make(chan struct{}, 1)}
	if store.logger == nil {
		store.logger = slog.Default()
	}
	if store.retentionHeights == 0 {
		store.retentionHeights = DefaultRetentionHeights
	}
	if store.changesetRetentionHeights == 0 {
		store.changesetRetentionHeights = DefaultChangesetRetentionHeights
	}
	if err := store.checkIndexes(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return store, nil
}

// Close closes the database.
func (store *Store) Close() error {
	return store.db.Close()
}

func heightKey(prefix []byte, height int64) []byte {
	key := make([]byte, len(prefix)+heightBytes)
	copy(key, prefix)
	binary.BigEndian.PutUint64(key[len(prefix):], uint64(height)) //nolint:gosec // heights are positive
	return key
}

func keyHeight(prefix, key []byte) int64 {
	return int64(binary.BigEndian.Uint64(key[len(prefix):])) //nolint:gosec // written by heightKey
}

// prefixEnd returns the smallest key above every key that starts with prefix.
func prefixEnd(prefix []byte) []byte {
	end := bytes.Clone(prefix)
	end[len(end)-1]++
	return end
}

type marshaler interface{ Marshal() ([]byte, error) }

func setMessage(batch *pebble.Batch, key []byte, message marshaler) error {
	value, err := message.Marshal()
	if err != nil {
		return fmt.Errorf("marshal %s: %w", key, err)
	}
	return batch.Set(key, value, nil)
}

// WriteBlock stores a block and its commit and prunes what the retention no longer keeps, in one batch.
func (store *Store) WriteBlock(block *streamv1.BlockFrame, commit *streamv1.CommitFrame) error {
	if block.Height != commit.Height {
		return fmt.Errorf("block height %d and commit height %d differ", block.Height, commit.Height)
	}
	header := *block
	header.FinalizeResponse = nil
	header.Txs = nil
	body := &streamv1.BlockFrame{Height: block.Height, FinalizeResponse: block.FinalizeResponse, Txs: block.Txs}
	store.mu.Lock()
	defer store.mu.Unlock()
	batch := store.db.NewBatch()
	defer func() { _ = batch.Close() }()
	if err := setMessage(batch, heightKey(headerPrefix, block.Height), &header); err != nil {
		return err
	}
	if err := setMessage(batch, heightKey(bodyPrefix, block.Height), body); err != nil {
		return err
	}
	if err := setMessage(batch, heightKey(changesetPrefix, block.Height), commit); err != nil {
		return err
	}
	if err := store.indexCommit(batch, commit); err != nil {
		return err
	}
	if err := store.prune(batch, block.Height); err != nil {
		return err
	}
	return batch.Commit(pebble.Sync)
}

// WriteGap stores a gap frame under its first height.
func (store *Store) WriteGap(gap *streamv1.GapFrame) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	batch := store.db.NewBatch()
	defer func() { _ = batch.Close() }()
	if err := setMessage(batch, heightKey(gapPrefix, gap.FromHeight), gap); err != nil {
		return err
	}
	if err := store.indexGap(batch, gap); err != nil {
		return err
	}
	return batch.Commit(pebble.Sync)
}

func (store *Store) prune(batch *pebble.Batch, tip int64) error {
	oldestKept := tip - store.retentionHeights + 1
	if oldestKept > 0 {
		if err := store.clipGap(batch, oldestKept); err != nil {
			return err
		}
		for _, prefix := range [][]byte{headerPrefix, bodyPrefix, gapPrefix} {
			if err := batch.DeleteRange(heightKey(prefix, 0), heightKey(prefix, oldestKept), nil); err != nil {
				return fmt.Errorf("prune %s: %w", prefix, err)
			}
		}
	}
	oldestChangeset := tip - store.changesetRetentionHeights + 1
	if oldestChangeset > 0 {
		if err := batch.DeleteRange(heightKey(changesetPrefix, 0), heightKey(changesetPrefix, oldestChangeset), nil); err != nil {
			return fmt.Errorf("prune %s: %w", changesetPrefix, err)
		}
	}
	return nil
}

// clipGap rewrites the gap that straddles oldestKept to start there, so the heights it covers that are still held keep their gap.
func (store *Store) clipGap(batch *pebble.Batch, oldestKept int64) error {
	iterator, err := store.db.NewIter(&pebble.IterOptions{LowerBound: gapPrefix, UpperBound: prefixEnd(gapPrefix)})
	if err != nil {
		return fmt.Errorf("iterate gaps: %w", err)
	}
	defer func() { _ = iterator.Close() }()
	if !iterator.SeekLT(heightKey(gapPrefix, oldestKept)) {
		return nil
	}
	gap := &streamv1.GapFrame{}
	if err := gap.Unmarshal(iterator.Value()); err != nil {
		return fmt.Errorf("unmarshal gap: %w", err)
	}
	if gap.ToHeight < oldestKept {
		return nil
	}
	gap.FromHeight = oldestKept
	return setMessage(batch, heightKey(gapPrefix, oldestKept), gap)
}

func (store *Store) get(key []byte, message interface{ Unmarshal([]byte) error }) (bool, error) {
	value, closer, err := store.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", key, err)
	}
	defer func() { _ = closer.Close() }()
	if err := message.Unmarshal(value); err != nil {
		return false, fmt.Errorf("unmarshal %s: %w", key, err)
	}
	return true, nil
}

// ReadBlock returns the block held for height without its changeset; ErrNotHeld when no block exists.
func (store *Store) ReadBlock(height int64) (*streamv1.BlockFrame, error) {
	block, found, err := store.readBlock(height)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotHeld
	}
	return block, nil
}

func (store *Store) readBlock(height int64) (*streamv1.BlockFrame, bool, error) {
	header := &streamv1.BlockFrame{}
	found, err := store.get(heightKey(headerPrefix, height), header)
	if err != nil || !found {
		return nil, false, err
	}
	body := &streamv1.BlockFrame{}
	if found, err = store.get(heightKey(bodyPrefix, height), body); err != nil || !found {
		return nil, false, fmt.Errorf("height %d has a header and no finalize record: %w", height, errors.Join(err, ErrNotHeld))
	}
	header.FinalizeResponse = body.FinalizeResponse
	header.Txs = body.Txs
	return header, true, nil
}

// Read returns the block with its changeset held for height, or the gap that covers it; ErrNotHeld when neither exists.
func (store *Store) Read(height int64) (Entry, error) {
	header, found, err := store.readBlock(height)
	if err != nil {
		return Entry{}, err
	}
	if !found {
		return store.readGap(height)
	}
	commit := &streamv1.CommitFrame{}
	if found, err = store.get(heightKey(changesetPrefix, height), commit); err != nil {
		return Entry{}, err
	} else if !found {
		commit = nil
	}
	return Entry{Block: header, Commit: commit}, nil
}

func (store *Store) readGap(height int64) (Entry, error) {
	iterator, err := store.db.NewIter(&pebble.IterOptions{LowerBound: gapPrefix, UpperBound: prefixEnd(gapPrefix)})
	if err != nil {
		return Entry{}, fmt.Errorf("iterate gaps: %w", err)
	}
	defer func() { _ = iterator.Close() }()
	if !iterator.SeekLT(heightKey(gapPrefix, height+1)) {
		return Entry{}, ErrNotHeld
	}
	gap := &streamv1.GapFrame{}
	if err := gap.Unmarshal(iterator.Value()); err != nil {
		return Entry{}, fmt.Errorf("unmarshal gap: %w", err)
	}
	if gap.ToHeight < height {
		return Entry{}, ErrNotHeld
	}
	return Entry{Gap: gap}, nil
}

func (store *Store) edge(prefix []byte, last bool) (int64, bool, error) {
	iterator, err := store.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return 0, false, fmt.Errorf("iterate %s: %w", prefix, err)
	}
	defer func() { _ = iterator.Close() }()
	valid := iterator.First()
	if last {
		valid = iterator.Last()
	}
	if !valid {
		return 0, false, nil
	}
	return keyHeight(prefix, iterator.Key()), true, nil
}

// Oldest returns the lowest height that has a block, and false when the store holds none.
func (store *Store) Oldest() (int64, bool, error) {
	return store.edge(headerPrefix, false)
}

// OldestChangeset returns the lowest height whose store writes are still held, and false when none is.
func (store *Store) OldestChangeset() (int64, bool, error) {
	return store.edge(changesetPrefix, false)
}

// Cursor returns the last height the store has seen, a block or the end of a gap, and 0 for an empty store.
func (store *Store) Cursor() (int64, error) {
	tip, _, err := store.edge(headerPrefix, true)
	if err != nil {
		return 0, err
	}
	iterator, err := store.db.NewIter(&pebble.IterOptions{LowerBound: gapPrefix, UpperBound: prefixEnd(gapPrefix)})
	if err != nil {
		return 0, fmt.Errorf("iterate gaps: %w", err)
	}
	defer func() { _ = iterator.Close() }()
	if iterator.Last() {
		gap := &streamv1.GapFrame{}
		if err := gap.Unmarshal(iterator.Value()); err != nil {
			return 0, fmt.Errorf("unmarshal gap: %w", err)
		}
		tip = max(tip, gap.ToHeight)
	}
	return tip, nil
}

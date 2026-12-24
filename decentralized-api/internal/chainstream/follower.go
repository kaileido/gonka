// Package chainstream follows the blocks readd streams and answers unchanged state queries from memory. See README.md.
package chainstream

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"common/logging"
	"common/queryapi/docs"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	"github.com/productscience/inference/x/inference/types"
)

// QuietLimit is how long a feed may bring nothing before dapi stops counting on it.
const QuietLimit = 30 * time.Second

const (
	reuseBlocks = docs.WindowBlocks
	sweepBlocks = 2 * reuseBlocks
)

// Clock is the time a Follower runs on; tests drive it by hand.
type Clock interface {
	docs.Clock
	Now() time.Time
}

// Follower keeps the last block readd streamed and the query answers that are still current; it stays unused until the stream and the node gave one height with the same hash.
type Follower struct {
	source          *docs.ReaddSource
	blockResultsURL string
	clock           Clock

	mu           sync.Mutex
	dependencies *docs.Dependencies
	entries      map[entryKey]entry
	applied      int64
	appliedAt    time.Time
	knownHeight  int64
	streamBlock  block
	nodeBlock    block
	trusted      bool
	off          bool
}

type block struct {
	height int64
	hash   string
}

type entryKey struct {
	method  string
	request string
}

type entry struct {
	answer abci.ResponseQuery
	asOf   int64
}

// New returns a follower of the readd service at readdURL, or nil when readdURL is empty.
func New(readdURL string, clock Clock) (*Follower, error) {
	if readdURL == "" {
		return nil, nil
	}
	source, err := docs.NewReaddSource(readdURL, nil, clock)
	if err != nil {
		return nil, err
	}
	blockResultsURL, err := url.JoinPath(readdURL, blockResultsPath)
	if err != nil {
		return nil, err
	}
	return &Follower{
		source:          source,
		blockResultsURL: blockResultsURL,
		clock:           clock,
		dependencies:    docs.NewDependencies(queryPrefixes),
		entries:         make(map[entryKey]entry),
	}, nil
}

// Follow reads the stream until ctx ends; announce gets each event after its writes are applied.
func (f *Follower) Follow(ctx context.Context, announce func(docs.CommitEvent)) {
	events, err := f.source.Subscribe(ctx, 0)
	if err != nil {
		logging.Error("Failed to subscribe to readd", types.EventProcessing, "error", err)
		return
	}
	for event := range events {
		f.Apply(event)
		announce(event)
	}
}

// Apply records a stream event: its height and the keys it wrote.
func (f *Follower) Apply(event docs.CommitEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dependencies.Apply(event)
	f.applied, f.appliedAt = event.Height, f.clock.Now()
	f.streamBlock = block{height: event.Height, hash: cmtbytes.HexBytes(event.BlockHash).String()}
	f.compareBlocks()
}

// NoteHeight stops answers older than height, a block dapi has learned of. A nil Follower ignores it.
func (f *Follower) NoteHeight(height int64) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.knownHeight = max(f.knownHeight, height)
}

// NodeBlock is NoteHeight for a block the node announced, with its hash in hex.
func (f *Follower) NodeBlock(height int64, hash string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.knownHeight = max(f.knownHeight, height)
	f.nodeBlock = block{height: height, hash: strings.ToUpper(hash)}
	f.compareBlocks()
}

func (f *Follower) compareBlocks() {
	if f.off || f.streamBlock.height != f.nodeBlock.height || f.streamBlock.hash == "" || f.nodeBlock.hash == "" {
		return
	}
	f.trusted = f.streamBlock == f.nodeBlock
	if !f.trusted {
		f.off = true
		logging.Error("readd and the node have different blocks at one height, readd is off until restart", types.EventProcessing,
			"height", f.nodeBlock.height, "readd_hash", f.streamBlock.hash, "node_hash", f.nodeBlock.hash)
	}
}

// Covers reports whether readd is on the node's chain and has streamed height.
func (f *Follower) Covers(height int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.trusted && height <= f.applied
}

// Lookup returns the kept answer if the node would still give it; on a miss asOf is the height to pass to Keep, 0 when the answer cannot be reused.
func (f *Follower) Lookup(method string, request []byte) (answer abci.ResponseQuery, asOf int64, hit bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, listed := queryPrefixes[docs.DocKind(method)]; !listed || !f.trusted {
		return abci.ResponseQuery{}, 0, false
	}
	kept, found := f.entries[entryKey{method, string(request)}]
	if !found || f.applied < f.knownHeight || f.clock.Now().Sub(f.appliedAt) > QuietLimit ||
		f.applied-kept.asOf >= reuseBlocks || !f.unchangedSince(method, kept.asOf) {
		return abci.ResponseQuery{}, f.applied, false
	}
	answer, err := atHeight(method, kept.answer, f.applied)
	return answer, f.applied, err == nil
}

// Keep stores the node's answer to a query for which Lookup returned asOf.
func (f *Follower) Keep(method string, request []byte, answer abci.ResponseQuery, asOf int64) {
	if asOf == 0 || answer.Height > asOf || !reusable(method, answer) {
		return
	}
	if answer.Height < asOf {
		logging.Warn("The node answered below the height readd streamed, the answer is not reused", types.EventProcessing,
			"method", method, "node_height", answer.Height, "readd_height", asOf)
		return
	}
	stored, err := atHeight(method, answer, 0)
	if err != nil {
		logging.Warn("Query answer cannot be reused", types.EventProcessing, "method", method, "error", err)
		return
	}
	fresh := entry{answer: stored, asOf: asOf}

	f.mu.Lock()
	defer f.mu.Unlock()
	key := entryKey{method, string(request)}
	if kept, found := f.entries[key]; found {
		if kept.asOf > asOf {
			return
		}
		if f.contradicts(method, kept, fresh) {
			f.dependencies.Disable(docs.DocKind(method))
			logging.Error("A query answer changed without a write to its keys, the query is no longer answered from memory", types.EventProcessing,
				"method", method, "kept_at", kept.asOf, "height", asOf)
			return
		}
	}
	f.entries[key] = fresh
	for other, kept := range f.entries {
		if f.applied-kept.asOf >= sweepBlocks {
			delete(f.entries, other)
		}
	}
}

// contradicts reports whether two answers differ although the stream shows no write between them, which means queryPrefixes is wrong.
func (f *Follower) contradicts(method string, kept, fresh entry) bool {
	return f.unchangedSince(method, kept.asOf) && (kept.answer.Code != fresh.answer.Code || !bytes.Equal(kept.answer.Value, fresh.answer.Value))
}

func (f *Follower) unchangedSince(method string, height int64) bool {
	changed, known := f.dependencies.KeyHeight(docs.DocKind(method), f.applied)
	return known && changed <= height
}

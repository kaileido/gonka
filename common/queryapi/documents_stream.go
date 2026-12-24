package queryapi

import (
	"bytes"
	"context"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	blstypes "github.com/productscience/inference/x/bls/types"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi/docs"
)

// streamedKeyMarker keeps the keys of stream-served documents apart from the keys of documents built per committed height.
const streamedKeyMarker = "s"

// A shadow rebuild is retried once before a difference counts, because a builder that skips a failed node read, as pricing does, gives different bytes for one failed read; its rebuild is bounded by shadowTimeout.
const (
	shadowAttempts = 2
	shadowTimeout  = 10 * time.Second
)

// currentEpochDependency is the key /v2 reads for the epoch of a document that has none of its own, so a kept document is rebuilt when the epoch changes.
var currentEpochDependency = docs.Dep{Store: inferencetypes.StoreKey, Prefix: inferencetypes.EffectiveEpochIndexPrefix.Bytes()}

// kindDependencies are the store prefixes each kind's builder reads, found by following the keeper query it calls down to its store reads, and the current epoch.
// A kind absent from it is rebuilt at every committed height: models carries its build time, the restrictions answer is computed from the block height, the PoC batches query also reads account public keys from the auth store, and the epoch and participants documents have their own lifetimes.
var kindDependencies = map[docs.DocKind][]docs.Dep{
	docs.KindGovernanceModels:       {currentEpochDependency, {Store: inferencetypes.StoreKey, Prefix: inferencetypes.ModelsPrefix.Bytes()}},
	docs.KindGovernanceModelsLegacy: {currentEpochDependency, {Store: inferencetypes.StoreKey, Prefix: inferencetypes.ModelsPrefix.Bytes()}},
	docs.KindPricing:                {currentEpochDependency, {Store: inferencetypes.StoreKey, Prefix: inferencetypes.EpochGroupDataPrefix.Bytes()}},
	docs.KindBridgeAddresses:        {currentEpochDependency, {Store: inferencetypes.StoreKey, Prefix: inferencetypes.BridgeContractAddressesPrefix.Bytes()}},
	docs.KindBLSEpoch:               {currentEpochDependency, blsDependency(blstypes.EpochBLSDataPrefix), blsDependency(blstypes.DealerPartPrefix), blsDependency(blstypes.VerificationSubmissionPrefix), blsDependency(blstypes.DealerComplaintPrefix)},
}

func blsDependency(prefix []byte) docs.Dep { return docs.Dep{Store: blstypes.StoreKey, Prefix: prefix} }

// ShadowObserver hears the outcome of each shadow check.
type ShadowObserver interface {
	ShadowChecked(mismatched bool)
}

// StreamOptions configures stream invalidation.
// ShadowRate is the share of stream-served documents to rebuild and compare, in [0, 1]; Random returns a value in [0, 1) and defaults to math/rand; Observer may be nil.
// Context ends the shadow rebuilds that are still running, and defaults to a context that never ends.
type StreamOptions struct {
	ShadowRate float64
	Random     func() float64
	Observer   ShadowObserver
	Context    context.Context
}

type streamState struct {
	dependencies *docs.Dependencies
	options      StreamOptions

	mu       sync.Mutex
	checking map[docs.DocKind]bool
}

// EnableStream makes a kind that declares its store prefixes keep one document across the heights that did not write them, and turns on the shadow check of those documents.
// The commit source must report the prefixes each height wrote in CommitEvent.Written. Call it before the handlers serve.
func (d *DocumentHandlers) EnableStream(options StreamOptions) {
	if options.Random == nil {
		options.Random = rand.Float64
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	d.stream = &streamState{
		dependencies: docs.NewDependencies(kindDependencies),
		options:      options,
		checking:     make(map[docs.DocKind]bool),
	}
}

// DisabledKinds is how many kinds the shadow check returned to a rebuild at every height.
func (d *DocumentHandlers) DisabledKinds() int {
	if d.stream == nil {
		return 0
	}
	return d.stream.dependencies.Disabled()
}

// documentKey is the sharedRead key of a document at committed, and whether it is shared by the heights that did not write its prefixes.
// A document built under a streamed key keeps the height it was built at.
func (d *DocumentHandlers) documentKey(kind docs.DocKind, argument string, committed int64) (key string, streamed bool) {
	if d.stream == nil {
		return argument + heightKeySeparator + heightKey(committed), false
	}
	keyHeight, streamed := d.stream.dependencies.KeyHeight(kind, committed)
	if streamed {
		return argument + heightKeySeparator + streamedKeyMarker + heightKey(keyHeight), true
	}
	return argument + heightKeySeparator + heightKey(keyHeight), false
}

// checkShadow rebuilds a sampled share of the stream-served documents built before committed and compares the bytes.
// A mismatch means a declared dependency missed a write: the kind goes back to a rebuild at every height and is logged once.
func (s *streamState) checkShadow(kind docs.DocKind, served *docs.Doc, committed int64, rebuild func(context.Context) (*docs.Doc, error)) {
	if served.Height >= committed || s.options.Random() >= s.dependencies.ShadowRate(committed, s.options.ShadowRate) {
		return
	}
	s.mu.Lock()
	busy := s.checking[kind]
	s.checking[kind] = true
	s.mu.Unlock()
	if busy {
		return
	}
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.checking, kind)
			s.mu.Unlock()
		}()
		mismatched := true
		for attempt := 0; attempt < shadowAttempts && mismatched; attempt++ {
			ctx, cancel := context.WithTimeout(s.options.Context, shadowTimeout)
			fresh, err := rebuild(ctx)
			cancel()
			if err != nil {
				slog.Warn("shadow check: rebuild failed", "kind", kind, "height", committed, "error", err)
				return
			}
			mismatched = !bytes.Equal(fresh.V1, served.V1)
		}
		if mismatched && s.dependencies.Disable(kind) {
			slog.Error("shadow check: stream-served document differs from a rebuild, the kind is rebuilt at every height until restart", "kind", kind, "served_height", served.Height, "height", committed)
		}
		if s.options.Observer != nil {
			s.options.Observer.ShadowChecked(mismatched)
		}
	}()
}

package queryapi

import (
	"context"
	"strconv"
	"time"

	"common/queryapi/docs"
)

// epochCoresKept is how many epochs' unchanging part is held: the current one and a few recent ones.
const epochCoresKept = 8

// heightKeySeparator joins an epoch and a height in a document key.
const heightKeySeparator = "@"

// currentEpochCoresKept is how many cores the current epoch's pool holds: the current epoch and the one that replaces it.
const currentEpochCoresKept = 2

// The current epoch has reads of its own, so a run over many epoch numbers cannot take the slot it needs; the others keep the bound of Handlers' numbered-epoch answers.
var (
	currentEpochDocumentsRead = withMaxKeys(currentEpochParticipantsRead, heightDocumentKeys)
	currentEpochCoresRead     = withMaxKeys(currentEpochParticipantsRead, currentEpochCoresKept)
	otherEpochDocumentsRead   = epochParticipantsRead
	otherEpochCoresRead       = withMaxKeys(epochParticipantsRead, epochCoresKept)
)

func withMaxKeys(cfg sharedReadConfig, maxKeys int) sharedReadConfig {
	cfg.maxKeys = maxKeys
	return cfg
}

// epochClass says how an epoch relates to the chain's current epoch at one height.
type epochClass int

const (
	// epochCurrent is the chain's current epoch.
	epochCurrent epochClass = iota
	// epochPast is below the current epoch, so its participants no longer change.
	epochPast
	// epochOther is above the current epoch, or one whose relation could not be read.
	epochOther
)

// epochDocuments builds the participants document of one epoch at one height from two reads of different age.
// The core (stored participants, proof, block, validators) is written once before the epoch starts, so it is read once per epoch.
// The excluded list changes while the epoch is current, so it is read once per height, and once more only for a document that is not yet settled.
type epochDocuments struct {
	current *epochPool
	others  *epochPool
	now     func() time.Time
}

// epochPool is the documents and cores of one class of epochs, with the limits of its own reads.
type epochPool struct {
	documents *sharedRead[*docs.Doc]
	cores     *sharedRead[*epochCore]
}

func newEpochDocuments(now func() time.Time) *epochDocuments {
	return &epochDocuments{
		current: newCurrentEpochPool(now),
		others:  newEpochPool(now, otherEpochDocumentsRead, otherEpochCoresRead),
		now:     now,
	}
}

// newCurrentEpochPool keeps a complete core only for the config's one block: an upgrade can rewrite the current epoch's stored participants, so an hour is too long.
func newCurrentEpochPool(now func() time.Time) *epochPool {
	pool := newEpochPool(now, currentEpochDocumentsRead, currentEpochCoresRead)
	pool.cores.lifetime = func(core *epochCore, _ time.Duration) (time.Duration, time.Duration, bool) {
		if core.complete() {
			return 0, 0, false
		}
		return incompleteEpochKeep, incompleteEpochKeep, true
	}
	return pool
}

func newEpochPool(now func() time.Time, documentsRead, coresRead sharedReadConfig) *epochPool {
	e := &epochPool{
		documents: newSharedRead[*docs.Doc](documentsRead),
		cores:     newSharedRead[*epochCore](coresRead),
	}
	e.documents.now, e.cores.now = now, now
	e.documents.lifetime = func(doc *docs.Doc, _ time.Duration) (time.Duration, time.Duration, bool) {
		var keep time.Duration
		switch {
		case doc.Freshness == docs.Immutable:
			keep = pastEpochKeep
		case !doc.Complete:
			keep = incompleteEpochKeep
		default:
			keep = heightDocumentKeep
		}
		return keep, keep, true
	}
	e.cores.lifetime = func(core *epochCore, _ time.Duration) (time.Duration, time.Duration, bool) {
		keep := incompleteEpochKeep
		if core.complete() {
			keep = pastEpochKeep
		}
		return keep, keep, true
	}
	return e
}

// get returns the participants document of epoch at height. A document of a past epoch no longer depends on the height, so it is shared by every height.
func (e *epochDocuments) get(ctx context.Context, epoch uint64, height int64, class epochClass, at ChainClient) (*docs.Doc, error) {
	pool, past := e.others, class == epochPast
	if class == epochCurrent {
		pool = e.current
	}
	epochKey := strconv.FormatUint(epoch, 10)
	documentKey := epochKey
	if !past {
		documentKey += heightKeySeparator + heightKey(height)
	}
	return pool.documents.get(ctx, documentKey, func(loadCtx context.Context) (*docs.Doc, error) {
		core, err := pool.cores.get(loadCtx, epochKey, func(coreCtx context.Context) (*epochCore, error) {
			return loadEpochCore(coreCtx, at, epoch, height)
		})
		if err != nil {
			return nil, err
		}
		excluded, excludedLoaded := getExcludedParticipants(loadCtx, at, epoch)
		complete := core.complete() && excludedLoaded
		freshness := docs.Block
		if past && complete {
			freshness = docs.Immutable
		}
		return docs.NewDoc(docs.DocKey{Kind: docs.KindEpochParticipants, Arg: epochKey},
			height, epoch, freshness, complete, core.response(excluded), e.now())
	})
}

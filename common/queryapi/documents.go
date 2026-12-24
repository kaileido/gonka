package queryapi

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/labstack/echo/v4"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi/docs"
	"common/queryapi/gen"
)

// heightDocumentKeep is how long a document built for one height is kept: past the last request of that height, short enough that a stalled commit source does not hold an old height for good.
const heightDocumentKeep = time.Minute

// sourceSilentLimit is how long the committed height may stay unchanged before the routes read the chain per request again: a stalled source, or a halted chain, must not keep answers at an old height.
const sourceSilentLimit = time.Minute

// Documents are keyed by the committed height, so at most this many heights of one kind are held.
const heightDocumentKeys = 4

// The limits of a read that builds a document once per height: the build, the wait of a caller, the concurrent builds and the callers queued behind them.
const (
	heightReadRetry      = time.Second
	heightReadLoadLimit  = 10 * time.Second
	heightReadCallerWait = 10 * time.Second
	heightReadSlots      = 2
	heightReadSlotWait   = 2 * time.Second
	heightReadMaxWaiting = 2
)

// epochLatestRead is the read of the documents built once per height; epochNumberAtRead, the number of the current epoch, shares its limits.
var (
	epochLatestRead = sharedReadConfig{
		fresh:      heightDocumentKeep,
		usable:     heightDocumentKeep,
		retry:      heightReadRetry,
		loadLimit:  heightReadLoadLimit,
		callerWait: heightReadCallerWait,
		slots:      heightReadSlots,
		slotWait:   heightReadSlotWait,
		maxWaiting: heightReadMaxWaiting,
		maxKeys:    heightDocumentKeys,
	}
	epochNumberAtRead = epochLatestRead
)

// DocumentHandlers serves the epoch clock, the epoch participants, the participants list and the routes of documents_routes.go from documents built at a committed height and stored as encoded bytes.
// Until the first commit is known it serves exactly as Handlers does.
// The documents go through the same sharedRead limits as Handlers: one load per key, a bounded number of loads and keys, a busy answer for a slow node.
// The commitFeed field hands committed heights to the /v2 event worker and is nil until NewV2Handlers sets it; a height that finds it full is dropped, and the worker sees the gap.
type DocumentHandlers struct {
	*Handlers
	chainAt func(height int64) ChainClient
	now     func() time.Time

	// committed is the highest height a commit source reported, 0 until the first, and committedAt when it was reported, in Unix nanoseconds.
	committed   atomic.Int64
	committedAt atomic.Int64

	epochLatest  *sharedRead[*docs.Doc]
	participants *sharedRead[*docs.Doc]
	epochs       *epochDocuments
	epochNumbers *sharedRead[uint64]
	// reads holds the documents of the routes in documents_routes.go, one read per kind.
	reads map[docs.DocKind]*sharedRead[*docs.Doc]

	commitFeed chan docs.CommitEvent
	stream     *streamState
}

var _ gen.ServerInterface = (*DocumentHandlers)(nil)

// NewDocumentHandlers wraps handlers for client; chainAt returns the same node's clients pinned to a height.
func NewDocumentHandlers(client ChainClient, chainAt func(height int64) ChainClient, now func() time.Time) *DocumentHandlers {
	d := &DocumentHandlers{
		Handlers:     NewHandlers(client),
		chainAt:      chainAt,
		now:          now,
		epochLatest:  newSharedRead[*docs.Doc](epochLatestRead),
		participants: newSharedRead[*docs.Doc](allParticipantsRead),
		epochs:       newEpochDocuments(now),
		epochNumbers: newSharedRead[uint64](epochNumberAtRead),
		reads:        routeDocumentReads(now),
	}
	d.participants.lifetime = func(_ *docs.Doc, took time.Duration) (time.Duration, time.Duration, bool) {
		return participantsLifetime(gen.ParticipantsResponse{}, took)
	}
	d.epochLatest.now, d.participants.now, d.epochNumbers.now = now, now, now
	return d
}

// MarkDirty records a committed height; a document keyed by height is not served at a newer one, while the participants list and a past epoch's document keep their own longer lifetimes.
// A resync needs nothing more. It must be called from one goroutine.
func (d *DocumentHandlers) MarkDirty(event docs.CommitEvent) {
	newer := event.Height > d.committed.Load()
	if !newer && !event.Resync {
		return
	}
	if d.stream != nil {
		d.stream.dependencies.Apply(event)
	}
	if newer {
		d.committedAt.Store(d.now().UnixNano())
		d.committed.Store(event.Height)
	}
	if d.commitFeed == nil {
		return
	}
	select {
	case d.commitFeed <- event:
	default:
	}
}

// committedHeight is the height documents are built at, or 0 when none is known or the source has been silent for sourceSilentLimit.
func (d *DocumentHandlers) committedHeight() int64 {
	height := d.committed.Load()
	if height == 0 || d.now().Sub(time.Unix(0, d.committedAt.Load())) > sourceSilentLimit {
		return 0
	}
	return height
}

func heightKey(height int64) string { return strconv.FormatInt(height, 10) }

func (d *DocumentHandlers) GetEpoch(ctx echo.Context, epoch string) error {
	height := d.committedHeight()
	if height == 0 || epoch != "latest" {
		return d.Handlers.GetEpoch(ctx, epoch)
	}
	doc, err := d.epochLatestDocument(ctx.Request().Context(), height)
	if err != nil {
		return sharedReadError(ctx, err)
	}
	return docs.Serve(ctx, doc)
}

// epochLatestDocument is the epoch clock document at height.
func (d *DocumentHandlers) epochLatestDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return d.epochLatest.get(ctx, heightKey(height), func(loadCtx context.Context) (*docs.Doc, error) {
		response, err := buildEpochResponse(loadCtx, d.chainAt(height))
		if err != nil {
			return nil, err
		}
		return docs.NewDoc(docs.DocKey{Kind: docs.KindEpochLatest}, height, response.LatestEpoch.Index, docs.Block, true, response, d.now())
	})
}

func (d *DocumentHandlers) GetParticipants(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetParticipants(ctx)
	}
	doc, err := d.participantsDocument(ctx.Request().Context(), height)
	if err != nil {
		return sharedReadError(ctx, err)
	}
	return docs.Serve(ctx, doc)
}

// participantsDocument is the participants list document, built at height unless a younger one is still held.
func (d *DocumentHandlers) participantsDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return d.participants.get(ctx, "all", func(loadCtx context.Context) (*docs.Doc, error) {
		response, err := scanParticipantsFrom(loadCtx, d.chainAt(height))
		if err != nil {
			return nil, err
		}
		return docs.NewDoc(docs.DocKey{Kind: docs.KindParticipantsAll}, height, 0, docs.Block, true, response, d.now())
	})
}

func (d *DocumentHandlers) GetEpochParticipants(ctx echo.Context, epochString string) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetEpochParticipants(ctx, epochString)
	}
	doc, err := d.epochParticipantsDocument(ctx.Request().Context(), epochString, height)
	if err != nil {
		return sharedReadError(ctx, err)
	}
	return docs.Serve(ctx, doc)
}

// epochParticipantsDocument is the participants document of epochString, a number or "current", at height.
// A bad number is refused before any chain read, with an HTTP error.
func (d *DocumentHandlers) epochParticipantsDocument(reqCtx context.Context, epochString string, height int64) (*docs.Doc, error) {
	var epoch uint64
	if epochString != "current" {
		parsed, err := getEpochFromParam(reqCtx, epochString, nil)
		if err != nil {
			return nil, err
		}
		if parsed == 0 {
			return nil, echo.NewHTTPError(http.StatusBadRequest, "Epoch enumeration starts with 1")
		}
		epoch = parsed
	}

	// The current number is read at the same height as the data, so an epoch that ends later cannot look past with data read while it was current.
	current, currentErr := d.currentEpochAt(reqCtx, height)
	if epochString == "current" {
		if currentErr != nil {
			return nil, currentErr
		}
		epoch = current
	}
	class := epochOther
	switch {
	case currentErr != nil:
	case epoch == current:
		class = epochCurrent
	case epoch < current:
		class = epochPast
	}
	return d.epochs.get(reqCtx, epoch, height, class, d.chainAt(height))
}

// currentEpochAt reads the chain's current epoch number at height, once per height.
func (d *DocumentHandlers) currentEpochAt(ctx context.Context, height int64) (uint64, error) {
	return d.epochNumbers.get(ctx, heightKey(height), func(loadCtx context.Context) (uint64, error) {
		response, err := d.chainAt(height).InferenceQueryClient().GetCurrentEpoch(loadCtx, &inferencetypes.QueryGetCurrentEpochRequest{})
		if err != nil {
			return 0, err
		}
		return response.Epoch, nil
	})
}

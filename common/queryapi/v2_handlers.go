package queryapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/cosmos/cosmos-sdk/version"
	"github.com/labstack/echo/v4"

	"common/queryapi/docs"
	"common/queryapi/gen"
	"common/queryapi/v2api"
)

// SourceNameNone is the commit source name /v2/status reports when documents are not built per committed height.
const SourceNameNone = "none"

// The encodings of one document: the plain data, and the data with its proof.
const (
	variantPlain = 0
	variantProof = 1
)

// bridgeChainPattern is what a bridge chain name may look like.
var bridgeChainPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Kinds of /v2 answers that no stored document backs, named for their ETags.
const (
	kindStatus   docs.DocKind = "status"
	kindVersions docs.DocKind = "versions"
)

// notReadyDetail is what a /v2 route says before it has a committed height.
const notReadyDetail = "no committed height is known yet"

// silentSourceDetail is what it says once the height it had is older than sourceSilentLimit.
const silentSourceDetail = "the commit source has reported no new height for over a minute"

// V2Handlers serves the /v2 routes from the documents /v1 serves, wrapped in the envelope of package v2api.
// Without documents, a commit source of none, every route but /v2/status answers 503 not_ready.
// publishedETag is the ETag the last doc event announced and lastPublishedHeight the last height published; only PublishCommit touches them.
type V2Handlers struct {
	documents  *DocumentHandlers
	sourceName string
	events     *docs.EventHub
	clock      docs.Clock

	publishedETag       string
	lastPublishedHeight int64
}

// NewV2Handlers returns the /v2 routes over documents, which may be nil.
// It owns the event hub that /v2/events streams; RunEvents publishes into it.
func NewV2Handlers(documents *DocumentHandlers, sourceName string, clock docs.Clock) *V2Handlers {
	v := &V2Handlers{documents: documents, sourceName: sourceName, clock: clock}
	if documents != nil {
		v.events = docs.NewEventHub()
		documents.commitFeed = make(chan docs.CommitEvent, eventQueueSize)
	}
	return v
}

// Events is the hub /v2/events streams from, or nil when there are no documents.
func (v *V2Handlers) Events() *docs.EventHub { return v.events }

// Register mounts the /v2 routes on e.
func (v *V2Handlers) Register(e *echo.Echo) {
	e.GET("/v2/status", v.getStatus)
	e.GET("/v2/versions", v.getVersions)
	e.GET("/v2/epochs/current", v.getEpoch)
	e.GET("/v2/epochs/:epoch/participants", v.getEpochParticipants)
	e.GET("/v2/participants", v.getParticipants)
	e.GET("/v2/participants/:address", v.getParticipant)
	e.GET("/v2/models", v.documentRoute(func(d *DocumentHandlers) documentGetter { return d.modelsDocument }))
	e.GET("/v2/pricing", v.documentRoute(func(d *DocumentHandlers) documentGetter { return d.pricingDocument }))
	e.GET("/v2/governance/models", v.documentRoute(func(d *DocumentHandlers) documentGetter { return d.governanceModelsDocument }))
	e.GET("/v2/restrictions", v.documentRoute(func(d *DocumentHandlers) documentGetter { return d.restrictionsStatusDocument }))
	e.GET("/v2/restrictions/exemptions", v.documentRoute(func(d *DocumentHandlers) documentGetter { return d.restrictionsExemptionsDocument }))
	e.GET("/v2/restrictions/exemptions/:id/usage/:account", v.getExemptionUsage)
	e.GET("/v2/bridge/addresses", v.getBridgeAddresses)
	e.GET("/v2/bls/epochs/:id", v.getBLSEpoch)
	e.GET("/v2/bls/signatures/:id", v.getBLSSignature)
	e.GET("/v2/poc/batches", v.getPoCBatches)
	e.GET(v2api.EventsPath, v.getEvents)
}

// committedHeight is the height /v2 answers are built at.
func (v *V2Handlers) committedHeight() (int64, error) {
	if v.documents == nil {
		return 0, v2api.NewFailure(http.StatusServiceUnavailable, v2api.CodeNotReady, "commit source is "+SourceNameNone)
	}
	// Read before the height, so a first commit landing in between is not reported as a silent source.
	detail := notReadyDetail
	if v.documents.committed.Load() != 0 {
		detail = silentSourceDetail
	}
	height := v.documents.committedHeight()
	if height == 0 {
		return 0, v2api.NewFailure(http.StatusServiceUnavailable, v2api.CodeNotReady, detail)
	}
	return height, nil
}

// readError turns an error of a document read into the error /v2 answers with; a busy read becomes 503 busy.
func (v *V2Handlers) readError(err error) error {
	if errors.Is(err, errChainReadBusy) {
		return v2api.NewFailure(http.StatusServiceUnavailable, v2api.CodeBusy, errChainReadBusy.Error())
	}
	return grpcErrorToHTTP(err)
}

// envelopeEpoch is the epoch a document belongs to; a document with none of its own gets the chain's current epoch at the committed height, a read the event worker already makes there.
func (v *V2Handlers) envelopeEpoch(ctx context.Context, doc *docs.Doc, committed int64) (uint64, error) {
	if doc.Epoch != 0 {
		return doc.Epoch, nil
	}
	return v.documents.currentEpochAt(ctx, committed)
}

// serveDocument answers with the encoding of variant of doc, built once by project from its source.
func (v *V2Handlers) serveDocument(ctx echo.Context, doc *docs.Doc, committed int64, variant int, project func(source any) any) error {
	epoch, err := v.envelopeEpoch(ctx.Request().Context(), doc, committed)
	if err != nil {
		return v.readError(err)
	}
	body, err := doc.Encoded(variant, func(built *docs.Doc) ([]byte, error) {
		return v2api.Encode(v2api.Envelope{Height: built.Height, Epoch: epoch, Data: project(built.Source)})
	})
	if err != nil {
		return err
	}
	meta := v2api.Meta{
		Height:    doc.Height,
		Epoch:     epoch,
		ETag:      v2api.ETag(doc.Key.Kind, doc.ETag, strconv.Itoa(variant), strconv.FormatUint(epoch, 10)),
		Immutable: doc.Freshness == docs.Immutable,
	}
	return v2api.Serve(ctx, meta, body)
}

func asSource(source any) any { return source }

// documentRoute serves a document that needs no argument.
func (v *V2Handlers) documentRoute(getter func(*DocumentHandlers) documentGetter) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		height, err := v.committedHeight()
		if err != nil {
			return err
		}
		return v.serveDocumentAt(ctx, height, getter(v.documents))
	}
}

func (v *V2Handlers) serveDocumentAt(ctx echo.Context, height int64, get documentGetter) error {
	doc, err := get(ctx.Request().Context(), height)
	if err != nil {
		return v.readError(err)
	}
	return v.serveDocument(ctx, doc, height, variantPlain, asSource)
}

// statusData is the data of /v2/status.
type statusData struct {
	Height int64  `json:"height"`
	Source string `json:"source"`
	Ready  bool   `json:"ready"`
}

func (v *V2Handlers) getStatus(ctx echo.Context) error {
	var height int64
	if v.documents != nil {
		height = v.documents.committedHeight()
	}
	data := statusData{Height: height, Source: v.sourceName, Ready: height != 0}
	return v2api.ServeValue(ctx, kindStatus, v2api.Envelope{Height: height, Data: data})
}

// versionsData is the data of /v2/versions.
type versionsData struct {
	APIVersion  gen.ApiVersion  `json:"api_version"`
	NodeVersion gen.NodeVersion `json:"node_version"`
}

func (v *V2Handlers) getVersions(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	response, err := v.documents.chainAt(height).CometServiceClient().GetNodeInfo(ctx.Request().Context(), &cmtservice.GetNodeInfoRequest{})
	if err != nil {
		return v.readError(err)
	}
	nodeVersion := response.ApplicationVersion
	data := versionsData{
		APIVersion:  gen.ApiVersion{ApplicationName: version.AppName, Version: version.Version, Commit: version.Commit},
		NodeVersion: gen.NodeVersion{ApplicationName: nodeVersion.Name, Version: nodeVersion.Version, Commit: nodeVersion.GitCommit},
	}
	return v2api.ServeValue(ctx, kindVersions, v2api.Envelope{Height: height, Data: data})
}

func (v *V2Handlers) getEpoch(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	return v.serveDocumentAt(ctx, height, v.documents.epochLatestDocument)
}

func (v *V2Handlers) getBridgeAddresses(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	chainName := ctx.QueryParam("chain")
	if !bridgeChainPattern.MatchString(chainName) {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "chain must match "+bridgeChainPattern.String())
	}
	return v.serveDocumentAt(ctx, height, v.documents.bridgeAddressesDocument(chainName))
}

func (v *V2Handlers) getBLSEpoch(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	id, err := strconv.ParseUint(ctx.Param("id"), 10, 64)
	if err != nil {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "id must be an unsigned integer")
	}
	if id == 0 {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "id must be at least 1")
	}
	return v.serveDocumentAt(ctx, height, v.documents.blsEpochDocument(id))
}

func (v *V2Handlers) getPoCBatches(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	stageHeight, err := strconv.ParseInt(ctx.QueryParam("height"), 10, 64)
	if err != nil || stageHeight < 1 {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "height must be a positive integer")
	}
	return v.serveDocumentAt(ctx, height, v.documents.pocBatchesDocument(stageHeight))
}

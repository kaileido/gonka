package queryapi

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi/docs"
	"common/queryapi/gen"
)

const (
	// argumentDocumentKeys is how many arguments of one kind are held, whatever heights they were built at.
	argumentDocumentKeys = 64
	// pocDocumentKeys is lower because one PoC batches body is large.
	pocDocumentKeys = 8
	// argumentDocumentSlots and argumentDocumentWaiting let the arguments in use rebuild together at a new height, each at its first request.
	argumentDocumentSlots   = 4
	argumentDocumentWaiting = 16
)

var (
	argumentDocumentsRead = argumentRead(argumentDocumentKeys)
	pocDocumentsRead      = argumentRead(pocDocumentKeys)
)

func argumentRead(maxKeys int) sharedReadConfig {
	config := withMaxKeys(epochLatestRead, maxKeys)
	config.slots, config.maxWaiting = argumentDocumentSlots, argumentDocumentWaiting
	return config
}

// routeDocumentReads is the read of every kind served by serveAtHeight: one per kind, so a run of arguments of one route cannot take the slots of another.
func routeDocumentReads(now func() time.Time) map[docs.DocKind]*sharedRead[*docs.Doc] {
	configs := map[docs.DocKind]sharedReadConfig{
		docs.KindModels:                 epochLatestRead,
		docs.KindPricing:                epochLatestRead,
		docs.KindGovernanceModels:       epochLatestRead,
		docs.KindGovernanceModelsLegacy: epochLatestRead,
		docs.KindRestrictionsStatus:     epochLatestRead,
		docs.KindRestrictionsExemptions: epochLatestRead,
		docs.KindBridgeAddresses:        argumentDocumentsRead,
		docs.KindBLSEpoch:               argumentDocumentsRead,
		docs.KindPoCBatches:             pocDocumentsRead,
	}
	reads := make(map[docs.DocKind]*sharedRead[*docs.Doc], len(configs))
	for kind, config := range configs {
		read := newSharedRead[*docs.Doc](config)
		read.now = now
		reads[kind] = read
	}
	return reads
}

// documentAtHeight returns the document of kind and argument at height, built by build on a miss.
// The key carries the height, so the next committed height never reads this one, unless stream invalidation shows that the height did not write what the kind reads.
func documentAtHeight[V any](ctx context.Context, d *DocumentHandlers, height int64, kind docs.DocKind, argument string, build func(context.Context, ChainClient) (V, error)) (*docs.Doc, error) {
	rebuild := func(loadCtx context.Context) (*docs.Doc, error) {
		value, err := build(loadCtx, d.chainAt(height))
		if err != nil {
			return nil, err
		}
		return docs.NewDoc(docs.DocKey{Kind: kind, Arg: argument}, height, 0, docs.Block, true, value, d.now())
	}
	key, streamed := d.documentKey(kind, argument, height)
	doc, err := d.reads[kind].get(ctx, key, rebuild)
	if err == nil && streamed {
		d.stream.checkShadow(kind, doc, height, rebuild)
	}
	return doc, err
}

// storedReadError answers a busy read with 503 and Retry-After and passes any other error on unchanged, so a route keeps the status it has without the store.
func storedReadError(ctx echo.Context, err error) error {
	if errors.Is(err, errChainReadBusy) {
		return sharedReadError(ctx, err)
	}
	return err
}

// documentGetter returns one document at a committed height; /v1 and /v2 both serve what it returns.
type documentGetter func(ctx context.Context, height int64) (*docs.Doc, error)

// serveDocument answers with the document get returns at height; a build error reaches the client as the request-time handler would send it.
func serveDocument(ctx echo.Context, height int64, get documentGetter) error {
	doc, err := get(ctx.Request().Context(), height)
	if err != nil {
		return storedReadError(ctx, err)
	}
	return docs.Serve(ctx, doc)
}

func (d *DocumentHandlers) modelsDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return documentAtHeight(ctx, d, height, docs.KindModels, "", func(loadCtx context.Context, at ChainClient) (gen.ModelsListResponse, error) {
		return buildModels(loadCtx, at, d.now())
	})
}

func (d *DocumentHandlers) pricingDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return documentAtHeight(ctx, d, height, docs.KindPricing, "", buildPricing)
}

func (d *DocumentHandlers) governanceModelsDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return documentAtHeight(ctx, d, height, docs.KindGovernanceModels, "", buildGovernanceModels)
}

func (d *DocumentHandlers) governanceModelsLegacyDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return documentAtHeight(ctx, d, height, docs.KindGovernanceModelsLegacy, "", buildGovernanceModelsLegacy)
}

func (d *DocumentHandlers) restrictionsStatusDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return documentAtHeight(ctx, d, height, docs.KindRestrictionsStatus, "", buildRestrictionsStatus)
}

func (d *DocumentHandlers) restrictionsExemptionsDocument(ctx context.Context, height int64) (*docs.Doc, error) {
	return documentAtHeight(ctx, d, height, docs.KindRestrictionsExemptions, "", buildRestrictionsExemptions)
}

func (d *DocumentHandlers) bridgeAddressesDocument(chainName string) documentGetter {
	return func(ctx context.Context, height int64) (*docs.Doc, error) {
		return documentAtHeight(ctx, d, height, docs.KindBridgeAddresses, chainName, func(loadCtx context.Context, at ChainClient) (gen.BridgeAddressesResponse, error) {
			return buildBridgeAddresses(loadCtx, at, chainName)
		})
	}
}

func (d *DocumentHandlers) blsEpochDocument(id uint64) documentGetter {
	return func(ctx context.Context, height int64) (*docs.Doc, error) {
		return documentAtHeight(ctx, d, height, docs.KindBLSEpoch, strconv.FormatUint(id, 10), func(loadCtx context.Context, at ChainClient) (gen.BLSEpochResponse, error) {
			return buildBLSEpoch(loadCtx, at, id)
		})
	}
}

func (d *DocumentHandlers) pocBatchesDocument(epoch int64) documentGetter {
	return func(ctx context.Context, height int64) (*docs.Doc, error) {
		return documentAtHeight(ctx, d, height, docs.KindPoCBatches, strconv.FormatInt(epoch, 10), func(loadCtx context.Context, at ChainClient) (*inferencetypes.QueryPocBatchesForStageResponse, error) {
			return buildPoCBatches(loadCtx, at, epoch)
		})
	}
}

func (d *DocumentHandlers) GetModels(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetModels(ctx)
	}
	return serveDocument(ctx, height, d.modelsDocument)
}

func (d *DocumentHandlers) GetPricing(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetPricing(ctx)
	}
	return serveDocument(ctx, height, d.pricingDocument)
}

func (d *DocumentHandlers) GetGovernanceModels(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetGovernanceModels(ctx)
	}
	return serveDocument(ctx, height, d.governanceModelsDocument)
}

func (d *DocumentHandlers) GetGovernanceModelsLegacy(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetGovernanceModelsLegacy(ctx)
	}
	return serveDocument(ctx, height, d.governanceModelsLegacyDocument)
}

func (d *DocumentHandlers) GetRestrictionsStatus(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetRestrictionsStatus(ctx)
	}
	return serveDocument(ctx, height, d.restrictionsStatusDocument)
}

func (d *DocumentHandlers) GetRestrictionsExemptions(ctx echo.Context) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetRestrictionsExemptions(ctx)
	}
	return serveDocument(ctx, height, d.restrictionsExemptionsDocument)
}

func (d *DocumentHandlers) GetBridgeAddresses(ctx echo.Context, params gen.GetBridgeAddressesParams) error {
	height := d.committedHeight()
	if height == 0 || !bridgeChainPattern.MatchString(params.Chain) {
		return d.Handlers.GetBridgeAddresses(ctx, params)
	}
	return serveDocument(ctx, height, d.bridgeAddressesDocument(params.Chain))
}

func (d *DocumentHandlers) GetBLSEpoch(ctx echo.Context, id uint64) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetBLSEpoch(ctx, id)
	}
	return serveDocument(ctx, height, d.blsEpochDocument(id))
}

// GetBLSEpochs is the alias of GetBLSEpoch; Handlers.GetBLSEpochs calls its own GetBLSEpoch, so it is repeated here.
func (d *DocumentHandlers) GetBLSEpochs(ctx echo.Context, id uint64) error {
	return d.GetBLSEpoch(ctx, id)
}

func (d *DocumentHandlers) GetPoCBatches(ctx echo.Context, epoch int64) error {
	height := d.committedHeight()
	if height == 0 {
		return d.Handlers.GetPoCBatches(ctx, epoch)
	}
	return serveDocument(ctx, height, d.pocBatchesDocument(epoch))
}

package queryapi

import (
	"context"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/productscience/inference/x/inference/types"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/logging"
	"common/queryapi/v1compat"
)

// Ported from decentralized-api/internal/server/public/get_poc_batches_handler.go:12
// Change: also returns 404 for a non-nil response with an empty PocBatch slice,
// not only when the response itself is nil.
func (h *Handlers) GetPoCBatches(ctx echo.Context, epoch int64) error {
	response, err := buildPoCBatches(ctx.Request().Context(), h.chain, epoch)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

// buildPoCBatches returns the batches of the PoC stage that starts at the block height epoch; a chain error is returned as it came.
func buildPoCBatches(reqCtx context.Context, c ChainClient, epoch int64) (*inferencetypes.QueryPocBatchesForStageResponse, error) {
	logging.Debug("getPoCBatches", types.PoC, "epoch", epoch)
	resp, err := c.InferenceQueryClient().PocBatchesForStage(reqCtx, &inferencetypes.QueryPocBatchesForStageRequest{BlockHeight: epoch})
	if err != nil {
		logging.Error("Failed to get PoC batches.", types.PoC, "epoch", epoch)
		return nil, err
	}
	if resp == nil || len(resp.PocBatch) == 0 {
		return nil, echo.NewHTTPError(http.StatusNotFound, fmt.Sprintf("PoC batches batches not found. epoch = %d", epoch))
	}
	return resp, nil
}

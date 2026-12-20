package queryapi

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	restrictionstypes "github.com/productscience/inference/x/restrictions/types"

	"common/queryapi/v1compat"
)

// Ported from decentralized-api/internal/server/public/restrictions_handlers.go:11
func (h *Handlers) GetRestrictionsStatus(ctx echo.Context) error {
	response, err := buildRestrictionsStatus(ctx.Request().Context(), h.chain)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildRestrictionsStatus(reqCtx context.Context, c ChainClient) (*restrictionstypes.QueryTransferRestrictionStatusResponse, error) {
	response, err := c.RestrictionsQueryClient().TransferRestrictionStatus(reqCtx, &restrictionstypes.QueryTransferRestrictionStatusRequest{})
	if err != nil {
		return nil, grpcErrorToHTTP(err)
	}
	return response, nil
}

// Ported from decentralized-api/internal/server/public/restrictions_handlers.go:20
func (h *Handlers) GetRestrictionsExemptions(ctx echo.Context) error {
	response, err := buildRestrictionsExemptions(ctx.Request().Context(), h.chain)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildRestrictionsExemptions(reqCtx context.Context, c ChainClient) (*restrictionstypes.QueryTransferExemptionsResponse, error) {
	response, err := c.RestrictionsQueryClient().TransferExemptions(reqCtx, &restrictionstypes.QueryTransferExemptionsRequest{})
	if err != nil {
		return nil, grpcErrorToHTTP(err)
	}
	return response, nil
}

// Ported from decentralized-api/internal/server/public/restrictions_handlers.go:29
func (h *Handlers) GetRestrictionsExemptionUsage(ctx echo.Context, id string, account string) error {
	response, err := h.chain.RestrictionsQueryClient().ExemptionUsage(
		ctx.Request().Context(),
		&restrictionstypes.QueryExemptionUsageRequest{
			ExemptionId:    id,
			AccountAddress: account,
		},
	)
	if err != nil {
		return grpcErrorToHTTP(err)
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

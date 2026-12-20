package queryapi

import (
	"context"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi/gen"
	"common/queryapi/v1compat"
)

// See: decentralized-api/internal/server/public/bridge_handlers.go:375
func (h *Handlers) GetBridgeAddresses(ctx echo.Context, params gen.GetBridgeAddressesParams) error {
	response, err := buildBridgeAddresses(ctx.Request().Context(), h.chain, params.Chain)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildBridgeAddresses(reqCtx context.Context, c ChainClient, chainName string) (gen.BridgeAddressesResponse, error) {
	resp, err := c.InferenceQueryClient().BridgeAddressesByChain(reqCtx, &inferencetypes.QueryBridgeAddressesByChainRequest{ChainId: chainName})
	if err != nil {
		return gen.BridgeAddressesResponse{}, echo.NewHTTPError(http.StatusInternalServerError, fmt.Sprintf("Failed to get addresses for chain '%s': %v", chainName, err))
	}

	var addresses []string
	for _, a := range resp.Addresses {
		addresses = append(addresses, a.Address)
	}
	return gen.BridgeAddressesResponse{
		ChainName: chainName,
		ChainId:   chainName,
		Addresses: addresses,
	}, nil
}

package queryapi

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi/gen"
	"common/queryapi/v1compat"
)

// Ported from decentralized-api/internal/server/public/get_models_handler.go:10
func (h *Handlers) GetModels(ctx echo.Context) error {
	response, err := buildModels(ctx.Request().Context(), h.chain, time.Now())
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

// buildModels lists the models of the current epoch group; created is the time every entry reports.
func buildModels(reqCtx context.Context, c ChainClient, created time.Time) (gen.ModelsListResponse, error) {
	qc := c.InferenceQueryClient()

	// Get the current epoch group to find out which models are active.
	currentEpoch, err := qc.CurrentEpochGroupData(reqCtx, &inferencetypes.QueryCurrentEpochGroupDataRequest{})
	if err != nil {
		return gen.ModelsListResponse{}, grpcErrorToHTTP(err)
	}

	parentEpochData := currentEpoch.GetEpochGroupData()
	models := make([]gen.ModelDescriptor, 0, len(parentEpochData.SubGroupModels))
	createdAt := created.Unix()

	// Iterate over the subgroup models to get the snapshot for each one.
	for _, modelId := range parentEpochData.SubGroupModels {
		req := &inferencetypes.QueryGetEpochGroupDataRequest{
			EpochIndex: parentEpochData.EpochIndex,
			ModelId:    modelId,
		}
		modelEpochData, err := qc.EpochGroupData(reqCtx, req)
		if err != nil {
			// If a model subgroup is listed but not found, skip it without failing the whole request.
			continue
		}

		if modelEpochData.EpochGroupData.ModelSnapshot != nil {
			m := modelEpochData.EpochGroupData.ModelSnapshot
			object := "model"
			desc := gen.ModelDescriptor{
				Object:           &object,
				Id:               m.Id,
				Name:             m.Id,
				Created:          createdAt,
				InputModalities:  []string{"text"},
				OutputModalities: []string{"text"},
				ContextLength:    m.ContextWindow,
				MaxOutputLength:  m.ContextWindow,
			}
			if m.HfRepo != "" {
				hfRepo := m.HfRepo
				desc.HuggingFaceId = &hfRepo
			}
			models = append(models, desc)
		}
	}

	return gen.ModelsListResponse{
		Object: "list",
		Data:   models,
	}, nil
}

// Ported from decentralized-api/internal/server/public/get_models_handler.go:45
func (h *Handlers) GetGovernanceModels(ctx echo.Context) error {
	response, err := buildGovernanceModels(ctx.Request().Context(), h.chain)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildGovernanceModels(reqCtx context.Context, c ChainClient) (governanceModelsResponse, error) {
	modelsResponse, err := c.InferenceQueryClient().ModelsAll(reqCtx, &inferencetypes.QueryModelsAllRequest{})
	if err != nil {
		return governanceModelsResponse{}, grpcErrorToHTTP(err)
	}
	return governanceModelsResponse{Models: modelsResponse.Model}, nil
}

// Ported from decentralized-api/internal/server/public/get_models_handler.go:62
// TODO: Remove later - response format used by old dashboard.
// GetGovernanceModelsLegacy is a temporary compatibility endpoint.
// It mirrors governance models but preserves the legacy chain-gateway field name: "model".
func (h *Handlers) GetGovernanceModelsLegacy(ctx echo.Context) error {
	response, err := buildGovernanceModelsLegacy(ctx.Request().Context(), h.chain)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildGovernanceModelsLegacy(reqCtx context.Context, c ChainClient) (map[string]any, error) {
	modelsResponse, err := c.InferenceQueryClient().ModelsAll(reqCtx, &inferencetypes.QueryModelsAllRequest{})
	if err != nil {
		return nil, grpcErrorToHTTP(err)
	}
	return map[string]any{"model": modelsResponse.Model}, nil
}

// Ported from decentralized-api/internal/server/public/get_pricing_handler.go:14
func (h *Handlers) GetPricing(ctx echo.Context) error {
	response, err := buildPricing(ctx.Request().Context(), h.chain)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildPricing(reqCtx context.Context, c ChainClient) (gen.PricingDto, error) {
	qc := c.InferenceQueryClient()

	// FIXME: handle epoch 0, there's a default price specifically for that,
	// but at the moment you just return 0 (since when epoch == 0 you get empty struct from CurrentEpochGroupData)
	response, err := qc.CurrentEpochGroupData(reqCtx, &inferencetypes.QueryCurrentEpochGroupDataRequest{})
	if err != nil {
		return gen.PricingDto{}, grpcErrorToHTTP(err)
	}

	unitOfComputePrice := response.EpochGroupData.UnitOfComputePrice
	parentEpochData := response.GetEpochGroupData()
	models := make([]gen.ModelPriceDto, 0, len(parentEpochData.SubGroupModels))

	for _, modelId := range parentEpochData.SubGroupModels {
		req := &inferencetypes.QueryGetEpochGroupDataRequest{
			EpochIndex: parentEpochData.EpochIndex,
			ModelId:    modelId,
		}
		modelEpochData, err := qc.EpochGroupData(reqCtx, req)
		if err != nil {
			continue
		}

		if modelEpochData.EpochGroupData.ModelSnapshot != nil {
			m := modelEpochData.EpochGroupData.ModelSnapshot
			pricePerToken := m.UnitsOfComputePerToken * uint64(unitOfComputePrice)
			models = append(models, gen.ModelPriceDto{
				Id:                     m.Id,
				UnitsOfComputePerToken: m.UnitsOfComputePerToken,
				PricePerToken:          pricePerToken,
			})
		}
	}

	return gen.PricingDto{
		UnitOfComputePrice: uint64(unitOfComputePrice),
		Models:             models,
	}, nil
}

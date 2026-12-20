package queryapi

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi/gen"
)

// Ported from decentralized-api/internal/server/public/get_models_handler.go:10
func (h *Handlers) GetModels(ctx echo.Context) error {
	qc := h.chain.InferenceQueryClient()
	reqCtx := ctx.Request().Context()

	// Get the current epoch group to find out which models are active.
	currentEpoch, err := qc.CurrentEpochGroupData(reqCtx, &inferencetypes.QueryCurrentEpochGroupDataRequest{})
	if err != nil {
		return grpcErrorToHTTP(err)
	}

	parentEpochData := currentEpoch.GetEpochGroupData()
	models := make([]gen.ModelDescriptor, 0, len(parentEpochData.SubGroupModels))
	createdAt := time.Now().Unix()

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

	return ctx.JSON(http.StatusOK, gen.ModelsListResponse{
		Object: "list",
		Data:   models,
	})
}

// Ported from decentralized-api/internal/server/public/get_models_handler.go:45
func (h *Handlers) GetGovernanceModels(ctx echo.Context) error {
	qc := h.chain.InferenceQueryClient()
	reqCtx := ctx.Request().Context()

	modelsResponse, err := qc.ModelsAll(reqCtx, &inferencetypes.QueryModelsAllRequest{})
	if err != nil {
		return grpcErrorToHTTP(err)
	}

	return ctx.JSON(http.StatusOK, governanceModelsResponse{
		Models: modelsResponse.Model,
	})
}

// Ported from decentralized-api/internal/server/public/get_models_handler.go:62
// TODO: Remove later - response format used by old dashboard.
// GetGovernanceModelsLegacy is a temporary compatibility endpoint.
// It mirrors governance models but preserves the legacy chain-gateway field name: "model".
func (h *Handlers) GetGovernanceModelsLegacy(ctx echo.Context) error {
	qc := h.chain.InferenceQueryClient()
	reqCtx := ctx.Request().Context()

	modelsResponse, err := qc.ModelsAll(reqCtx, &inferencetypes.QueryModelsAllRequest{})
	if err != nil {
		return grpcErrorToHTTP(err)
	}

	return ctx.JSON(http.StatusOK, map[string]any{
		"model": modelsResponse.Model,
	})
}

// Ported from decentralized-api/internal/server/public/get_pricing_handler.go:14
func (h *Handlers) GetPricing(ctx echo.Context) error {
	qc := h.chain.InferenceQueryClient()
	reqCtx := ctx.Request().Context()

	// FIXME: handle epoch 0, there's a default price specifically for that,
	// but at the moment you just return 0 (since when epoch == 0 you get empty struct from CurrentEpochGroupData)
	response, err := qc.CurrentEpochGroupData(reqCtx, &inferencetypes.QueryCurrentEpochGroupDataRequest{})
	if err != nil {
		return grpcErrorToHTTP(err)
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

	return ctx.JSON(http.StatusOK, gen.PricingDto{
		UnitOfComputePrice: uint64(unitOfComputePrice),
		Models:             models,
	})
}

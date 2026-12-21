package keeper

import (
	"context"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/settle"
	"github.com/productscience/inference/x/inference/types"
	"github.com/shopspring/decimal"
)

func (k *Keeper) GetSettleParameters(ctx context.Context) (*settle.SettleParameters, error) {
	u := k.settleUnit()
	return u.GetSettleParameters(ctx)
}

func (k *Keeper) AggregateMLNodesFromModelSubgroups(ctx context.Context, epochIndex uint64, validationWeights []*types.ValidationWeight) map[string]map[string][]*types.MLNodeInfo {
	u := k.settleUnit()
	return u.AggregateMLNodesFromModelSubgroups(ctx, epochIndex, validationWeights)
}

func (k *Keeper) SettleAccounts(ctx context.Context, currentEpochIndex uint64, previousEpochIndex uint64) (map[string]struct{}, error) {
	u := k.settleUnit()
	return u.SettleAccounts(ctx, currentEpochIndex, previousEpochIndex)
}

func (k Keeper) SetDeveloperStats(ctx context.Context, inference types.Inference) error {
	u := k.settleUnit()
	return u.SetDeveloperStats(ctx, inference)
}

func (k Keeper) GetDevelopersStatsByEpoch(ctx context.Context, developerAddr string, epochId uint64) (types.DeveloperStatsByEpoch, bool) {
	u := k.settleUnit()
	return u.GetDevelopersStatsByEpoch(ctx, developerAddr, epochId)
}

func (k Keeper) GetDeveloperStatsByTime(
	ctx context.Context,
	developerAddr string,
	timeFrom, timeTo int64,
) []*types.DeveloperStatsByTime {
	u := k.settleUnit()
	return u.GetDeveloperStatsByTime(ctx, developerAddr, timeFrom, timeTo)
}

func (k Keeper) GetSummaryByTime(ctx context.Context, from, to int64) settle.StatsSummary {
	u := k.settleUnit()
	return u.GetSummaryByTime(ctx, from, to)
}

func (k Keeper) GetSummaryLastNEpochs(ctx context.Context, n int) settle.StatsSummary {
	u := k.settleUnit()
	return u.GetSummaryLastNEpochs(ctx, n)
}

func (k Keeper) GetSummaryLastNEpochsByDeveloper(ctx context.Context, developerAddr string, n int) settle.StatsSummary {
	u := k.settleUnit()
	return u.GetSummaryLastNEpochsByDeveloper(ctx, developerAddr, n)
}

func (k Keeper) GetSummaryByModelAndTime(ctx context.Context, from, to int64) map[string]settle.StatsSummary {
	u := k.settleUnit()
	return u.GetSummaryByModelAndTime(ctx, from, to)
}

func (k Keeper) DumpAllDeveloperStats(ctx context.Context) (map[string][]*types.DeveloperStatsByEpoch, map[string][]*types.DeveloperStatsByTime) {
	u := k.settleUnit()
	return u.DumpAllDeveloperStats(ctx)
}

func (k *Keeper) UpdateDynamicPricing(ctx context.Context) error {
	u := k.settleUnit()
	return u.UpdateDynamicPricing(ctx)
}

func (k *Keeper) CalculateModelDynamicPrice(ctx context.Context, modelId string, utilization decimal.Decimal) (uint64, uint64, error) {
	u := k.settleUnit()
	return u.CalculateModelDynamicPrice(ctx, modelId, utilization)
}

func (k *Keeper) RecordInferencePrice(
	ctx context.Context,
	inference *types.Inference,
	inferenceId string,
) {
	u := k.settleUnit()
	u.RecordInferencePrice(ctx, inference, inferenceId)
}

func (k *Keeper) CacheModelCapacity(ctx context.Context, modelId string, capacity int64) error {
	u := k.settleUnit()
	return u.CacheModelCapacity(ctx, modelId, capacity)
}

func (k *Keeper) GetCachedModelCapacity(ctx context.Context, modelId string) (int64, error) {
	u := k.settleUnit()
	return u.GetCachedModelCapacity(ctx, modelId)
}

func (k *Keeper) CacheAllModelCapacities(ctx context.Context) error {
	u := k.settleUnit()
	return u.CacheAllModelCapacities(ctx)
}

func (k *Keeper) SetModelCurrentPrice(ctx context.Context, modelId string, price uint64) error {
	u := k.settleUnit()
	return u.SetModelCurrentPrice(ctx, modelId, price)
}

func (k *Keeper) GetModelCurrentPrice(ctx context.Context, modelId string) (uint64, error) {
	u := k.settleUnit()
	return u.GetModelCurrentPrice(ctx, modelId)
}

func (k *Keeper) GetAllModelCurrentPrices(ctx context.Context) (map[string]uint64, error) {
	u := k.settleUnit()
	return u.GetAllModelCurrentPrices(ctx)
}

func (k Keeper) Prune(ctx context.Context, currentEpochIndex int64) error {
	u := k.settleUnit()
	return u.Prune(ctx, currentEpochIndex)
}

func (k Keeper) GetPoCValidationsV2Pruner(params types.Params) settle.Pruner[collections.Triple[int64, sdk.AccAddress, collections.Pair[string, sdk.AccAddress]], types.PoCValidationV2] {
	u := k.settleUnit()
	return u.GetPoCValidationsV2Pruner(params)
}

func (k Keeper) GetPoCV2StoreCommitPruner(params types.Params) settle.Pruner[collections.Triple[int64, sdk.AccAddress, string], types.PoCV2StoreCommit] {
	u := k.settleUnit()
	return u.GetPoCV2StoreCommitPruner(params)
}

func (k Keeper) GetMLNodeWeightDistributionPruner(params types.Params) settle.Pruner[collections.Triple[int64, sdk.AccAddress, string], types.MLNodeWeightDistribution] {
	u := k.settleUnit()
	return u.GetMLNodeWeightDistributionPruner(params)
}

func (k Keeper) GetPoCValidationSnapshotPruner(params types.Params) settle.Pruner[int64, types.PoCValidationSnapshot] {
	u := k.settleUnit()
	return u.GetPoCValidationSnapshotPruner(params)
}

func (k Keeper) GetEpochGroupValidationPruner(params types.Params) settle.Pruner[collections.Triple[uint64, string, string], collections.NoValue] {
	u := k.settleUnit()
	return u.GetEpochGroupValidationPruner(params)
}

func (k Keeper) GetInferencePruner(params types.Params) settle.Pruner[collections.Pair[int64, string], collections.NoValue] {
	u := k.settleUnit()
	return u.GetInferencePruner(params)
}

func (k Keeper) GetPoCBatchesPruner(params types.Params) settle.Pruner[collections.Triple[int64, sdk.AccAddress, string], types.PoCBatch] {
	u := k.settleUnit()
	return u.GetPoCBatchesPruner(params)
}

func (k Keeper) GetDevshardPruner(params types.Params) settle.Pruner[collections.Pair[uint64, uint64], collections.NoValue] {
	u := k.settleUnit()
	return u.GetDevshardPruner(params)
}

func (k Keeper) GetClaimRecipientPruner(params types.Params) settle.Pruner[collections.Pair[uint64, sdk.AccAddress], collections.NoValue] {
	u := k.settleUnit()
	return u.GetClaimRecipientPruner(params)
}

func (k Keeper) GetPoCValidationsPruner(params types.Params) settle.Pruner[collections.Triple[int64, sdk.AccAddress, sdk.AccAddress], types.PoCValidation] {
	u := k.settleUnit()
	return u.GetPoCValidationsPruner(params)
}

func (k Keeper) EstimateBitcoinReward(ctx context.Context, req *types.QueryEstimateBitcoinRewardRequest) (*types.QueryEstimateBitcoinRewardResponse, error) {
	u := k.settleUnit()
	return u.EstimateBitcoinReward(ctx, req)
}

func (k Keeper) SetSettleAmount(ctx context.Context, settleAmount types.SettleAmount) error {
	u := k.settleUnit()
	return u.SetSettleAmount(ctx, settleAmount)
}

func (k Keeper) GetSettleAmount(
	ctx context.Context,
	participant string,
) (val types.SettleAmount, found bool) {
	u := k.settleUnit()
	return u.GetSettleAmount(ctx, participant)
}

func (k Keeper) RemoveSettleAmount(
	ctx context.Context,
	participant string,
) {
	u := k.settleUnit()
	u.RemoveSettleAmount(ctx, participant)
}

func (k Keeper) GetAllSettleAmount(ctx context.Context) (list []types.SettleAmount) {
	u := k.settleUnit()
	return u.GetAllSettleAmount(ctx)
}

func (k Keeper) SetSettleAmountWithGovernanceTransfer(ctx context.Context, settleAmount types.SettleAmount) error {
	u := k.settleUnit()
	return u.SetSettleAmountWithGovernanceTransfer(ctx, settleAmount)
}

func (k Keeper) TransferOldSettleAmountsToGovernance(ctx context.Context, beforeEpochIndex uint64) error {
	u := k.settleUnit()
	return u.TransferOldSettleAmountsToGovernance(ctx, beforeEpochIndex)
}

func CalculateFixedEpochReward(epochsSinceGenesis uint64, initialReward uint64, decayRate *types.Decimal) (uint64, error) {
	return settle.CalculateFixedEpochReward(epochsSinceGenesis, initialReward, decayRate)
}

func ApplyPowerCappingForWeights(participants []*types.ActiveParticipant) ([]*types.ActiveParticipant, bool) {
	return settle.ApplyPowerCappingForWeights(participants)
}

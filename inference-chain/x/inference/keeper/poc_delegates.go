package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/poc"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) SetConfirmationPoCEvent(ctx context.Context, event types.ConfirmationPoCEvent) error {
	return k.pocUnit().SetConfirmationPoCEvent(ctx, event)
}

func (k Keeper) GetConfirmationPoCEvent(ctx context.Context, epochIndex uint64, eventSequence uint64) (types.ConfirmationPoCEvent, bool, error) {
	return k.pocUnit().GetConfirmationPoCEvent(ctx, epochIndex, eventSequence)
}

func (k Keeper) GetActiveConfirmationPoCEvent(ctx context.Context) (*types.ConfirmationPoCEvent, bool, error) {
	return k.pocUnit().GetActiveConfirmationPoCEvent(ctx)
}

func (k Keeper) SetActiveConfirmationPoCEvent(ctx context.Context, event types.ConfirmationPoCEvent) error {
	return k.pocUnit().SetActiveConfirmationPoCEvent(ctx, event)
}

func (k Keeper) ClearActiveConfirmationPoCEvent(ctx context.Context) error {
	return k.pocUnit().ClearActiveConfirmationPoCEvent(ctx)
}

func (k Keeper) GetAllConfirmationPoCEventsForEpoch(ctx context.Context, epochIndex uint64) ([]types.ConfirmationPoCEvent, error) {
	return k.pocUnit().GetAllConfirmationPoCEventsForEpoch(ctx, epochIndex)
}

func (k Keeper) SetDelegationRewardTransferSnapshot(ctx context.Context, snapshot types.DelegationRewardTransferSnapshot) error {
	return k.pocUnit().SetDelegationRewardTransferSnapshot(ctx, snapshot)
}

func (k Keeper) GetDelegationRewardTransferSnapshot(ctx context.Context) (types.DelegationRewardTransferSnapshot, bool) {
	return k.pocUnit().GetDelegationRewardTransferSnapshot(ctx)
}

func (k Keeper) GetDelegationRewardTransfersForEpoch(ctx context.Context, epochIndex uint64) ([]*types.DelegationRewardTransfer, error) {
	return k.pocUnit().GetDelegationRewardTransfersForEpoch(ctx, epochIndex)
}

func (k Keeper) GetDelegationRewardPenaltiesForEpoch(ctx context.Context, epochIndex uint64) ([]*types.DelegationRewardPenalty, error) {
	return k.pocUnit().GetDelegationRewardPenaltiesForEpoch(ctx, epochIndex)
}

func (k Keeper) CheckEpochModelCommit(ctx context.Context, epochIndex uint64, participant sdk.AccAddress, entries []*types.PoCV2CommitEntry) error {
	return k.pocUnit().CheckEpochModelCommit(ctx, epochIndex, participant, entries)
}

func (k Keeper) CanonicalMLNodeWeightDistribution(ctx context.Context, startBlockHeight int64, participant sdk.AccAddress, entries []*types.MLNodeDistributionEntry) ([]*types.MLNodeDistributionEntry, error) {
	return k.pocUnit().CanonicalMLNodeWeightDistribution(ctx, startBlockHeight, participant, entries)
}

func (k Keeper) SetPocBatch(ctx context.Context, batch types.PoCBatch) error {
	return k.pocUnit().SetPocBatch(ctx, batch)
}

func (k Keeper) GetPoCBatchesByStage(ctx context.Context, pocStageStartBlockHeight int64) (map[string][]types.PoCBatch, error) {
	return k.pocUnit().GetPoCBatchesByStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) GetPoCBatchesCountByStage(ctx context.Context, pocStageStartBlockHeight int64) (uint64, error) {
	return k.pocUnit().GetPoCBatchesCountByStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) HasPoCValidation(ctx context.Context, pocStageStartBlockHeight int64, participantAddress string, validatorAddress string) (bool, error) {
	return k.pocUnit().HasPoCValidation(ctx, pocStageStartBlockHeight, participantAddress, validatorAddress)
}

func (k Keeper) SetPoCValidation(ctx context.Context, validation types.PoCValidation) error {
	return k.pocUnit().SetPoCValidation(ctx, validation)
}

func (k Keeper) GetPoCValidationByStage(ctx context.Context, pocStageStartBlockHeight int64) (map[string][]types.PoCValidation, error) {
	return k.pocUnit().GetPoCValidationByStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) GetPocValidationCountByStage(ctx context.Context, pocStageStartBlockHeight int64) (uint64, error) {
	return k.pocUnit().GetPocValidationCountByStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) GetPoCChallenge(ctx context.Context, target string) (types.PoCChallenge, bool, error) {
	return k.pocUnit().GetPoCChallenge(ctx, target)
}

func (k Keeper) SetPoCChallenge(ctx context.Context, ch types.PoCChallenge) error {
	return k.pocUnit().SetPoCChallenge(ctx, ch)
}

func (k Keeper) ListPoCChallenges(ctx context.Context) ([]types.PoCChallenge, error) {
	return k.pocUnit().ListPoCChallenges(ctx)
}

func (k Keeper) CountPoCChallenges(ctx context.Context) (int, error) {
	return k.pocUnit().CountPoCChallenges(ctx)
}

func (k Keeper) SameEpochChallengeTargets(ctx context.Context, epochIndex uint64) (map[string]struct{}, error) {
	return k.pocUnit().SameEpochChallengeTargets(ctx, epochIndex)
}

func (k Keeper) CheckConfirmationPoCCommitEligibility(ctx context.Context, epochIndex uint64, participant sdk.AccAddress) error {
	return k.pocUnit().CheckConfirmationPoCCommitEligibility(ctx, epochIndex, participant)
}

func (k Keeper) ChallengeSafetyFinish(ctx context.Context, ch types.PoCChallenge) (int64, error) {
	return k.pocUnit().ChallengeSafetyFinish(ctx, ch)
}

func (k Keeper) ChallengeFinish(ctx context.Context, ch types.PoCChallenge) (int64, error) {
	return k.pocUnit().ChallengeFinish(ctx, ch)
}

func (k Keeper) IsUnderChallenge(ctx context.Context, addr string) bool {
	return k.pocUnit().IsUnderChallenge(ctx, addr)
}

func (k Keeper) HasActiveChallengeRecord(ctx context.Context, addr string) bool {
	return k.pocUnit().HasActiveChallengeRecord(ctx, addr)
}

func (k Keeper) ListChallengeCommits(ctx context.Context, target string) ([]types.PoCV2StoreCommit, error) {
	return k.pocUnit().ListChallengeCommits(ctx, target)
}

func (k Keeper) ListChallengeValidations(ctx context.Context, target string) ([]types.PoCValidationV2, error) {
	return k.pocUnit().ListChallengeValidations(ctx, target)
}

func (k Keeper) DeleteChallengeSegmentData(ctx context.Context, target string) error {
	return k.pocUnit().DeleteChallengeSegmentData(ctx, target)
}

func (k Keeper) DeletePoCChallenge(ctx context.Context, target string) error {
	return k.pocUnit().DeletePoCChallenge(ctx, target)
}

func (k Keeper) MarkChallengeAborted(ctx context.Context, target, cause string) error {
	return k.pocUnit().MarkChallengeAborted(ctx, target, cause)
}

func (k Keeper) MarkChallengeFailed(ctx context.Context, target string) error {
	return k.pocUnit().MarkChallengeFailed(ctx, target)
}

func (k Keeper) MarkChallengePassed(ctx context.Context, target string) error {
	return k.pocUnit().MarkChallengePassed(ctx, target)
}

func (k Keeper) RotateChallengeSegment(ctx context.Context, target string, startHeight int64, seed []byte) error {
	return k.pocUnit().RotateChallengeSegment(ctx, target, startHeight, seed)
}

func (k Keeper) CreatePoCChallenge(ctx context.Context, msg *types.MsgCreatePoCChallenge) (*types.MsgCreatePoCChallengeResponse, error) {
	return k.pocUnit().CreatePoCChallenge(ctx, msg)
}

func (k Keeper) PayAndDeleteOldChallenges(ctx context.Context, newEffectiveEpoch uint64) {
	k.pocUnit().PayAndDeleteOldChallenges(ctx, newEffectiveEpoch)
}

func (k Keeper) WaiveDevshardMissesForActiveChallenge(ctx context.Context, host string, hostStats types.DevshardSettlementHostStats, assignedToSlot uint64) (types.DevshardSettlementHostStats, uint64) {
	return k.pocUnit().WaiveDevshardMissesForActiveChallenge(ctx, host, hostStats, assignedToSlot)
}

func (k Keeper) SetPoCDelegation(ctx context.Context, d types.PoCDelegation) error {
	return k.pocUnit().SetPoCDelegation(ctx, d)
}

func (k Keeper) GetPoCDelegation(ctx context.Context, modelID, delegator string) (types.PoCDelegation, bool) {
	return k.pocUnit().GetPoCDelegation(ctx, modelID, delegator)
}

func (k Keeper) DeletePoCDelegation(ctx context.Context, modelID, delegator string) error {
	return k.pocUnit().DeletePoCDelegation(ctx, modelID, delegator)
}

func (k Keeper) GetPoCDelegationsForModel(ctx context.Context, modelID string) ([]types.PoCDelegation, error) {
	return k.pocUnit().GetPoCDelegationsForModel(ctx, modelID)
}

func (k Keeper) GetAllPoCDelegations(ctx context.Context) ([]types.PoCDelegation, error) {
	return k.pocUnit().GetAllPoCDelegations(ctx)
}

func (k Keeper) GetPoCDelegationsForParticipant(ctx context.Context, participant string) ([]types.PoCDelegation, error) {
	return k.pocUnit().GetPoCDelegationsForParticipant(ctx, participant)
}

func (k Keeper) SetPoCRefusal(ctx context.Context, modelID, participant string) error {
	return k.pocUnit().SetPoCRefusal(ctx, modelID, participant)
}

func (k Keeper) HasPoCRefusal(ctx context.Context, modelID, participant string) bool {
	return k.pocUnit().HasPoCRefusal(ctx, modelID, participant)
}

func (k Keeper) DeletePoCRefusal(ctx context.Context, modelID, participant string) error {
	return k.pocUnit().DeletePoCRefusal(ctx, modelID, participant)
}

func (k Keeper) DeleteAllPoCRefusals(ctx context.Context) error {
	return k.pocUnit().DeleteAllPoCRefusals(ctx)
}

func (k Keeper) GetPoCRefusalsForParticipant(ctx context.Context, participant string) ([]types.PoCRefusal, error) {
	return k.pocUnit().GetPoCRefusalsForParticipant(ctx, participant)
}

func (k Keeper) SetPoCDirectIntent(ctx context.Context, modelID, participant string) error {
	return k.pocUnit().SetPoCDirectIntent(ctx, modelID, participant)
}

func (k Keeper) HasPoCDirectIntent(ctx context.Context, modelID, participant string) bool {
	return k.pocUnit().HasPoCDirectIntent(ctx, modelID, participant)
}

func (k Keeper) DeletePoCDirectIntent(ctx context.Context, modelID, participant string) error {
	return k.pocUnit().DeletePoCDirectIntent(ctx, modelID, participant)
}

func (k Keeper) DeleteAllPoCDirectIntents(ctx context.Context) error {
	return k.pocUnit().DeleteAllPoCDirectIntents(ctx)
}

func (k Keeper) GetPoCDirectIntentsForParticipant(ctx context.Context, participant string) ([]types.PoCDirectIntent, error) {
	return k.pocUnit().GetPoCDirectIntentsForParticipant(ctx, participant)
}

func (k Keeper) SetDelegationSnapshot(ctx context.Context, snapshot types.DelegationSnapshot) error {
	return k.pocUnit().SetDelegationSnapshot(ctx, snapshot)
}

func (k Keeper) GetDelegationSnapshot(ctx context.Context) (types.DelegationSnapshot, bool) {
	return k.pocUnit().GetDelegationSnapshot(ctx)
}

func (k Keeper) DeleteDelegationSnapshot(ctx context.Context) error {
	return k.pocUnit().DeleteDelegationSnapshot(ctx)
}

func (k Keeper) SetBootstrapDelegationSnapshot(ctx context.Context, snapshot types.BootstrapDelegationSnapshot) error {
	return k.pocUnit().SetBootstrapDelegationSnapshot(ctx, snapshot)
}

func (k Keeper) GetBootstrapDelegationSnapshot(ctx context.Context) (types.BootstrapDelegationSnapshot, bool) {
	return k.pocUnit().GetBootstrapDelegationSnapshot(ctx)
}

func (k Keeper) DeleteBootstrapDelegationSnapshot(ctx context.Context) error {
	return k.pocUnit().DeleteBootstrapDelegationSnapshot(ctx)
}

func (k Keeper) ClearOtherDelegationState(ctx context.Context, modelID, participant, keep string) {
	k.pocUnit().ClearOtherDelegationState(ctx, modelID, participant, keep)
}

func (k Keeper) CheckPoCMessageTooLate(ctx sdk.Context, startBlockHeight int64, windowType PoCWindowType) error {
	return k.pocUnit().CheckPoCMessageTooLate(ctx, startBlockHeight, windowType)
}

func (k Keeper) CheckPoCV2StoreCommitMempool(ctx sdk.Context, msg *types.MsgPoCV2StoreCommit) error {
	return k.pocUnit().CheckPoCV2StoreCommitMempool(ctx, msg)
}

func (k Keeper) CheckPoCChallengeStoreCommitMempool(ctx sdk.Context, msg *types.MsgPoCChallengeStoreCommit) error {
	return k.pocUnit().CheckPoCChallengeStoreCommitMempool(ctx, msg)
}

func (k Keeper) GetPocStageRecipe(ctx context.Context, stageHeight int64) (types.PocStageRecipe, bool, error) {
	return k.pocUnit().GetPocStageRecipe(ctx, stageHeight)
}

func (k Keeper) FreezePocStageRecipe(ctx context.Context, stageHeight int64) (*types.PocStageRecipe, error) {
	return k.pocUnit().FreezePocStageRecipe(ctx, stageHeight)
}

func (k Keeper) GetEpochPocRecipe(ctx context.Context, epochIndex uint64) (types.PocStageRecipe, bool, error) {
	return k.pocUnit().GetEpochPocRecipe(ctx, epochIndex)
}

func (k Keeper) HasPocValidationV2(ctx context.Context, pocStageStartBlockHeight int64, participantAddress, modelID, validatorAddress string) (bool, error) {
	return k.pocUnit().HasPocValidationV2(ctx, pocStageStartBlockHeight, participantAddress, modelID, validatorAddress)
}

func (k Keeper) HasPoCV2StoreCommit(ctx context.Context, pocStageStartBlockHeight int64, participantAddress, modelID string) (bool, error) {
	return k.pocUnit().HasPoCV2StoreCommit(ctx, pocStageStartBlockHeight, participantAddress, modelID)
}

func (k Keeper) IsGenesisGuardianAccAddress(ctx context.Context, validatorAddr string) bool {
	return k.pocUnit().IsGenesisGuardianAccAddress(ctx, validatorAddr)
}

func (k Keeper) BuildPocStageVoterEligibility(ctx context.Context, pocStageStartBlockHeight int64, validatorAddr string) (PocStageVoterEligibility, bool, error) {
	return k.pocUnit().BuildPocStageVoterEligibility(ctx, pocStageStartBlockHeight, validatorAddr)
}

func (k Keeper) SetPocValidationV2(ctx context.Context, validation types.PoCValidationV2) error {
	return k.pocUnit().SetPocValidationV2(ctx, validation)
}

func (k Keeper) GetPoCValidationsV2ByStage(ctx context.Context, pocStageStartBlockHeight int64) (map[types.PoCParticipantModelKey][]types.PoCValidationV2, error) {
	return k.pocUnit().GetPoCValidationsV2ByStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) GetAllPoCV2StoreCommitsForStage(ctx context.Context, pocStageStartBlockHeight int64) (map[types.PoCParticipantModelKey]types.PoCV2StoreCommit, error) {
	return k.pocUnit().GetAllPoCV2StoreCommitsForStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) GetAllMLNodeWeightDistributionsForStage(ctx context.Context, pocStageStartBlockHeight int64) (map[types.PoCParticipantModelKey]types.MLNodeWeightDistribution, error) {
	return k.pocUnit().GetAllMLNodeWeightDistributionsForStage(ctx, pocStageStartBlockHeight)
}

func (k Keeper) GetMLNodeWeightDistribution(ctx context.Context, pocStageStartBlockHeight int64, participantAddress, modelID string) (types.MLNodeWeightDistribution, error) {
	return k.pocUnit().GetMLNodeWeightDistribution(ctx, pocStageStartBlockHeight, participantAddress, modelID)
}

func (k Keeper) SetPoCV2StoreCommit(ctx context.Context, commit types.PoCV2StoreCommit) error {
	return k.pocUnit().SetPoCV2StoreCommit(ctx, commit)
}

func (k Keeper) SetMLNodeWeightDistribution(ctx context.Context, distribution types.MLNodeWeightDistribution) error {
	return k.pocUnit().SetMLNodeWeightDistribution(ctx, distribution)
}

func (k Keeper) SetPocV2EnabledEpoch(ctx context.Context, epoch uint64) error {
	return k.pocUnit().SetPocV2EnabledEpoch(ctx, epoch)
}

func (k Keeper) GetPocV2EnabledEpoch(ctx context.Context) (uint64, bool) {
	return k.pocUnit().GetPocV2EnabledEpoch(ctx)
}

func (k Keeper) SetPoCValidationSnapshot(ctx context.Context, snapshot types.PoCValidationSnapshot) error {
	return k.pocUnit().SetPoCValidationSnapshot(ctx, snapshot)
}

func (k Keeper) GetPoCValidationSnapshot(ctx context.Context, pocStageStartHeight int64) (types.PoCValidationSnapshot, bool, error) {
	return k.pocUnit().GetPoCValidationSnapshot(ctx, pocStageStartHeight)
}

func (k Keeper) DeletePoCValidationSnapshot(ctx context.Context, pocStageStartHeight int64) error {
	return k.pocUnit().DeletePoCValidationSnapshot(ctx, pocStageStartHeight)
}

func (k Keeper) PoCV2StoreCommit(goCtx context.Context, req *types.QueryPoCV2StoreCommitRequest) (*types.QueryPoCV2StoreCommitResponse, error) {
	return k.pocUnit().PoCV2StoreCommit(goCtx, req)
}

func (k Keeper) AllPoCV2StoreCommitsForStage(goCtx context.Context, req *types.QueryAllPoCV2StoreCommitsForStageRequest) (*types.QueryAllPoCV2StoreCommitsForStageResponse, error) {
	return k.pocUnit().AllPoCV2StoreCommitsForStage(goCtx, req)
}

func (k Keeper) MLNodeWeightDistribution(goCtx context.Context, req *types.QueryMLNodeWeightDistributionRequest) (*types.QueryMLNodeWeightDistributionResponse, error) {
	return k.pocUnit().MLNodeWeightDistribution(goCtx, req)
}

func (k Keeper) AllMLNodeWeightDistributionsForStage(goCtx context.Context, req *types.QueryAllMLNodeWeightDistributionsForStageRequest) (*types.QueryAllMLNodeWeightDistributionsForStageResponse, error) {
	return k.pocUnit().AllMLNodeWeightDistributionsForStage(goCtx, req)
}

type PoCWindowType = poc.PoCWindowType

const (
	PoCWindowBatch      = poc.PoCWindowBatch
	PoCWindowValidation = poc.PoCWindowValidation
)

type PocStageVoterEligibility = poc.PocStageVoterEligibility

func SafetyWindowHeight(nextPoCStart, safetyWindow int64) int64 {
	return poc.SafetyWindowHeight(nextPoCStart, safetyWindow)
}

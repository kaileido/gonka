package keeper

import (
	"context"

	sdkerrors "cosmossdk.io/errors"
	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) PoCChallengeStoreCommit(goCtx context.Context, msg *types.MsgPoCChallengeStoreCommit) (*types.MsgPoCChallengeStoreCommitResponse, error) {
	if err := k.CheckPermission(goCtx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().PoCChallengeStoreCommit(goCtx, msg)
}

func (k msgServer) SubmitPoCChallengeValidations(goCtx context.Context, msg *types.MsgSubmitPoCChallengeValidations) (*types.MsgSubmitPoCChallengeValidationsResponse, error) {
	if err := k.CheckPermission(goCtx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().SubmitPoCChallengeValidations(goCtx, msg)
}

func (k msgServer) SetPoCDelegation(ctx context.Context, msg *types.MsgSetPoCDelegation) (*types.MsgSetPoCDelegationResponse, error) {
	if err := k.CheckPermission(ctx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().HandleSetPoCDelegation(ctx, msg)
}

func (k msgServer) RefusePoCDelegation(ctx context.Context, msg *types.MsgRefusePoCDelegation) (*types.MsgRefusePoCDelegationResponse, error) {
	if err := k.CheckPermission(ctx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().RefusePoCDelegation(ctx, msg)
}

func (k msgServer) DeclarePoCIntent(ctx context.Context, msg *types.MsgDeclarePoCIntent) (*types.MsgDeclarePoCIntentResponse, error) {
	if err := k.CheckPermission(ctx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().DeclarePoCIntent(ctx, msg)
}

func (k msgServer) PoCV2StoreCommit(goCtx context.Context, msg *types.MsgPoCV2StoreCommit) (*types.MsgPoCV2StoreCommitResponse, error) {
	if err := k.CheckPermission(goCtx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().HandlePoCV2StoreCommit(goCtx, msg)
}

func (k msgServer) MLNodeWeightDistribution(goCtx context.Context, msg *types.MsgMLNodeWeightDistribution) (*types.MsgMLNodeWeightDistributionResponse, error) {
	// Bound the decoded message before permission, window, or store lookups.
	if err := msg.ValidateRawBounds(); err != nil {
		return nil, err
	}
	if err := k.CheckPermission(goCtx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().HandleMLNodeWeightDistribution(goCtx, msg)
}

func (k msgServer) SubmitPocValidationsV2(goCtx context.Context, msg *types.MsgSubmitPocValidationsV2) (*types.MsgSubmitPocValidationsV2Response, error) {
	params, err := k.GetParams(goCtx)
	if err != nil {
		return nil, err
	}
	if len(msg.Validations) == 0 {
		return nil, sdkerrors.Wrap(types.ErrIllegalState, "validations must not be empty")
	}
	if len(msg.Validations) > params.GetEpochValidationParams().ValidationsPerMessageLimit() {
		return nil, sdkerrors.Wrap(types.ErrIllegalState, "too many validations in one message")
	}
	if err := k.CheckPermission(goCtx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().SubmitPocValidationsV2(goCtx, msg, params)
}

func (k msgServer) SubmitPocBatch(goCtx context.Context, msg *types.MsgSubmitPocBatch) (*types.MsgSubmitPocBatchResponse, error) {
	if err := k.CheckPermission(goCtx, msg, ParticipantPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().SubmitPocBatch(goCtx, msg)
}

func (k msgServer) CreatePoCChallenge(goCtx context.Context, msg *types.MsgCreatePoCChallenge) (*types.MsgCreatePoCChallengeResponse, error) {
	if err := k.CheckPermission(goCtx, msg, AccountPermission); err != nil {
		return nil, err
	}
	return k.pocUnit().CreatePoCChallenge(goCtx, msg)
}

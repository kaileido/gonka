package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) HandleSetPoCDelegation(ctx context.Context, msg *types.MsgSetPoCDelegation) (*types.MsgSetPoCDelegationResponse, error) {

	sender, err := types.CanonicalAccAddress(msg.Sender)
	if err != nil {
		return nil, err
	}
	senderAddr := sender.String()

	if _, found := k.GetGovernanceModel(ctx, msg.ModelId); !found {
		return nil, types.ErrInvalidModel
	}

	if msg.DelegateTo == "" {
		// Clear delegation
		_ = k.DeletePoCDelegation(ctx, msg.ModelId, senderAddr)
	} else {
		delegate, err := types.CanonicalAccAddress(msg.DelegateTo)
		if err != nil {
			return nil, err
		}
		if sender.Equals(delegate) {
			return nil, types.ErrSelfDelegation
		}
		delegateAddr := delegate.String()
		if _, found := k.GetParticipant(ctx, delegateAddr); !found {
			return nil, types.ErrParticipantNotFound
		}
		if err := k.SetPoCDelegation(ctx, types.PoCDelegation{
			ModelId:    msg.ModelId,
			Delegator:  senderAddr,
			DelegateTo: delegateAddr,
		}); err != nil {
			return nil, err
		}
	}

	// Last-write-wins: clear refusal and intent
	k.ClearOtherDelegationState(ctx, msg.ModelId, senderAddr, "delegation")

	return &types.MsgSetPoCDelegationResponse{}, nil
}

func (k Keeper) RefusePoCDelegation(ctx context.Context, msg *types.MsgRefusePoCDelegation) (*types.MsgRefusePoCDelegationResponse, error) {
	sender, err := types.CanonicalAccAddress(msg.Sender)
	if err != nil {
		return nil, err
	}
	senderAddr := sender.String()

	if _, found := k.GetGovernanceModel(ctx, msg.ModelId); !found {
		return nil, types.ErrInvalidModel
	}

	if err := k.SetPoCRefusal(ctx, msg.ModelId, senderAddr); err != nil {
		return nil, err
	}

	// Last-write-wins: clear delegation and intent
	k.ClearOtherDelegationState(ctx, msg.ModelId, senderAddr, "refusal")

	return &types.MsgRefusePoCDelegationResponse{}, nil
}

func (k Keeper) DeclarePoCIntent(ctx context.Context, msg *types.MsgDeclarePoCIntent) (*types.MsgDeclarePoCIntentResponse, error) {
	sender, err := types.CanonicalAccAddress(msg.Sender)
	if err != nil {
		return nil, err
	}
	senderAddr := sender.String()

	if _, found := k.GetGovernanceModel(ctx, msg.ModelId); !found {
		return nil, types.ErrInvalidModel
	}

	if err := k.SetPoCDirectIntent(ctx, msg.ModelId, senderAddr); err != nil {
		return nil, err
	}

	// Last-write-wins: clear delegation and refusal
	k.ClearOtherDelegationState(ctx, msg.ModelId, senderAddr, "intent")

	return &types.MsgDeclarePoCIntentResponse{}, nil
}

package ops

import (
	"context"

	sdkerrors "cosmossdk.io/errors"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) SubmitNewUnfundedParticipant(goCtx context.Context, msg *types.MsgSubmitNewUnfundedParticipant) (*types.MsgSubmitNewUnfundedParticipantResponse, error) {
	return nil, sdkerrors.Wrap(
		types.ErrDeprecated,
		"MsgSubmitNewUnfundedParticipant is deprecated; fund the account and register with MsgSubmitNewParticipant",
	)
}

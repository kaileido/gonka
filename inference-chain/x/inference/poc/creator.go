package poc

import (
	sdkerrors "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

// decodePoCCreator decodes a message creator before any blocklist comparison.
// AccAddressFromBech32 accepts an all-uppercase spelling of the same account.
func decodePoCCreator(creator string) (sdk.AccAddress, error) {
	addr, err := sdk.AccAddressFromBech32(creator)
	if err != nil {
		return nil, sdkerrors.Wrapf(types.ErrInvalidAddress, "invalid creator address: %v", err)
	}
	return addr, nil
}

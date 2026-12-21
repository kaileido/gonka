package keeper

import (
	"context"

	sdkerrors "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	paramsunit "github.com/productscience/inference/x/inference/params"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) paramsUnit() paramsunit.Keeper {
	return paramsunit.New(k.storeService, k.cdc, k)
}

// decodePoCCreator decodes a message creator before any blocklist comparison.
// AccAddressFromBech32 accepts an all-uppercase spelling of the same account.
func decodePoCCreator(creator string) (sdk.AccAddress, error) {
	addr, err := sdk.AccAddressFromBech32(creator)
	if err != nil {
		return nil, sdkerrors.Wrapf(types.ErrInvalidAddress, "invalid creator address: %v", err)
	}
	return addr, nil
}

func (k Keeper) GetParams(ctx context.Context) (params types.Params, err error) {
	return k.paramsUnit().GetParams(ctx)
}

func (k Keeper) InjectParamsIntoContext(ctx sdk.Context) (sdk.Context, error) {
	return k.paramsUnit().InjectParamsIntoContext(ctx)
}

func (k Keeper) SetParams(ctx context.Context, params types.Params) error {
	return k.paramsUnit().SetParams(ctx, params)
}

func (k Keeper) GetV1Params(ctx context.Context) (params types.ParamsV1, err error) {
	return k.paramsUnit().GetV1Params(ctx)
}

func (k Keeper) GetBandwidthLimitsParams(ctx context.Context) (*types.BandwidthLimitsParams, error) {
	return k.paramsUnit().GetBandwidthLimitsParams(ctx)
}

func (k Keeper) GetGenesisGuardianAddresses(ctx context.Context) []string {
	return k.paramsUnit().GetGenesisGuardianAddresses(ctx)
}

func (k Keeper) GetGenesisGuardianNetworkMaturityThreshold(ctx context.Context) int64 {
	return k.paramsUnit().GetGenesisGuardianNetworkMaturityThreshold(ctx)
}

func (k Keeper) GetGenesisGuardianNetworkMaturityMinHeight(ctx context.Context) int64 {
	return k.paramsUnit().GetGenesisGuardianNetworkMaturityMinHeight(ctx)
}

func (k Keeper) InNetworkMature(ctx context.Context, height int64, totalNetworkPower int64) bool {
	return k.paramsUnit().InNetworkMature(ctx, height, totalNetworkPower)
}

func (k Keeper) GetDeveloperAccessParams(ctx context.Context) *types.DeveloperAccessParams {
	return k.paramsUnit().GetDeveloperAccessParams(ctx)
}

func (k Keeper) IsDeveloperAccessRestricted(ctx context.Context, height int64) bool {
	return k.paramsUnit().IsDeveloperAccessRestricted(ctx, height)
}

func (k Keeper) IsAllowedDeveloper(ctx context.Context, developerAddress string) bool {
	return k.paramsUnit().IsAllowedDeveloper(ctx, developerAddress)
}

func (k Keeper) GetParticipantAccessParams(ctx context.Context) *types.ParticipantAccessParams {
	return k.paramsUnit().GetParticipantAccessParams(ctx)
}

func (k Keeper) IsNewParticipantRegistrationClosed(ctx context.Context, height int64) bool {
	return k.paramsUnit().IsNewParticipantRegistrationClosed(ctx, height)
}

func (k Keeper) IsPoCParticipantBlocked(ctx context.Context, address string) bool {
	return k.paramsUnit().IsPoCParticipantBlocked(ctx, address)
}

func (k Keeper) GetTransferAgentAccessParams(ctx context.Context) *types.TransferAgentAccessParams {
	return k.paramsUnit().GetTransferAgentAccessParams(ctx)
}

func (k Keeper) IsTransferAgentRestricted(ctx context.Context) bool {
	return k.paramsUnit().IsTransferAgentRestricted(ctx)
}

func (k Keeper) IsAllowedTransferAgent(ctx context.Context, taAddress string) bool {
	return k.paramsUnit().IsAllowedTransferAgent(ctx, taAddress)
}

func (k Keeper) GetDevshardEscrowParams(ctx context.Context) *types.DevshardEscrowParams {
	return k.paramsUnit().GetDevshardEscrowParams(ctx)
}

func (k Keeper) IsAllowedEscrowCreator(ctx context.Context, address string) bool {
	return k.paramsUnit().IsAllowedEscrowCreator(ctx, address)
}

func (k Keeper) GetMaintenanceParams(ctx context.Context) *types.MaintenanceParams {
	return k.paramsUnit().GetMaintenanceParams(ctx)
}

func (k Keeper) SetGenesisOnlyParams(ctx context.Context, params *types.GenesisOnlyParams) error {
	return k.paramsUnit().SetGenesisOnlyParams(ctx, params)
}

func (k Keeper) GetGenesisOnlyParams(ctx context.Context) (val types.GenesisOnlyParams, found bool) {
	return k.paramsUnit().GetGenesisOnlyParams(ctx)
}

func (k Keeper) GetGenesisGuardianMultiplier(ctx context.Context) *types.Decimal {
	return k.paramsUnit().GetGenesisGuardianMultiplier(ctx)
}

func (k Keeper) GetMaxIndividualPowerPercentage(ctx context.Context) *types.Decimal {
	return k.paramsUnit().GetMaxIndividualPowerPercentage(ctx)
}

func (k Keeper) GetGenesisGuardianEnabled(ctx context.Context) bool {
	return k.paramsUnit().GetGenesisGuardianEnabled(ctx)
}

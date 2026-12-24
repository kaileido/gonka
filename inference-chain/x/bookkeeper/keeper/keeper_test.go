package keeper_test

import (
	"context"
	"testing"

	"cosmossdk.io/log/v2"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/x/bookkeeper/keeper"
)

type recordingBank struct {
	calls []string
}

func (b *recordingBank) SendCoins(_ context.Context, _, _ sdk.AccAddress, amt sdk.Coins) error {
	b.calls = append(b.calls, "SendCoins "+amt.String())
	return nil
}

func (b *recordingBank) SendCoinsFromModuleToAccount(_ context.Context, sender string, _ sdk.AccAddress, amt sdk.Coins) error {
	b.calls = append(b.calls, "SendCoinsFromModuleToAccount "+sender+" "+amt.String())
	return nil
}

func (b *recordingBank) SendCoinsFromModuleToModule(_ context.Context, sender, recipient string, amt sdk.Coins) error {
	b.calls = append(b.calls, "SendCoinsFromModuleToModule "+sender+" "+recipient+" "+amt.String())
	return nil
}

func (b *recordingBank) SendCoinsFromAccountToModule(_ context.Context, _ sdk.AccAddress, recipient string, amt sdk.Coins) error {
	b.calls = append(b.calls, "SendCoinsFromAccountToModule "+recipient+" "+amt.String())
	return nil
}

func (b *recordingBank) MintCoins(_ context.Context, module string, amt sdk.Coins) error {
	b.calls = append(b.calls, "MintCoins "+module+" "+amt.String())
	return nil
}

func (b *recordingBank) BurnCoins(_ context.Context, module string, amt sdk.Coins) error {
	b.calls = append(b.calls, "BurnCoins "+module+" "+amt.String())
	return nil
}

// Test flow:
// 1. Build a keeper over a bank that records every call it receives.
// 2. Run one of each money movement, plus a zero mint and a zero burn.
// 3. Assert the bank saw exactly the non-zero movements, in order, with the same amounts.
func TestKeeperForwardsMovementsToBank(t *testing.T) {
	bank := &recordingBank{}
	authority := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	k := keeper.NewKeeper(nil, nil, log.NewNopLogger(), authority, bank, keeper.LogConfig{})
	ctx := sdk.Context{}
	account := sdk.AccAddress("account_____________")
	coins := sdk.NewCoins(sdk.NewInt64Coin("ngonka", 7))

	require.NoError(t, k.SendCoins(ctx, account, account, coins, "memo"))
	require.NoError(t, k.SendCoinsFromModuleToAccount(ctx, "from", account, coins, "memo"))
	require.NoError(t, k.SendCoinsFromModuleToModule(ctx, "from", "to", coins, "memo"))
	require.NoError(t, k.SendCoinsFromAccountToModule(ctx, account, "to", coins, "memo"))
	require.NoError(t, k.MintCoins(ctx, "minter", coins, "memo"))
	require.NoError(t, k.MintCoins(ctx, "minter", sdk.NewCoins(), "memo"))
	require.NoError(t, k.BurnCoins(ctx, "burner", coins, "memo"))
	require.NoError(t, k.BurnCoins(ctx, "burner", sdk.NewCoins(), "memo"))

	require.Equal(t, []string{
		"SendCoins 7ngonka",
		"SendCoinsFromModuleToAccount from 7ngonka",
		"SendCoinsFromModuleToModule from to 7ngonka",
		"SendCoinsFromAccountToModule to 7ngonka",
		"MintCoins minter 7ngonka",
		"BurnCoins burner 7ngonka",
	}, bank.calls)
}

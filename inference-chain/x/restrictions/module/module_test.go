package restrictions_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keepertest "github.com/productscience/inference/testutil/keeper"
	restrictions "github.com/productscience/inference/x/restrictions/module"
	"github.com/productscience/inference/x/restrictions/types"
)

// Test flow:
// 1. Build the module over a keeper whose restriction ends at block 100.
// 2. Run EndBlock at block 99 and assert no event.
// 3. Run EndBlock at block 100 and assert one restriction-lifted event with both height attributes.
// 4. Run EndBlock at block 101 and assert no second event.
func TestEndBlockUnregistersRestrictionOnce(t *testing.T) {
	const endBlock = 100
	k, ctx := keepertest.RestrictionsKeeper(t)
	params := types.DefaultParams()
	params.RestrictionEndBlock = endBlock
	require.NoError(t, k.SetParams(ctx, params))
	module := restrictions.NewAppModule(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), k)

	beforeEnd := ctx.WithBlockHeight(endBlock - 1).WithEventManager(sdk.NewEventManager())
	require.NoError(t, module.EndBlock(beforeEnd))
	require.Empty(t, beforeEnd.EventManager().Events())

	atEnd := ctx.WithBlockHeight(endBlock).WithEventManager(sdk.NewEventManager())
	require.NoError(t, module.EndBlock(atEnd))
	events := atEnd.EventManager().Events()
	require.Len(t, events, 1)
	require.Equal(t, types.EventTypeRestrictionLifted, events[0].Type)
	attributes := map[string]string{}
	for _, attribute := range events[0].Attributes {
		attributes[attribute.Key] = attribute.Value
	}
	require.Equal(t, map[string]string{
		types.AttributeKeyCurrentBlock:        "100",
		types.AttributeKeyRestrictionEndBlock: "100",
	}, attributes)

	afterEnd := ctx.WithBlockHeight(endBlock + 1).WithEventManager(sdk.NewEventManager())
	require.NoError(t, module.EndBlock(afterEnd))
	require.Empty(t, afterEnd.EventManager().Events())
}

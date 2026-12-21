package bridge

import (
	"bytes"
	"encoding/hex"
	"testing"

	"cosmossdk.io/collections"
	"cosmossdk.io/log/v2"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

func TestSetBridgeMintPendingRefund_RejectsDuplicateRequestID(t *testing.T) {
	k, ctx := setupKeeperForPendingRefundGuardTests(t)
	requestID := bytes.Repeat([]byte{0xA1}, 32)
	requestKey := hex.EncodeToString(requestID)

	first := types.MsgRequestBridgeMint{
		Creator:            "gonka1firstmintrequestcreatoraddress00000000000",
		Amount:             "1000",
		DestinationAddress: "0x111",
		ChainId:            "ethereum",
	}
	second := types.MsgRequestBridgeMint{
		Creator:            "gonka1secondmintrequestcreatoraddress0000000000",
		Amount:             "2000",
		DestinationAddress: "0x222",
		ChainId:            "base",
	}

	require.NoError(t, k.setBridgeMintPendingRefund(ctx, requestID, &first))

	err := k.setBridgeMintPendingRefund(ctx, requestID, &second)
	require.Error(t, err)
	require.Contains(t, err.Error(), "already exists")

	stored, err := k.BridgeMintRefundsMap.Get(ctx, requestKey)
	require.NoError(t, err)
	require.Equal(t, first, stored)
}

func TestSetBridgeWithdrawalPendingRefund_RejectsDuplicateRequestID(t *testing.T) {
	k, ctx := setupKeeperForPendingRefundGuardTests(t)
	requestID := bytes.Repeat([]byte{0xB2}, 32)
	requestKey := hex.EncodeToString(requestID)

	first := types.MsgRequestBridgeWithdrawal{
		Creator:            "gonka1firstwithdrawcreatoraddress0000000000000",
		UserAddress:        "gonka1firstwithdrawuseraddress000000000000000",
		Amount:             "3000",
		DestinationAddress: "0x333",
	}
	firstRef := types.BridgeTokenReference{
		ChainId:         "ethereum",
		ContractAddress: "0x333",
	}
	second := types.MsgRequestBridgeWithdrawal{
		Creator:            "gonka1secondwithdrawcreatoraddress000000000000",
		UserAddress:        "gonka1secondwithdrawuseraddress00000000000000",
		Amount:             "4000",
		DestinationAddress: "0x444",
	}
	secondRef := types.BridgeTokenReference{
		ChainId:         "polygon",
		ContractAddress: "0x444",
	}

	require.NoError(t, k.setBridgeWithdrawalPendingRefund(ctx, requestID, &first, firstRef))

	err := k.setBridgeWithdrawalPendingRefund(ctx, requestID, &second, secondRef)
	require.Error(t, err)
	require.Contains(t, err.Error(), "already exists")

	stored, err := k.BridgeWithdrawalRefundsMap.Get(ctx, requestKey)
	require.NoError(t, err)
	require.Equal(t, first, stored)

	storedRef, err := k.BridgeWithdrawalTokenRefsMap.Get(ctx, requestKey)
	require.NoError(t, err)
	require.Equal(t, firstRef, storedRef)
}

func setupKeeperForPendingRefundGuardTests(t *testing.T) (Keeper, sdk.Context) {
	t.Helper()

	storeKey := storetypes.NewKVStoreKey(types.StoreKey)

	db := dbm.NewMemDB()
	stateStore := store.NewCommitMultiStore(db, log.NewNopLogger())
	stateStore.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, db)
	require.NoError(t, stateStore.LoadLatestVersion())

	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	sb := collections.NewSchemaBuilder(runtime.NewKVStoreService(storeKey))
	k := Keeper{
		BridgeMintRefundsMap: collections.NewMap(
			sb,
			types.BridgeMintRefundsPrefix,
			"bridge_mint_refunds",
			collections.StringKey,
			codec.CollValue[types.MsgRequestBridgeMint](cdc),
		),
		BridgeWithdrawalRefundsMap: collections.NewMap(
			sb,
			types.BridgeWithdrawalRefundsPrefix,
			"bridge_withdrawal_refunds",
			collections.StringKey,
			codec.CollValue[types.MsgRequestBridgeWithdrawal](cdc),
		),
		BridgeWithdrawalTokenRefsMap: collections.NewMap(
			sb,
			types.BridgeWithdrawalTokenRefsPrefix,
			"bridge_withdrawal_token_refs",
			collections.StringKey,
			codec.CollValue[types.BridgeTokenReference](cdc),
		),
	}

	ctx := sdk.NewContext(stateStore, cmtproto.Header{}, false, log.NewNopLogger())

	return k, ctx
}

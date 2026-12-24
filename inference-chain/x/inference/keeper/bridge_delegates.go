package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/bridge"
	"github.com/productscience/inference/x/inference/types"
)

type TokenMetadata = bridge.TokenMetadata

type ValidatedBridgeExchange = bridge.ValidatedBridgeExchange

func (k Keeper) RequireActiveParticipantAtOffset(ctx sdk.Context, addr sdk.AccAddress, epochOffset uint64) error {
	return k.bridgeUnit().RequireActiveParticipantAtOffset(ctx, addr, epochOffset)
}

func (k Keeper) MarkBridgeEpochForRecheck(ctx context.Context, epochIndex uint64) {
	k.bridgeUnit().MarkBridgeEpochForRecheck(ctx, epochIndex)
}

func (k Keeper) HasBridgeTradeApprovedToken(ctx sdk.Context, chainId, contractAddress string) bool {
	return k.bridgeUnit().HasBridgeTradeApprovedToken(ctx, chainId, contractAddress)
}

func (k Keeper) GetWrappedTokenContract(ctx sdk.Context, externalChain, externalContract string) (types.BridgeWrappedTokenContract, bool) {
	return k.bridgeUnit().GetWrappedTokenContract(ctx, externalChain, externalContract)
}

func (k Keeper) GetTokenMetadata(ctx sdk.Context, externalChain, externalContract string) (TokenMetadata, bool) {
	return k.bridgeUnit().GetTokenMetadata(ctx, externalChain, externalContract)
}

func (k Keeper) GetLiquidityPool(ctx context.Context) (val types.LiquidityPool, found bool) {
	return k.bridgeUnit().GetLiquidityPool(ctx)
}

func (k Keeper) GetBridgeContractAddressesByChain(ctx context.Context, chainId string) []types.BridgeContractAddress {
	return k.bridgeUnit().GetBridgeContractAddressesByChain(ctx, chainId)
}

func (k Keeper) GetAllBridgeTradeApprovedTokens(ctx sdk.Context) []types.BridgeTokenReference {
	return k.bridgeUnit().GetAllBridgeTradeApprovedTokens(ctx)
}

func (k Keeper) WrappedTokenBalances(goCtx context.Context, req *types.QueryWrappedTokenBalancesRequest) (*types.QueryWrappedTokenBalancesResponse, error) {
	return k.bridgeUnit().WrappedTokenBalances(goCtx, req)
}

func (k Keeper) BridgeTransaction(goCtx context.Context, req *types.QueryGetBridgeTransactionRequest) (*types.QueryGetBridgeTransactionResponse, error) {
	return k.bridgeUnit().BridgeTransaction(goCtx, req)
}

func (k Keeper) BridgeTransactions(goCtx context.Context, req *types.QueryAllBridgeTransactionsRequest) (*types.QueryAllBridgeTransactionsResponse, error) {
	return k.bridgeUnit().BridgeTransactions(goCtx, req)
}

func (k Keeper) BackfillBridgePendingIndex(ctx context.Context) (int, error) {
	return k.bridgeUnit().BackfillBridgePendingIndex(ctx)
}

func (k Keeper) CleanupBridgePendingRefundByBlsRequestID(ctx context.Context, blsRequestID []byte) error {
	return k.bridgeUnit().CleanupBridgePendingRefundByBlsRequestID(ctx, blsRequestID)
}

func (k Keeper) GetAllBridgeContractAddresses(ctx context.Context) []types.BridgeContractAddress {
	return k.bridgeUnit().GetAllBridgeContractAddresses(ctx)
}

func (k Keeper) GetAllBridgeKeyLinks(ctx context.Context) ([]types.BridgeKeyLink, error) {
	return k.bridgeUnit().GetAllBridgeKeyLinks(ctx)
}

func (k Keeper) GetAllBridgePendingMintRefunds(ctx context.Context) []types.BridgePendingMintRefund {
	return k.bridgeUnit().GetAllBridgePendingMintRefunds(ctx)
}

func (k Keeper) GetAllBridgePendingWithdrawalRefunds(ctx context.Context) []types.BridgePendingWithdrawalRefund {
	return k.bridgeUnit().GetAllBridgePendingWithdrawalRefunds(ctx)
}

func (k Keeper) GetAllBridgeTokenMetadata(ctx sdk.Context) []types.BridgeTokenMetadata {
	return k.bridgeUnit().GetAllBridgeTokenMetadata(ctx)
}

func (k Keeper) GetWrappedTokenCodeID(ctx sdk.Context) (uint64, bool) {
	return k.bridgeUnit().GetWrappedTokenCodeID(ctx)
}

func (k Keeper) IsIBCDenomEligibleForTrade(ctx sdk.Context, denom string) bool {
	return k.bridgeUnit().IsIBCDenomEligibleForTrade(ctx, denom)
}

func (k Keeper) IsWrappedContractEligibleForTrade(ctx sdk.Context, contractAddr string) bool {
	return k.bridgeUnit().IsWrappedContractEligibleForTrade(ctx, contractAddr)
}

func (k Keeper) ProcessAutoRefundForFailedBridgeOperation(ctx context.Context, blsRequestID []byte, reason string) (bool, error) {
	return k.bridgeUnit().ProcessAutoRefundForFailedBridgeOperation(ctx, blsRequestID, reason)
}

func (k Keeper) RecheckPendingBridgeTransactions(ctx sdk.Context) {
	k.bridgeUnit().RecheckPendingBridgeTransactions(ctx)
}

func (k Keeper) SetBridgeContractAddress(ctx context.Context, address types.BridgeContractAddress) {
	k.bridgeUnit().SetBridgeContractAddress(ctx, address)
}

func (k Keeper) SetBridgeTradeApprovedToken(ctx sdk.Context, approvedToken types.BridgeTokenReference) error {
	return k.bridgeUnit().SetBridgeTradeApprovedToken(ctx, approvedToken)
}

func (k Keeper) SetTokenMetadata(ctx sdk.Context, externalChain, externalContract string, metadata TokenMetadata) error {
	return k.bridgeUnit().SetTokenMetadata(ctx, externalChain, externalContract, metadata)
}

func (k Keeper) ValidateBridgeExchange(ctx sdk.Context, msg *types.MsgBridgeExchange) (*ValidatedBridgeExchange, error) {
	return k.bridgeUnit().ValidateBridgeExchange(ctx, msg)
}

func (k Keeper) VoidPendingBridgeTransactions(ctx context.Context, epochs []uint64, reason string) (int, error) {
	return k.bridgeUnit().VoidPendingBridgeTransactions(ctx, epochs, reason)
}
func (k Keeper) AddBridgeTransactionValidator(ctx context.Context, tx *types.BridgeTransaction, validator string) error {
	return k.bridgeUnit().AddBridgeTransactionValidator(ctx, tx, validator)
}

func (k Keeper) GetBridgeTransactionByContent(ctx context.Context, tx *types.BridgeTransaction) (*types.BridgeTransaction, bool) {
	return k.bridgeUnit().GetBridgeTransactionByContent(ctx, tx)
}

func (k Keeper) GetOrCreateWrappedTokenContract(ctx sdk.Context, chainId, contractAddress string) (string, error) {
	return k.bridgeUnit().GetOrCreateWrappedTokenContract(ctx, chainId, contractAddress)
}

func (k Keeper) GetWrappedTokenContractByWrappedAddress(ctx sdk.Context, wrappedContractAddress string) (types.BridgeWrappedTokenContract, bool) {
	return k.bridgeUnit().GetWrappedTokenContractByWrappedAddress(ctx, wrappedContractAddress)
}

func (k Keeper) HandleNativeTokenRelease(ctx sdk.Context, bridgeTx *types.BridgeTransaction, recipient string) error {
	return k.bridgeUnit().HandleNativeTokenRelease(ctx, bridgeTx, recipient)
}

func (k Keeper) HasBridgeTransactionValidator(ctx context.Context, tx *types.BridgeTransaction, validator string) (bool, error) {
	return k.bridgeUnit().HasBridgeTransactionValidator(ctx, tx, validator)
}

func (k Keeper) IsBridgeContractAddress(ctx context.Context, chainId, contractAddress string) bool {
	return k.bridgeUnit().IsBridgeContractAddress(ctx, chainId, contractAddress)
}

func (k Keeper) ListBridgeTransactionValidators(ctx context.Context, tx *types.BridgeTransaction) ([]string, error) {
	return k.bridgeUnit().ListBridgeTransactionValidators(ctx, tx)
}

func (k Keeper) ResolveBridgeRecipient(ctx context.Context, ownerAddress string) (string, error) {
	return k.bridgeUnit().ResolveBridgeRecipient(ctx, ownerAddress)
}

func (k Keeper) SetBridgeTransaction(ctx context.Context, tx *types.BridgeTransaction) {
	k.bridgeUnit().SetBridgeTransaction(ctx, tx)
}

func (k Keeper) SetIBCTokenMetadata(ctx sdk.Context, chainId, ibcDenom string, metadata types.BridgeTokenMetadata) error {
	return k.bridgeUnit().SetIBCTokenMetadata(ctx, chainId, ibcDenom, metadata)
}

func (k Keeper) SetIBCTradeApprovedToken(ctx sdk.Context, approvedToken types.BridgeTokenReference) error {
	return k.bridgeUnit().SetIBCTradeApprovedToken(ctx, approvedToken)
}

func (k Keeper) SetLiquidityPool(ctx context.Context, pool types.LiquidityPool) error {
	return k.bridgeUnit().SetLiquidityPool(ctx, pool)
}

func (k Keeper) SetWrappedTokenCodeID(ctx sdk.Context, codeID uint64) error {
	return k.bridgeUnit().SetWrappedTokenCodeID(ctx, codeID)
}

func (k Keeper) SetWrappedTokenContract(ctx sdk.Context, contract types.BridgeWrappedTokenContract) error {
	return k.bridgeUnit().SetWrappedTokenContract(ctx, contract)
}

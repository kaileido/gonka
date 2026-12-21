package keeper

import "github.com/productscience/inference/x/inference/bridge"

// bridgeUnit builds the bridge unit over this keeper's collections; building it reads no store.
func (k Keeper) bridgeUnit() bridge.Keeper {
	return bridge.Keeper{
		Host:                           k,
		BankKeeper:                     k.BankKeeper,
		BankView:                       k.BankView,
		AccountKeeper:                  k.AccountKeeper,
		BlsKeeper:                      k.BlsKeeper,
		ActiveParticipantsSet:          k.ActiveParticipantsSet,
		EffectiveEpochIndex:            k.EffectiveEpochIndex,
		BridgeContractAddresses:        k.BridgeContractAddresses,
		BridgeTransactionsMap:          k.BridgeTransactionsMap,
		BridgeTransactionValidators:    k.BridgeTransactionValidators,
		BridgeKeyLinks:                 k.BridgeKeyLinks,
		BridgePendingByEpoch:           k.BridgePendingByEpoch,
		BridgeRecheckEpochs:            k.BridgeRecheckEpochs,
		BridgeRecheckRestart:           k.BridgeRecheckRestart,
		BridgeMintRefundsMap:           k.BridgeMintRefundsMap,
		BridgeWithdrawalRefundsMap:     k.BridgeWithdrawalRefundsMap,
		BridgeWithdrawalTokenRefsMap:   k.BridgeWithdrawalTokenRefsMap,
		WrappedTokenCodeIDItem:         k.WrappedTokenCodeIDItem,
		WrappedTokenMetadataMap:        k.WrappedTokenMetadataMap,
		WrappedTokenContractsMap:       k.WrappedTokenContractsMap,
		WrappedContractReverseIndex:    k.WrappedContractReverseIndex,
		LiquidityPoolItem:              k.LiquidityPoolItem,
		LiquidityPoolApprovedTokensMap: k.LiquidityPoolApprovedTokensMap,
	}.WithMintTokensFn(k.mintTokensFn)
}

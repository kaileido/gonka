package app

import (
	"sync"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// CoinType is the BIP-44 coin type of the chain's accounts.
const CoinType = 1200

var configureSDKOnce sync.Once

// ConfigureSDK sets and seals the process-wide bech32 prefixes and coin type; the node and replayd call it before they build the app, and later calls do nothing.
func ConfigureSDK() {
	configureSDKOnce.Do(func() {
		config := sdk.GetConfig()
		config.SetCoinType(CoinType)
		config.SetBech32PrefixForAccount(AccountAddressPrefix, AccountAddressPrefix+"pub")
		config.SetBech32PrefixForValidator(AccountAddressPrefix+"valoper", AccountAddressPrefix+"valoperpub")
		config.SetBech32PrefixForConsensusNode(AccountAddressPrefix+"valcons", AccountAddressPrefix+"valconspub")
		config.Seal()
	})
}

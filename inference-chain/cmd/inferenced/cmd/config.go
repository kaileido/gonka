package cmd

import (
	"time"

	cmtcfg "github.com/cometbft/cometbft/config"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/app"
	"github.com/productscience/inference/stream"
)

const (
	CoinType = 1200

	// The RPC limits below are the CometBFT fork's defaults, written out so that a fork bump cannot change the limits of homes created later; each comment gives the reason to keep the value.
	// Stays under a 1024 file-descriptor limit with room for p2p connections and databases.
	rpcMaxOpenConnections = 900
	// Each API node holds one NewBlock subscription, so 100 clients leave room for tooling.
	rpcMaxSubscriptionClients = 100
	// A broadcast_tx body carries one base64 transaction.
	rpcMaxBodyBytes = 1_000_000
	// The net/http default.
	rpcMaxHeaderBytes = 1 << 20
	// The fork's limiter for expensive calls such as block_results and tx_search; the read-node profile raises it.
	rpcMaxConcurrentHeavyRequests = 8
	rpcHeavyRequestTimeout        = 10 * time.Second
)

func initSDKConfig() {
	// Set prefixes
	accountPubKeyPrefix := app.AccountAddressPrefix + "pub"
	validatorAddressPrefix := app.AccountAddressPrefix + "valoper"
	validatorPubKeyPrefix := app.AccountAddressPrefix + "valoperpub"
	consNodeAddressPrefix := app.AccountAddressPrefix + "valcons"
	consNodePubKeyPrefix := app.AccountAddressPrefix + "valconspub"

	// Set and seal config
	config := sdk.GetConfig()
	config.SetCoinType(CoinType) // TODO: change to custom coin type
	config.SetBech32PrefixForAccount(app.AccountAddressPrefix, accountPubKeyPrefix)
	config.SetBech32PrefixForValidator(validatorAddressPrefix, validatorPubKeyPrefix)
	config.SetBech32PrefixForConsensusNode(consNodeAddressPrefix, consNodePubKeyPrefix)
	config.Seal()
}

// initCometBFTConfig helps to override default CometBFT Config values.
// return cmtcfg.DefaultConfig if no custom configuration is required for the application.
func initCometBFTConfig() *cmtcfg.Config {
	cfg := cmtcfg.DefaultConfig()
	cfg.DBBackend = app.DefaultDBBackend
	cfg.RPC.MaxOpenConnections = rpcMaxOpenConnections
	cfg.RPC.MaxSubscriptionClients = rpcMaxSubscriptionClients
	cfg.RPC.MaxBodyBytes = rpcMaxBodyBytes
	cfg.RPC.MaxHeaderBytes = rpcMaxHeaderBytes
	cfg.RPC.MaxConcurrentHeavyRequests = rpcMaxConcurrentHeavyRequests
	cfg.RPC.HeavyRequestTimeout = rpcHeavyRequestTimeout

	// devshardd keeps one WebSocket and five queries on it: NewBlock, the two
	// escrow filters, and the two warm-key filters. The Comet default of 5
	// leaves no room. A refused warm-key Subscribe is skipped; 10 lets those
	// queries stay on the socket. A node that already has config.toml keeps
	// its file; set rpc.max_subscriptions_per_client there too.
	cfg.RPC.MaxSubscriptionsPerClient = 10

	// these values put a higher strain on node memory
	// cfg.P2P.MaxNumInboundPeers = 100
	// cfg.P2P.MaxNumOutboundPeers = 40

	return cfg
}

// initAppConfig helps to override default appConfig template and configs.
// return "", nil if no custom configuration is required for the application.
func initAppConfig() (string, interface{}) {
	// The following code snippet is just for reference.
	type CustomAppConfig struct {
		serverconfig.Config `mapstructure:",squash"`

		Stream stream.Config `mapstructure:"stream"`
	}

	// Optionally allow the chain developer to overwrite the SDK's default
	// server config.
	srvCfg := serverconfig.DefaultConfig()
	// The SDK's default minimum gas price is set to "" (empty value) inside
	// app.toml. If left empty by validators, the node will halt on startup.
	// However, the chain developer can set a default app.toml value for their
	// validators here.
	//
	// In summary:
	// - if you leave srvCfg.MinGasPrices = "", all validators MUST tweak their
	//   own app.toml config,
	// - if you set srvCfg.MinGasPrices non-empty, validators CAN tweak their
	//   own app.toml to override, or use this default value.
	//
	// In tests, we set the min gas prices to 0.
	// srvCfg.MinGasPrices = "0stake"
	srvCfg.AppDBBackend = app.DefaultDBBackend
	srvCfg.IAVLDisableFastNode = false
	srvCfg.IAVLCacheSize = app.DefaultIAVLCacheSize
	srvCfg.QueryGasLimit = app.DefaultQueryGasLimit

	customAppConfig := CustomAppConfig{
		Config: *srvCfg,
		Stream: stream.DefaultConfig(),
	}

	customAppTemplate := serverconfig.DefaultConfigTemplate + stream.ConfigTemplate
	// Edit the default template file
	//
	// customAppTemplate := serverconfig.DefaultConfigTemplate + `
	// [wasm]
	// # This is the maximum sdk gas (wasm and storage) that we allow for any x/wasm "smart" queries
	// query_gas_limit = 300000
	// # This is the number of wasm vm instances we keep cached in memory for speed-up
	// # Warning: this is currently unstable and may lead to crashes, best to keep for 0 unless testing locally
	// lru_size = 0`

	return customAppTemplate, customAppConfig
}

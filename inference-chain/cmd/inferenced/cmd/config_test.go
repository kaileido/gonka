package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cmtcfg "github.com/cometbft/cometbft/config"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/app"
	"github.com/productscience/inference/stream"
)

const (
	profilesDir           = "../../../profiles"
	loopbackRPCAddress    = "tcp://127.0.0.1:26657"
	loopbackAPIAddress    = "tcp://127.0.0.1:1317"
	loopbackGRPCAddress   = "127.0.0.1:9090"
	readNodeHeavyRequests = 16
	readNodeHeavyTimeout  = 15 * time.Second
)

// renderShippedConfigs writes the app.toml and config.toml that `inferenced init` writes into a new home and returns their text.
func renderShippedConfigs(t *testing.T) (appToml, cometToml string) {
	t.Helper()
	home := t.TempDir()
	appTemplate, appConfig := initAppConfig()
	serverconfig.SetConfigTemplate(appTemplate)
	appPath := filepath.Join(home, "app.toml")
	serverconfig.WriteConfigFile(appPath, appConfig)
	cometPath := filepath.Join(home, "config.toml")
	cmtcfg.WriteConfigFile(cometPath, initCometBFTConfig())
	appBytes, err := os.ReadFile(appPath)
	require.NoError(t, err)
	cometBytes, err := os.ReadFile(cometPath)
	require.NoError(t, err)
	return string(appBytes), string(cometBytes)
}

func decodeAppToml(t *testing.T, text string) serverconfig.Config {
	t.Helper()
	reader := viper.New()
	reader.SetConfigType("toml")
	require.NoError(t, reader.ReadConfig(strings.NewReader(text)))
	decoded, err := serverconfig.GetConfig(reader)
	require.NoError(t, err)
	return decoded
}

func decodeCometToml(t *testing.T, text string) cmtcfg.Config {
	t.Helper()
	reader := viper.New()
	reader.SetConfigType("toml")
	require.NoError(t, reader.ReadConfig(strings.NewReader(text)))
	decoded := cmtcfg.DefaultConfig()
	require.NoError(t, reader.Unmarshal(decoded))
	return *decoded
}

func readProfile(t *testing.T, profile, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(profilesDir, profile, name))
	require.NoError(t, err)
	return string(content)
}

// Test flow:
// 1. Render the app.toml and config.toml that a new home gets and decode them back into the SDK and CometBFT config structs.
// 2. The app config carries the Pebble backend, fast node on, the shared cache size and the query gas limit.
// 3. The CometBFT config carries the Pebble backend and the flood mempool, and passes ValidateBasic.
func TestShippedConfigCarriesTheStorageDefaults(t *testing.T) {
	appToml, cometToml := renderShippedConfigs(t)

	appConfig := decodeAppToml(t, appToml)
	require.Equal(t, app.DefaultDBBackend, appConfig.AppDBBackend)
	require.False(t, appConfig.IAVLDisableFastNode)
	require.Equal(t, uint64(app.DefaultIAVLCacheSize), appConfig.IAVLCacheSize)
	require.Equal(t, uint64(app.DefaultQueryGasLimit), appConfig.QueryGasLimit)

	cometConfig := decodeCometToml(t, cometToml)
	require.Equal(t, app.DefaultDBBackend, cometConfig.DBBackend)
	require.Equal(t, cmtcfg.MempoolTypeFlood, cometConfig.Mempool.Type)
	require.NoError(t, cometConfig.ValidateBasic())
}

// Test flow:
// 1. For each profile, merge its app.toml and config.toml over the shipped files with MergeTomlFiles, as patch-toml does, and decode the result.
// 2. Both profiles bind the API, gRPC and RPC to loopback and keep the shared storage values and the Pebble backend of the shipped files.
// 3. Only the read node switches the mempool to nop and raises the heavy request limits, and the merged CometBFT config passes ValidateBasic.
func TestProfilesOverlayTheShippedConfig(t *testing.T) {
	shippedApp, shippedComet := renderShippedConfigs(t)
	tests := []struct {
		profile           string
		mempoolType       string
		heavyRequestLimit int
		heavyRequestTime  time.Duration
	}{
		{profile: "validator", mempoolType: cmtcfg.MempoolTypeFlood, heavyRequestLimit: rpcMaxConcurrentHeavyRequests, heavyRequestTime: rpcHeavyRequestTimeout},
		{profile: "read-node", mempoolType: cmtcfg.MempoolTypeNop, heavyRequestLimit: readNodeHeavyRequests, heavyRequestTime: readNodeHeavyTimeout},
	}
	for _, test := range tests {
		t.Run(test.profile, func(t *testing.T) {
			mergedApp, err := MergeTomlFiles(shippedApp, readProfile(t, test.profile, "app.toml"))
			require.NoError(t, err)
			mergedComet, err := MergeTomlFiles(shippedComet, readProfile(t, test.profile, "config.toml"))
			require.NoError(t, err)

			appConfig := decodeAppToml(t, mergedApp)
			require.Equal(t, loopbackAPIAddress, appConfig.API.Address)
			require.Equal(t, loopbackGRPCAddress, appConfig.GRPC.Address)
			require.Equal(t, app.DefaultDBBackend, appConfig.AppDBBackend)
			require.False(t, appConfig.IAVLDisableFastNode)
			require.Equal(t, uint64(app.DefaultIAVLCacheSize), appConfig.IAVLCacheSize)
			require.Equal(t, uint64(app.DefaultQueryGasLimit), appConfig.QueryGasLimit)

			cometConfig := decodeCometToml(t, mergedComet)
			require.Equal(t, loopbackRPCAddress, cometConfig.RPC.ListenAddress)
			require.Equal(t, app.DefaultDBBackend, cometConfig.DBBackend)
			require.Equal(t, test.mempoolType, cometConfig.Mempool.Type)
			require.Equal(t, test.heavyRequestLimit, cometConfig.RPC.MaxConcurrentHeavyRequests)
			require.Equal(t, test.heavyRequestTime, cometConfig.RPC.HeavyRequestTimeout)
			require.NoError(t, cometConfig.ValidateBasic())
		})
	}
}

func TestInitCometBFTConfig_SubscriptionRoom(t *testing.T) {
	cfg := initCometBFTConfig()
	if cfg.RPC.MaxSubscriptionsPerClient != 10 {
		t.Fatalf("max_subscriptions_per_client = %d, want 10", cfg.RPC.MaxSubscriptionsPerClient)
	}
}

// Test flow:
// 1. Render the shipped app.toml and read its [stream] section through stream.ConfigFromOptions, as app.New does.
// 2. The shipped file has the publisher off with the default ring size.
// 3. Merge each profile over it: the read node turns the publisher on, the validator keeps it off, both keep the ring size.
func TestStreamSectionIsOffByDefaultAndOnForTheReadNode(t *testing.T) {
	shippedApp, _ := renderShippedConfigs(t)
	readOptions := func(t *testing.T, text string) stream.Config {
		t.Helper()
		reader := viper.New()
		reader.SetConfigType("toml")
		require.NoError(t, reader.ReadConfig(strings.NewReader(text)))
		config, err := stream.ConfigFromOptions(reader)
		require.NoError(t, err)
		return config
	}

	require.Equal(t, stream.DefaultConfig(), readOptions(t, shippedApp))

	tests := []struct {
		profile string
		enabled bool
	}{
		{profile: "validator", enabled: false},
		{profile: "read-node", enabled: true},
	}
	for _, test := range tests {
		t.Run(test.profile, func(t *testing.T) {
			mergedApp, err := MergeTomlFiles(shippedApp, readProfile(t, test.profile, "app.toml"))
			require.NoError(t, err)
			require.Equal(t, stream.Config{Enabled: test.enabled, RingBlocks: stream.DefaultRingBlocks}, readOptions(t, mergedApp))
		})
	}
}

package apiconfig

import (
	"testing"

	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/stretchr/testify/require"
)

// Test flow:
//  1. Load a config that does not name readd: expect an empty URL, which means off.
//  2. Set DAPI_CHAIN_NODE__READD_URL and load again: expect its value.
func TestReaddUrlComesFromEnvironment(t *testing.T) {
	provider := rawbytes.Provider([]byte("chain_node:\n  url: http://node:26657\n"))
	config, err := readConfig(provider)
	require.NoError(t, err)
	require.Empty(t, config.ChainNode.ReaddUrl)

	t.Setenv("DAPI_CHAIN_NODE__READD_URL", "http://readd:26680")
	config, err = readConfig(provider)
	require.NoError(t, err)
	require.Equal(t, "http://readd:26680", config.ChainNode.ReaddUrl)
}

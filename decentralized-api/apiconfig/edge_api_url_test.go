package apiconfig_test

import (
	"testing"

	"decentralized-api/apiconfig"

	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/stretchr/testify/require"
)

// Test flow:
//  1. Validate an empty value, absolute http and https URLs, and values that are not http or https base URLs with a host.
//  2. Expect the first three to pass and each of the others to be refused with a message naming api.edge_api_url.
func TestValidateEdgeApiUrl(t *testing.T) {
	for _, accepted := range []string{"", "http://edge-api:18080", "http://edge-api:18080/", "https://edge.example.test"} {
		require.NoError(t, apiconfig.ValidateEdgeApiUrl(accepted), accepted)
	}
	for _, refused := range []string{"edge-api:18080", "/v1/status", "ftp://edge-api:21", "http://", "http://edge api:1", "http://:18080", "http://edge-api:18080/v1", "http://edge-api:18080?x=1"} {
		require.ErrorContains(t, apiconfig.ValidateEdgeApiUrl(refused), "api.edge_api_url", refused)
	}
}

// Test flow:
//  1. Load the test config with DAPI_API__EDGE_API_URL set to a URL, then to an invalid value.
//  2. Expect the URL in api.edge_api_url after the first load, and the second load to fail.
func TestConfigLoadReadsAndChecksEdgeApiUrl(t *testing.T) {
	t.Setenv("DAPI_API__EDGE_API_URL", "http://edge-api:18080")
	manager := &apiconfig.ConfigManager{KoanProvider: rawbytes.Provider([]byte(testYaml))}
	require.NoError(t, manager.Load())
	require.Equal(t, "http://edge-api:18080", manager.GetApiConfig().EdgeApiUrl)

	t.Setenv("DAPI_API__EDGE_API_URL", "edge-api:18080")
	require.ErrorContains(t, manager.Load(), "api.edge_api_url")
}

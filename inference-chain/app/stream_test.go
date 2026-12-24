package app

import (
	"testing"

	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	"github.com/stretchr/testify/require"
)

// Test flow:
// 1. A table of api.enable and grpc.enable values, with the key absent for the SDK default (the REST API off, gRPC on).
// 2. Only the case with both off is refused, and the error names both keys.
func TestStreamIsRefusedWhenNeitherTheRESTAPINorGRPCIsEnabled(t *testing.T) {
	tests := []struct {
		name    string
		options simtestutil.AppOptionsMap
		refused bool
	}{
		{"defaults", simtestutil.AppOptionsMap{}, false},
		{"grpc on", simtestutil.AppOptionsMap{"grpc.enable": true}, false},
		{"rest api on, grpc off", simtestutil.AppOptionsMap{"api.enable": true, "grpc.enable": false}, false},
		{"both off", simtestutil.AppOptionsMap{"api.enable": false, "grpc.enable": false}, true},
		{"grpc off, rest api absent", simtestutil.AppOptionsMap{"grpc.enable": "false"}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := checkStreamStarts(test.options)
			if !test.refused {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, "api.enable")
			require.ErrorContains(t, err, "grpc.enable")
		})
	}
}

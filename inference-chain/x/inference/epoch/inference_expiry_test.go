package epoch_test

import (
	"testing"

	epoch "github.com/productscience/inference/x/inference/epoch"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

func TestShouldCheckPreserveNodeUsesAssignmentBlockOnly(t *testing.T) {
	expiryCtx := &epoch.InferenceExpiryContext{
		CurrentBlockHeight: 105,
		TimeoutDuration:    5,
		PoCRange: &epoch.PoCTimeRange{
			StartBlock: 100,
			EndBlock:   110,
			IsActive:   true,
		},
	}

	require.True(t, expiryCtx.ShouldCheckPreserveNode(types.Inference{
		StartBlockHeight: 95,
	}))

	require.True(t, expiryCtx.ShouldCheckPreserveNode(types.Inference{
		StartBlockHeight: 102,
	}))
}

package poc

import (
	"github.com/productscience/inference/x/inference/settle"
	"github.com/productscience/inference/x/inference/types"
)

// CalculateFixedEpochReward is the settle unit's fixed epoch reward, kept under this name for the challenge payout.
func CalculateFixedEpochReward(epochsSinceGenesis uint64, initialReward uint64, decayRate *types.Decimal) (uint64, error) {
	return settle.CalculateFixedEpochReward(epochsSinceGenesis, initialReward, decayRate)
}

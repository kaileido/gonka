// Package source defines where the replay reads blocks and their FinalizeBlock results from.
package source

import (
	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
)

// BlockSource returns the block and the recorded FinalizeBlock response of a height.
type BlockSource interface {
	Block(height int64) (*cmttypes.Block, error)
	Results(height int64) (*abci.ResponseFinalizeBlock, error)
}

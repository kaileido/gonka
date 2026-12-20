// Package rpc is a BlockSource backed by the /block and /block_results CometBFT RPC endpoints.
package rpc

import (
	"context"
	"errors"
	"fmt"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	cmttypes "github.com/cometbft/cometbft/types"
)

const (
	websocketEndpoint = "/websocket"
	requestTimeout    = 30 * time.Second
)

// Source reads blocks over RPC; it issues no other query.
type Source struct {
	client *rpchttp.HTTP
}

// New returns a Source for the RPC server at url.
func New(url string) (*Source, error) {
	client, err := rpchttp.New(url, websocketEndpoint)
	if err != nil {
		return nil, fmt.Errorf("rpc client for %s: %w", url, err)
	}
	return &Source{client: client}, nil
}

// Block returns the block at height.
func (source *Source) Block(height int64) (*cmttypes.Block, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	result, err := source.client.Block(ctx, &height)
	if err != nil {
		return nil, fmt.Errorf("rpc /block height %d: %w", height, err)
	}
	if result.Block == nil {
		return nil, errors.New("rpc /block returned no block for height " + fmt.Sprint(height))
	}
	return result.Block, nil
}

// Results returns the FinalizeBlock response recorded for height.
func (source *Source) Results(height int64) (*abci.ResponseFinalizeBlock, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	result, err := source.client.BlockResults(ctx, &height)
	if err != nil {
		return nil, fmt.Errorf("rpc /block_results height %d: %w", height, err)
	}
	return &abci.ResponseFinalizeBlock{
		Events:                result.FinalizeBlockEvents,
		TxResults:             result.TxsResults,
		ValidatorUpdates:      result.ValidatorUpdates,
		ConsensusParamUpdates: result.ConsensusParamUpdates,
		AppHash:               result.AppHash,
	}, nil
}

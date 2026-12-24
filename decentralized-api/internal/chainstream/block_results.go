package chainstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	cmtjson "github.com/cometbft/cometbft/libs/json"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"
)

const (
	blockResultsTimeout = time.Second
	blockResultsPath    = "block_results"
)

// BlockResults reads the results of a covered height from readd. A caller falls back to the node on any error, so the wait is short.
func (f *Follower) BlockResults(ctx context.Context, height int64) (*coretypes.ResultBlockResults, error) {
	ctx, cancel := context.WithTimeout(ctx, blockResultsTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?height=%d", f.blockResultsURL, height), nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New(response.Status)
	}
	var envelope rpctypes.RPCResponse
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	if envelope.Error != nil {
		return nil, envelope.Error
	}
	var results coretypes.ResultBlockResults
	if err := cmtjson.Unmarshal(envelope.Result, &results); err != nil {
		return nil, err
	}
	if results.Height != height {
		return nil, fmt.Errorf("asked for block results of height %d, got %d", height, results.Height)
	}
	return &results, nil
}

// Package nodeclient reads module queries from the node's CometBFT RPC at a chosen height.
package nodeclient

import (
	"context"
	"fmt"
	"net/http"
	"time"

	rpcclient "github.com/cometbft/cometbft/rpc/client"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
)

// callTimeout bounds every call, so a node that stops answering fails the caller.
const callTimeout = 30 * time.Second

// Client queries one node.
type Client struct {
	rpc *rpchttp.HTTP
}

// New returns a client of the CometBFT RPC at address.
func New(address string) (*Client, error) {
	rpc, err := rpchttp.NewWithClient(address, "/websocket", &http.Client{Timeout: callTimeout})
	if err != nil {
		return nil, fmt.Errorf("node RPC client for %s: %w", address, err)
	}
	return &Client{rpc: rpc}, nil
}

// Height returns the last height the node's application committed.
func (client *Client) Height(ctx context.Context) (int64, error) {
	info, err := client.rpc.ABCIInfo(ctx)
	if err != nil {
		return 0, fmt.Errorf("abci_info: %w", err)
	}
	return info.Response.LastBlockHeight, nil
}

// Query returns the node's response bytes of the module query path at height.
func (client *Client) Query(ctx context.Context, path string, request []byte, height int64) ([]byte, error) {
	result, err := client.rpc.ABCIQueryWithOptions(ctx, path, request, rpcclient.ABCIQueryOptions{Height: height})
	if err != nil {
		return nil, fmt.Errorf("abci_query %s at %d: %w", path, height, err)
	}
	if result.Response.Code != 0 {
		return nil, fmt.Errorf("abci_query %s at %d: code %d: %s", path, height, result.Response.Code, result.Response.Log)
	}
	if result.Response.Height != height {
		return nil, fmt.Errorf("abci_query %s at %d answered for height %d", path, height, result.Response.Height)
	}
	return result.Response.Value, nil
}

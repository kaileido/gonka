package docs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	cmtjson "github.com/cometbft/cometbft/libs/json"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	ctypes "github.com/cometbft/cometbft/rpc/core/types"
	jsonrpcclient "github.com/cometbft/cometbft/rpc/jsonrpc/client"
	cmttypes "github.com/cometbft/cometbft/types"
)

// The node's websocket path, the query of one event per committed block, how many headers wait for HeaderSource before the reader blocks, and how long a subscribe call may wait for the socket.
const (
	cometWebsocketPath = "/websocket"
	newHeaderQuery     = "tm.event='NewBlockHeader'"
	headerBuffer       = 16
	subscribeTimeout   = 10 * time.Second
)

// errSocketReconnecting is returned while the websocket redials; the source polls and asks again.
var errSocketReconnecting = errors.New("comet websocket is reconnecting")

// CometFeed is the HeaderFeed over a node's CometBFT RPC: the websocket for pushes and abci_info for polls.
// Its methods are called from one goroutine at a time.
type CometFeed struct {
	rpcURL string
	poller *rpchttp.HTTP
	socket *jsonrpcclient.WSClient
}

var _ HeaderFeed = (*CometFeed)(nil)

// NewCometFeed prepares the connection to rpcURL; nothing is dialled until the first subscription.
func NewCometFeed(rpcURL string) (*CometFeed, error) {
	poller, err := rpchttp.New(rpcURL, cometWebsocketPath)
	if err != nil {
		return nil, fmt.Errorf("comet rpc client %s: %w", rpcURL, err)
	}
	return &CometFeed{rpcURL: rpcURL, poller: poller}, nil
}

func (f *CometFeed) SubscribeHeaders(ctx context.Context) (<-chan Header, error) {
	socket, err := f.openSocket()
	if err != nil {
		return nil, err
	}
	if err := subscribeHeaders(ctx, socket); err != nil {
		return nil, err
	}

	headers := make(chan Header, headerBuffer)
	go func() {
		defer close(headers)
		for {
			select {
			case <-ctx.Done():
				return
			case response, open := <-socket.ResponsesCh:
				if !open {
					return
				}
				header, ok := decodeHeader(response.Result, response.Error == nil)
				if !ok {
					continue
				}
				select {
				case headers <- header:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return headers, nil
}

// openSocket returns the websocket, dialling a new one only when none exists or the library gave up on the old one.
// A socket is never stopped from here: the library redials it once by itself, and a stop during that redial leaves goroutines behind.
func (f *CometFeed) openSocket() (*jsonrpcclient.WSClient, error) {
	if f.socket != nil {
		if f.socket.IsReconnecting() {
			return nil, errSocketReconnecting
		}
		if f.socket.IsRunning() {
			return f.socket, nil
		}
	}
	var socket *jsonrpcclient.WSClient
	socket, err := jsonrpcclient.NewWS(f.rpcURL, cometWebsocketPath,
		jsonrpcclient.MaxReconnectAttempts(0),
		jsonrpcclient.OnReconnect(func() {
			if err := subscribeHeaders(context.Background(), socket); err != nil {
				slog.Warn("comet websocket: resubscribe after reconnect failed", "error", err)
			}
		}))
	if err != nil {
		return nil, fmt.Errorf("comet websocket client %s: %w", f.rpcURL, err)
	}
	if err := socket.Start(); err != nil {
		return nil, fmt.Errorf("start comet websocket: %w", err)
	}
	f.socket = socket
	return socket, nil
}

// subscribeHeaders asks the node for new headers; a node that already holds the subscription answers with an error the reader ignores.
func subscribeHeaders(ctx context.Context, socket *jsonrpcclient.WSClient) error {
	callCtx, cancel := context.WithTimeout(ctx, subscribeTimeout)
	defer cancel()
	if err := socket.Subscribe(callCtx, newHeaderQuery); err != nil {
		return fmt.Errorf("subscribe %s: %w", newHeaderQuery, err)
	}
	return nil
}

// decodeHeader reads a new-header event from a websocket response; ok is false for an error answer or any other event.
func decodeHeader(result []byte, succeeded bool) (Header, bool) {
	if !succeeded {
		return Header{}, false
	}
	event := new(ctypes.ResultEvent)
	if err := cmtjson.Unmarshal(result, event); err != nil || event.Query != newHeaderQuery {
		return Header{}, false
	}
	data, ok := event.Data.(cmttypes.EventDataNewBlockHeader)
	if !ok {
		return Header{}, false
	}
	return Header{Height: data.Header.Height, Time: data.Header.Time}, true
}

// LatestHeader reads the app's last committed height: /status reports the block store, which is ahead of the app while a block executes, and a read pinned there is refused.
func (f *CometFeed) LatestHeader(ctx context.Context) (Header, error) {
	info, err := f.poller.ABCIInfo(ctx)
	if err != nil {
		return Header{}, fmt.Errorf("comet abci info: %w", err)
	}
	return Header{Height: info.Response.LastBlockHeight}, nil
}

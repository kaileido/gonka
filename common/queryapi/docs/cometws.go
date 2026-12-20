package docs

import (
	"context"
	"fmt"
	"time"

	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	ctypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
)

const (
	// cometWebsocketPath is the path CometBFT serves its websocket on.
	cometWebsocketPath = "/websocket"
	// newHeaderQuery selects one event per committed block, carrying its header.
	newHeaderQuery = "tm.event='NewBlockHeader'"
	// headerSubscriber names the subscription for the client library, which does not send it to the node.
	headerSubscriber = "edge-api-docs"
	// headerBuffer is how many headers wait for HeaderSource before the websocket reader blocks.
	headerBuffer = 16
	// subscribeTimeout bounds the calls that open a subscription, which block while the socket reconnects.
	subscribeTimeout = 10 * time.Second
)

// CometFeed is the HeaderFeed over a node's CometBFT RPC: the websocket for pushes and /status for polls.
// Its methods are called from one goroutine at a time.
type CometFeed struct {
	rpcURL string
	client *rpchttp.HTTP
	// subscribed is set once a subscription was opened on the current client.
	subscribed bool
}

var _ HeaderFeed = (*CometFeed)(nil)

// NewCometFeed prepares the connection to rpcURL; nothing is dialled until the first subscription.
func NewCometFeed(rpcURL string) (*CometFeed, error) {
	client, err := rpchttp.New(rpcURL, cometWebsocketPath)
	if err != nil {
		return nil, fmt.Errorf("comet rpc client %s: %w", rpcURL, err)
	}
	return &CometFeed{rpcURL: rpcURL, client: client}, nil
}

func (f *CometFeed) SubscribeHeaders(ctx context.Context) (<-chan Header, error) {
	events, err := f.openSubscription()
	if err != nil {
		// The client stops its websocket for good after too many reconnects, so the next attempt starts from a new one.
		_ = f.client.Stop()
		if fresh, newErr := rpchttp.New(f.rpcURL, cometWebsocketPath); newErr == nil {
			f.client, f.subscribed = fresh, false
		}
		return nil, err
	}

	headers := make(chan Header, headerBuffer)
	go func() {
		defer close(headers)
		for {
			select {
			case <-ctx.Done():
				return
			case event, open := <-events:
				if !open {
					return
				}
				data, ok := event.Data.(cmttypes.EventDataNewBlockHeader)
				if !ok {
					continue
				}
				select {
				case headers <- Header{Height: data.Header.Height, Time: data.Header.Time}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return headers, nil
}

func (f *CometFeed) openSubscription() (<-chan ctypes.ResultEvent, error) {
	callCtx, cancel := context.WithTimeout(context.Background(), subscribeTimeout)
	defer cancel()
	if !f.client.IsRunning() {
		if err := f.client.Start(); err != nil {
			return nil, fmt.Errorf("start comet websocket: %w", err)
		}
	}
	// The client keeps one subscription per query, so an earlier one from a feed that went quiet is dropped first.
	if f.subscribed {
		_ = f.client.Unsubscribe(callCtx, headerSubscriber, newHeaderQuery)
	}
	events, err := f.client.Subscribe(callCtx, headerSubscriber, newHeaderQuery, headerBuffer)
	if err != nil {
		return nil, fmt.Errorf("subscribe %s: %w", newHeaderQuery, err)
	}
	f.subscribed = true
	return events, nil
}

// LatestHeader reads the app's last committed height: /status reports the block store, which is ahead of the app while a block executes, and a read pinned there is refused.
func (f *CometFeed) LatestHeader(ctx context.Context) (Header, error) {
	info, err := f.client.ABCIInfo(ctx)
	if err != nil {
		return Header{}, fmt.Errorf("comet abci info: %w", err)
	}
	return Header{Height: info.Response.LastBlockHeight}, nil
}

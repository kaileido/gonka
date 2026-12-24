package event_listener

import (
	"context"
	"strconv"
	"sync"
	"time"

	"common/logging"
	"common/queryapi/docs"
	"decentralized-api/internal/chainstream"
	"decentralized-api/internal/event_listener/chainevents"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/productscience/inference/x/inference/types"
)

const streamGrace = time.Second

// blockSource puts each new block in the block queue once and in increasing order, from readd's stream or from the node's websocket.
// It is also the node client of the listener, with BlockResults answered by readd when it can. See internal/chainstream/README.md.
type blockSource struct {
	TmHTTPClient
	follower *chainstream.Follower
	clock    chainstream.Clock
	results  *blockResultsCache
	queue    chan<- *chainevents.JSONRPCResponse

	streamMoved chan struct{}

	mu           sync.Mutex
	admitted     int64
	streamOnTime bool
	nodeHeight   int64
	nodeAt       time.Time
	chainID      string
}

func newBlockSource(node TmHTTPClient, follower *chainstream.Follower, clock chainstream.Clock) *blockSource {
	source := &blockSource{
		TmHTTPClient: node,
		follower:     follower,
		clock:        clock,
		streamMoved:  make(chan struct{}, 1),
	}
	source.results = newBlockResultsCache(source, blockResultsCacheSize)
	return source
}

// fromStream offers a block of the stream. The websocket brings the blocks it cannot offer: one before readd is trusted, one without results and, unless the websocket is silent, one after a gap.
func (s *blockSource) fromStream(ctx context.Context, event docs.CommitEvent) {
	wake(s.streamMoved)
	message := s.streamMessage(ctx, event)
	if message == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nodeAge := s.clock.Now().Sub(s.nodeAt)
	if event.Height == s.nodeHeight {
		s.streamOnTime = nodeAge <= streamGrace
	}
	if event.Height == s.admitted+1 || (event.Height > s.admitted && nodeAge > chainstream.QuietLimit) {
		s.streamOnTime = true
		s.admitted = event.Height
		s.queue <- message
	}
}

func (s *blockSource) streamMessage(ctx context.Context, event docs.CommitEvent) *chainevents.JSONRPCResponse {
	if len(event.BlockHash) == 0 || !s.follower.Covers(event.Height) {
		return nil
	}
	ctx, cancel := chainQueryCtx(ctx)
	defer cancel()
	results, err := s.results.Get(ctx, event.Height)
	if err != nil {
		logging.Warn("No block results for a streamed block", types.EventProcessing, "height", event.Height, "error", err)
		return nil
	}
	s.mu.Lock()
	chainID := s.chainID
	s.mu.Unlock()
	return newBlockMessage(event, chainID, results.FinalizeBlockEvents)
}

// fromNode offers a block of the websocket. While the stream is on time it gets streamGrace to offer the block first.
func (s *blockSource) fromNode(ctx context.Context, message *chainevents.JSONRPCResponse) {
	block, err := parseNewBlockInfo(message)
	if err != nil {
		s.queue <- message
		return
	}
	s.mu.Lock()
	s.chainID, s.nodeHeight, s.nodeAt = block.ChainID, block.Height, s.clock.Now()
	s.mu.Unlock()
	s.follower.NodeBlock(block.Height, block.Hash)
	s.awaitStream(ctx, block.Height)

	s.mu.Lock()
	defer s.mu.Unlock()
	if block.Height > s.admitted {
		s.admitted = block.Height
		s.queue <- message
	}
}

func (s *blockSource) awaitStream(ctx context.Context, height int64) {
	var timeout <-chan time.Time
	for {
		s.mu.Lock()
		done := !s.streamOnTime || s.follower.Covers(height)
		s.mu.Unlock()
		if done {
			return
		}
		if timeout == nil {
			timeout = s.clock.After(streamGrace)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.streamMoved:
		case <-timeout:
			logging.Info("readd is late, taking blocks from the node", types.EventProcessing, "height", height)
			s.mu.Lock()
			s.streamOnTime = false
			s.mu.Unlock()
		}
	}
}

// BlockResults asks readd for a height it has streamed, and the node for any other or when readd fails.
func (s *blockSource) BlockResults(ctx context.Context, height *int64) (*coretypes.ResultBlockResults, error) {
	if height != nil && s.follower.Covers(*height) {
		results, err := s.follower.BlockResults(ctx, *height)
		if err == nil {
			return results, nil
		}
		logging.Warn("readd gave no block results, asking the node", types.EventProcessing, "height", *height, "error", err)
	}
	return s.TmHTTPClient.BlockResults(ctx, height)
}

// newBlockMessage builds the fields dapi reads from the websocket's NewBlock message.
func newBlockMessage(event docs.CommitEvent, chainID string, finalizeEvents []abci.Event) *chainevents.JSONRPCResponse {
	return &chainevents.JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      "readd-" + strconv.FormatInt(event.Height, 10),
		Result: chainevents.Result{
			Query: cmttypes.EventQueryNewBlock.String(),
			Data: chainevents.Data{Type: newBlockEventType, Value: map[string]any{
				"block_id": map[string]any{"hash": cmtbytes.HexBytes(event.BlockHash).String()},
				"block": map[string]any{"header": map[string]any{
					"chain_id": chainID,
					"height":   strconv.FormatInt(event.Height, 10),
					"time":     event.Time.UTC().Format(time.RFC3339Nano),
				}},
			}},
			Events: newBlockEvents(finalizeEvents),
		},
	}
}

// newBlockEvents flattens events the way CometBFT's event bus does for a NewBlock subscriber.
func newBlockEvents(events []abci.Event) map[string][]string {
	flat := map[string][]string{cmttypes.EventTypeKey: {cmttypes.EventNewBlock}}
	for _, event := range events {
		for _, attribute := range event.Attributes {
			key := event.Type + "." + attribute.Key
			flat[key] = append(flat[key], attribute.Value)
		}
	}
	return flat
}

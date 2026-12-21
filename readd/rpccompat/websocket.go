// Package rpccompat serves the CometBFT-compatible RPC surface readd can answer: the /websocket event subscription and the immutable block_results cache.
package rpccompat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtcfg "github.com/cometbft/cometbft/config"
	"github.com/cometbft/cometbft/libs/log"
	cmtquery "github.com/cometbft/cometbft/libs/pubsub/query"
	"github.com/cometbft/cometbft/rpc/core"
	ctypes "github.com/cometbft/cometbft/rpc/core/types"
	rpcserver "github.com/cometbft/cometbft/rpc/jsonrpc/server"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"
	cmttypes "github.com/cometbft/cometbft/types"

	"github.com/productscience/inference/stream/streamv1"

	"readd/derive"
)

// WebsocketPath is the route CometBFT serves its event subscription on.
const WebsocketPath = "/websocket"

const queryArgument = "query"

// DefaultEventTypes are the devshard events the websocket serves when no other list is given.
var DefaultEventTypes = []string{"devshard_escrow_created", "devshard_escrow_settled"}

// ErrQueryNotServed is returned for a subscription query readd cannot answer the way CometBFT does.
var ErrQueryNotServed = errors.New("readd serves only Tx queries that name an allowed event type")

// Bridge publishes the transactions of stored blocks that carry an allowed event type into a CometBFT event bus and serves that bus on /websocket.
type Bridge struct {
	bus          *cmttypes.EventBus
	environment  *core.Environment
	eventTypes   map[string]bool
	eventTypeSet []string
	onSubscribed func()
}

// NewBridge starts an event bus that serves queries on the given event types.
func NewBridge(eventTypes []string) (*Bridge, error) {
	bus := cmttypes.NewEventBus()
	if err := bus.Start(); err != nil {
		return nil, fmt.Errorf("start event bus: %w", err)
	}
	bridge := &Bridge{bus: bus, eventTypes: map[string]bool{}, eventTypeSet: eventTypes}
	for _, eventType := range eventTypes {
		bridge.eventTypes[eventType] = true
	}
	bridge.environment = &core.Environment{EventBus: bus, Logger: log.NewNopLogger(), Config: *cmtcfg.DefaultConfig().RPC}
	return bridge, nil
}

// Close stops the event bus.
func (bridge *Bridge) Close() error {
	return bridge.bus.Stop()
}

// EventBus returns the bus the bridge publishes into.
func (bridge *Bridge) EventBus() *cmttypes.EventBus {
	return bridge.bus
}

// Publish publishes, as CometBFT does after a block, the Tx event of each transaction that carries an allowed event type.
func (bridge *Bridge) Publish(block *streamv1.BlockFrame) error {
	response, err := derive.DecodeFinalize(block)
	if err != nil {
		return err
	}
	if len(block.Txs) != len(response.TxResults) {
		return fmt.Errorf("height %d has %d transactions and %d results", block.Height, len(block.Txs), len(response.TxResults))
	}
	var failures []error
	for index, result := range response.TxResults {
		if !bridge.carriesAllowedEvent(result.Events) {
			continue
		}
		data := cmttypes.EventDataTx{TxResult: abci.TxResult{Height: block.Height, Index: uint32(index), Tx: block.Txs[index], Result: *result}} //nolint:gosec // index is bounded by the block
		if err := bridge.bus.PublishEventTx(data); err != nil {
			failures = append(failures, fmt.Errorf("publish tx %d of height %d: %w", index, block.Height, err))
		}
	}
	return errors.Join(failures...)
}

func (bridge *Bridge) carriesAllowedEvent(events []abci.Event) bool {
	for _, event := range events {
		if bridge.eventTypes[event.Type] {
			return true
		}
	}
	return false
}

// Handler serves /websocket with the subscribe, unsubscribe, unsubscribe_all and health methods of CometBFT.
func (bridge *Bridge) Handler() http.Handler {
	routes := map[string]*rpcserver.RPCFunc{
		"subscribe":       rpcserver.NewWSRPCFunc(bridge.subscribe, queryArgument),
		"unsubscribe":     rpcserver.NewWSRPCFunc(bridge.environment.Unsubscribe, queryArgument),
		"unsubscribe_all": rpcserver.NewWSRPCFunc(bridge.environment.UnsubscribeAll, ""),
		"health":          rpcserver.NewRPCFunc(func(*rpctypes.Context) (*ctypes.ResultHealth, error) { return &ctypes.ResultHealth{}, nil }, ""),
	}
	manager := rpcserver.NewWebsocketManager(routes,
		rpcserver.OnDisconnect(bridge.unsubscribeClient),
		rpcserver.ReadLimit(bridge.environment.Config.MaxBodyBytes),
	)
	manager.SetLogger(log.NewNopLogger())
	return http.HandlerFunc(manager.WebsocketHandler)
}

// unsubscribeClient drops the subscriptions of a disconnected client, as the CometBFT node does, so they do not count against the client limit.
func (bridge *Bridge) unsubscribeClient(remoteAddress string) {
	_ = bridge.bus.UnsubscribeAll(context.Background(), remoteAddress)
}

func (bridge *Bridge) subscribe(ctx *rpctypes.Context, query string) (*ctypes.ResultSubscribe, error) {
	if err := bridge.checkQuery(query); err != nil {
		return nil, err
	}
	result, err := bridge.environment.Subscribe(ctx, query)
	if err == nil && bridge.onSubscribed != nil {
		bridge.onSubscribed()
	}
	return result, err
}

// checkQuery accepts a query only when it is a Tx query with at least one condition on an allowed event type, so that it matches exactly what the bridge publishes.
func (bridge *Bridge) checkQuery(query string) error {
	parsed, err := cmtquery.New(query)
	if err != nil {
		return fmt.Errorf("failed to parse query: %w", err)
	}
	isTx, namesAllowedType := false, false
	for _, condition := range parsed.Syntax() {
		switch {
		case condition.Tag == cmttypes.EventTypeKey:
			isTx = condition.Arg != nil && condition.Arg.Value() == cmttypes.EventTx
		case condition.Tag == cmttypes.TxHeightKey:
		case bridge.namesAllowedType(condition.Tag):
			namesAllowedType = true
		default:
			return fmt.Errorf("%w: condition on %q, allowed types are %s", ErrQueryNotServed, condition.Tag, strings.Join(bridge.eventTypeSet, ","))
		}
	}
	if !isTx || !namesAllowedType {
		return fmt.Errorf("%w: %q needs tm.event='Tx' and a condition on one of %s", ErrQueryNotServed, query, strings.Join(bridge.eventTypeSet, ","))
	}
	return nil
}

func (bridge *Bridge) namesAllowedType(tag string) bool {
	eventType, _, found := strings.Cut(tag, ".")
	return found && bridge.eventTypes[eventType]
}

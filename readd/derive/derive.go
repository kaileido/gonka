// Package derive turns a stored height into the StreamEvent bodies a subscriber asked for.
package derive

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"cosmossdk.io/collections"
	abci "github.com/cometbft/cometbft/abci/types"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/store"
)

// UnitPrefixBytes is how many leading key bytes name the unit a write belongs to in a height body.
const UnitPrefixBytes = 1

// BlockEventTxIndex is the tx_index of an event that belongs to the block and not to a transaction.
const BlockEventTxIndex = -1

// Filter is what one subscriber asked for.
type Filter struct {
	topics     map[streamv1.Topic]bool
	eventTypes map[string]bool
	units      []*streamv1.StoreUnit
}

// NewFilter builds the filter of a request; a request without topics asks for every topic.
func NewFilter(request *streamv1.SubscribeRequest) Filter {
	filter := Filter{topics: map[streamv1.Topic]bool{}, eventTypes: map[string]bool{}, units: request.Units}
	for _, topic := range request.Topics {
		filter.topics[topic] = true
	}
	if len(filter.topics) == 0 {
		for topic := range streamv1.Topic_name {
			filter.topics[streamv1.Topic(topic)] = true
		}
	}
	for _, eventType := range request.EventTypes {
		filter.eventTypes[eventType] = true
	}
	return filter
}

// NeedsChangeset reports whether the filter reads the store writes of a block; HEIGHTS does, for the written units.
func (filter Filter) NeedsChangeset() bool {
	return filter.topics[streamv1.Topic_UNITS] || filter.topics[streamv1.Topic_EPOCH] || filter.topics[streamv1.Topic_PARAMS] || filter.topics[streamv1.Topic_HEIGHTS]
}

// DecodeFinalize unmarshals the ResponseFinalizeBlock a block frame carries.
func DecodeFinalize(block *streamv1.BlockFrame) (*abci.ResponseFinalizeBlock, error) {
	response := &abci.ResponseFinalizeBlock{}
	if err := response.Unmarshal(block.FinalizeResponse); err != nil {
		return nil, fmt.Errorf("decode finalize response of height %d: %w", block.Height, err)
	}
	return response, nil
}

// Events returns the bodies the filter selects from one stored entry; a gap is always returned.
func Events(entry store.Entry, filter Filter) ([]*streamv1.StreamEvent, error) {
	if entry.Gap != nil {
		return []*streamv1.StreamEvent{{
			Height: entry.Gap.FromHeight,
			Body:   &streamv1.StreamEvent_Gap{Gap: &streamv1.GapBody{FromHeight: entry.Gap.FromHeight, ToHeight: entry.Gap.ToHeight, Reason: entry.Gap.Reason}},
		}}, nil
	}
	base := func() *streamv1.StreamEvent {
		return &streamv1.StreamEvent{Height: entry.Block.Height, BlockHash: entry.Block.BlockHash, AppHash: entry.Block.AppHash, Time: entry.Block.Time}
	}
	var events []*streamv1.StreamEvent
	if filter.topics[streamv1.Topic_HEIGHTS] {
		event := base()
		event.Body = &streamv1.StreamEvent_HeightBody{HeightBody: &streamv1.HeightBody{NumTxs: int64(len(entry.Block.TxHashes)), WrittenUnits: writtenUnits(entry.Commit)}}
		events = append(events, event)
	}
	if filter.topics[streamv1.Topic_EVENTS] {
		bodies, err := eventBodies(entry.Block, filter.eventTypes)
		if err != nil {
			return nil, err
		}
		for _, body := range bodies {
			event := base()
			event.Body = &streamv1.StreamEvent_Event{Event: body}
			events = append(events, event)
		}
	}
	if entry.Commit != nil {
		events = append(events, changesetEvents(entry.Commit, filter, base)...)
	}
	return events, nil
}

func writtenUnits(commit *streamv1.CommitFrame) []*streamv1.StoreUnit {
	if commit == nil {
		return nil
	}
	var units []*streamv1.StoreUnit
	for _, write := range commit.Writes {
		prefix := write.Key[:min(UnitPrefixBytes, len(write.Key))]
		unit := &streamv1.StoreUnit{Store: write.Store, Prefix: bytes.Clone(prefix)}
		if !slices.ContainsFunc(units, func(seen *streamv1.StoreUnit) bool {
			return seen.Store == unit.Store && bytes.Equal(seen.Prefix, unit.Prefix)
		}) {
			units = append(units, unit)
		}
	}
	slices.SortFunc(units, func(left, right *streamv1.StoreUnit) int {
		return compareUnits(left.Store, right.Store, left.Prefix, right.Prefix)
	})
	return units
}

func compareUnits(leftStore, rightStore string, leftPrefix, rightPrefix []byte) int {
	if byStore := strings.Compare(leftStore, rightStore); byStore != 0 {
		return byStore
	}
	return bytes.Compare(leftPrefix, rightPrefix)
}

func eventBodies(block *streamv1.BlockFrame, eventTypes map[string]bool) ([]*streamv1.EventBody, error) {
	response, err := DecodeFinalize(block)
	if err != nil {
		return nil, err
	}
	var bodies []*streamv1.EventBody
	collect := func(txHash []byte, txIndex int, events []abci.Event) {
		for eventIndex, event := range events {
			if len(eventTypes) > 0 && !eventTypes[event.Type] {
				continue
			}
			body := &streamv1.EventBody{TxHash: txHash, TxIndex: int32(txIndex), EventIndex: int32(eventIndex), Type: event.Type} //nolint:gosec // indexes are bounded by the block
			for _, attribute := range event.Attributes {
				body.Attributes = append(body.Attributes, &streamv1.EventAttribute{Key: attribute.Key, Value: attribute.Value})
			}
			bodies = append(bodies, body)
		}
	}
	for txIndex, result := range response.TxResults {
		if txIndex >= len(block.TxHashes) {
			return nil, fmt.Errorf("height %d has %d tx results and %d tx hashes", block.Height, len(response.TxResults), len(block.TxHashes))
		}
		collect(block.TxHashes[txIndex], txIndex, result.Events)
	}
	collect(nil, BlockEventTxIndex, response.Events)
	return bodies, nil
}

func changesetEvents(commit *streamv1.CommitFrame, filter Filter, base func() *streamv1.StreamEvent) []*streamv1.StreamEvent {
	var events []*streamv1.StreamEvent
	add := func(set func(event *streamv1.StreamEvent)) {
		event := base()
		set(event)
		events = append(events, event)
	}
	if filter.topics[streamv1.Topic_UNITS] {
		for _, unit := range filter.units {
			var writes []*streamv1.UnitWrite
			for _, write := range commit.Writes {
				if write.Store == unit.Store && bytes.HasPrefix(write.Key, unit.Prefix) {
					writes = append(writes, &streamv1.UnitWrite{Key: write.Key, Value: write.Value, Delete: write.Delete})
				}
			}
			if len(writes) > 0 {
				add(func(event *streamv1.StreamEvent) {
					event.Body = &streamv1.StreamEvent_Unit{Unit: &streamv1.UnitBody{Unit: unit, Writes: writes}}
				})
			}
		}
	}
	for _, write := range commit.Writes {
		if write.Store != inferencetypes.StoreKey || write.Delete {
			continue
		}
		if filter.topics[streamv1.Topic_EPOCH] && bytes.Equal(write.Key, inferencetypes.EffectiveEpochIndexPrefix.Bytes()) {
			if index, err := collections.Uint64Value.Decode(write.Value); err == nil {
				add(func(event *streamv1.StreamEvent) {
					event.Body = &streamv1.StreamEvent_Epoch{Epoch: &streamv1.EpochBody{Index: index}}
				})
			}
		}
		if filter.topics[streamv1.Topic_PARAMS] && bytes.Equal(write.Key, inferencetypes.ParamsKey) {
			add(func(event *streamv1.StreamEvent) {
				event.Body = &streamv1.StreamEvent_Params{Params: &streamv1.ParamsBody{Params: write.Value}}
			})
		}
	}
	return events
}

package index

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"

	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"
)

// EpochSummaryPrefix holds each stored epoch performance summary under the big-endian epoch index, then the participant as the node orders it.
var EpochSummaryPrefix = []byte("ix/eps/")

// epochSummaryKey is the key codec of the inference keeper's EpochPerformanceSummaries map.
var epochSummaryKey = collections.PairKeyCodec(sdk.AccAddressKey, collections.Uint64Key)

// EpochSummaries indexes the epoch performance summaries by epoch.
var EpochSummaries = Definition{Name: "eps", Prefixes: [][]byte{EpochSummaryPrefix}, Ops: epochSummaryWrite}

func epochSummaryWrite(write *streamv1.StoreWrite) ([]Op, error) {
	prefix := inferencetypes.EpochPerformanceSummaryPrefix.Bytes()
	if write.Store != inferencetypes.StoreKey || !bytes.HasPrefix(write.Key, prefix) {
		return nil, nil
	}
	raw := write.Key[len(prefix):]
	read, pair, err := epochSummaryKey.Decode(raw)
	if err != nil || read != len(raw) {
		return nil, fmt.Errorf("decode epoch summary key %x: read %d of %d bytes: %w", write.Key, read, len(raw), err)
	}
	if !write.Delete {
		var summary inferencetypes.EpochPerformanceSummary
		if err := summary.Unmarshal(write.Value); err != nil {
			return nil, fmt.Errorf("unmarshal the summary of key %x: %w", write.Key, err)
		}
		// The node answers by the value's epoch and the index by the key's.
		if summary.EpochIndex != pair.K2() {
			return nil, fmt.Errorf("summary of key %x names epoch %d, not %d", write.Key, summary.EpochIndex, pair.K2())
		}
	}
	return EpochSummaryEntries(pair.K1(), pair.K2(), write.Value, write.Delete)
}

// EpochSummaryEntries sets, or with remove deletes, the entry of the summary of participant in epoch whose stored bytes are value.
func EpochSummaryEntries(participant sdk.AccAddress, epoch uint64, value []byte, remove bool) ([]Op, error) {
	encoded := make([]byte, sdk.AccAddressKey.SizeNonTerminal(participant))
	if _, err := sdk.AccAddressKey.EncodeNonTerminal(encoded, participant); err != nil {
		return nil, fmt.Errorf("encode participant %x: %w", participant.Bytes(), err)
	}
	key := append(EpochSummariesOf(epoch), encoded...)
	return []Op{{Key: key, Value: value, Delete: remove}}, nil
}

// EpochSummariesOf returns the prefix of the entries of one epoch.
func EpochSummariesOf(epoch uint64) []byte {
	return binary.BigEndian.AppendUint64(slices.Clone(EpochSummaryPrefix), epoch)
}

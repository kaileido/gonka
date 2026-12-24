// Package nodefixtures holds key and value pairs read from the store of a mainnet node, for tests.
package nodefixtures

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"
)

//go:embed feegrant.json
var feegrantPairs []byte

//go:embed epoch_summaries.json
var epochSummaryPairs []byte

type pair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func writes(t testing.TB, storeName string, data []byte) []*streamv1.StoreWrite {
	t.Helper()
	var pairs []pair
	if err := json.Unmarshal(data, &pairs); err != nil {
		t.Fatalf("read the %s fixtures: %v", storeName, err)
	}
	result := make([]*streamv1.StoreWrite, 0, len(pairs))
	for _, held := range pairs {
		key, err := hex.DecodeString(held.Key)
		if err != nil {
			t.Fatalf("decode a %s key: %v", storeName, err)
		}
		value, err := hex.DecodeString(held.Value)
		if err != nil {
			t.Fatalf("decode a %s value: %v", storeName, err)
		}
		result = append(result, &streamv1.StoreWrite{Store: storeName, Key: key, Value: value})
	}
	return result
}

// Feegrants returns the writes that created the sampled fee allowances: three grants from each of three granters.
func Feegrants(t testing.TB) []*streamv1.StoreWrite {
	t.Helper()
	return writes(t, feegrant.StoreKey, feegrantPairs)
}

// EpochSummaries returns the writes that stored the sampled epoch performance summaries: four participants in epoch 494 and four in epoch 495.
func EpochSummaries(t testing.TB) []*streamv1.StoreWrite {
	t.Helper()
	return writes(t, inferencetypes.StoreKey, epochSummaryPairs)
}

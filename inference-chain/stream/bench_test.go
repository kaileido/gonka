package stream

import (
	"fmt"
	"slices"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
)

const (
	benchmarkWrites       = 2000
	benchmarkValueBytes   = 128
	benchmarkTransactions = 50
	benchmarkTxBytes      = 400
	benchmarkEventsPerTx  = 6
	percentile99          = 0.99
)

// newBenchmarkBlock builds a block the size of a busy mainnet block: many writes and transactions with events.
func newBenchmarkBlock(height int64) testBlock {
	block := newTestBlock(height)
	block.request.Txs = make([][]byte, benchmarkTransactions)
	block.response.TxResults = make([]*abci.ExecTxResult, benchmarkTransactions)
	for index := range benchmarkTransactions {
		block.request.Txs[index] = make([]byte, benchmarkTxBytes)
		events := make([]abci.Event, benchmarkEventsPerTx)
		for eventIndex := range events {
			events[eventIndex] = abci.Event{Type: "transfer", Attributes: []abci.EventAttribute{{Key: "amount", Value: fmt.Sprint(index)}, {Key: "recipient", Value: "gonka1recipient"}}}
		}
		block.response.TxResults[index] = &abci.ExecTxResult{GasWanted: 200_000, GasUsed: 150_000, Events: events}
	}
	block.pairs = make([]*storetypes.StoreKVPair, benchmarkWrites)
	for index := range benchmarkWrites {
		block.pairs[index] = &storetypes.StoreKVPair{StoreKey: "inference", Key: fmt.Appendf(nil, "key/%08d", index), Value: make([]byte, benchmarkValueBytes)}
	}
	return block
}

// reportPercentile99 reports the 99th percentile of the measured durations, the figure the Commit-path gate is about.
func reportPercentile99(b *testing.B, durations []time.Duration) {
	b.Helper()
	slices.Sort(durations)
	index := min(int(float64(len(durations))*percentile99), len(durations)-1)
	b.ReportMetric(float64(durations[index].Nanoseconds()), "p99-ns")
}

func BenchmarkListenFinalizeBlock(b *testing.B) {
	listener := NewListener(newTestRing(b, DefaultRingBlocks), testAppVersion)
	block := newBenchmarkBlock(1)
	durations := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for range b.N {
		start := time.Now()
		_ = listener.ListenFinalizeBlock(commitContext(1), block.request, block.response)
		durations = append(durations, time.Since(start))
	}
	b.StopTimer()
	reportPercentile99(b, durations)
}

func BenchmarkListenCommit(b *testing.B) {
	listener := NewListener(newTestRing(b, DefaultRingBlocks), testAppVersion)
	block := newBenchmarkBlock(1)
	durations := make([]time.Duration, 0, b.N)
	for range b.N {
		b.StopTimer()
		_ = listener.ListenFinalizeBlock(commitContext(1), block.request, block.response)
		b.StartTimer()
		start := time.Now()
		_ = listener.ListenCommit(commitContext(1), abci.ResponseCommit{}, block.pairs)
		durations = append(durations, time.Since(start))
	}
	b.StopTimer()
	reportPercentile99(b, durations)
}

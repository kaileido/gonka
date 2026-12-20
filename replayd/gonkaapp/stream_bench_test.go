package gonkaapp

import (
	"slices"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"

	inferencemodule "github.com/productscience/inference/x/inference/module"
)

const (
	// The test chain has no participants, so it can run only a few dozen blocks before its first epoch transition fails.
	maxBenchmarkBlocks = 40
	percentile99       = 0.99
)

func reportPercentile99(b *testing.B, name string, durations []time.Duration) {
	b.Helper()
	sorted := slices.Clone(durations)
	slices.Sort(sorted)
	b.ReportMetric(float64(sorted[min(int(float64(len(sorted))*percentile99), len(sorted)-1)].Nanoseconds()), name+"-p99-ns")
}

// BenchmarkCommitStreamOnOff runs the real FinalizeBlock and Commit of the test chain with the stream publisher off and on, and reports the p99 of each call.
// Run it with -benchtime=40x: the chain can run only maxBenchmarkBlocks blocks.
func BenchmarkCommitStreamOnOff(b *testing.B) {
	inferencemodule.IgnoreDuplicateDenomRegistration = true
	consensusKey := ed25519.GenPrivKeyFromSecret([]byte("replayd stream benchmark validator"))
	senders := senderKeys()
	recipient := sdk.AccAddress(secp256k1.GenPrivKeyFromSecret([]byte("stream benchmark recipient")).PubKey().Address())
	for _, mode := range []struct {
		name    string
		enabled bool
	}{{name: "off"}, {name: "on", enabled: true}} {
		b.Run(mode.name, func(b *testing.B) {
			if b.N > maxBenchmarkBlocks {
				b.Skipf("run with -benchtime=%dx: the test chain can run only %d blocks", maxBenchmarkBlocks, maxBenchmarkBlocks)
			}
			app := openFundedChain(b, Options{StreamEnabled: mode.enabled}, consensusKey, senders)
			finalizeDurations := make([]time.Duration, 0, b.N)
			commitDurations := make([]time.Duration, 0, b.N)
			for height := int64(1); height <= int64(b.N); height++ {
				var transactions [][]byte
				if height >= firstSendHeight {
					for _, sender := range senders {
						transactions = append(transactions, signedSend(b, app, sender, recipient, uint64(height-firstSendHeight)))
					}
				}
				start := time.Now()
				if _, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Txs: transactions, ProposerAddress: consensusKey.PubKey().Address(), Time: genesisTime.Add(time.Duration(height) * blockInterval)}); err != nil {
					b.Fatal(err)
				}
				finalizeDurations = append(finalizeDurations, time.Since(start))
				start = time.Now()
				if err := app.Commit(); err != nil {
					b.Fatal(err)
				}
				commitDurations = append(commitDurations, time.Since(start))
				if _, err := app.TakeChanges(); err != nil {
					b.Fatal(err)
				}
			}
			reportPercentile99(b, "finalize", finalizeDurations)
			reportPercentile99(b, "commit", commitDurations)
		})
	}
}

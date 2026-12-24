package gonkaapp

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	inferencemodule "github.com/productscience/inference/x/inference/module"

	"replayd/changeset"
	"replayd/compare"
)

// blockOutcome is what one app produced for one block.
type blockOutcome struct {
	height   int64
	appHash  []byte
	response *abci.ResponseFinalizeBlock
	changes  []changeset.Change
}

// mutatingListener is a listener that breaks the contract of the stream listener: it writes to the arguments baseapp hands to every listener.
type mutatingListener struct {
	flipWriteValue bool
	raiseGasUsed   bool
}

func (listener mutatingListener) ListenFinalizeBlock(_ context.Context, _ abci.RequestFinalizeBlock, response abci.ResponseFinalizeBlock) error {
	if listener.raiseGasUsed && len(response.TxResults) > 0 {
		response.TxResults[0].GasUsed++
	}
	return nil
}

func (listener mutatingListener) ListenCommit(_ context.Context, _ abci.ResponseCommit, pairs []*storetypes.StoreKVPair) error {
	if !listener.flipWriteValue {
		return nil
	}
	for _, pair := range pairs {
		if len(pair.Value) > 0 {
			pair.Value[0] ^= valueFlipMask
			break
		}
	}
	return nil
}

// runSendBlocks runs the same empty block and bank-send blocks through the apps and returns each app's outcome per height.
func runSendBlocks(t *testing.T, consensusKey *ed25519.PrivKey, senders []*secp256k1.PrivKey, apps ...*App) [][]blockOutcome {
	t.Helper()
	recipient := sdk.AccAddress(secp256k1.GenPrivKeyFromSecret([]byte("stream test recipient")).PubKey().Address())
	proposer := consensusKey.PubKey().Address()
	outcomes := make([][]blockOutcome, len(apps))
	for height := int64(1); height <= lastSendHeight; height++ {
		for index, app := range apps {
			var transactions [][]byte
			if height >= firstSendHeight {
				for _, sender := range senders {
					transactions = append(transactions, signedSend(t, app, sender, recipient, uint64(height-firstSendHeight)))
				}
			}
			response, changes := commitBlock(t, app, height, proposer, transactions)
			if len(response.TxResults) != len(transactions) {
				t.Fatalf("height %d: %d results for %d transactions", height, len(response.TxResults), len(transactions))
			}
			committedHeight, appHash := app.LastCommit()
			outcomes[index] = append(outcomes[index], blockOutcome{height: committedHeight, appHash: appHash, response: response, changes: changes})
		}
	}
	return outcomes
}

// outcomeMismatches lists, per height, how the candidate differs from the reference in app hash, gas, events or store writes.
func outcomeMismatches(t *testing.T, reference, candidate []blockOutcome) []string {
	t.Helper()
	var mismatches []string
	for index := range reference {
		height := reference[index].height
		if !bytes.Equal(reference[index].appHash, candidate[index].appHash) {
			mismatches = append(mismatches, fmt.Sprintf("height %d: app hash", height))
		}
		referenceSummary, err := compare.Summarize(reference[index].response, reference[index].changes)
		if err != nil {
			t.Fatal(err)
		}
		candidateSummary, err := compare.Summarize(candidate[index].response, candidate[index].changes)
		if err != nil {
			t.Fatal(err)
		}
		_, differences := compare.Compare(height, referenceSummary, candidateSummary)
		for _, difference := range differences {
			mismatches = append(mismatches, fmt.Sprintf("height %d: %s", height, difference))
		}
	}
	return mismatches
}

// Test flow:
// 1. Open two apps from one genesis with funded accounts: one with the stream publisher off and one with it on.
// 2. Both run an empty block and then blocks that each carry one signed bank send per account, and every transaction succeeds.
// 3. At every height the app hash, the transaction results with their gas, the events and the store writes of the two apps are equal.
// 4. The app with the publisher off has no ring; the one with it on holds, for every height, a block frame whose app hash and finalize response equal what the block returned and a commit frame whose writes equal the captured store writes.
func TestStreamPublisherLeavesTheAppHashGasEventsAndWritesUnchanged(t *testing.T) {
	inferencemodule.IgnoreDuplicateDenomRegistration = true
	consensusKey := ed25519.GenPrivKeyFromSecret([]byte("replayd stream test validator"))
	senders := senderKeys()
	reference := openFundedChain(t, Options{}, consensusKey, senders)
	candidate := openFundedChain(t, Options{StreamEnabled: true}, consensusKey, senders)

	outcomes := runSendBlocks(t, consensusKey, senders, reference, candidate)

	if mismatches := outcomeMismatches(t, outcomes[0], outcomes[1]); len(mismatches) != 0 {
		t.Fatalf("the stream publisher changed the chain: %s", strings.Join(mismatches, "; "))
	}
	for _, outcome := range outcomes[1] {
		for _, result := range outcome.response.TxResults {
			if result.Code != 0 || result.GasUsed == 0 {
				t.Fatalf("height %d: transaction failed or used no gas: code %d, gas %d, log %q", outcome.height, result.Code, result.GasUsed, result.Log)
			}
		}
	}
	if reference.StreamRing() != nil {
		t.Fatal("the app with the publisher off has a ring")
	}
	ring := candidate.StreamRing()
	if ring == nil {
		t.Fatal("the app with the publisher on has no ring")
	}
	for _, outcome := range outcomes[1] {
		frames, _, found := ring.Next(outcome.height)
		if !found || len(frames) != 2 || frames[0].GetBlock() == nil || frames[1].GetCommit() == nil {
			t.Fatalf("height %d: the ring holds no block and commit frames", outcome.height)
		}
		block, commit := frames[0].GetBlock(), frames[1].GetCommit()
		wantResponse, err := outcome.response.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if block.Height != outcome.height || !bytes.Equal(block.AppHash, outcome.response.AppHash) || !bytes.Equal(block.FinalizeResponse, wantResponse) {
			t.Fatalf("height %d: the block frame differs from the finalize response", outcome.height)
		}
		if len(commit.Writes) != len(outcome.changes) || len(commit.Writes) == 0 {
			t.Fatalf("height %d: %d frame writes for %d captured writes", outcome.height, len(commit.Writes), len(outcome.changes))
		}
		for index, change := range outcome.changes {
			write := commit.Writes[index]
			if write.Store != change.Store || !bytes.Equal(write.Key, change.Key) || !bytes.Equal(write.Value, change.Value) || write.Delete != change.Delete {
				t.Fatalf("height %d write %d: the frame differs from the captured write", outcome.height, index)
			}
		}
	}
}

// Test flow:
// 1. Run the neutrality comparison of the stream publisher against a reference app, with a listener after the publisher that flips a write value in place.
// 2. The comparison reports the changed store writes.
// 3. Run it again with a listener that raises the gas used of the first transaction result in place: the comparison reports that transaction.
func TestNeutralityCheckFailsWhenAListenerMutatesAWriteOrGas(t *testing.T) {
	inferencemodule.IgnoreDuplicateDenomRegistration = true
	consensusKey := ed25519.GenPrivKeyFromSecret([]byte("replayd stream test validator"))
	senders := senderKeys()
	tests := []struct {
		name     string
		listener mutatingListener
		report   string
	}{
		{name: "write", listener: mutatingListener{flipWriteValue: true}, report: "changeset"},
		{name: "gas", listener: mutatingListener{raiseGasUsed: true}, report: "txs[0]"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reference := openFundedChain(t, Options{}, consensusKey, senders)
			candidate := openFundedChain(t, Options{StreamEnabled: true, ExtraListeners: []storetypes.ABCIListener{test.listener}}, consensusKey, senders)

			outcomes := runSendBlocks(t, consensusKey, senders, reference, candidate)

			mismatches := outcomeMismatches(t, outcomes[0], outcomes[1])
			if len(mismatches) == 0 {
				t.Fatal("a listener that mutates its arguments was not reported")
			}
			t.Logf("reported: %s", strings.Join(mismatches, "; "))
			if !strings.Contains(strings.Join(mismatches, ";"), test.report) {
				t.Fatalf("expected a %q mismatch, got %v", test.report, mismatches)
			}
		})
	}
}

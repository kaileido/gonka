package driver

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
)

func committedHeight(app App) int64 {
	height, _ := app.LastCommit()
	return height
}

// Test flow:
// 1. Record a chain whose header of height 6 holds a wrong app hash, and replay it.
// 2. The run fails at height 5 and both apps stay at height 4.
// 3. Fix the header and run again from height 5 with the same apps; the run passes.
func TestRunLeavesBothAppsResumableAfterChainMismatch(t *testing.T) {
	chain := buildChain(replayedHeights)
	genuine := chain.blocks[6].AppHash
	chain.blocks[6].AppHash = bytes.Repeat([]byte{9}, 32)
	reference, candidate := newFakeApp(), newFakeApp()
	config := newConfig(chain, reference, candidate, t.TempDir(), &bytes.Buffer{})
	var mismatch *ChainMismatchError
	if _, err := Run(config); !errors.As(err, &mismatch) || mismatch.Height != 5 {
		t.Fatalf("unexpected error %v", err)
	}
	if committedHeight(reference) != 4 || committedHeight(candidate) != 4 {
		t.Fatalf("heights: reference %d, candidate %d", committedHeight(reference), committedHeight(candidate))
	}
	chain.blocks[6].AppHash = genuine
	config.StartHeight, config.Count = 5, 2
	if _, err := Run(config); err != nil {
		t.Fatalf("resume failed: %v", err)
	}
}

// Test flow:
// 1. Make the candidate fail in FinalizeBlock at height 4.
// 2. The run fails naming the candidate and height 4, and both apps stay at height 3.
func TestRunLeavesBothAppsAtPreviousHeightWhenCandidateFinalizeFails(t *testing.T) {
	chain := buildChain(replayedHeights)
	reference, candidate := newFakeApp(), newFakeApp()
	candidate.failFinalizeAt = 4
	_, err := Run(newConfig(chain, reference, candidate, t.TempDir(), &bytes.Buffer{}))
	if err == nil || !strings.Contains(err.Error(), "candidate at height 4") || !errors.Is(err, errFake) {
		t.Fatalf("unexpected error %v", err)
	}
	if committedHeight(reference) != 3 || committedHeight(candidate) != 3 {
		t.Fatalf("heights: reference %d, candidate %d", committedHeight(reference), committedHeight(candidate))
	}
}

// Test flow:
// 1. Make the candidate fail in Commit at height 4, after the reference committed it.
// 2. The run fails and the error says the reference is already at height 4; the apps are at heights 4 and 3.
func TestRunNamesTheHeightOfTheReferenceWhenCandidateCommitFails(t *testing.T) {
	chain := buildChain(replayedHeights)
	reference, candidate := newFakeApp(), newFakeApp()
	candidate.failCommitAt = 4
	_, err := Run(newConfig(chain, reference, candidate, t.TempDir(), &bytes.Buffer{}))
	if err == nil || !strings.Contains(err.Error(), "the reference is already at height 4") {
		t.Fatalf("unexpected error %v", err)
	}
	if committedHeight(reference) != 4 || committedHeight(candidate) != 3 {
		t.Fatalf("heights: reference %d, candidate %d", committedHeight(reference), committedHeight(candidate))
	}
}

func executedRequest(txCount int) *abci.RequestFinalizeBlock {
	request := &abci.RequestFinalizeBlock{Height: 1}
	for range txCount {
		request.Txs = append(request.Txs, []byte("k=v"))
	}
	return request
}

// Test flow:
// 1. Execute a block with one transaction on an app that returns no transaction results.
// 2. finalize fails and the error names the result and transaction counts.
func TestFinalizeRejectsMissingTxResults(t *testing.T) {
	app := newFakeApp()
	app.dropTxResults = true
	_, err := finalize(app, executedRequest(1))
	if err == nil || !strings.Contains(err.Error(), "0 tx results for 1 txs") {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Execute a block, then commit it on an app that reports a wrong height, and on one that reports a wrong hash.
// 2. commit fails for both with the committed-state error; an app that reports correctly commits and returns its changes.
func TestCommitChecksTheCommittedState(t *testing.T) {
	cases := []struct {
		name   string
		app    func() *fakeApp
		failed bool
	}{
		{"correct", newFakeApp, false},
		{"wrong height", func() *fakeApp { app := newFakeApp(); app.heightDrift = 1; return app }, true},
		{"wrong hash", func() *fakeApp { app := newFakeApp(); app.hashDrift = true; return app }, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			app := testCase.app()
			request := executedRequest(1)
			response, err := finalize(app, request)
			if err != nil {
				t.Fatal(err)
			}
			changes, err := commit(app, request, response)
			if testCase.failed {
				if err == nil || !strings.Contains(err.Error(), "does not match the FinalizeBlock app hash") {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			if err != nil || len(changes) == 0 {
				t.Fatalf("changes %d, error %v", len(changes), err)
			}
		})
	}
}

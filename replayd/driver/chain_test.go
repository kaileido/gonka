package driver

import (
	"bytes"
	"errors"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
)

// Test flow:
// 1. For each case, record a chain and change one thing in a header or in the recorded results.
// 2. Replay with two equal apps; the run fails at the expected height with the named chain check, and the candidate has not executed that height.
func TestRunReportsEachChainMismatch(t *testing.T) {
	junk := bytes.Repeat([]byte{7}, 32)
	cases := []struct {
		name   string
		tamper func(chain *fakeChain)
		height int64
		check  string
	}{
		{"last results hash", func(chain *fakeChain) { chain.blocks[3].LastResultsHash = junk }, 2, CheckLastResultsHash},
		{"tx gas", func(chain *fakeChain) { chain.results[2].TxResults[0].GasUsed++ }, 2, CheckRecordedTxResults},
		{"tx codespace", func(chain *fakeChain) { chain.results[2].TxResults[0].Codespace = "other" }, 2, CheckRecordedTxResults},
		{"tx log", func(chain *fakeChain) { chain.results[2].TxResults[0].Log = "other" }, 2, CheckRecordedTxResults},
		{"tx info", func(chain *fakeChain) { chain.results[2].TxResults[0].Info = "other" }, 2, CheckRecordedTxResults},
		{"block events", func(chain *fakeChain) { chain.results[2].Events = []abci.Event{{Type: "extra"}} }, 2, CheckRecordedEvents},
		{"tx events", func(chain *fakeChain) { chain.results[2].TxResults[0].Events = []abci.Event{{Type: "extra"}} }, 2, CheckRecordedEvents},
		{"validator updates", func(chain *fakeChain) { chain.results[2].ValidatorUpdates = nil }, 2, CheckRecordedValidators},
		{"param updates", func(chain *fakeChain) {
			chain.results[2].ConsensusParamUpdates = &cmtproto.ConsensusParams{Block: &cmtproto.BlockParams{MaxBytes: 1}}
		}, 2, CheckRecordedParamUpdates},
		{"next validators hash", func(chain *fakeChain) { chain.blocks[3].NextValidatorsHash = junk }, 3, CheckNextValidatorsHash},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			chain := buildChain(replayedHeights)
			testCase.tamper(chain)
			candidate := newFakeApp()
			_, err := Run(newConfig(chain, newFakeApp(), candidate, t.TempDir(), &bytes.Buffer{}))
			var mismatch *ChainMismatchError
			if !errors.As(err, &mismatch) || mismatch.Height != testCase.height || mismatch.Check != testCase.check {
				t.Fatalf("want %q at height %d, got %v", testCase.check, testCase.height, err)
			}
			if executed := int64(len(candidate.requests)); executed != testCase.height-1 {
				t.Fatalf("the candidate executed %d heights, want %d", executed, testCase.height-1)
			}
		})
	}
}

// Test flow:
// 1. Replay heights 1 to 4 with two apps, which adds the third validator to their state.
// 2. Change the validators hash in the header of height 4 and start at height 5; the run fails before executing it, naming the previous validators hash.
// 3. Restore the header and continue at height 5 with the same apps; the start set matches and the run passes.
func TestRunChecksValidatorSetOfFirstLastCommit(t *testing.T) {
	chain := buildChain(replayedHeights)
	reference, candidate := newFakeApp(), newFakeApp()
	config := Config{Source: chain, Reference: reference, Candidate: candidate, InitialHeight: 1, StartHeight: 1, Count: 4, Lines: &bytes.Buffer{}, OutDir: t.TempDir()}
	if _, err := Run(config); err != nil {
		t.Fatal(err)
	}
	config.StartHeight, config.Count = 5, 2
	genuine := chain.blocks[4].ValidatorsHash
	chain.blocks[4].ValidatorsHash = bytes.Repeat([]byte{7}, 32)
	_, err := Run(config)
	var mismatch *ChainMismatchError
	if !errors.As(err, &mismatch) || mismatch.Height != 4 || mismatch.Check != CheckPreviousValidatorsHash {
		t.Fatalf("unexpected error %v", err)
	}
	chain.blocks[4].ValidatorsHash = genuine
	if _, err := Run(config); err != nil {
		t.Fatalf("a resumed run with the right start set must pass, got %v", err)
	}
}

// Test flow:
// 1. Record consensus param updates at height 2 and give them to the reference only.
// 2. The reference matches the chain, the candidate does not; the run reports a divergence at height 2 with exactly one mismatch.
func TestRunComparesConsensusParamUpdates(t *testing.T) {
	updates := &cmtproto.ConsensusParams{Block: &cmtproto.BlockParams{MaxBytes: 1}}
	chain := buildChain(replayedHeights)
	chain.results[2].ConsensusParamUpdates = updates
	reference := newFakeApp()
	reference.paramUpdates = updates
	result, err := Run(newConfig(chain, reference, newFakeApp(), t.TempDir(), &bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	if result.Divergence == nil || result.Divergence.Height != 2 || len(result.Divergence.Mismatches) != 1 {
		t.Fatalf("unexpected result %+v", result)
	}
}

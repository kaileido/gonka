package driver

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"replayd/changeset"
	"replayd/compare"
	"replayd/layout"
	"replayd/msgindex"
)

const replayedHeights = 6

func newConfig(chain *fakeChain, reference, candidate App, out string, lines *bytes.Buffer) Config {
	return Config{Source: chain, Reference: reference, Candidate: candidate, InitialHeight: 1, StartHeight: 1, Count: replayedHeights, Lines: lines, OutDir: out}
}

// Test flow:
// 1. Record a chain of six heights with a validator added at height 2, which signs from height 5.
// 2. Replay it into a reference and a candidate built from the same code; every height matches and no divergence is reported.
// 3. The request at height 4 carries two last-commit votes and the request at height 5 three, so the delayed validator update is applied.
// 4. One JSON line per height is written.
func TestRunSelfCheckMatchesChain(t *testing.T) {
	chain := buildChain(replayedHeights)
	reference, candidate := newFakeApp(), newFakeApp()
	var lines bytes.Buffer
	result, err := Run(newConfig(chain, reference, candidate, t.TempDir(), &lines))
	if err != nil {
		t.Fatal(err)
	}
	if result.Divergence != nil || result.Replayed != replayedHeights {
		t.Fatalf("unexpected result %+v", result)
	}
	if votes := len(reference.requests[3].DecidedLastCommit.Votes); votes != 2 {
		t.Fatalf("height 4 votes: %d", votes)
	}
	if votes := len(reference.requests[4].DecidedLastCommit.Votes); votes != 3 {
		t.Fatalf("height 5 votes: %d", votes)
	}
	if got := strings.Count(lines.String(), "\n"); got != replayedHeights {
		t.Fatalf("want %d lines, got %d", replayedHeights, got)
	}
}

// Test flow:
// 1. Record a chain and give the candidate a tamper hook that flips one byte of the value written for key k4 at height 4.
// 2. Replay; the run stops at height 4 with a divergence and has replayed only heights 1 to 3.
// 3. The first differing store and key are bank and k4, the app hashes differ, and the bundle directory holds both sides.
func TestRunDetectsInjectedByte(t *testing.T) {
	chain := buildChain(replayedHeights)
	candidate := newFakeApp()
	candidate.tamper = func(height int64, change *changeset.Change) {
		if height == 4 && string(change.Key) == "k4" {
			change.Value = append([]byte(nil), change.Value...)
			change.Value[0] ^= 0x01
		}
	}
	out := t.TempDir()
	var lines bytes.Buffer
	result, err := Run(newConfig(chain, newFakeApp(), candidate, out, &lines))
	if err != nil {
		t.Fatal(err)
	}
	divergence := result.Divergence
	if divergence == nil || divergence.Height != 4 || result.Replayed != 3 {
		t.Fatalf("unexpected result %+v", result)
	}
	if divergence.First.Store != bankStore || divergence.First.Key != hex.EncodeToString([]byte("k4")) {
		t.Fatalf("first difference %+v", divergence.First)
	}
	if !strings.Contains(strings.Join(divergence.Mismatches, ","), compare.MismatchAppHash) {
		t.Fatalf("mismatches %v", divergence.Mismatches)
	}
	if want := filepath.Join(out, layout.DivergenceDir, "4"); divergence.BundleDir != want {
		t.Fatalf("bundle dir %s", divergence.BundleDir)
	}
	if _, err := os.Stat(filepath.Join(divergence.BundleDir, layout.ChangesetFile(layout.CandidateSide))); err != nil {
		t.Fatal(err)
	}
}

// Test flow:
// 1. Record a chain and give the reference an app whose change capture reports nothing although its app hash moves.
// 2. Replay; the run fails at the first height instead of comparing two empty changesets.
func TestRunFailsWhenCaptureRecordsNothing(t *testing.T) {
	chain := buildChain(replayedHeights)
	reference := newFakeApp()
	reference.dropChanges = true
	_, err := Run(newConfig(chain, reference, newFakeApp(), t.TempDir(), &bytes.Buffer{}))
	if err == nil || !strings.Contains(err.Error(), "recorded no store writes") {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Record a chain and give the candidate an extra block event, so only the events differ and the store writes are equal.
// 2. Replay; the run reports a divergence at height 1 whose mismatches name the events and whose first store difference is nil.
func TestRunReportsDivergenceWithEqualStoreWrites(t *testing.T) {
	chain := buildChain(replayedHeights)
	candidate := newFakeApp()
	candidate.extraEvent = true
	result, err := Run(newConfig(chain, newFakeApp(), candidate, t.TempDir(), &bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	divergence := result.Divergence
	if divergence == nil || divergence.Height != 1 || divergence.First != nil || len(divergence.Mismatches) != 1 || divergence.Mismatches[0] != compare.MismatchEvents {
		t.Fatalf("unexpected result %+v", divergence)
	}
}

// Test flow:
// 1. Record a chain, change the app hash that the header of height 5 expects from height 4, and also tamper with the candidate at height 4.
// 2. Replay; the run fails with a chain mismatch at height 4 and writes no divergence bundle, because the reference itself is wrong.
func TestRunPrefersChainMismatchOverDivergence(t *testing.T) {
	chain := buildChain(replayedHeights)
	chain.blocks[5].AppHash = bytes.Repeat([]byte{9}, 32)
	candidate := newFakeApp()
	candidate.tamper = func(height int64, change *changeset.Change) {
		if height == 4 && string(change.Key) == "k4" {
			change.Value = []byte("other")
		}
	}
	out := t.TempDir()
	_, err := Run(newConfig(chain, newFakeApp(), candidate, out, &bytes.Buffer{}))
	var mismatch *ChainMismatchError
	if !errors.As(err, &mismatch) || mismatch.Height != 4 {
		t.Fatalf("unexpected error %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(out, layout.DivergenceDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("no bundle must be written, stat error %v", statErr)
	}
}

// Test flow:
// 1. Record a chain, then replace the address of the first last-commit signature in the block of height 3.
// 2. Replay; the run fails at height 3 because the signature does not belong to the tracked validator at that index.
func TestRunRejectsLastCommitOfOtherValidators(t *testing.T) {
	chain := buildChain(replayedHeights)
	chain.blocks[3].LastCommit.Signatures[0].ValidatorAddress = bytes.Repeat([]byte{5}, 20)
	_, err := Run(newConfig(chain, newFakeApp(), newFakeApp(), t.TempDir(), &bytes.Buffer{}))
	if err == nil || !strings.Contains(err.Error(), "height 3: last commit signature 0") {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Record a chain, then change the validators hash in the header of height 3.
// 2. Replay; the run fails at height 3 with a validators hash mismatch before executing the block.
func TestRunReportsValidatorsHashMismatch(t *testing.T) {
	chain := buildChain(replayedHeights)
	chain.blocks[3].ValidatorsHash = bytes.Repeat([]byte{7}, 32)
	_, err := Run(newConfig(chain, newFakeApp(), newFakeApp(), t.TempDir(), &bytes.Buffer{}))
	var mismatch *ChainMismatchError
	if !errors.As(err, &mismatch) || mismatch.Height != 3 || mismatch.Check != CheckValidatorsHash {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Record a chain, then change the app hash in the header of height 5, which is the expected result of height 4.
// 2. Replay; both apps agree with each other, but the run fails at height 4 because the reference does not match the chain.
func TestRunReportsAppHashMismatchWithChain(t *testing.T) {
	chain := buildChain(replayedHeights)
	chain.blocks[5].AppHash = bytes.Repeat([]byte{9}, 32)
	_, err := Run(newConfig(chain, newFakeApp(), newFakeApp(), t.TempDir(), &bytes.Buffer{}))
	var mismatch *ChainMismatchError
	if !errors.As(err, &mismatch) || mismatch.Height != 4 || mismatch.Check != CheckAppHash {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Record a chain and replay it with a message index and a decoder that returns the key of each tx as its type URL.
// 2. Each height is indexed under its tx's key.
func TestRunFillsMessageIndex(t *testing.T) {
	chain := buildChain(replayedHeights)
	config := newConfig(chain, newFakeApp(), newFakeApp(), t.TempDir(), &bytes.Buffer{})
	config.Index = msgindex.New()
	config.Decode = func(tx []byte) ([]string, error) {
		key, _, _ := strings.Cut(string(tx), "=")
		return []string{key}, nil
	}
	if _, err := Run(config); err != nil {
		t.Fatal(err)
	}
	if heights := config.Index.Heights("k3"); len(heights) != 1 || heights[0] != 3 {
		t.Fatalf("heights of k3: %v", heights)
	}
}

// Test flow:
// 1. Record a chain and give the candidate a tamper hook that changes one write at height 4; replay with a message index and a decoder.
// 2. The run diverges at height 4 and the index lists height 4 under its transaction key.
func TestRunIndexesTheDivergentHeight(t *testing.T) {
	chain := buildChain(replayedHeights)
	candidate := newFakeApp()
	candidate.tamper = func(height int64, change *changeset.Change) {
		if height == 4 && string(change.Key) == "k4" {
			change.Value = []byte("other")
		}
	}
	config := newConfig(chain, newFakeApp(), candidate, t.TempDir(), &bytes.Buffer{})
	config.Index = msgindex.New()
	config.Decode = func(tx []byte) ([]string, error) {
		key, _, _ := strings.Cut(string(tx), "=")
		return []string{key}, nil
	}
	result, err := Run(config)
	if err != nil || result.Divergence == nil || result.Divergence.Height != 4 {
		t.Fatalf("unexpected result %+v, error %v", result, err)
	}
	if heights := config.Index.Heights("k4"); len(heights) != 1 || heights[0] != 4 || config.Index.Through() != 4 {
		t.Fatalf("heights of k4: %v, through %d", heights, config.Index.Through())
	}
}

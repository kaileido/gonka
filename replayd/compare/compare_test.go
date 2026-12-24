package compare

import (
	"slices"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"

	"replayd/changeset"
)

func response() *abci.ResponseFinalizeBlock {
	return &abci.ResponseFinalizeBlock{
		Events: []abci.Event{{Type: "block", Attributes: []abci.EventAttribute{{Key: "k", Value: "v"}}}},
		TxResults: []*abci.ExecTxResult{
			{Code: 0, GasWanted: 100, GasUsed: 60, Data: []byte("ok"), Events: []abci.Event{{Type: "transfer"}}},
			{Code: 5, GasWanted: 100, GasUsed: 10},
		},
		ValidatorUpdates: []abci.ValidatorUpdate{{Power: 7}},
		AppHash:          []byte{1, 2, 3},
	}
}

func changes() []changeset.Change {
	return []changeset.Change{{Store: "bank", Key: []byte("a"), Value: []byte("1")}}
}

func summarize(t *testing.T, mutate func(*abci.ResponseFinalizeBlock, *[]changeset.Change)) Summary {
	t.Helper()
	produced, writes := response(), changes()
	mutate(produced, &writes)
	summary, err := Summarize(produced, writes)
	if err != nil {
		t.Fatal(err)
	}
	return summary
}

func unchanged(*abci.ResponseFinalizeBlock, *[]changeset.Change) {}

// Test flow:
// 1. Summarize the same response twice and compare; there is no mismatch.
// 2. Check the line carries the reference's tx summaries and both app hashes.
func TestCompareEqual(t *testing.T) {
	reference, candidate := summarize(t, unchanged), summarize(t, unchanged)
	line, mismatches := Compare(42, reference, candidate)
	if len(mismatches) != 0 {
		t.Fatalf("unexpected mismatches %v", mismatches)
	}
	if line.Height != 42 || line.AppHashReference != "010203" || line.AppHashCandidate != "010203" || len(line.Txs) != 2 || line.Txs[1].Code != 5 {
		t.Fatalf("bad line %+v", line)
	}
}

// Test flow:
// 1. For each case, change one thing in the candidate's response or changeset.
// 2. Compare it with the reference; exactly the expected field names are reported.
func TestCompareReportsEachField(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*abci.ResponseFinalizeBlock, *[]changeset.Change)
		want   []string
	}{
		{"app hash", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.AppHash = []byte{9} }, []string{MismatchAppHash}},
		{"tx gas wanted", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[0].GasWanted++ }, []string{"txs[0]"}},
		{"tx codespace", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[0].Codespace = "other" }, []string{"txs[0]"}},
		{"tx log", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[1].Log = "other" }, []string{"txs[1]"}},
		{"tx info", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[1].Info = "other" }, []string{"txs[1]"}},
		{"param updates appear", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) {
			r.ConsensusParamUpdates = &cmtproto.ConsensusParams{Block: &cmtproto.BlockParams{MaxBytes: 5}}
		}, []string{MismatchConsensusParamUpdates}},
		{"tx gas used", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[0].GasUsed++ }, []string{"txs[0]"}},
		{"tx data", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[0].Data = []byte("no") }, []string{"txs[0]"}},
		{"tx code", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[1].Code = 6 }, []string{"txs[1]"}},
		{"tx event", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults[0].Events[0].Type = "send" }, []string{MismatchEvents}},
		{"event moves to the next tx", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) {
			r.TxResults[1].Events, r.TxResults[0].Events = r.TxResults[0].Events, nil
		}, []string{MismatchEvents}},
		{"block event", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.Events[0].Attributes[0].Value = "w" }, []string{MismatchEvents}},
		{"validator update", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.ValidatorUpdates[0].Power = 8 }, []string{MismatchValidatorUpdates}},
		{"changeset", func(_ *abci.ResponseFinalizeBlock, c *[]changeset.Change) { (*c)[0].Value = []byte("2") }, []string{MismatchChangeset}},
		{"tx count", func(r *abci.ResponseFinalizeBlock, _ *[]changeset.Change) { r.TxResults = r.TxResults[:1] }, []string{"txs: 2 results in reference, 1 in candidate", MismatchEvents}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, mismatches := Compare(1, summarize(t, unchanged), summarize(t, testCase.mutate))
			if !slices.Equal(mismatches, testCase.want) {
				t.Fatalf("want %v, got %v", testCase.want, mismatches)
			}
		})
	}
}

// Test flow:
// 1. Summarize pairs of responses whose events would give the same bytes without the delimiters: an empty block event against one more transaction, and one event split in two.
// 2. The events hashes of each pair differ.
func TestSummarizeSeparatesEventBoundaries(t *testing.T) {
	attribute := abci.EventAttribute{Key: "k", Value: "v"}
	pairs := []struct {
		name        string
		first, last *abci.ResponseFinalizeBlock
	}{
		{
			"block event or extra transaction",
			&abci.ResponseFinalizeBlock{Events: []abci.Event{{}}, TxResults: []*abci.ExecTxResult{{}}},
			&abci.ResponseFinalizeBlock{TxResults: []*abci.ExecTxResult{{}, {}}},
		},
		{
			"one event or two",
			&abci.ResponseFinalizeBlock{Events: []abci.Event{{Type: "a", Attributes: []abci.EventAttribute{attribute}}, {}}},
			&abci.ResponseFinalizeBlock{Events: []abci.Event{{Type: "a"}, {Attributes: []abci.EventAttribute{attribute}}}},
		},
	}
	for _, pair := range pairs {
		t.Run(pair.name, func(t *testing.T) {
			first, err := Summarize(pair.first, nil)
			if err != nil {
				t.Fatal(err)
			}
			last, err := Summarize(pair.last, nil)
			if err != nil {
				t.Fatal(err)
			}
			if first.EventsSHA256 == last.EventsSHA256 {
				t.Fatal("the events hashes must differ")
			}
		})
	}
}

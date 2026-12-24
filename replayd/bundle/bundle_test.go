package bundle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"

	"replayd/changeset"
	"replayd/layout"
)

func side(name string, changes ...changeset.Change) Side {
	return Side{Name: name, Changes: changes, Response: &abci.ResponseFinalizeBlock{AppHash: []byte(name)}}
}

// Test flow:
// 1. Write a bundle for height 12 where the candidate's second write has a different value.
// 2. The directory divergence/12 holds both changesets and both responses.
// 3. report.json names the first differing store and key and the mismatching fields.
func TestWriteNamesFirstDifferingKey(t *testing.T) {
	out := t.TempDir()
	reference := side(layout.ReferenceSide, changeset.Change{Store: "bank", Key: []byte("a"), Value: []byte("1")}, changeset.Change{Store: "bank", Key: []byte("b"), Value: []byte("2")})
	candidate := side(layout.CandidateSide, changeset.Change{Store: "bank", Key: []byte("a"), Value: []byte("1")}, changeset.Change{Store: "bank", Key: []byte("b"), Value: []byte("3")})
	first := changeset.FirstDifference(reference.Changes, candidate.Changes)
	dir, err := Write(out, 12, []string{"app_hash", "changeset_sha256"}, first, reference, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(out, layout.DivergenceDir, "12") {
		t.Fatalf("unexpected dir %s", dir)
	}
	for _, name := range []string{layout.ChangesetFile(layout.ReferenceSide), layout.ChangesetFile(layout.CandidateSide), layout.FinalizeFile(layout.ReferenceSide), layout.FinalizeFile(layout.CandidateSide), layout.ReportFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	var report Report
	raw, err := os.ReadFile(filepath.Join(dir, layout.ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Height != 12 || report.First == nil || report.First.Store != "bank" || report.First.Key != "62" || report.First.Position != 1 {
		t.Fatalf("unexpected report %+v", report)
	}
}

// Test flow:
// 1. Write a bundle where the candidate has one write fewer than the reference.
// 2. The first difference is the reference's extra write, and the changeset files hold one and two lines.
func TestWriteWhenWriteCountsDiffer(t *testing.T) {
	reference := side(layout.ReferenceSide, changeset.Change{Store: "bank", Key: []byte("a")}, changeset.Change{Store: "wasm", Key: []byte("w")})
	candidate := side(layout.CandidateSide, changeset.Change{Store: "bank", Key: []byte("a")})
	first := changeset.FirstDifference(reference.Changes, candidate.Changes)
	dir, err := Write(t.TempDir(), 3, []string{"changeset_sha256"}, first, reference, candidate)
	if err != nil {
		t.Fatal(err)
	}
	referenceLines, err := os.ReadFile(filepath.Join(dir, layout.ChangesetFile(layout.ReferenceSide)))
	if err != nil {
		t.Fatal(err)
	}
	candidateLines, err := os.ReadFile(filepath.Join(dir, layout.ChangesetFile(layout.CandidateSide)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(referenceLines), "\n") != 2 || strings.Count(string(candidateLines), "\n") != 1 {
		t.Fatalf("line counts: reference %q candidate %q", referenceLines, candidateLines)
	}
	var report Report
	raw, err := os.ReadFile(filepath.Join(dir, layout.ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.First == nil || report.First.Store != "wasm" || report.First.Position != 1 || report.First.Candidate != nil {
		t.Fatalf("unexpected report %+v", report)
	}
}

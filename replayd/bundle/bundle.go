// Package bundle writes the evidence of the first divergence into divergence/<height>/.
package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	abci "github.com/cometbft/cometbft/abci/types"

	"replayd/changeset"
	"replayd/layout"
)

// Side is what one app produced at the divergent height.
type Side struct {
	Name     string
	Changes  []changeset.Change
	Response *abci.ResponseFinalizeBlock
}

// Report is written as report.json next to the two sides.
type Report struct {
	Height     int64                 `json:"height"`
	Mismatches []string              `json:"mismatches"`
	First      *changeset.Difference `json:"first_difference,omitempty"`
}

// Write creates <out>/divergence/<height>/ with the changeset and the FinalizeBlock response of both sides and report.json, and returns the directory.
// first is the first difference of the two changesets, or nil when they are equal.
func Write(out string, height int64, mismatches []string, first *changeset.Difference, reference, candidate Side) (string, error) {
	dir := filepath.Join(out, layout.DivergenceDir, strconv.FormatInt(height, 10))
	if err := os.MkdirAll(dir, layout.DirPerm); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	for _, side := range []Side{reference, candidate} {
		if err := writeSide(dir, side); err != nil {
			return "", err
		}
	}
	report := Report{Height: height, Mismatches: mismatches, First: first}
	if err := writeJSON(filepath.Join(dir, layout.ReportFile), report); err != nil {
		return "", err
	}
	return dir, nil
}

func writeSide(dir string, side Side) error {
	changesPath := filepath.Join(dir, layout.ChangesetFile(side.Name))
	file, err := os.OpenFile(changesPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, layout.FilePerm)
	if err != nil {
		return fmt.Errorf("open %s: %w", changesPath, err)
	}
	writeErr := changeset.WriteJSONLines(file, side.Changes)
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return fmt.Errorf("write %s: %w", changesPath, writeErr)
	}
	return writeJSON(filepath.Join(dir, layout.FinalizeFile(side.Name)), side.Response)
}

func writeJSON(path string, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.WriteFile(path, append(encoded, '\n'), layout.FilePerm); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

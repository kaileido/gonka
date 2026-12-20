package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"replayd/layout"
	"replayd/msgindex"
)

// refuseAfterDivergence stops a run whose output directory already holds a divergence, because both homes committed the divergent height and a continued run would step over it.
func refuseAfterDivergence(out string) error {
	entries, err := os.ReadDir(filepath.Join(out, layout.DivergenceDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s holds a divergence; fix the candidate, restore both homes from the snapshot and use a new --out", out)
	}
	return nil
}

// openIndex loads the message index of an earlier run and checks that it ends at the height the homes are at; a missing file is accepted at the snapshot height.
func openIndex(path string, homeHeight, snapshotHeight int64) (*msgindex.Index, error) {
	index, found, err := msgindex.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !found {
		index.SetThrough(snapshotHeight)
	}
	if index.Through() != homeHeight {
		return nil, fmt.Errorf("%s is indexed through height %d (snapshot height %d, found=%t) but the homes are at height %d; a run that was killed cannot be continued, so use a new --out and restore both homes", path, index.Through(), snapshotHeight, found, homeHeight)
	}
	return index, nil
}

// openLines opens the lines file for appending after checking that it ends at the height the homes are at; the file of a fresh run may be missing or empty when the homes are at the snapshot height.
func openLines(path string, homeHeight, snapshotHeight int64) (*os.File, error) {
	last, found, err := lastRecordedHeight(path)
	if err != nil {
		return nil, err
	}
	expected := snapshotHeight
	if found {
		expected = last
	}
	if homeHeight != expected {
		return nil, fmt.Errorf("%s ends at height %d (snapshot height %d, found=%t) but the homes are at height %d; use an empty output directory or restore the homes from the snapshot", path, expected, snapshotHeight, found, homeHeight)
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, layout.FilePerm)
}

// lastRecordedHeight returns the height of the last line of the lines file; found is false for a missing or empty file.
func lastRecordedHeight(path string) (height int64, found bool, err error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = file.Close() }()
	reader := bufio.NewReader(file)
	var lastLine []byte
	for {
		line, readErr := reader.ReadBytes('\n')
		if errors.Is(readErr, io.EOF) {
			if len(line) > 0 {
				return 0, false, fmt.Errorf("%s ends with a partial line; remove it or use an empty output directory", path)
			}
			break
		}
		if readErr != nil {
			return 0, false, readErr
		}
		lastLine = line
	}
	if len(bytes.TrimSpace(lastLine)) == 0 {
		return 0, false, nil
	}
	var recorded struct {
		Height int64 `json:"height"`
	}
	if err := json.Unmarshal(lastLine, &recorded); err != nil {
		return 0, false, fmt.Errorf("decode the last line of %s: %w", path, err)
	}
	return recorded.Height, true, nil
}

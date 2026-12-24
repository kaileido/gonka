package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"replayd/layout"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), layout.DirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), layout.FilePerm); err != nil {
		t.Fatal(err)
	}
}

// Test flow:
// 1. For each lines file (missing, empty, ending at height 7, ending at a gap, with a partial last line) call openLines with homes at a given height.
// 2. A continuation opens for appending and a new line lands after the old ones; a gap or a partial line fails with an error naming the heights.
func TestOpenLinesAcceptsOnlyAContinuation(t *testing.T) {
	cases := []struct {
		name       string
		content    *string
		homeHeight int64
		wantErr    string
	}{
		{"missing file at the snapshot height", nil, 5, ""},
		{"empty file at the snapshot height", ptr(""), 5, ""},
		{"missing file after the snapshot height", nil, 7, "the homes are at height 7"},
		{"continuation", ptr("{\"height\":6}\n{\"height\":7}\n"), 7, ""},
		{"homes ahead of the lines", ptr("{\"height\":6}\n"), 7, "ends at height 6"},
		{"homes behind the lines", ptr("{\"height\":9}\n"), 7, "ends at height 9"},
		{"partial last line", ptr("{\"height\":6}\n{\"hei"), 6, "partial line"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), layout.LinesFile)
			if testCase.content != nil {
				writeFile(t, path, *testCase.content)
			}
			file, err := openLines(path, testCase.homeHeight, 5)
			if testCase.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
					t.Fatalf("want error with %q, got %v", testCase.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("{\"height\":99}\n"); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(string(written), "{\"height\":99}\n") || (testCase.content != nil && !strings.HasPrefix(string(written), *testCase.content)) {
				t.Fatalf("the earlier lines must stay: %q", written)
			}
		})
	}
}

func ptr(value string) *string { return &value }

// Test flow:
// 1. Leave a half-finished copy beside the destination, holding a file the source does not have.
// 2. copySnapshots replaces it: the destination holds exactly the source files and the partial directory is gone.
func TestCopySnapshotsRedoesAnUnfinishedCopy(t *testing.T) {
	source := filepath.Join(t.TempDir(), "snapshots")
	writeFile(t, filepath.Join(source, "metadata.db", "000001.log"), "metadata")
	writeFile(t, filepath.Join(source, "3", "10", "0"), "chunk")
	destination := filepath.Join(t.TempDir(), "home", "data", "snapshots")
	writeFile(t, destination+partialSuffix+"/stale", "stale")
	if err := copySnapshots(source, destination); err != nil {
		t.Fatal(err)
	}
	if chunk, err := os.ReadFile(filepath.Join(destination, "3", "10", "0")); err != nil || string(chunk) != "chunk" {
		t.Fatalf("chunk %q, %v", chunk, err)
	}
	if _, err := os.Stat(filepath.Join(destination, "stale")); !os.IsNotExist(err) {
		t.Fatalf("the stale file must not survive, stat error %v", err)
	}
	if _, err := os.Stat(destination + partialSuffix); !os.IsNotExist(err) {
		t.Fatalf("the partial directory must be gone, stat error %v", err)
	}
}

// Test flow:
// 1. Parse the required flags with a snapshot format that does not fit in 32 bits.
// 2. parseFlags fails and names the flag; the same flags with format 3 parse.
func TestParseFlagsRejectsSnapshotFormatOutOfRange(t *testing.T) {
	base := []string{"--reference-home", "a", "--candidate-home", "b", "--chain-id", "c", "--out", "d", "--count", "1", "--rpc", "http://127.0.0.1:1"}
	if _, err := parseFlags(append(base, "--snapshot-format", "4294967296")); err == nil || !strings.Contains(err.Error(), "--snapshot-format") {
		t.Fatalf("unexpected error %v", err)
	}
	if _, err := parseFlags(append(base, "--snapshot-format", "3")); err != nil {
		t.Fatal(err)
	}
}

// Test flow:
// 1. Check an output directory without a divergence, with an empty divergence directory and with one holding a height.
// 2. Only the last is refused, and the error says to use a new output directory.
func TestRefuseAfterDivergence(t *testing.T) {
	out := t.TempDir()
	if err := refuseAfterDivergence(out); err != nil {
		t.Fatalf("no divergence directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(out, layout.DivergenceDir), layout.DirPerm); err != nil {
		t.Fatal(err)
	}
	if err := refuseAfterDivergence(out); err != nil {
		t.Fatalf("empty divergence directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(out, layout.DivergenceDir, "12"), layout.DirPerm); err != nil {
		t.Fatal(err)
	}
	if err := refuseAfterDivergence(out); err == nil || !strings.Contains(err.Error(), "new --out") {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Open the index with no file at the snapshot height, with a file through the homes' height and with a file that ends earlier.
// 2. The first two open; the stale file is refused with an error naming both heights.
func TestOpenIndexAcceptsOnlyAnIndexThroughTheHomesHeight(t *testing.T) {
	path := filepath.Join(t.TempDir(), layout.MessageIndexFile)
	if _, err := openIndex(path, 5, 5); err != nil {
		t.Fatalf("missing file at the snapshot height: %v", err)
	}
	if _, err := openIndex(path, 7, 5); err == nil {
		t.Fatal("a missing file after the snapshot height must be refused")
	}
	writeFile(t, path, `{"indexed_through": 7, "type_urls": {"/a.MsgSend": [6, 7]}}`)
	index, err := openIndex(path, 7, 5)
	if err != nil || index.Through() != 7 {
		t.Fatalf("matching file: %v", err)
	}
	if _, err := openIndex(path, 9, 5); err == nil || !strings.Contains(err.Error(), "through height 7") || !strings.Contains(err.Error(), "at height 9") {
		t.Fatalf("unexpected error %v", err)
	}
}

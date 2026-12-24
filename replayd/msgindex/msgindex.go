// Package msgindex records which heights carry which message type URLs.
package msgindex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"replayd/layout"
)

// UndecodableKey collects the heights that carry a transaction the decoder rejected.
const UndecodableKey = "<undecodable>"

// Decoder returns the message type URLs of one raw transaction.
type Decoder func(tx []byte) ([]string, error)

// Index maps a message type URL to the sorted heights where it appears, and remembers the last height it has seen.
type Index struct {
	heights map[string][]int64
	through int64
}

// fileFormat is the JSON form of an Index.
type fileFormat struct {
	IndexedThrough int64              `json:"indexed_through"`
	TypeURLs       map[string][]int64 `json:"type_urls"`
}

// New returns an empty Index.
func New() *Index {
	return &Index{heights: map[string][]int64{}}
}

// ReadFile loads an index written by WriteFile; found is false for a missing file, which gives an empty index.
func ReadFile(path string) (index *Index, found bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	var decoded fileFormat
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, false, fmt.Errorf("decode %s: %w", path, err)
	}
	index = New()
	index.through = decoded.IndexedThrough
	if decoded.TypeURLs != nil {
		index.heights = decoded.TypeURLs
	}
	return index, true, nil
}

// Add records the messages of every transaction of one block; heights must be added in ascending order.
func (index *Index) Add(height int64, txs [][]byte, decode Decoder) {
	index.through = height
	seen := map[string]bool{}
	for _, tx := range txs {
		typeURLs, err := decode(tx)
		if err != nil {
			typeURLs = []string{UndecodableKey}
		}
		for _, typeURL := range typeURLs {
			if seen[typeURL] {
				continue
			}
			seen[typeURL] = true
			index.heights[typeURL] = append(index.heights[typeURL], height)
		}
	}
}

// Through returns the last height that was added or set.
func (index *Index) Through() int64 { return index.through }

// SetThrough marks the index as complete up to height, for an index that starts after a snapshot.
func (index *Index) SetThrough(height int64) { index.through = height }

// Heights returns the heights recorded for a type URL.
func (index *Index) Heights(typeURL string) []int64 {
	return index.heights[typeURL]
}

// TypeURLs returns the recorded type URLs in sorted order.
func (index *Index) TypeURLs() []string {
	typeURLs := make([]string, 0, len(index.heights))
	for typeURL := range index.heights {
		typeURLs = append(typeURLs, typeURL)
	}
	sort.Strings(typeURLs)
	return typeURLs
}

// WriteFile writes the index as one JSON object through a temporary file, so an interrupted write keeps the earlier file; keys are sorted by encoding/json.
func (index *Index) WriteFile(path string) error {
	encoded, err := json.MarshalIndent(fileFormat{IndexedThrough: index.through, TypeURLs: index.heights}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode message index: %w", err)
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append(encoded, '\n'), layout.FilePerm); err != nil {
		return fmt.Errorf("write %s: %w", temporary, err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

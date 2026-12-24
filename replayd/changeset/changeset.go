// Package changeset holds the store writes of one block and the hash and difference rules that compare them.
package changeset

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
)

// Change is one store write: the store it went to, the key, the value and whether it was a delete.
type Change struct {
	Store  string `json:"store"`
	Key    []byte `json:"key"`
	Value  []byte `json:"value"`
	Delete bool   `json:"delete"`
}

// Difference names the first position where two changesets disagree.
type Difference struct {
	Position  int     `json:"position"`
	Store     string  `json:"store"`
	Key       string  `json:"key_hex"`
	Reason    string  `json:"reason"`
	Reference *Change `json:"reference,omitempty"`
	Candidate *Change `json:"candidate,omitempty"`
}

const (
	reasonValue         = "value or delete flag differs"
	reasonKey           = "different store or key at this position"
	reasonReferenceOnly = "write only in the reference"
	reasonCandidateOnly = "write only in the candidate"
)

// Hash returns the hex sha256 over the length-prefixed changes in emitted order; the order is part of the contract.
func Hash(changes []Change) string {
	hasher := sha256.New()
	for index := range changes {
		writePrefixed(hasher, []byte(changes[index].Store))
		writePrefixed(hasher, changes[index].Key)
		writePrefixed(hasher, changes[index].Value)
		if changes[index].Delete {
			hasher.Write([]byte{1})
		} else {
			hasher.Write([]byte{0})
		}
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// FirstDifference walks both changesets in emitted order and returns the first disagreement, or nil when they are equal.
func FirstDifference(reference, candidate []Change) *Difference {
	shared := min(len(reference), len(candidate))
	for position := range shared {
		if equal(reference[position], candidate[position]) {
			continue
		}
		reason := reasonKey
		if reference[position].Store == candidate[position].Store && bytes.Equal(reference[position].Key, candidate[position].Key) {
			reason = reasonValue
		}
		return newDifference(position, reason, &reference[position], &candidate[position])
	}
	switch {
	case len(reference) > shared:
		return newDifference(shared, reasonReferenceOnly, &reference[shared], nil)
	case len(candidate) > shared:
		return newDifference(shared, reasonCandidateOnly, nil, &candidate[shared])
	}
	return nil
}

// WriteJSONLines writes one JSON object per change.
func WriteJSONLines(writer io.Writer, changes []Change) error {
	encoder := json.NewEncoder(writer)
	for index := range changes {
		if err := encoder.Encode(&changes[index]); err != nil {
			return fmt.Errorf("encode change %d: %w", index, err)
		}
	}
	return nil
}

func newDifference(position int, reason string, reference, candidate *Change) *Difference {
	named := reference
	if named == nil {
		named = candidate
	}
	return &Difference{
		Position:  position,
		Store:     named.Store,
		Key:       hex.EncodeToString(named.Key),
		Reason:    reason,
		Reference: reference,
		Candidate: candidate,
	}
}

func equal(left, right Change) bool {
	return left.Store == right.Store && left.Delete == right.Delete &&
		bytes.Equal(left.Key, right.Key) && bytes.Equal(left.Value, right.Value)
}

func writePrefixed(writer io.Writer, data []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(data)))
	_, _ = writer.Write(length[:])
	_, _ = writer.Write(data)
}

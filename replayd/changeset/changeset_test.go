package changeset

import (
	"bytes"
	"testing"
)

func sample() []Change {
	return []Change{
		{Store: "bank", Key: []byte("a"), Value: []byte("1")},
		{Store: "bank", Key: []byte("b"), Value: []byte("2")},
		{Store: "inference", Key: []byte("c"), Delete: true},
	}
}

// Test flow:
// 1. Build a changeset and a copy of it; the hashes are equal.
// 2. Flip one byte of one value in the copy; the hash changes.
// 3. Swap two changes in the copy; the hash changes, because emitted order is part of the contract.
func TestHashCoversValueAndOrder(t *testing.T) {
	reference := sample()
	if Hash(reference) != Hash(sample()) {
		t.Fatal("equal changesets must hash equal")
	}
	flipped := sample()
	flipped[1].Value = []byte("3")
	if Hash(reference) == Hash(flipped) {
		t.Fatal("a changed value must change the hash")
	}
	swapped := sample()
	swapped[0], swapped[1] = swapped[1], swapped[0]
	if Hash(reference) == Hash(swapped) {
		t.Fatal("a changed order must change the hash")
	}
}

// Test flow:
// 1. For each pair, build two changesets that differ in exactly one aspect: the store, the key, the delete flag, or where the store name ends and the key begins.
// 2. The hashes of the two changesets differ.
func TestHashCoversEveryField(t *testing.T) {
	pairs := []struct {
		name        string
		first, last Change
	}{
		{"store", Change{Store: "x", Key: []byte("k"), Value: []byte("v")}, Change{Store: "y", Key: []byte("k"), Value: []byte("v")}},
		{"key", Change{Store: "x", Key: []byte("k"), Value: []byte("v")}, Change{Store: "x", Key: []byte("j"), Value: []byte("v")}},
		{"delete flag", Change{Store: "x", Key: []byte("k"), Delete: true}, Change{Store: "x", Key: []byte("k")}},
		{"boundary between store and key", Change{Store: "ab", Key: []byte("c")}, Change{Store: "a", Key: []byte("bc")}},
		{"boundary between key and value", Change{Store: "x", Key: []byte("ab"), Value: []byte("c")}, Change{Store: "x", Key: []byte("a"), Value: []byte("bc")}},
	}
	for _, pair := range pairs {
		t.Run(pair.name, func(t *testing.T) {
			if Hash([]Change{pair.first}) == Hash([]Change{pair.last}) {
				t.Fatal("the hashes must differ")
			}
		})
	}
}

// Test flow:
// 1. For each case, mutate a copy of the sample changeset.
// 2. Call FirstDifference and compare position, store, key and reason with the expected values.
func TestFirstDifference(t *testing.T) {
	cases := []struct {
		name         string
		mutate       func([]Change) []Change
		wantNil      bool
		wantPosition int
		wantStore    string
		wantKeyHex   string
		wantReason   string
	}{
		{name: "equal", mutate: func(changes []Change) []Change { return changes }, wantNil: true},
		{
			name:         "value differs",
			mutate:       func(changes []Change) []Change { changes[1].Value = []byte("x"); return changes },
			wantPosition: 1, wantStore: "bank", wantKeyHex: "62", wantReason: reasonValue,
		},
		{
			name:         "delete flag differs",
			mutate:       func(changes []Change) []Change { changes[2].Delete = false; return changes },
			wantPosition: 2, wantStore: "inference", wantKeyHex: "63", wantReason: reasonValue,
		},
		{
			name:         "key differs",
			mutate:       func(changes []Change) []Change { changes[0].Key = []byte("z"); return changes },
			wantPosition: 0, wantStore: "bank", wantKeyHex: "61", wantReason: reasonKey,
		},
		{
			name:         "candidate has fewer writes",
			mutate:       func(changes []Change) []Change { return changes[:2] },
			wantPosition: 2, wantStore: "inference", wantKeyHex: "63", wantReason: reasonReferenceOnly,
		},
		{
			name: "candidate has an extra write",
			mutate: func(changes []Change) []Change {
				return append(changes, Change{Store: "wasm", Key: []byte("d"), Value: []byte("4")})
			},
			wantPosition: 3, wantStore: "wasm", wantKeyHex: "64", wantReason: reasonCandidateOnly,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := FirstDifference(sample(), testCase.mutate(sample()))
			if testCase.wantNil {
				if got != nil {
					t.Fatalf("want no difference, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("want a difference, got none")
			}
			if got.Position != testCase.wantPosition || got.Store != testCase.wantStore || got.Key != testCase.wantKeyHex || got.Reason != testCase.wantReason {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

// Test flow:
// 1. Write the sample changeset as JSON lines.
// 2. Check there is one line per change and the delete flag is present.
func TestWriteJSONLines(t *testing.T) {
	var buffer bytes.Buffer
	if err := WriteJSONLines(&buffer, sample()); err != nil {
		t.Fatal(err)
	}
	if lines := bytes.Count(buffer.Bytes(), []byte("\n")); lines != 3 {
		t.Fatalf("want 3 lines, got %d", lines)
	}
	if !bytes.Contains(buffer.Bytes(), []byte(`"delete":true`)) {
		t.Fatalf("delete flag missing in %s", buffer.String())
	}
}

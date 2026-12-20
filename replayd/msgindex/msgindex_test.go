package msgindex

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fakeDecoder(tx []byte) ([]string, error) {
	if string(tx) == "bad" {
		return nil, errors.New("cannot decode")
	}
	return strings.Split(string(tx), ","), nil
}

// Test flow:
// 1. Add height 5 with a two-message tx, a tx repeating one of its types and an undecodable tx.
// 2. Add height 9 with one of the same types.
// 3. Each type URL lists each height once, in ascending order, and the undecodable tx is recorded under its own key.
func TestIndexRecordsHeightsOncePerType(t *testing.T) {
	index := New()
	index.Add(5, [][]byte{[]byte("/a.MsgSend,/b.MsgVote"), []byte("/a.MsgSend"), []byte("bad")}, fakeDecoder)
	index.Add(9, [][]byte{[]byte("/a.MsgSend")}, fakeDecoder)
	if got := index.Heights("/a.MsgSend"); !slices.Equal(got, []int64{5, 9}) {
		t.Fatalf("MsgSend heights %v", got)
	}
	if got := index.Heights("/b.MsgVote"); !slices.Equal(got, []int64{5}) {
		t.Fatalf("MsgVote heights %v", got)
	}
	if got := index.Heights(UndecodableKey); !slices.Equal(got, []int64{5}) {
		t.Fatalf("undecodable heights %v", got)
	}
	if got := index.TypeURLs(); !slices.Equal(got, []string{"/a.MsgSend", "/b.MsgVote", UndecodableKey}) {
		t.Fatalf("type URLs %v", got)
	}
}

// Test flow:
// 1. Add one block and write the index to a temporary file.
// 2. The file is one JSON object mapping the type URL to its heights.
func TestWriteFile(t *testing.T) {
	index := New()
	index.Add(3, [][]byte{[]byte("/a.MsgSend")}, fakeDecoder)
	path := filepath.Join(t.TempDir(), "msgindex.json")
	if err := index.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), `"/a.MsgSend": [`) || !strings.Contains(string(written), "3") {
		t.Fatalf("unexpected file %s", written)
	}
}

// Test flow:
// 1. Write an index with heights 3 and 4 and read it back; the heights and the indexed-through height are the same.
// 2. Add height 8 to the loaded index; the type URL lists 3, 4 and 8 and the index is through 8.
// 3. Reading a missing file reports it as not found and gives an empty index; the write leaves no temporary file.
func TestReadFileContinuesAnEarlierIndex(t *testing.T) {
	index := New()
	index.Add(3, [][]byte{[]byte("/a.MsgSend")}, fakeDecoder)
	index.Add(4, [][]byte{[]byte("/a.MsgSend")}, fakeDecoder)
	dir := t.TempDir()
	path := filepath.Join(dir, "msgindex.json")
	if err := index.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the temporary file must be renamed, stat error %v", err)
	}
	loaded, found, err := ReadFile(path)
	if err != nil || !found || loaded.Through() != 4 {
		t.Fatalf("found %t, error %v", found, err)
	}
	loaded.Add(8, [][]byte{[]byte("/a.MsgSend")}, fakeDecoder)
	if got := loaded.Heights("/a.MsgSend"); !slices.Equal(got, []int64{3, 4, 8}) || loaded.Through() != 8 {
		t.Fatalf("heights %v, through %d", got, loaded.Through())
	}
	missing, found, err := ReadFile(filepath.Join(dir, "absent.json"))
	if err != nil || found || len(missing.TypeURLs()) != 0 {
		t.Fatalf("missing file: found %t, %v, %v", found, missing, err)
	}
}

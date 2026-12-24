package docs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// frameData returns the data line of a recorded frame.
func frameData(t *testing.T, frame string) []byte {
	t.Helper()
	for _, line := range strings.Split(frame, "\n") {
		if data, found := strings.CutPrefix(line, "data: "); found {
			return []byte(data)
		}
	}
	t.Fatalf("frame has no data line: %q", frame)
	return nil
}

// Test flow:
//  1. Decode every frame of the stream recorded from readd: heights 1 to 4, a gap over 5 and 6, and height 7.
//  2. Each event carries the height, time, app hash, block hash and the written prefixes as recorded; an empty block gives an empty, non-nil Written; the gap gives a resync at its last height.
func TestDecodeReaddEvent_ReadsTheRecordedStreamExactly(t *testing.T) {
	wantTime := func(second int) time.Time { return time.Date(2023, time.November, 14, 22, 13, second, 0, time.UTC) }
	want := []CommitEvent{
		{Height: 1, Time: wantTime(21), AppHash: []byte{0xa0, 1}, BlockHash: []byte{0xb0, 1}, Written: []Dep{}},
		{Height: 2, Time: wantTime(22), AppHash: []byte{0xa0, 2}, BlockHash: []byte{0xb0, 2}, Written: []Dep{{Store: "inference", Prefix: []byte{0x06}}}},
		{Height: 3, Time: wantTime(23), AppHash: []byte{0xa0, 3}, BlockHash: []byte{0xb0, 3}, Written: []Dep{{Store: "bank", Prefix: []byte{0x02}}, {Store: "bls", Prefix: []byte("e")}}},
		{Height: 4, Time: wantTime(24), AppHash: []byte{0xa0, 4}, BlockHash: []byte{0xb0, 4}, Written: []Dep{{Store: "upgrade", Prefix: []byte{0x01}}}},
		{Height: 6, Resync: true},
		{Height: 7, Time: wantTime(27), AppHash: []byte{0xa0, 7}, BlockHash: []byte{0xb0, 7}, Written: []Dep{}},
	}

	frames := fixtureFrames(t)
	require.Len(t, frames, len(want))
	for index, frame := range frames {
		event, ok, err := decodeReaddEvent(frameData(t, frame))
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, want[index], event, "frame %d", index)
	}
}

// Test flow:
//  1. Decode a body of a topic the source did not ask for, and a body that is not JSON.
//  2. The first is passed over without an error; the second is an error.
func TestDecodeReaddEvent_PassesOverOtherBodiesAndRejectsBadJSON(t *testing.T) {
	_, ok, err := decodeReaddEvent([]byte(`{"height":"3","epoch":{"index":"4"}}`))
	require.NoError(t, err)
	assert.False(t, ok)

	_, _, err = decodeReaddEvent([]byte(`{"height":3}`))
	assert.Error(t, err, "readd sends heights as strings")
}

// Test flow:
//  1. Decode the recorded 410 body.
//  2. It names height 6 as the oldest one readd holds.
func TestReaddGone_ReadsTheRecordedBody(t *testing.T) {
	recorded, err := os.ReadFile(filepath.Join(fixtureDirectory, "gone.json"))
	require.NoError(t, err)
	var gone readdGone
	require.NoError(t, json.Unmarshal(recorded, &gone))
	assert.Equal(t, int64(6), gone.OldestHeight)
}

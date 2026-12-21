package stream

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/stream/streamv1"
)

func newTestRing(t testing.TB, capacity int) *Ring {
	t.Helper()
	ring, err := NewRing(capacity)
	require.NoError(t, err)
	return ring
}

// Test flow:
// 1. NewRing with a capacity of 0 or below returns an error that names the minimum instead of a ring that panics on its first push.
// 2. A capacity of 1 returns a ring that accepts a push.
func TestNewRingRefusesACapacityBelowOne(t *testing.T) {
	for _, capacity := range []int{0, -1} {
		ring, err := NewRing(capacity)
		require.ErrorContains(t, err, "must be at least 1")
		require.Nil(t, ring)
	}
	newTestRing(t, 1).Push(1, blockOnlyFrame(1))
}

func blockOnlyFrame(height int64) *streamv1.Frame {
	return &streamv1.Frame{Body: &streamv1.Frame_Block{Block: &streamv1.BlockFrame{Height: height}}}
}

// Test flow:
// 1. Push six heights into a ring that holds three.
// 2. A cursor below the oldest held height gets a gap that ends just below it, and the cursor after the gap is the oldest height.
// 3. The oldest-height request, a cursor inside the ring and a cursor past the newest height behave as a reader expects: the first two get blocks, the last finds nothing yet.
func TestRingNextSeparatesGapsFromHeldBlocks(t *testing.T) {
	const capacity = 3
	ring := newTestRing(t, capacity)
	for height := int64(1); height <= 6; height++ {
		ring.Push(height, blockOnlyFrame(height))
	}

	frames, next, found := ring.Next(2)
	require.True(t, found)
	require.Equal(t, []*streamv1.Frame{newGap(2, 3, ReasonNotHeld)}, frames)
	require.Equal(t, int64(4), next)

	frames, next, found = ring.Next(ResumeFromOldest)
	require.True(t, found)
	require.Equal(t, int64(4), frames[0].GetBlock().Height)
	require.Equal(t, int64(5), next)

	frames, next, found = ring.Next(6)
	require.True(t, found)
	require.Equal(t, int64(6), frames[0].GetBlock().Height)
	require.Equal(t, int64(7), next)

	_, _, found = ring.Next(7)
	require.False(t, found)
}

// Test flow:
// 1. Push twice into an empty ring without anyone receiving on Notify.
// 2. The second push does not block on the full one-slot wake channel, and exactly one wake-up is pending.
func TestRingPushNeverWaitsOnTheWakeChannel(t *testing.T) {
	ring := newTestRing(t, 2)
	ring.Push(1, blockOnlyFrame(1))
	ring.Push(2, blockOnlyFrame(2))

	require.Len(t, ring.Notify(), 1)
	_, _, found := ring.Next(ResumeFromOldest)
	require.True(t, found)
}

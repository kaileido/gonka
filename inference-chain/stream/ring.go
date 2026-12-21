package stream

import (
	"fmt"
	"sync"

	"github.com/productscience/inference/stream/streamv1"
)

const (
	// ResumeFromOldest asks for the oldest height the ring holds.
	ResumeFromOldest int64 = 0

	// ReasonNotHeld is the reason of a gap that covers heights the ring no longer holds.
	ReasonNotHeld = "the ring no longer holds these heights"
)

type ringEntry struct {
	height int64
	frames []*streamv1.Frame
}

// Ring keeps the frames of the newest blocks; pushing into a full ring evicts the oldest block and never waits for a reader.
type Ring struct {
	mutex    sync.Mutex
	capacity int
	entries  []ringEntry
	notify   chan struct{}
}

// NewRing returns a ring that holds the frames of at most capacity blocks; a capacity below minimumRingBlocks is refused.
func NewRing(capacity int) (*Ring, error) {
	if capacity < minimumRingBlocks {
		return nil, fmt.Errorf("ring capacity is %d, it must be at least %d", capacity, minimumRingBlocks)
	}
	return &Ring{capacity: capacity, notify: make(chan struct{}, 1)}, nil
}

// Push stores the frames of one block, evicting the oldest block when the ring is full, and wakes the reader.
func (ring *Ring) Push(height int64, frames ...*streamv1.Frame) {
	ring.mutex.Lock()
	if len(ring.entries) == ring.capacity {
		copy(ring.entries, ring.entries[1:])
		ring.entries[len(ring.entries)-1] = ringEntry{}
		ring.entries = ring.entries[:len(ring.entries)-1]
	}
	ring.entries = append(ring.entries, ringEntry{height: height, frames: frames})
	ring.mutex.Unlock()

	select {
	case ring.notify <- struct{}{}:
	default:
	}
}

// Notify returns a channel that receives after a push; a reader that finds nothing to send waits on it.
func (ring *Ring) Notify() <-chan struct{} {
	return ring.notify
}

// Next returns the frames a reader at cursor receives and the cursor after them.
// It returns a gap frame when the cursor is below the oldest height held, and found is false when no block at or above the cursor has arrived yet.
func (ring *Ring) Next(cursor int64) (frames []*streamv1.Frame, next int64, found bool) {
	ring.mutex.Lock()
	defer ring.mutex.Unlock()
	if cursor == ResumeFromOldest && len(ring.entries) > 0 {
		cursor = ring.entries[0].height
	}
	for _, entry := range ring.entries {
		if entry.height < cursor {
			continue
		}
		if entry.height > cursor {
			return []*streamv1.Frame{newGap(cursor, entry.height-1, ReasonNotHeld)}, entry.height, true
		}
		return entry.frames, entry.height + 1, true
	}
	return nil, cursor, false
}

func newGap(fromHeight, toHeight int64, reason string) *streamv1.Frame {
	return &streamv1.Frame{Body: &streamv1.Frame_Gap{Gap: &streamv1.GapFrame{
		FromHeight: fromHeight,
		ToHeight:   toHeight,
		Reason:     reason,
	}}}
}

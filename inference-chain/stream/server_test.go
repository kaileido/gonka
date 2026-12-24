package stream

import (
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"cosmossdk.io/log/v2"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/stream/streamv1"
)

type pipeAddress struct{}

func (pipeAddress) Network() string { return "pipe" }
func (pipeAddress) String() string  { return "pipe" }

// pipeListener hands out in-memory connections, so server tests run without a socket.
type pipeListener struct {
	connections chan net.Conn
	closed      chan struct{}
	closeOnce   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{connections: make(chan net.Conn), closed: make(chan struct{})}
}

func (listener *pipeListener) Accept() (net.Conn, error) {
	select {
	case connection := <-listener.connections:
		return connection, nil
	case <-listener.closed:
		return nil, net.ErrClosed
	}
}

func (listener *pipeListener) Close() error {
	listener.closeOnce.Do(func() { close(listener.closed) })
	return nil
}

func (listener *pipeListener) Addr() net.Addr { return pipeAddress{} }

// dial connects a reader that asks for fromHeight.
func (listener *pipeListener) dial(t *testing.T, fromHeight int64) net.Conn {
	t.Helper()
	serverSide, clientSide := net.Pipe()
	listener.connections <- serverSide
	require.NoError(t, WriteResumeRequest(clientSide, &streamv1.ResumeRequest{FromHeight: fromHeight}))
	return clientSide
}

// serveInBubble starts a server on a pipe listener and returns a stop function that waits for Serve to return.
func serveInBubble(t *testing.T, ring *Ring) (*pipeListener, func()) {
	t.Helper()
	listener := newPipeListener()
	server := NewServer(ring, "unused", log.NewNopLogger())
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	return listener, func() {
		server.Close()
		require.NoError(t, <-served)
	}
}

func pushBlocks(t *testing.T, listener *Listener, from, to int64) {
	t.Helper()
	for height := from; height <= to; height++ {
		newTestBlock(height).run(t, listener)
	}
}

func readHeights(t *testing.T, connection net.Conn, frameCount int) (heights []int64, gaps []*streamv1.GapFrame) {
	t.Helper()
	for range frameCount {
		frame, err := ReadFrame(connection)
		require.NoError(t, err)
		switch {
		case frame.GetBlock() != nil:
			heights = append(heights, frame.GetBlock().Height)
		case frame.GetGap() != nil:
			gaps = append(gaps, frame.GetGap())
		}
	}
	return heights, gaps
}

// Test flow:
// 1. Put heights 1 to 5 into the ring and connect a reader that asks to resume at height 3, which the ring holds.
// 2. The reader receives the block and commit frames of heights 3, 4 and 5 in order, and no gap.
// 3. A block committed after the reader connected arrives live.
func TestServerResumesFromAHeldHeightAndThenFollowsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks*2)
		listener := NewListener(ring, testAppVersion)
		pushBlocks(t, listener, 1, 5)
		pipes, stop := serveInBubble(t, ring)
		reader := pipes.dial(t, 3)

		heights, gaps := readHeights(t, reader, 6)
		require.Equal(t, []int64{3, 4, 5}, heights)
		require.Empty(t, gaps)

		pushBlocks(t, listener, 6, 6)
		heights, _ = readHeights(t, reader, 2)
		require.Equal(t, []int64{6}, heights)

		require.NoError(t, reader.Close())
		stop()
	})
}

// Test flow:
// 1. Push more blocks than the ring holds, so heights 1 to 3 are dropped, and connect a reader that asks to resume at height 2.
// 2. The first frame is a gap for heights 2 and 3 and after it come the held blocks from height 4 on.
func TestServerAnswersAResumeFromADroppedHeightWithAGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks)
		listener := NewListener(ring, testAppVersion)
		pushBlocks(t, listener, 1, 3+testRingBlocks)
		pipes, stop := serveInBubble(t, ring)
		reader := pipes.dial(t, 2)

		heights, gaps := readHeights(t, reader, 1+2*testRingBlocks)
		require.Equal(t, []*streamv1.GapFrame{{FromHeight: 2, ToHeight: 3, Reason: ReasonNotHeld}}, gaps)
		require.Equal(t, int64(4), heights[0])
		require.Len(t, heights, testRingBlocks)

		require.NoError(t, reader.Close())
		stop()
	})
}

// Test flow:
// 1. Connect a reader that sends its resume request and then never reads, and run three times the ring capacity in blocks through the listener.
// 2. Every Commit returns, so a stalled reader does not slow the listener; the synctest bubble would report a deadlock otherwise.
// 3. Just before the write timeout the reader is still connected and receives its first frame.
// 4. After the next write has stalled for the write timeout the server drops the reader, which then sees its connection closed.
func TestSlowReaderNeverBlocksCommitAndIsDroppedAfterTheWriteTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks)
		listener := NewListener(ring, testAppVersion)
		pipes, stop := serveInBubble(t, ring)
		stalled := pipes.dial(t, ResumeFromOldest)

		pushBlocks(t, listener, 1, 3*testRingBlocks)
		synctest.Wait()
		time.Sleep(WriteTimeout - time.Second)
		_, err := ReadFrame(stalled)
		require.NoError(t, err)

		synctest.Wait()
		time.Sleep(WriteTimeout + time.Second)
		synctest.Wait()
		_, err = ReadFrame(stalled)
		require.Error(t, err)
		require.NoError(t, stalled.Close())
		stop()
	})
}

// Test flow:
// 1. Connect a reader that is caught up and idle for longer than the resume request timeout.
// 2. A block that arrives afterwards is still delivered: the resume request deadline does not outlive the request.
func TestIdleReaderStaysConnectedPastTheResumeRequestTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks)
		listener := NewListener(ring, testAppVersion)
		pipes, stop := serveInBubble(t, ring)
		reader := pipes.dial(t, ResumeFromOldest)

		synctest.Wait()
		time.Sleep(2 * ResumeRequestTimeout)
		pushBlocks(t, listener, 1, 1)
		heights, _ := readHeights(t, reader, 2)
		require.Equal(t, []int64{1}, heights)

		require.NoError(t, reader.Close())
		stop()
	})
}

// Test flow:
// 1. Connect a reader that never reads while the ring holds frames, so the server is blocked in a write.
// 2. Close returns at once: it closes the connection instead of waiting for the write timeout.
func TestCloseDoesNotWaitForAStalledReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks)
		pushBlocks(t, NewListener(ring, testAppVersion), 1, 2)
		pipes, stop := serveInBubble(t, ring)
		stalled := pipes.dial(t, ResumeFromOldest)
		synctest.Wait()

		start := time.Now()
		stop()

		require.Less(t, time.Since(start), WriteTimeout)
		require.NoError(t, stalled.Close())
	})
}

// Test flow:
// 1. Run three times the ring capacity in blocks through the listener while no reader ever connects to the server.
// 2. Every Commit returns and a reader that connects afterwards starts with a gap and then the newest blocks.
func TestAbsentReaderNeverBlocksCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks)
		listener := NewListener(ring, testAppVersion)
		pipes, stop := serveInBubble(t, ring)

		pushBlocks(t, listener, 1, 3*testRingBlocks)
		reader := pipes.dial(t, 1)
		heights, gaps := readHeights(t, reader, 1+2*testRingBlocks)

		require.Len(t, gaps, 1)
		require.Equal(t, int64(1), gaps[0].FromHeight)
		require.Equal(t, int64(2*testRingBlocks), gaps[0].ToHeight)
		require.Equal(t, int64(2*testRingBlocks+1), heights[0])
		require.NoError(t, reader.Close())
		stop()
	})
}

// Test flow:
// 1. Connect a reader, read a frame, and close its side.
// 2. The server frees the single reader slot: a second reader connects and receives the same ring content.
func TestServerAcceptsANewReaderAfterTheFirstLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ring := newTestRing(t, testRingBlocks)
		listener := NewListener(ring, testAppVersion)
		pushBlocks(t, listener, 1, 2)
		pipes, stop := serveInBubble(t, ring)

		first := pipes.dial(t, 1)
		heights, _ := readHeights(t, first, 2)
		require.Equal(t, []int64{1}, heights)
		require.NoError(t, first.Close())

		second := pipes.dial(t, 1)
		heights, _ = readHeights(t, second, 4)
		require.Equal(t, []int64{1, 2}, heights)
		require.NoError(t, second.Close())
		stop()
	})
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("", "stream")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(directory)) })
	return directory
}

// Test flow:
// 1. Leave a socket file from an earlier run at the socket path and start the server: the stale socket is replaced and the new one has mode 0600.
// 2. A reader connects over the real unix socket and receives the block that is in the ring.
// 3. Close removes the socket file.
func TestServerStartReplacesAStaleSocketAndCloseRemovesIt(t *testing.T) {
	path := filepath.Join(shortSocketDir(t), SocketFileName)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	require.NoError(t, err)
	stale.SetUnlinkOnClose(false)
	require.NoError(t, stale.Close())
	require.FileExists(t, path)

	ring := newTestRing(t, testRingBlocks)
	pushBlocks(t, NewListener(ring, testAppVersion), 1, 1)
	server := NewServer(ring, path, log.NewNopLogger())
	require.NoError(t, server.Start())

	info, err := os.Lstat(path)
	require.NoError(t, err)
	require.Equal(t, os.ModeSocket|socketPermissions, info.Mode())

	reader, err := net.Dial("unix", path)
	require.NoError(t, err)
	require.NoError(t, WriteResumeRequest(reader, &streamv1.ResumeRequest{FromHeight: ResumeFromOldest}))
	heights, _ := readHeights(t, reader, 2)
	require.Equal(t, []int64{1}, heights)
	require.NoError(t, reader.Close())

	server.Close()
	require.NoFileExists(t, path)
}

// Test flow:
// 1. Put a regular file at the socket path and start the server.
// 2. Start refuses with an error and leaves the file in place.
func TestServerStartRefusesToReplaceARegularFile(t *testing.T) {
	path := filepath.Join(shortSocketDir(t), SocketFileName)
	require.NoError(t, os.WriteFile(path, []byte("keep"), 0o600))

	server := NewServer(newTestRing(t, testRingBlocks), path, log.NewNopLogger())
	require.ErrorContains(t, server.Start(), "is not a socket")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "keep", string(content))
}

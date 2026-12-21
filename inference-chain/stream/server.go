package stream

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cosmossdk.io/log/v2"

	"github.com/productscience/inference/stream/streamv1"
)

// SocketFileName is the unix socket of the publisher inside the data directory of the home.
const SocketFileName = "stream.sock"

// WriteTimeout is how long one frame may take to reach the reader before the connection is dropped, so a stalled reader does not hold the only slot.
const WriteTimeout = 10 * time.Second

// ResumeRequestTimeout is how long a connected reader has to send its resume request.
const ResumeRequestTimeout = 5 * time.Second

const socketPermissions os.FileMode = 0o600

// Server serves the frames of a ring to one reader at a time over a unix socket.
type Server struct {
	ring   *Ring
	path   string
	logger log.Logger

	context context.Context
	cancel  context.CancelFunc
	serving sync.WaitGroup
}

// SocketPath is the socket of the publisher of the node with the given home directory.
func SocketPath(home string) string {
	return filepath.Join(home, "data", SocketFileName)
}

// NewServer returns a server that listens on path once started.
func NewServer(ring *Ring, path string, logger log.Logger) *Server {
	serverContext, cancel := context.WithCancel(context.Background())
	return &Server{ring: ring, path: path, logger: logger, context: serverContext, cancel: cancel}
}

// Start listens on the unix socket, replacing a socket file left by an earlier run, and serves in the background until Close.
func (server *Server) Start() error {
	if err := removeStaleSocket(server.path); err != nil {
		return err
	}
	listener, err := net.Listen("unix", server.path)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", server.path, err)
	}
	if err := os.Chmod(server.path, socketPermissions); err != nil {
		return errors.Join(fmt.Errorf("set permissions of %s: %w", server.path, err), listener.Close())
	}
	server.serving.Add(1)
	go func() {
		defer server.serving.Done()
		if err := server.Serve(listener); err != nil {
			server.logger.Error("stream server stopped", "err", err)
		}
	}()
	return nil
}

// Close stops accepting, drops the connected reader and waits for the serving goroutine.
func (server *Server) Close() {
	server.cancel()
	server.serving.Wait()
}

// Serve accepts readers one at a time on listener until Close, and returns nil after a Close.
func (server *Server) Serve(listener net.Listener) error {
	stopped := context.AfterFunc(server.context, func() { _ = listener.Close() })
	defer stopped()
	for {
		connection, err := listener.Accept()
		if err != nil {
			if server.context.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		server.serveConnection(connection)
	}
}

func (server *Server) serveConnection(connection net.Conn) {
	defer func() { _ = connection.Close() }()
	if err := connection.SetReadDeadline(time.Now().Add(ResumeRequestTimeout)); err != nil {
		server.logger.Error("stream reader rejected", "err", err)
		return
	}
	request, err := ReadResumeRequest(connection)
	if err != nil {
		server.logger.Error("stream reader sent no resume request", "err", err)
		return
	}
	if request.FromHeight < 0 {
		server.logger.Error("stream reader asked for a negative height", "from_height", request.FromHeight)
		return
	}
	if err := connection.SetReadDeadline(time.Time{}); err != nil {
		server.logger.Error("stream reader rejected", "err", err)
		return
	}
	readerContext, readerGone := context.WithCancel(server.context)
	defer readerGone()
	closeOnCancel := context.AfterFunc(readerContext, func() { _ = connection.Close() })
	defer closeOnCancel()
	go func() {
		// The reader sends nothing after its request, so any read result means it went away.
		_, _ = connection.Read(make([]byte, 1))
		readerGone()
	}()
	server.logger.Info("stream reader connected", "from_height", request.FromHeight)
	if err := server.sendFrames(readerContext, connection, request.FromHeight); err != nil {
		server.logger.Info("stream reader dropped", "err", err)
	}
}

func (server *Server) sendFrames(readerContext context.Context, connection net.Conn, cursor int64) error {
	for readerContext.Err() == nil {
		frames, next, found := server.ring.Next(cursor)
		if !found {
			select {
			case <-server.ring.Notify():
				continue
			case <-readerContext.Done():
				return nil
			}
		}
		for _, frame := range frames {
			if err := writeWithin(connection, frame); err != nil {
				return err
			}
		}
		cursor = next
	}
	return nil
}

func writeWithin(connection net.Conn, frame *streamv1.Frame) error {
	if err := connection.SetWriteDeadline(time.Now().Add(WriteTimeout)); err != nil {
		return fmt.Errorf("set write deadline: %w", err)
	}
	return WriteFrame(connection, frame)
}

// removeStaleSocket deletes path when it is a socket file and refuses to touch anything else.
func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket", path)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove stale socket %s: %w", path, err)
	}
	return nil
}

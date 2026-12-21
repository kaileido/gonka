// Package ingest reads the frames of the node's stream socket into the store and resumes by height after a reconnect.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/productscience/inference/stream"
	"github.com/productscience/inference/stream/streamv1"

	"readd/store"
)

// DefaultReconnectDelay is how long the reader waits before it dials the socket again.
const DefaultReconnectDelay = 2 * time.Second

// Clock is the time source of the reconnect wait.
type Clock interface {
	After(delay time.Duration) <-chan time.Time
}

// Dialer opens one connection to the stream socket.
type Dialer func(ctx context.Context) (net.Conn, error)

// UnixDialer dials the unix socket at path.
func UnixDialer(path string) Dialer {
	return func(ctx context.Context) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", path)
	}
}

// Reader is the one reader of the node's stream socket.
type Reader struct {
	Store          *store.Store
	Dial           Dialer
	Clock          Clock
	ReconnectDelay time.Duration
	Publish        func(store.Entry)
	Logger         *slog.Logger
}

// Run reads frames until ctx ends, dialing again after every failure.
func (reader *Reader) Run(ctx context.Context) error {
	for {
		err := reader.readOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		reader.Logger.Warn("stream connection ended", "err", err, "retry_in", reader.ReconnectDelay)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-reader.Clock.After(reader.ReconnectDelay):
		}
	}
}

func (reader *Reader) readOnce(ctx context.Context) error {
	cursor, err := reader.Store.Cursor()
	if err != nil {
		return err
	}
	from := stream.ResumeFromOldest
	if cursor > 0 {
		from = cursor + 1
	}
	connection, err := reader.Dial(ctx)
	if err != nil {
		return fmt.Errorf("dial stream socket: %w", err)
	}
	defer func() { _ = connection.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	if err := stream.WriteResumeRequest(connection, &streamv1.ResumeRequest{FromHeight: from}); err != nil {
		return err
	}
	var pending *streamv1.BlockFrame
	for {
		frame, err := stream.ReadFrame(connection)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("socket closed by the node: %w", err)
			}
			return err
		}
		if pending, err = reader.handle(frame, pending); err != nil {
			return err
		}
	}
}

func (reader *Reader) handle(frame *streamv1.Frame, pending *streamv1.BlockFrame) (*streamv1.BlockFrame, error) {
	switch body := frame.Body.(type) {
	case *streamv1.Frame_Block:
		return body.Block, nil
	case *streamv1.Frame_Commit:
		if pending == nil || pending.Height != body.Commit.Height {
			return nil, fmt.Errorf("commit frame of height %d has no block frame before it", body.Commit.Height)
		}
		if err := reader.Store.WriteBlock(pending, body.Commit); err != nil {
			return nil, err
		}
		reader.Publish(store.Entry{Block: pending, Commit: body.Commit})
		return nil, nil
	case *streamv1.Frame_Gap:
		if err := reader.Store.WriteGap(body.Gap); err != nil {
			return nil, err
		}
		reader.Publish(store.Entry{Gap: body.Gap})
		return pending, nil
	default:
		return nil, errors.New("frame has no body")
	}
}

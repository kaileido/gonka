// Package testmonitor runs a freshness.Monitor on a node height and a clock that the test drives.
package testmonitor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"readd/freshness"
	"readd/store"
)

// handshakeBound fails a test whose monitor stopped polling; a passing test never waits for it.
const handshakeBound = 3 * time.Second

// Driver owns the node and the clock of a running Monitor.
type Driver struct {
	Monitor *freshness.Monitor

	t      testing.TB
	waits  chan struct{}
	fire   chan time.Time
	height int64
	err    error
}

// Start runs a Monitor over the indexes of held and returns after its first read, which answers height or err.
func Start(t testing.TB, held *store.Store, maxLag, height int64, err error, indexes ...string) *Driver {
	t.Helper()
	driver := &Driver{t: t, waits: make(chan struct{}), fire: make(chan time.Time), height: height, err: err}
	driver.Monitor = &freshness.Monitor{Node: driver, Clock: driver, Store: held, Indexes: indexes, MaxLag: maxLag, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		driver.Monitor.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(handshakeBound):
			t.Error("waited for the monitor to stop")
		}
	})
	driver.awaitRead()
	return driver
}

// Read makes the node answer height or err and returns after the monitor read it.
func (driver *Driver) Read(height int64, err error) {
	driver.t.Helper()
	driver.height, driver.err = height, err
	select {
	case driver.fire <- time.Time{}:
	case <-time.After(handshakeBound):
		driver.t.Fatal("waited for the monitor to take the clock tick")
	}
	driver.awaitRead()
}

func (driver *Driver) awaitRead() {
	driver.t.Helper()
	select {
	case <-driver.waits:
	case <-time.After(handshakeBound):
		driver.t.Fatal("waited for the monitor to finish reading the node height")
	}
}

// Height implements freshness.Node; a read without a deadline fails, so it never counts.
func (driver *Driver) Height(ctx context.Context) (int64, error) {
	if _, bounded := ctx.Deadline(); !bounded {
		return 0, errors.New("height read without a deadline")
	}
	return driver.height, driver.err
}

// After implements freshness.Clock.
func (driver *Driver) After(time.Duration) <-chan time.Time {
	driver.waits <- struct{}{}
	return driver.fire
}

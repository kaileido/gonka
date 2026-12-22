// Package freshness refuses index answers that are too far behind the node's latest height.
package freshness

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"readd/store"
)

const (
	// DefaultMaxLag is about half a minute of blocks, well above normal stream delay and one reconnect.
	DefaultMaxLag int64 = 5
	pollInterval        = time.Second
	// pollTimeout keeps a hung call from holding the known height for the node client's whole timeout.
	pollTimeout = 2 * time.Second
)

var lagDescription = prometheus.NewDesc("readd_index_lag_heights", "Heights the index is behind the node's latest height.", []string{"index"}, nil)

// Node tells its latest committed height.
type Node interface {
	Height(ctx context.Context) (int64, error)
}

// Clock is the time source of the wait between polls.
type Clock interface {
	After(delay time.Duration) <-chan time.Time
}

// Monitor holds the last node height it read and judges index heights against it; it is also the collector of the lag of each of Indexes.
type Monitor struct {
	Node    Node
	Clock   Clock
	Store   *store.Store
	Indexes []string
	// MaxLag is the most heights an index may be behind and still answer.
	MaxLag int64
	Logger *slog.Logger

	nodeHeight atomic.Int64
}

var _ prometheus.Collector = (*Monitor)(nil)

// Run reads the node height now and then every poll interval until ctx ends; a failed read keeps the last height.
func (monitor *Monitor) Run(ctx context.Context) {
	failing := false
	for {
		err := monitor.poll(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !failing:
			monitor.Logger.Warn("node height unreadable, keeping the last one", "height", monitor.nodeHeight.Load(), "err", err)
		case err == nil && failing:
			monitor.Logger.Info("node height readable again", "height", monitor.nodeHeight.Load())
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-monitor.Clock.After(pollInterval):
		}
	}
}

func (monitor *Monitor) poll(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	height, err := monitor.Node.Height(ctx)
	if err != nil {
		return err
	}
	if height <= 0 {
		return fmt.Errorf("node reports height %d", height)
	}
	monitor.nodeHeight.Store(height)
	return nil
}

// Check returns an error if the index at indexHeight must not answer: it is more than MaxLag behind the node, or no node height was ever read.
func (monitor *Monitor) Check(name string, indexHeight int64) error {
	nodeHeight := monitor.nodeHeight.Load()
	if nodeHeight == 0 {
		return fmt.Errorf("%s index at height %d: the node height is not known yet", name, indexHeight)
	}
	if lag := nodeHeight - indexHeight; lag > monitor.MaxLag {
		return fmt.Errorf("%s index at height %d is %d heights behind node height %d, the limit is %d", name, indexHeight, lag, nodeHeight, monitor.MaxLag)
	}
	return nil
}

// Describe implements prometheus.Collector.
func (monitor *Monitor) Describe(descriptions chan<- *prometheus.Desc) {
	descriptions <- lagDescription
}

// Collect implements prometheus.Collector; an index that is not ready, or an unknown node height, has no sample.
func (monitor *Monitor) Collect(samples chan<- prometheus.Metric) {
	nodeHeight := monitor.nodeHeight.Load()
	if nodeHeight == 0 {
		return
	}
	for _, name := range monitor.Indexes {
		view, err := monitor.Store.View(name)
		if errors.Is(err, store.ErrIndexNotReady) {
			continue
		}
		if err != nil {
			monitor.Logger.Warn("read index height for metrics", "index", name, "err", err)
			continue
		}
		indexHeight := view.Height
		if err := view.Close(); err != nil {
			monitor.Logger.Warn("close index view", "index", name, "err", err)
		}
		samples <- prometheus.MustNewConstMetric(lagDescription, prometheus.GaugeValue, float64(max(0, nodeHeight-indexHeight)), name)
	}
}

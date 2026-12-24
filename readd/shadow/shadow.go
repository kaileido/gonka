// Package shadow compares a sample of the answers readd served with the node's answers at the same height.
package shadow

import (
	"bytes"
	"context"
	"log/slog"
	"math/rand/v2"

	"github.com/prometheus/client_golang/prometheus"
)

// queueEntries bounds the answers waiting for the one worker; a sample beyond it is counted as dropped.
const queueEntries = 64

const (
	resultMatch    = "match"
	resultMismatch = "mismatch"
	resultError    = "error"
	resultDropped  = "dropped"
)

// Node answers a module query at a height.
type Node interface {
	Query(ctx context.Context, path string, request []byte, height int64) ([]byte, error)
}

type message interface{ Marshal() ([]byte, error) }

type sample struct {
	method            string
	request, response message
	height            int64
}

// Shadow samples served answers; a nil Shadow samples nothing.
type Shadow struct {
	node    Node
	rate    float64
	queue   chan sample
	results *prometheus.CounterVec
	logger  *slog.Logger
}

// New returns a Shadow that samples the fraction rate of answers, from 0 to 1, and counts the outcomes in registry.
func New(node Node, rate float64, registry prometheus.Registerer, logger *slog.Logger) *Shadow {
	results := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "readd_shadow_total", Help: "Sampled answers compared with the node at the same height, by outcome."}, []string{"method", "result"})
	registry.MustRegister(results)
	return &Shadow{node: node, rate: rate, queue: make(chan sample, queueEntries), results: results, logger: logger}
}

// Offer queues the answer of method at height for comparison if it is sampled, without blocking; request and response must not change afterwards.
func (shadow *Shadow) Offer(method string, request, response message, height int64) {
	if shadow == nil || rand.Float64() >= shadow.rate { //nolint:gosec // sampling needs no secrecy
		return
	}
	select {
	case shadow.queue <- sample{method: method, request: request, response: response, height: height}:
	default:
		shadow.results.WithLabelValues(method, resultDropped).Inc()
	}
}

// Run compares queued answers one at a time until ctx ends.
func (shadow *Shadow) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case queued := <-shadow.queue:
			shadow.compare(ctx, queued)
		}
	}
}

func (shadow *Shadow) compare(ctx context.Context, queued sample) {
	result := resultMatch
	defer func() { shadow.results.WithLabelValues(queued.method, result).Inc() }()
	request, requestErr := queued.request.Marshal()
	served, responseErr := queued.response.Marshal()
	if requestErr != nil || responseErr != nil {
		result = resultError
		shadow.logger.Warn("shadow marshal failed", "method", queued.method, "request_err", requestErr, "response_err", responseErr)
		return
	}
	node, err := shadow.node.Query(ctx, queued.method, request, queued.height)
	switch {
	case err != nil:
		result = resultError
		shadow.logger.Warn("shadow query failed", "method", queued.method, "height", queued.height, "err", err)
	case !bytes.Equal(node, served):
		result = resultMismatch
		shadow.logger.Error("shadow mismatch", "method", queued.method, "height", queued.height, "request", request, "index_bytes", len(served), "node_bytes", len(node))
	}
}

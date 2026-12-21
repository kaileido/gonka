package shadow

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

const method = "/cosmos.feegrant.v1beta1.Query/AllowancesByGranter"

type bytesMessage string

func (message bytesMessage) Marshal() ([]byte, error) { return []byte(message), nil }

// scriptedNode answers "node" at height 7 and an error at any other height.
type scriptedNode struct{ t *testing.T }

func (node scriptedNode) Query(_ context.Context, path string, request []byte, height int64) ([]byte, error) {
	require.Equal(node.t, method, path)
	require.Equal(node.t, "request", string(request))
	if height != 7 {
		return nil, errors.New("height pruned")
	}
	return []byte("node"), nil
}

func newShadow(t *testing.T, rate float64) *Shadow {
	t.Helper()
	return New(scriptedNode{t}, rate, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
}

func count(shadow *Shadow, result string) float64 {
	return testutil.ToFloat64(shadow.results.WithLabelValues(method, result))
}

// Test flow:
// 1. Sample every answer: one equal to the node's, one different and one at a height the node no longer holds.
// 2. Let the worker step compare each.
// 3. Expect one match, one mismatch and one error.
func TestCompareCountsEachOutcome(t *testing.T) {
	shadow := newShadow(t, 1)
	shadow.Offer(method, bytesMessage("request"), bytesMessage("node"), 7)
	shadow.Offer(method, bytesMessage("request"), bytesMessage("index"), 7)
	shadow.Offer(method, bytesMessage("request"), bytesMessage("node"), 6)

	for len(shadow.queue) > 0 {
		shadow.compare(t.Context(), <-shadow.queue)
	}

	for _, result := range []string{resultMatch, resultMismatch, resultError} {
		require.InDelta(t, 1, count(shadow, result), 0, result)
	}
}

// Test flow:
// 1. Offer answers at rate 0, on a nil Shadow, and at rate 1 past the queue bound with no worker running.
// 2. Expect nothing queued at rate 0.
// 3. Expect a full queue at rate 1 and the excess counted as dropped without blocking.
func TestOfferIsSampledAndBounded(t *testing.T) {
	off := newShadow(t, 0)
	var absent *Shadow
	for range 100 {
		off.Offer(method, bytesMessage("request"), bytesMessage("node"), 7)
		absent.Offer(method, bytesMessage("request"), bytesMessage("node"), 7)
	}
	require.Empty(t, off.queue)

	full := newShadow(t, 1)
	for range queueEntries + 3 {
		full.Offer(method, bytesMessage("request"), bytesMessage("node"), 7)
	}
	require.Len(t, full.queue, queueEntries)
	require.InDelta(t, 3, count(full, resultDropped), 0)
}

package freshness_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"readd/index"
	"readd/internal/testmonitor"
	"readd/store"
)

// Test flow:
// 1. Open a store with one index complete at height 10 and one that is not ready, while the node height is unknown.
// 2. Collect the metrics, then again after the node reads 14 and after it reads 8.
// 3. Expect no sample while the node height is unknown, then lag 4 and lag 0 for the ready index only.
func TestLagMetricPerReadyIndex(t *testing.T) {
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.Feegrant, index.EpochSummaries}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, held.Close()) })
	require.NoError(t, held.ResetIndex(index.Feegrant))
	require.NoError(t, held.CompleteIndex(index.Feegrant, 10, store.DialectCollections))
	node := testmonitor.Start(t, held, 3, 0, errors.New("node is down"), index.Feegrant.Name, index.EpochSummaries.Name)
	lagOfFeegrant := func(lag string) string {
		return "# HELP readd_index_lag_heights Heights the index is behind the node's latest height.\n# TYPE readd_index_lag_heights gauge\nreadd_index_lag_heights{index=\"" + index.Feegrant.Name + "\"} " + lag + "\n"
	}

	require.Zero(t, testutil.CollectAndCount(node.Monitor))
	node.Read(14, nil)
	require.NoError(t, testutil.CollectAndCompare(node.Monitor, strings.NewReader(lagOfFeegrant("4"))))
	node.Read(8, nil)
	require.NoError(t, testutil.CollectAndCompare(node.Monitor, strings.NewReader(lagOfFeegrant("0"))))
}

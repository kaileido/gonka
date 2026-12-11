package poc

import (
	"context"
	"fmt"
	"testing"

	"decentralized-api/chainphase"
	"decentralized-api/cosmosclient"
	"decentralized-api/cosmosclient/tx_manager"
	"decentralized-api/poc/artifacts"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

type finalWindowSubmission struct {
	height  int64
	timeout uint64
	entries []*types.PoCV2CommitEntry
}

type finalWindowRecorder struct {
	cosmosclient.MockCosmosMessageClient
	worker      *CommitWorker
	submissions []finalWindowSubmission
	failures    map[string]error
	refreshes   int
	prev        map[string]uint32
}

func (r *finalWindowRecorder) SubmitPoCV2StoreCommitWithTimeout(msg *types.MsgPoCV2StoreCommit, timeout uint64) error {
	r.submissions = append(r.submissions, finalWindowSubmission{r.worker.blockHeight, timeout, msg.Entries})
	return r.failures[msg.Entries[0].ModelId]
}
func (r *finalWindowRecorder) SubmitMLNodeWeightDistribution(*types.MsgMLNodeWeightDistribution) error {
	return nil
}

func (r *finalWindowRecorder) RefreshFeeTree(context.Context) error      { r.refreshes++; return nil }
func (r *finalWindowRecorder) SetStoreCommitPrev(prev map[string]uint32) { r.prev = prev }

func newFinalWindowWorker(t *testing.T, height int64) (*CommitWorker, *finalWindowRecorder, *commitWorkerQueryServer) {
	t.Helper()
	store := artifacts.NewManagedArtifactStore(t.TempDir(), 5)
	t.Cleanup(func() { store.Close() })
	store.ActivateStage(100)
	for _, model := range []string{"model-a", "model-b"} {
		a, err := store.GetOrCreateStore(100, model)
		require.NoError(t, err)
		require.NoError(t, a.AddWithNode(1, []byte("vec"), "node-1"))
		require.NoError(t, a.Flush())
	}
	server := &commitWorkerQueryServer{commitCounts: map[string]uint32{}, failModels: map[string]bool{}}
	client, cleanup := newCommitWorkerQueryClient(t, server)
	t.Cleanup(cleanup)
	recorder := &finalWindowRecorder{failures: map[string]error{}}
	recorder.On("NewInferenceQueryClient").Return(client)
	worker := &CommitWorker{store: store, recorder: recorder, tracker: &chainphase.ChainPhaseTracker{}, participantAddress: "participant_addr"}
	setFinalWindowHeight(worker.tracker, height)
	recorder.worker = worker
	return worker, recorder, server
}

func setFinalWindowHeight(tracker *chainphase.ChainPhaseTracker, height int64) {
	epoch := &types.Epoch{Index: 1, PocStartBlockHeight: 100}
	params := &types.EpochParams{
		EpochLength:           1000,
		PocStageDuration:      100,
		PocExchangeDuration:   50,
		PocValidationDelay:    51,
		PocValidationDuration: 100,
	}
	tracker.Update(chainphase.BlockInfo{Height: height, Hash: fmt.Sprintf("h-%d", height)}, epoch, params, true, nil)
}

// Test flow:
// 1. At 246 both models go out in one batch.
// 2. At 247 the chain confirms both and the stores grow, so each model goes out alone with the deadline as timeout.
// 3. At 248 and 249 those commits are still in flight, so nothing is sent, and every query is pinned to its block.
// 4. At the deadline nothing is sent.
func TestCommitWorker_FinalWindowSplitsBatchAndWaitsForInFlightCommits(t *testing.T) {
	w, r, q := newFinalWindowWorker(t, 246)
	w.tick()
	require.Len(t, r.submissions, 1)
	require.Len(t, r.submissions[0].entries, 2)
	require.Equal(t, uint64(249), r.submissions[0].timeout)
	q.commitCounts["100|participant_addr|model-a"] = 1
	q.commitCounts["100|participant_addr|model-b"] = 1
	growFinalWindowModels(t, w, 2)
	setFinalWindowHeight(w.tracker, 247)
	w.tick()
	require.Len(t, r.submissions, 3)
	for _, sub := range r.submissions[1:] {
		require.Len(t, sub.entries, 1)
		require.Equal(t, int64(247), sub.height)
		require.Equal(t, uint64(250), sub.timeout)
		require.Equal(t, uint32(2), sub.entries[0].Count)
	}
	for h := int64(248); h <= 249; h++ {
		q.queryHeights = nil
		growFinalWindowModels(t, w, uint32(h-245))
		setFinalWindowHeight(w.tracker, h)
		w.tick()
		require.Len(t, r.submissions, 3, "the commit from 247 is still in flight")
		require.NotEmpty(t, q.queryHeights)
		for _, queryHeight := range q.queryHeights {
			require.Equal(t, fmt.Sprint(h), queryHeight)
		}
	}
	setFinalWindowHeight(w.tracker, 250)
	w.tick()
	require.Len(t, r.submissions, 3)
}

func TestCommitWorker_FinalWindowFailuresDoNotBlockOtherModels(t *testing.T) {
	for _, tc := range []struct {
		name       string
		queryFails bool
		err        error
	}{
		{"query", true, nil},
		{"transient", false, fmt.Errorf("connection lost")},
		{"fee", false, tx_manager.ErrTxCheckTxInsufficientFee},
		{"permanent", false, tx_manager.ErrTxCheckTxFail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, r, q := newFinalWindowWorker(t, 247)
			q.failModels["model-a"] = tc.queryFails
			r.failures["model-a"] = tc.err
			w.tick()
			b := commitKey{100, "model-b"}
			require.Equal(t, int64(247), w.pending[b].submittedHeight)
			require.Equal(t, uint64(250), w.pending[b].timeoutHeight)
			require.Equal(t, "model-b", r.submissions[len(r.submissions)-1].entries[0].ModelId)
			before := len(r.submissions)
			w.tick()
			require.Len(t, r.submissions, before)
			if tc.name == "fee" {
				require.Equal(t, 1, r.refreshes)
			}
		})
	}
}

// Test flow:
// 1. At 247 both models send count 1, then model-a grows to count 2.
// 2. At 248 the chain shows count 1, so model-a sends count 2 with count 1 as the confirmed previous count.
// 3. At 249 the chain still shows count 1, so count 2 stays pending and nothing is sent.
func TestCommitWorker_FinalWindowOlderConfirmationKeepsNewerPending(t *testing.T) {
	w, r, q := newFinalWindowWorker(t, 247)
	w.tick()
	a, err := w.store.GetOrCreateStore(100, "model-a")
	require.NoError(t, err)
	require.NoError(t, a.AddWithNode(2, []byte("vec2"), "node-1"))
	require.NoError(t, a.Flush())
	q.commitCounts["100|participant_addr|model-a"] = 1
	q.commitCounts["100|participant_addr|model-b"] = 1
	before := len(r.submissions)
	setFinalWindowHeight(w.tracker, 248)
	w.tick()
	key := commitKey{100, "model-a"}
	require.Len(t, r.submissions, before+1)
	require.Equal(t, "model-a", r.submissions[before].entries[0].ModelId)
	require.Equal(t, uint32(2), r.submissions[before].entries[0].Count)
	require.Equal(t, uint32(1), r.prev["model-a"])
	require.Equal(t, uint32(2), w.pending[key].state.count)
	setFinalWindowHeight(w.tracker, 249)
	w.tick()
	require.Len(t, r.submissions, before+1)
	require.Equal(t, uint32(1), w.lastCommitted[key].count)
	require.Equal(t, uint32(2), w.pending[key].state.count)
}

func TestCommitWorker_NormalPendingModelDoesNotBlockNewModel(t *testing.T) {
	w, r, q := newFinalWindowWorker(t, 110)
	w.tick()
	q.commitCounts["100|participant_addr|model-b"] = 1
	b, err := w.store.GetOrCreateStore(100, "model-b")
	require.NoError(t, err)
	require.NoError(t, b.AddWithNode(2, []byte("vec2"), "node-1"))
	require.NoError(t, b.Flush())
	setFinalWindowHeight(w.tracker, 111)
	w.tick()
	require.Len(t, r.submissions, 2)
	require.Len(t, r.submissions[1].entries, 1)
	require.Equal(t, "model-b", r.submissions[1].entries[0].ModelId)
	require.Equal(t, uint32(2), r.submissions[1].entries[0].Count)
	require.Equal(t, int64(110), w.pending[commitKey{100, "model-a"}].submittedHeight)
}

// Test flow:
// 1. At 247 model-a's query fails, so only model-b sends; once the query works model-a sends, and a repeat tick in the same block sends nothing.
// 2. At 248 both models have a newer count, but only model-b's previous commit is confirmed, so only model-b sends.
func TestCommitWorker_FinalWindowAdmissionLimitIsPerModel(t *testing.T) {
	w, r, q := newFinalWindowWorker(t, 247)
	q.failModels["model-a"] = true
	w.tick()
	require.Len(t, r.submissions, 1)
	require.Equal(t, "model-b", r.submissions[0].entries[0].ModelId)
	b, err := w.store.GetOrCreateStore(100, "model-b")
	require.NoError(t, err)
	require.NoError(t, b.AddWithNode(2, []byte("vec2"), "node-1"))
	require.NoError(t, b.Flush())
	q.failModels["model-a"] = false
	w.tick()
	require.Len(t, r.submissions, 2)
	require.Equal(t, "model-a", r.submissions[1].entries[0].ModelId)
	w.tick()
	require.Len(t, r.submissions, 2)
	growFinalWindowModels(t, w, 2)
	q.commitCounts["100|participant_addr|model-b"] = 1
	setFinalWindowHeight(w.tracker, 248)
	w.tick()
	require.Len(t, r.submissions, 3, "model-a's commit from 247 is still in flight")
	require.Equal(t, "model-b", r.submissions[2].entries[0].ModelId)
	require.Equal(t, uint32(2), w.pending[commitKey{100, "model-b"}].state.count)
}

type scheduledCommit struct {
	sentAt  int64
	lands   int64
	timeout uint64
	entry   *types.PoCV2CommitEntry
}

type commitChain struct {
	recorder *finalWindowRecorder
	server   *commitWorkerQueryServer
	late     map[int64]int64
	seen     int
	queue    []scheduledCommit
	counts   map[string]uint32
	rejected int
	expired  int
}

func (c *commitChain) mine(block int64) {
	for ; c.seen < len(c.recorder.submissions); c.seen++ {
		sub := c.recorder.submissions[c.seen]
		for _, entry := range sub.entries {
			c.queue = append(c.queue, scheduledCommit{sub.height, sub.height + 1 + c.late[sub.height], sub.timeout, entry})
		}
	}
	committed := map[string]bool{}
	rest := c.queue[:0]
	for _, tx := range c.queue {
		switch {
		case tx.lands != block:
			rest = append(rest, tx)
		case uint64(block) > tx.timeout:
			c.expired++
		case committed[tx.entry.ModelId] || tx.entry.Count <= c.counts[tx.entry.ModelId]:
			c.rejected++
		default:
			committed[tx.entry.ModelId] = true
			c.counts[tx.entry.ModelId] = tx.entry.Count
			c.server.commitCounts["100|participant_addr|"+tx.entry.ModelId] = tx.entry.Count
		}
	}
	c.queue = rest
}

func growFinalWindowModels(t *testing.T, w *CommitWorker, count uint32) {
	t.Helper()
	for _, model := range []string{"model-a", "model-b"} {
		s, err := w.store.GetOrCreateStore(100, model)
		require.NoError(t, err)
		current, _ := s.GetFlushedRoot()
		for n := current + 1; n <= count; n++ {
			require.NoError(t, s.AddWithNode(int32(n), []byte(fmt.Sprint(n)), "node-1"))
		}
		require.NoError(t, s.Flush())
	}
}

// Test flow:
// 1. A commit goes out after every block from 246 on, with count h-245, and the deadline is block 250.
// 2. A fake chain lands each one in the next block, or later when the case delays it, keeps one commit per model per block and drops a commit past its timeout.
// 3. No commit is rejected as a second one in its block, and the stage never ends below the count of the commit sent after block 248.
func TestCommitWorker_FinalWindowLateCommitNeverSharesABlock(t *testing.T) {
	for _, tc := range []struct {
		name string
		late map[int64]int64
	}{
		{"on time", nil},
		{"commit after 246 lands in 248", map[int64]int64{246: 1}},
		{"commit after 248 lands in 250", map[int64]int64{248: 1}},
		{"commits after 248 and 249 both miss their next block", map[int64]int64{248: 1, 249: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, r, q := newFinalWindowWorker(t, 246)
			chain := &commitChain{recorder: r, server: q, late: tc.late, counts: map[string]uint32{}}
			for h := int64(246); h <= 249; h++ {
				growFinalWindowModels(t, w, uint32(h-245))
				chain.mine(h)
				setFinalWindowHeight(w.tracker, h)
				w.tick()
			}
			chain.mine(250)
			chain.mine(251)
			t.Logf("final count a=%d b=%d rejected=%d expired=%d", chain.counts["model-a"], chain.counts["model-b"], chain.rejected, chain.expired)
			require.Zero(t, chain.rejected, "a second commit landed in the block of the first")
			for _, model := range []string{"model-a", "model-b"} {
				require.GreaterOrEqual(t, chain.counts[model], uint32(3), model)
			}
		})
	}
}

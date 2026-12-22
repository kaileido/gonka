package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdkquery "github.com/cosmos/cosmos-sdk/types/query"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/index"
	"readd/internal/nodefixtures"
	"readd/store"
)

// fakeNode answers the bootstrap's queries from grant writes; accounts and grants page one at a time.
type fakeNode struct {
	t        *testing.T
	height   int64
	accounts []*codectypes.Any
	grants   map[string][]*feegrant.Grant
	// summaries page one at a time too.
	summaries []inferencetypes.EpochPerformanceSummary
	// onHeight runs before each height answer; its error is the answer.
	onHeight func() error
	// onQuery runs before each answer; its error is the answer.
	onQuery func(path string) error
}

func newFakeNode(t *testing.T, height int64, writes ...*streamv1.StoreWrite) *fakeNode {
	t.Helper()
	node := &fakeNode{t: t, height: height, grants: map[string][]*feegrant.Grant{}, onHeight: func() error { return nil }, onQuery: func(string) error { return nil }}
	for _, write := range writes {
		grant := &feegrant.Grant{}
		require.NoError(t, grant.Unmarshal(write.Value))
		if node.grants[grant.Grantee] == nil {
			account, err := codectypes.NewAnyWithValue(&authtypes.BaseAccount{Address: grant.Grantee})
			require.NoError(t, err)
			node.accounts = append(node.accounts, account)
		}
		node.grants[grant.Grantee] = append(node.grants[grant.Grantee], grant)
	}
	return node
}

func (node *fakeNode) Height(context.Context) (int64, error) { return node.height, node.onHeight() }

func page(total int, request *sdkquery.PageRequest) (int, *sdkquery.PageResponse) {
	position := 0
	if len(request.Key) > 0 {
		position = int(request.Key[0])
	}
	response := &sdkquery.PageResponse{}
	if position+1 < total {
		response.NextKey = []byte{byte(position + 1)}
	}
	return position, response
}

func (node *fakeNode) Query(_ context.Context, path string, request []byte, height int64) ([]byte, error) {
	require.Equal(node.t, node.height, height)
	if err := node.onQuery(path); err != nil {
		return nil, err
	}
	switch path {
	case nodeInfoPath:
		return (&cmtservice.GetNodeInfoResponse{ApplicationVersion: &cmtservice.VersionInfo{CosmosSdkVersion: "v0.53.3-ps23"}}).Marshal()
	case accountsPath:
		query := &authtypes.QueryAccountsRequest{}
		require.NoError(node.t, query.Unmarshal(request))
		position, pagination := page(len(node.accounts), query.Pagination)
		return (&authtypes.QueryAccountsResponse{Accounts: node.accounts[position : position+1], Pagination: pagination}).Marshal()
	case allowancesPath:
		query := &feegrant.QueryAllowancesRequest{}
		require.NoError(node.t, query.Unmarshal(request))
		grants := node.grants[query.Grantee]
		position, pagination := page(len(grants), query.Pagination)
		return (&feegrant.QueryAllowancesResponse{Allowances: grants[position:min(position+1, len(grants))], Pagination: pagination}).Marshal()
	case epochSummariesPath:
		query := &inferencetypes.QueryAllEpochPerformanceSummaryRequest{}
		require.NoError(node.t, query.Unmarshal(request))
		position, pagination := page(len(node.summaries), query.Pagination)
		return (&inferencetypes.QueryAllEpochPerformanceSummaryResponse{EpochPerformanceSummary: node.summaries[position : position+1], Pagination: pagination}).Marshal()
	default:
		return nil, errors.New("unexpected query " + path)
	}
}

func newBootstrapper(t *testing.T, node Node) *Bootstrapper {
	t.Helper()
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.Feegrant, index.EpochSummaries}, Logger: slog.New(slog.DiscardHandler)})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, held.Close()) })
	return &Bootstrapper{Store: held, Node: node, Sources: []Source{Feegrant}, RetryDelay: time.Minute, Logger: slog.New(slog.DiscardHandler)}
}

func writeHeight(t *testing.T, held *store.Store, height int64, writes ...*streamv1.StoreWrite) {
	t.Helper()
	require.NoError(t, held.WriteBlock(&streamv1.BlockFrame{Height: height}, &streamv1.CommitFrame{Height: height, Writes: writes}))
}

// requireIndex expects the feegrant index at height to hold the granter entries of the given writes.
func requireIndex(t *testing.T, held *store.Store, height int64, writes ...*streamv1.StoreWrite) {
	t.Helper()
	view, err := held.View(index.Feegrant.Name)
	require.NoError(t, err)
	defer func() { require.NoError(t, view.Close()) }()
	require.Equal(t, height, view.Height)
	require.Equal(t, store.DialectFiltered, view.Dialect)
	var want []string
	for _, write := range writes {
		ops, err := index.Feegrant.Ops(write)
		require.NoError(t, err)
		want = append(want, string(ops[1].Key)+"="+string(ops[1].Value))
	}
	slices.Sort(want)
	iterator, err := view.Iterator(index.FeegrantGranterPrefix, []byte("ix/feegrant/granter0"))
	require.NoError(t, err)
	defer func() { require.NoError(t, iterator.Close()) }()
	var got []string
	for valid := iterator.First(); valid; valid = iterator.Next() {
		got = append(got, string(iterator.Key())+"="+string(iterator.Value()))
	}
	require.Equal(t, want, got)
}

// Test flow:
// 1. The node holds two sampled grants at height 20, which is ahead of the store's height 18.
// 2. While the accounts are crawled, readd writes heights 19 to 22: 19 and 20 are already in what the node holds, 21 adds a grant and 22 deletes one.
// 3. Expect the index at height 22 with the crawled and replayed grants and without the deleted one.
func TestBootstrapReplaysWritesThatLandDuringTheCrawl(t *testing.T) {
	sample := nodefixtures.Feegrants(t)
	node := newFakeNode(t, 20, sample[0], sample[1])
	bootstrapper := newBootstrapper(t, node)
	writeHeight(t, bootstrapper.Store, 18)
	written := false
	node.onQuery = func(path string) error {
		if path == accountsPath && !written {
			written = true
			writeHeight(t, bootstrapper.Store, 19, sample[2])
			writeHeight(t, bootstrapper.Store, 20)
			writeHeight(t, bootstrapper.Store, 21, sample[3])
			writeHeight(t, bootstrapper.Store, 22, &streamv1.StoreWrite{Store: sample[0].Store, Key: sample[0].Key, Delete: true})
		}
		return nil
	}

	require.NoError(t, bootstrapper.ensure(t.Context(), Feegrant))

	requireIndex(t, bootstrapper.Store, 22, sample[1], sample[3])
}

// Test flow:
// 1. Fail the crawl after its first page was seeded, as a pruned height would, and expect the index not ready.
// 2. Let the node drop that first grant and bootstrap again.
// 3. Expect only the grants the node still holds, at the node's height.
func TestBootstrapStartsOverAfterAFailedCrawl(t *testing.T) {
	sample := nodefixtures.Feegrants(t)
	node := newFakeNode(t, 20, sample[0], sample[3])
	bootstrapper := newBootstrapper(t, node)
	pages := 0
	node.onQuery = func(path string) error {
		if path == accountsPath {
			if pages++; pages == 2 {
				return errors.New("height 20 has been pruned")
			}
		}
		return nil
	}
	require.ErrorContains(t, bootstrapper.ensure(t.Context(), Feegrant), "pruned")
	_, err := bootstrapper.Store.View(index.Feegrant.Name)
	require.ErrorIs(t, err, store.ErrIndexNotReady)

	*node = *newFakeNode(t, 25, sample[3])
	require.NoError(t, bootstrapper.ensure(t.Context(), Feegrant))

	requireIndex(t, bootstrapper.Store, 25, sample[3])
}

// Test flow:
// 1. The node lists an account of a type the crawl does not know.
// 2. Bootstrap.
// 3. Expect an error naming the type and the index not ready.
func TestBootstrapFailsOnAnUnknownAccountType(t *testing.T) {
	node := newFakeNode(t, 20, nodefixtures.Feegrants(t)[0])
	node.accounts[0].TypeUrl = "/example.NewAccount"
	bootstrapper := newBootstrapper(t, node)

	require.ErrorContains(t, bootstrapper.ensure(t.Context(), Feegrant), "/example.NewAccount")

	_, err := bootstrapper.Store.View(index.Feegrant.Name)
	require.ErrorIs(t, err, store.ErrIndexNotReady)
}

type manualClock struct {
	waits chan time.Duration
	fire  chan time.Time
}

func (clock manualClock) After(delay time.Duration) <-chan time.Time {
	clock.waits <- delay
	return clock.fire
}

// finishedHandler signals each finished bootstrap, which the bootstrapper logs after its marker is written.
type finishedHandler struct {
	slog.Handler
	finished chan struct{}
}

func (finishedHandler) Enabled(context.Context, slog.Level) bool { return true }

func (handler finishedHandler) Handle(_ context.Context, record slog.Record) error {
	if record.Message == "index bootstrap finished" {
		handler.finished <- struct{}{}
	}
	return nil
}

// Test flow:
// 1. Run the bootstrapper on a manual clock against a node that fails twice.
// 2. Fire each wait, then write a gap that makes the finished index stale and fire again.
// 3. Expect the retry delay to double, the index to be bootstrapped, and to be bootstrapped again after the gap.
func TestRunRetriesAndBootstrapsAgainAfterAGap(t *testing.T) {
	node := newFakeNode(t, 20, nodefixtures.Feegrants(t)[0])
	bootstrapper := newBootstrapper(t, node)
	clock := manualClock{waits: make(chan time.Duration), fire: make(chan time.Time)}
	bootstrapper.Clock = clock
	failures, finished := 2, make(chan struct{}, 2)
	bootstrapper.Logger = slog.New(finishedHandler{slog.DiscardHandler, finished})
	node.onQuery = func(path string) error {
		if path == nodeInfoPath && failures > 0 {
			failures--
			return errors.New("node is down")
		}
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- bootstrapper.Run(ctx) }()

	require.Equal(t, time.Minute, <-clock.waits)
	clock.fire <- time.Time{}
	require.Equal(t, 2*time.Minute, <-clock.waits)
	clock.fire <- time.Time{}
	<-finished
	require.NoError(t, bootstrapper.Store.WriteGap(&streamv1.GapFrame{FromHeight: 21, ToHeight: 30}))
	require.Equal(t, time.Minute, <-clock.waits)
	node.height = 31
	clock.fire <- time.Time{}
	<-finished
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
}

// receive fails the test, naming what it waited for, when channel stays silent.
func receive[T any](t *testing.T, channel <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// Test flow:
// 1. Run the bootstrapper on a manual clock against a node that does not answer its height three times, and expect a wait of one minute each time.
// 2. Fail the crawl twice, then the height once, then the crawl again, and expect the crawl's waits of 1, 2 and 4 minutes around the height's 1 minute.
// 3. Let the crawl succeed, write a gap and fail the crawl twice, and expect the waits to start over at 1 minute.
func TestRunDoublesTheDelayOnlyAfterAFailedCrawl(t *testing.T) {
	node := newFakeNode(t, 20, nodefixtures.Feegrants(t)[0])
	bootstrapper := newBootstrapper(t, node)
	clock := manualClock{waits: make(chan time.Duration), fire: make(chan time.Time, 1)}
	bootstrapper.Clock = clock
	finished := make(chan struct{}, 2)
	bootstrapper.Logger = slog.New(finishedHandler{slog.DiscardHandler, finished})
	down, pruned := errors.New("connection refused"), errors.New("height has been pruned")
	heightErr, crawlErr := down, error(nil)
	node.onHeight = func() error { return heightErr }
	node.onQuery = func(path string) error {
		if path == accountsPath {
			return crawlErr
		}
		return nil
	}
	// retry expects the wait, sets how the node answers the next attempt and ends the wait.
	retry := func(want time.Duration, nextHeightErr, nextCrawlErr error, what string) {
		t.Helper()
		require.Equal(t, want, receive(t, clock.waits, what), what)
		heightErr, crawlErr = nextHeightErr, nextCrawlErr
		clock.fire <- time.Time{}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- bootstrapper.Run(ctx) }()

	retry(time.Minute, down, nil, "the wait after the first height failure")
	retry(time.Minute, down, nil, "the wait after the second height failure")
	retry(time.Minute, nil, pruned, "the wait after the third height failure")
	retry(time.Minute, nil, pruned, "the wait after the first failed crawl")
	retry(2*time.Minute, down, nil, "the wait after the second failed crawl")
	retry(time.Minute, nil, pruned, "the wait after a height failure between failed crawls")
	retry(4*time.Minute, nil, nil, "the wait after the third failed crawl")
	receive(t, finished, "the first bootstrap")
	require.NoError(t, bootstrapper.Store.WriteGap(&streamv1.GapFrame{FromHeight: 21, ToHeight: 30}))
	node.height = 31
	retry(time.Minute, nil, pruned, "the wait after the gap")
	retry(time.Minute, nil, pruned, "the wait after the first failed crawl since the success")
	retry(2*time.Minute, nil, nil, "the wait after the second failed crawl since the success")
	receive(t, finished, "the bootstrap after the gap")
	cancel()
	require.ErrorIs(t, receive(t, done, "Run to return"), context.Canceled)
}

// Test flow:
// 1. Run two sources: in every round the first one's crawl fails and the node does not answer the second one's height.
// 2. Expect the waits of a failed crawl, 1 and then 2 minutes.
func TestRunGrowsTheDelayWhenOneSourceFailsItsCrawl(t *testing.T) {
	node := newFakeNode(t, 20, nodefixtures.Feegrants(t)[0])
	bootstrapper := newBootstrapper(t, node)
	bootstrapper.Sources = []Source{Feegrant, EpochSummaries}
	clock := manualClock{waits: make(chan time.Duration), fire: make(chan time.Time, 1)}
	bootstrapper.Clock = clock
	heights := 0
	node.onHeight = func() error {
		if heights++; heights%2 == 0 {
			return errors.New("connection refused")
		}
		return nil
	}
	node.onQuery = func(path string) error {
		if path == accountsPath {
			return errors.New("height has been pruned")
		}
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- bootstrapper.Run(ctx) }()

	require.Equal(t, time.Minute, receive(t, clock.waits, "the wait after the first round"))
	clock.fire <- time.Time{}
	require.Equal(t, 2*time.Minute, receive(t, clock.waits, "the wait after the second round"))
	cancel()
	require.ErrorIs(t, receive(t, done, "Run to return"), context.Canceled)
}

// Test flow:
// 1. The node pages three sampled epoch performance summaries of epoch 494.
// 2. Bootstrap the epoch index.
// 3. Expect the three stored values under epoch 494 at the node's height.
func TestBootstrapReadsEveryEpochSummaryPage(t *testing.T) {
	node := newFakeNode(t, 20)
	var want []string
	for _, write := range nodefixtures.EpochSummaries(t)[:3] {
		var summary inferencetypes.EpochPerformanceSummary
		require.NoError(t, summary.Unmarshal(write.Value))
		node.summaries = append(node.summaries, summary)
		want = append(want, string(write.Value))
	}
	bootstrapper := newBootstrapper(t, node)

	require.NoError(t, bootstrapper.ensure(t.Context(), EpochSummaries))

	view, err := bootstrapper.Store.View(index.EpochSummaries.Name)
	require.NoError(t, err)
	defer func() { require.NoError(t, view.Close()) }()
	require.EqualValues(t, 20, view.Height)
	iterator, err := view.Iterator(index.EpochSummariesOf(494), index.EpochSummariesOf(495))
	require.NoError(t, err)
	defer func() { require.NoError(t, iterator.Close()) }()
	var got []string
	for valid := iterator.First(); valid; valid = iterator.Next() {
		got = append(got, string(iterator.Value()))
	}
	require.ElementsMatch(t, want, got)
}

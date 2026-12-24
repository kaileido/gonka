package queryapitest

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	inferencetypes "github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"common/queryapi/docs"
)

const (
	lastEventIDHeader = "Last-Event-ID"
	heartbeatText     = ": heartbeat"
)

// sseFrame is one event of a stream, or one comment line.
type sseFrame struct {
	id      string
	event   string
	data    string
	comment string
}

// eventStream is a running v2 fixture served over a loopback listener, with the worker that publishes events.
type eventStream struct {
	*v2Fixture
	url string
}

func startEventStream(t *testing.T, fixture *v2Fixture) *eventStream {
	t.Helper()
	server := httptest.NewServer(fixture.router)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(fixture.v2.Events().Close)
	go fixture.v2.RunEvents(ctx)
	return &eventStream{v2Fixture: fixture, url: server.URL}
}

// open starts a stream; lastEventID is sent when it is not empty.
func (s *eventStream) open(t *testing.T, lastEventID string) <-chan sseFrame {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, s.url+"/v2/events", nil)
	require.NoError(t, err)
	if lastEventID != "" {
		request.Header.Set(lastEventIDHeader, lastEventID)
	}
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	require.Equal(t, http.StatusOK, response.StatusCode)
	require.Equal(t, docs.MIMEEventStream, response.Header.Get("Content-Type"))

	frames := make(chan sseFrame, 64)
	go func() {
		defer close(frames)
		scanner := bufio.NewScanner(response.Body)
		var frame sseFrame
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case line == "":
				frames <- frame
				frame = sseFrame{}
			case strings.HasPrefix(line, ":"):
				frames <- sseFrame{comment: line}
			case strings.HasPrefix(line, "id: "):
				frame.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				frame.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				frame.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return frames
}

func nextFrame(t *testing.T, frames <-chan sseFrame) sseFrame {
	t.Helper()
	frame, open := <-frames
	require.True(t, open, "the stream ended while an event was expected")
	return frame
}

func requireClosed(t *testing.T, frames <-chan sseFrame) {
	t.Helper()
	frame, open := <-frames
	require.False(t, open, "the stream sent %+v instead of ending", frame)
}

func epochFixture(t *testing.T) (*v2Fixture, *goldenInference) {
	t.Helper()
	inference := goldenEpochInference()
	return newV2Fixture(t, goldenBackends{inference: inference, comet: newGoldenEpochComet(t, false)}), inference
}

func requireEvent(t *testing.T, frame sseFrame, height int64, event string) {
	t.Helper()
	assert.Equal(t, event, frame.event)
	if event == docs.EventHeight {
		assert.Equal(t, strconv.FormatInt(height, 10), frame.id)
		return
	}
	assert.Empty(t, frame.id, "only a height event carries an id")
}

// Test flow:
//  1. Open a stream, then commit three heights over a chain whose excluded list does not change.
//  2. Read the stream: the first height announces the current epoch's participants and each height is announced after its documents.
//  3. Open a second stream with Last-Event-ID of the first height and expect the later heights replayed, none twice.
func TestV2EventsAnnounceHeightsAndDocumentsAndResumeInsideTheWindow(t *testing.T) {
	fixture, _ := epochFixture(t)
	stream := startEventStream(t, fixture)
	frames := stream.open(t, "")

	for height := storeFirstHeight; height < storeFirstHeight+3; height++ {
		fixture.commit(height)
	}

	document := nextFrame(t, frames)
	requireEvent(t, document, storeFirstHeight, docs.EventDocument)
	var announced struct {
		Kind   string `json:"kind"`
		Arg    string `json:"arg"`
		Height int64  `json:"height"`
		ETag   string `json:"etag"`
	}
	require.NoError(t, json.Unmarshal([]byte(document.data), &announced))
	assert.Equal(t, "epoch.participants", announced.Kind)
	assert.Equal(t, "7", announced.Arg)
	assert.Equal(t, storeFirstHeight, announced.Height)

	for height := storeFirstHeight; height < storeFirstHeight+3; height++ {
		requireEvent(t, nextFrame(t, frames), height, docs.EventHeight)
	}

	resumed := stream.open(t, strconv.FormatInt(storeFirstHeight, 10))
	requireEvent(t, nextFrame(t, resumed), storeFirstHeight+1, docs.EventHeight)
	requireEvent(t, nextFrame(t, resumed), storeFirstHeight+2, docs.EventHeight)
}

// Test flow:
//  1. Commit one height, then a second after an exclusion was added to the chain.
//  2. Read the stream.
//  3. Expect a document event at the second height with a new ETag, announced before that height.
func TestV2EventsAnnounceADocumentOnlyWhenItsContentChanged(t *testing.T) {
	fixture, inference := epochFixture(t)
	stream := startEventStream(t, fixture)
	frames := stream.open(t, "")
	fixture.commit(storeFirstHeight)
	first := nextFrame(t, frames)
	requireEvent(t, first, storeFirstHeight, docs.EventDocument)
	requireEvent(t, nextFrame(t, frames), storeFirstHeight, docs.EventHeight)

	inference.excluded = append(inference.excluded, &inferencetypes.ExcludedParticipant{Address: "gonka1excludedthree", ExclusionBlockHeight: 1130, Reason: "left"})
	fixture.commit(storeSecondHeight)

	second := nextFrame(t, frames)
	requireEvent(t, second, storeSecondHeight, docs.EventDocument)
	assert.NotEqual(t, first.data, second.data)
	requireEvent(t, nextFrame(t, frames), storeSecondHeight, docs.EventHeight)
}

// Test flow:
//  1. Publish a committed height while no stream is open, then open a stream and publish the next height.
//  2. Read the node calls and the events.
//  3. Expect no read of the chain for the height that had no subscriber, a doc event and a height event for the next one.
func TestV2EventsBuildNoDocumentWhileNobodyListens(t *testing.T) {
	fixture, _ := epochFixture(t)
	ctx := context.Background()

	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeFirstHeight})
	assert.Empty(t, fixture.node.calls, "a document was built for a height nobody listened to")
	subscription, err := fixture.v2.Events().Subscribe(false, 0)
	require.NoError(t, err)
	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeSecondHeight})

	assert.Equal(t, docs.EventDocument, (<-subscription.Events).Name)
	assert.Equal(t, docs.EventHeight, (<-subscription.Events).Name)
	for _, call := range fixture.node.calls {
		assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), call.pinnedHeight)
	}
}

// Test flow:
//  1. Publish two committed heights while no stream is open, then resume from the first.
//  2. Read the replay.
//  3. Expect a resync event for the unbuilt height before its height event, so the client refetches what it could not be told.
func TestV2EventsResumeAcrossAHeightCommittedWithNoStreamGetsAResync(t *testing.T) {
	fixture, _ := epochFixture(t)
	ctx := context.Background()
	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeFirstHeight})
	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeSecondHeight})

	subscription, err := fixture.v2.Events().Subscribe(true, storeFirstHeight)
	require.NoError(t, err)

	require.Len(t, subscription.Replay, 2)
	assert.Equal(t, docs.EventResync, subscription.Replay[0].Name)
	assert.Contains(t, string(subscription.Replay[0].Data), docs.ResyncReasonNoStream)
	assert.Equal(t, docs.EventHeight, subscription.Replay[1].Name)
}

// Test flow:
//  1. Publish three heights while no stream is open and resume from the first.
//  2. Expect the replay to hold one resync, before the heights it covers, and both later height events.
func TestV2EventsReplayAcrossAGapWithNoStreamHoldsOneResync(t *testing.T) {
	fixture, _ := epochFixture(t)
	for height := storeFirstHeight; height < storeFirstHeight+3; height++ {
		fixture.v2.PublishCommit(context.Background(), docs.CommitEvent{Height: height})
	}

	subscription, err := fixture.v2.Events().Subscribe(true, storeFirstHeight)

	require.NoError(t, err)
	names := make([]string, 0, len(subscription.Replay))
	for _, event := range subscription.Replay {
		names = append(names, event.Name)
	}
	assert.Equal(t, []string{docs.EventResync, docs.EventHeight, docs.EventHeight}, names)
}

// Test flow:
//  1. Commit three heights, then open streams resuming from an id before the window and from a malformed id.
//  2. Read the first frame of the first stream and the answer to the second.
//  3. Expect a resync event with no id, and a 400 problem for the malformed id, valid against the spec.
func TestV2EventsResyncOutsideTheWindowAndRefuseAMalformedLastEventID(t *testing.T) {
	_, router := loadV2Spec(t)
	fixture, _ := epochFixture(t)
	stream := startEventStream(t, fixture)
	live := stream.open(t, "")
	fixture.commit(storeFirstHeight)
	requireEvent(t, nextFrame(t, live), storeFirstHeight, docs.EventDocument)
	requireEvent(t, nextFrame(t, live), storeFirstHeight, docs.EventHeight)

	resync := nextFrame(t, stream.open(t, "1"))
	assert.Empty(t, resync.id)
	assert.Equal(t, docs.EventResync, resync.event)
	assert.JSONEq(t, `{"from":1001,"reason":"last event is outside the replay window"}`, resync.data)

	request := newV2Request(t, "/v2/events", lastEventIDHeader, "abc")
	recorder := fixture.serve(request)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	requireConformsToSpec(t, router, request, recorder.Code, recorder.Header(), recorder.Body.Bytes())
}

// Test flow:
//  1. Open a stream and wait until it asks the injected clock for its heartbeat timer.
//  2. Fire the clock.
//  3. Expect a heartbeat comment, and none before the clock fired.
func TestV2EventsHeartbeatOnTheInjectedClock(t *testing.T) {
	fixture, _ := epochFixture(t)
	stream := startEventStream(t, fixture)
	frames := stream.open(t, "")
	fixture.eventClock.waitForTimer(t)
	select {
	case frame := <-frames:
		t.Fatalf("an idle stream sent %+v before the clock fired", frame)
	default:
	}

	fixture.eventClock.fire()

	assert.Equal(t, heartbeatText, nextFrame(t, frames).comment)
}

// Test flow:
//  1. Open a stream and close the event hub, as the server does when it shuts down.
//  2. Read the stream to its end.
//  3. Expect it to end, and a stream opened afterwards to be refused with 503.
func TestV2EventsEndWhenTheHubCloses(t *testing.T) {
	fixture, _ := epochFixture(t)
	stream := startEventStream(t, fixture)
	frames := stream.open(t, "")

	fixture.v2.Events().Close()

	requireClosed(t, frames)
	recorder := fixture.serve(newV2Request(t, "/v2/events"))
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

// Test flow:
//  1. Fill the event hub with the most streams it allows.
//  2. Request the event stream once more.
//  3. Expect 503 problem+json with the busy code and Retry-After, valid against the spec.
func TestV2EventsRefuseStreamsBeyondTheLimitWithBusy(t *testing.T) {
	_, router := loadV2Spec(t)
	fixture, _ := epochFixture(t)
	for range docs.MaxEventSubscribers {
		_, err := fixture.v2.Events().Subscribe(false, 0)
		require.NoError(t, err)
	}

	request := newV2Request(t, "/v2/events")
	recorder := fixture.serve(request)

	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Equal(t, "1", recorder.Header().Get("Retry-After"))
	var problem map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
	assert.Equal(t, problemType, problem["type"])
	assert.Equal(t, "busy", problem["code"])
	requireConformsToSpec(t, router, request, recorder.Code, recorder.Header(), recorder.Body.Bytes())
}

// Test flow:
//  1. Open a stream, then publish a height, a height five later with none between, and a flagged resync.
//  2. Read the stream, then resume a second stream from the first height.
//  3. Expect a resync event before the later height each time, and the resync replayed to the stream that resumes from before it.
func TestV2EventsAnnounceAGapAndKeepTheAnnouncementForReplay(t *testing.T) {
	fixture, _ := epochFixture(t)
	ctx := context.Background()
	live, err := fixture.v2.Events().Subscribe(false, 0)
	require.NoError(t, err)

	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeFirstHeight})
	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeFirstHeight + 5})
	fixture.v2.PublishCommit(ctx, docs.CommitEvent{Height: storeFirstHeight + 6, Resync: true})

	var names []string
	for range 8 {
		names = append(names, (<-live.Events).Name)
	}
	assert.Equal(t, []string{
		docs.EventDocument, docs.EventHeight,
		docs.EventResync, docs.EventDocument, docs.EventHeight,
		docs.EventResync, docs.EventDocument, docs.EventHeight,
	}, names)
	resumed, err := fixture.v2.Events().Subscribe(true, storeFirstHeight)
	require.NoError(t, err)
	require.NotEmpty(t, resumed.Replay)
	assert.Equal(t, docs.EventResync, resumed.Replay[0].Name)
	assert.JSONEq(t, `{"from":1005,"reason":"source gap"}`, string(resumed.Replay[0].Data))
}

// currentEpochInference is goldenInference with a current epoch, or a failure to read it, that a test sets between heights.
type currentEpochInference struct {
	*goldenInference
	epoch   uint64
	failure error
}

func (s *currentEpochInference) GetCurrentEpoch(context.Context, *inferencetypes.QueryGetCurrentEpochRequest) (*inferencetypes.QueryGetCurrentEpochResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &inferencetypes.QueryGetCurrentEpochResponse{Epoch: s.epoch}, nil
}

// captureErrorLog collects what is logged at ERROR until the test ends.
func captureErrorLog(t *testing.T) *strings.Builder {
	t.Helper()
	logged := &strings.Builder{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return logged
}

// publishedNames drains the events already published to a subscription.
func publishedNames(events <-chan docs.Event) []string {
	var names []string
	for len(events) > 0 {
		names = append(names, (<-events).Name)
	}
	return names
}

func currentEpochFixture(t *testing.T, inference *currentEpochInference) *v2Fixture {
	t.Helper()
	return newV2Fixture(t, goldenBackends{inference: inference, comet: newGoldenEpochComet(t, false)})
}

// Test flow:
//  1. Subscribe, then publish two heights of a chain in epoch 0, which has no participants document.
//  2. Move the chain to a later epoch and publish the next height.
//  3. Expect height events only and no ERROR record in epoch 0, then a doc event again.
func TestV2EventsAnnounceNoDocumentAndNoErrorInEpochZero(t *testing.T) {
	inference := &currentEpochInference{goldenInference: goldenEpochInference()}
	fixture := currentEpochFixture(t, inference)
	logged := captureErrorLog(t)
	subscription, err := fixture.v2.Events().Subscribe(false, 0)
	require.NoError(t, err)

	fixture.v2.PublishCommit(context.Background(), docs.CommitEvent{Height: storeFirstHeight})
	fixture.v2.PublishCommit(context.Background(), docs.CommitEvent{Height: storeFirstHeight + 1})

	assert.Equal(t, []string{docs.EventHeight, docs.EventHeight}, publishedNames(subscription.Events))
	assert.Empty(t, logged.String())

	inference.epoch = goldenCurrentEpoch
	fixture.v2.PublishCommit(context.Background(), docs.CommitEvent{Height: storeFirstHeight + 2})

	assert.Equal(t, []string{docs.EventDocument, docs.EventHeight}, publishedNames(subscription.Events))
}

// Test flow:
//  1. Subscribe, then publish a height whose current epoch the node cannot answer.
//  2. Read the events and the log.
//  3. Expect the height event without a doc event, and an ERROR record for the failed build.
func TestV2EventsLogAFailedDocumentBuildAtError(t *testing.T) {
	inference := &currentEpochInference{goldenInference: goldenEpochInference(), failure: status.Error(codes.Unavailable, "node is down")}
	fixture := currentEpochFixture(t, inference)
	logged := captureErrorLog(t)
	subscription, err := fixture.v2.Events().Subscribe(false, 0)
	require.NoError(t, err)

	fixture.v2.PublishCommit(context.Background(), docs.CommitEvent{Height: storeFirstHeight})

	assert.Equal(t, []string{docs.EventHeight}, publishedNames(subscription.Events))
	assert.Contains(t, logged.String(), `level=ERROR msg="event document build failed"`)
}

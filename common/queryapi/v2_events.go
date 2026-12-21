package queryapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"common/queryapi/docs"
	"common/queryapi/v2api"
)

// eventQueueSize is how many committed heights wait for the event worker; a source that gets further ahead makes the worker send a resync instead.
const eventQueueSize = 256

// eventBuildTimeout bounds the reads that build the documents one height announces.
const eventBuildTimeout = 20 * time.Second

// headerLastEventID is the header an event-stream client resumes with.
const headerLastEventID = "Last-Event-ID"

// currentEpochArgument names the epoch participants document that events follow.
const currentEpochArgument = "current"

// heightEventData is the data of a height event.
type heightEventData struct {
	Height int64  `json:"height"`
	Time   string `json:"time,omitempty"`
	Source string `json:"source"`
}

// documentEventData is the data of a doc event: which document changed and the ETag of its default representation, the one without proof.
type documentEventData struct {
	Kind   docs.DocKind `json:"kind"`
	Arg    string       `json:"arg"`
	Height int64        `json:"height"`
	ETag   string       `json:"etag"`
}

// RunEvents publishes an event per committed height until ctx ends.
// A height's doc events come before its height event, so a client that resumes after a height has seen everything that height announced.
func (v *V2Handlers) RunEvents(ctx context.Context) {
	if v.documents == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case commit := <-v.documents.commitFeed:
			v.PublishCommit(ctx, commit)
		}
	}
}

// PublishCommit publishes the events of one committed height; RunEvents calls it once per height and never concurrently.
func (v *V2Handlers) PublishCommit(ctx context.Context, commit docs.CommitEvent) {
	var events []docs.Event
	if commit.Resync || (v.lastPublishedHeight != 0 && commit.Height > v.lastPublishedHeight+1) {
		events = append(events, docs.NewResyncEvent(commit.Height, docs.ResyncReasonSourceGap))
		v.publishedETag = ""
	}
	v.lastPublishedHeight = commit.Height
	if v.events.Subscribers() > 0 {
		if event, etag, ok := v.documentEvent(ctx, commit.Height, v.publishedETag); ok {
			events = append(events, event)
			v.publishedETag = etag
		}
	} else {
		events = append(events, docs.NewResyncEvent(commit.Height, docs.ResyncReasonNoStream))
		v.publishedETag = ""
	}
	events = append(events, heightEvent(commit, v.sourceName))
	v.events.Publish(events...)
}

// documentEvent builds the current epoch's participants at height and reports an event when its ETag differs from published.
func (v *V2Handlers) documentEvent(ctx context.Context, height int64, published string) (docs.Event, string, bool) {
	buildCtx, cancel := context.WithTimeout(ctx, eventBuildTimeout)
	defer cancel()
	doc, err := v.documents.epochParticipantsDocument(buildCtx, currentEpochArgument, height)
	if err != nil {
		slog.Error("event document build failed", "kind", docs.KindEpochParticipants, "height", height, "error", err)
		return docs.Event{}, published, false
	}
	etag := v2api.ETag(doc.Key.Kind, doc.ETag, strconv.Itoa(variantPlain), strconv.FormatUint(doc.Epoch, 10))
	if etag == published {
		return docs.Event{}, published, false
	}
	data, _ := json.Marshal(documentEventData{Kind: doc.Key.Kind, Arg: doc.Key.Arg, Height: height, ETag: etag})
	return docs.Event{Height: height, Name: docs.EventDocument, Data: data}, etag, true
}

func heightEvent(commit docs.CommitEvent, sourceName string) docs.Event {
	data := heightEventData{Height: commit.Height, Source: sourceName}
	if !commit.Time.IsZero() {
		data.Time = commit.Time.UTC().Format(time.RFC3339Nano)
	}
	encoded, _ := json.Marshal(data)
	return docs.Event{Height: commit.Height, Name: docs.EventHeight, Data: encoded}
}

// getEvents streams the events of RunEvents as server-sent events.
func (v *V2Handlers) getEvents(ctx echo.Context) error {
	if v.events == nil {
		return v2api.NewFailure(http.StatusServiceUnavailable, v2api.CodeNotReady, "commit source is "+SourceNameNone)
	}
	lastID, resume, err := parseLastEventID(ctx.Request().Header.Get(headerLastEventID))
	if err != nil {
		return err
	}
	subscription, err := v.events.Subscribe(resume, lastID)
	switch {
	case errors.Is(err, docs.ErrTooManySubscribers):
		return v2api.NewFailure(http.StatusServiceUnavailable, v2api.CodeBusy, err.Error())
	case err != nil:
		return v2api.NewFailure(http.StatusServiceUnavailable, v2api.CodeNotReady, err.Error())
	}
	return docs.Stream(ctx.Request().Context(), ctx.Response(), subscription, v.clock)
}

func parseLastEventID(header string) (id int64, resume bool, err error) {
	if header == "" {
		return 0, false, nil
	}
	id, err = strconv.ParseInt(header, 10, 64)
	if err != nil || id < 0 {
		return 0, false, v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, headerLastEventID+" must be a height")
	}
	return id, true, nil
}

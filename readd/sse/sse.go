// Package sse serves GET /stream/v1, the Server-Sent Events form of Stream/Subscribe.
package sse

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/cosmos/gogoproto/jsonpb"

	"github.com/productscience/inference/stream/streamv1"

	"readd/broker"
)

// Path is the route of the SSE API.
const Path = "/stream/v1"

const (
	lastEventIDHeader = "Last-Event-ID"
	eventName         = "stream"
	listSeparator     = ","
	queryFrom         = "from"
	queryTopics       = "topics"
	queryEvent        = "event"
	queryUnit         = "unit"
)

// Handler serves the SSE API.
type Handler struct {
	Broker *broker.Broker
}

// GoneBody is the JSON body of a 410 response.
type GoneBody struct {
	OldestHeight int64 `json:"oldest_height"`
}

// ServeHTTP streams events and puts `id: <height>` on the last event of each height; Last-Event-ID resumes after that height and wins over `from`.
func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	subscribe, err := parseRequest(request)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	started := false
	accepted := func() {
		started = true
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.Header().Set("Cache-Control", "no-cache")
		writer.WriteHeader(http.StatusOK)
		flusher.Flush()
	}
	marshaler := jsonpb.Marshaler{EmitDefaults: true, OrigName: true}
	err = handler.Broker.SubscribeAccepted(request.Context(), subscribe, accepted, func(events []*streamv1.StreamEvent) error {
		for index, event := range events {
			body, err := marshaler.MarshalToString(event)
			if err != nil {
				return err
			}
			if index == len(events)-1 {
				_, err = fmt.Fprintf(writer, "id: %d\nevent: %s\ndata: %s\n\n", resumeHeight(event), eventName, body)
			} else {
				_, err = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", eventName, body)
			}
			if err != nil {
				return err
			}
		}
		flusher.Flush()
		return nil
	})
	if !started {
		refuse(writer, err)
	}
}

// refuse answers a request that Subscribe turned away before it sent anything.
func refuse(writer http.ResponseWriter, err error) {
	var notHeld *broker.NotHeldError
	switch {
	case errors.As(err, &notHeld):
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusGone)
		_ = json.NewEncoder(writer).Encode(GoneBody{OldestHeight: notHeld.Oldest})
	case errors.Is(err, broker.ErrNegativeFromHeight):
		http.Error(writer, err.Error(), http.StatusBadRequest)
	case errors.Is(err, broker.ErrTooManySubscribers):
		http.Error(writer, err.Error(), http.StatusServiceUnavailable)
	default:
		http.Error(writer, err.Error(), http.StatusInternalServerError)
	}
}

// resumeHeight is the id of the last event of a batch: a client that resumes after it has received every event of that height, or the whole gap.
func resumeHeight(event *streamv1.StreamEvent) int64 {
	if gap := event.GetGap(); gap != nil {
		return gap.ToHeight
	}
	return event.Height
}

func parseRequest(request *http.Request) (*streamv1.SubscribeRequest, error) {
	query := request.URL.Query()
	subscribe := &streamv1.SubscribeRequest{}
	if from := query.Get(queryFrom); from != "" {
		height, err := strconv.ParseInt(from, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("from must be a height, got %q", from)
		}
		subscribe.FromHeight = height
	}
	if lastEventID := request.Header.Get(lastEventIDHeader); lastEventID != "" {
		height, err := strconv.ParseInt(lastEventID, 10, 64)
		if err != nil || height < 0 {
			return nil, fmt.Errorf("%s must be a height, got %q", lastEventIDHeader, lastEventID)
		}
		subscribe.FromHeight = height + 1
	}
	for _, name := range splitList(query.Get(queryTopics)) {
		topic, known := streamv1.Topic_value[strings.ToUpper(name)]
		if !known || topic == int32(streamv1.Topic_TOPIC_UNSPECIFIED) {
			return nil, fmt.Errorf("unknown topic %q", name)
		}
		subscribe.Topics = append(subscribe.Topics, streamv1.Topic(topic))
	}
	subscribe.EventTypes = splitList(query.Get(queryEvent))
	for _, spec := range query[queryUnit] {
		storeName, prefix, _ := strings.Cut(spec, ":")
		subscribe.Units = append(subscribe.Units, &streamv1.StoreUnit{Store: storeName, Prefix: []byte(prefix)})
	}
	return subscribe, nil
}

func splitList(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(value, listSeparator)
}

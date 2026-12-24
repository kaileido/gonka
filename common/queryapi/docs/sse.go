package docs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
)

// MIMEEventStream is the content type of a server-sent event stream.
const MIMEEventStream = "text/event-stream"

// HeaderLastEventID is the header an event-stream client resumes with.
const HeaderLastEventID = "Last-Event-ID"

// headerAccelBuffering tells nginx not to buffer a stream.
const headerAccelBuffering = "X-Accel-Buffering"

// heartbeatFrame is an SSE comment: clients ignore it, proxies see traffic.
const heartbeatFrame = ": heartbeat\n\n"

// Stream writes the subscription to w as server-sent events until the client leaves, the hub drops it or closes, or a write fails.
// Every write has its own deadline, so the server's write timeout does not end a healthy stream and a client that stops reading does.
func Stream(ctx context.Context, w http.ResponseWriter, subscription *Subscription, clock Clock) error {
	defer subscription.Close()
	header := w.Header()
	header.Set(echo.HeaderContentType, MIMEEventStream)
	header.Set(echo.HeaderCacheControl, "no-cache")
	header.Set(headerAccelBuffering, "no")
	w.WriteHeader(http.StatusOK)
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	write := func(frame string) error {
		if err := controller.SetWriteDeadline(time.Now().Add(EventWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := fmt.Fprint(w, frame); err != nil {
			return err
		}
		return controller.Flush()
	}
	if err := write(""); err != nil {
		return err
	}
	for _, event := range subscription.Replay {
		if err := write(frameOf(event)); err != nil {
			return err
		}
	}
	for {
		select {
		case event := <-subscription.Events:
			if err := write(frameOf(event)); err != nil {
				return err
			}
		case <-clock.After(EventHeartbeatInterval):
			if err := write(heartbeatFrame); err != nil {
				return err
			}
		case <-subscription.Done():
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// frameOf renders one event; only a height event has an id, and the data is a single line of JSON.
func frameOf(event Event) string {
	var frame string
	if event.Name == EventHeight {
		frame = "id: " + strconv.FormatInt(event.Height, 10) + "\n"
	}
	return frame + "event: " + event.Name + "\ndata: " + string(event.Data) + "\n\n"
}

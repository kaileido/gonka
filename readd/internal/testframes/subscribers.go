package testframes

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/productscience/inference/stream/streamv1"

	"readd/broker"
)

// subscriberStartBound is how long HoldSubscribers waits for the subscriptions to start; only a defect reaches it.
const subscriberStartBound = 10 * time.Second

// HoldSubscribers starts broker.MaxSubscribers subscriptions from the height from, which the store must hold with its changeset, and returns once each has received its first event. The returned function ends them and waits for them; the test cleanup does the same.
func HoldSubscribers(t testing.TB, hub *broker.Broker, from int64) (release func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	received := make(chan struct{}, broker.MaxSubscribers)
	var group sync.WaitGroup
	request := &streamv1.SubscribeRequest{FromHeight: from, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}
	for range broker.MaxSubscribers {
		group.Add(1)
		go func() {
			defer group.Done()
			var signalled bool
			_ = hub.Subscribe(ctx, request, func([]*streamv1.StreamEvent) error {
				if !signalled {
					signalled = true
					received <- struct{}{}
				}
				return nil
			})
		}()
	}
	release = func() {
		cancel()
		group.Wait()
	}
	t.Cleanup(release)
	for range broker.MaxSubscribers {
		select {
		case <-received:
		case <-time.After(subscriberStartBound):
			t.Fatalf("timed out waiting for %d subscriptions to start", broker.MaxSubscribers)
		}
	}
	return release
}

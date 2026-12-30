package hub_test

import (
	"testing"
	"time"

	"github.com/o-mid/go-sse-relay/internal/hub"
)

func TestPublishFansOutToSubscribers(t *testing.T) {
	h := hub.New()
	a := h.Subscribe("user_1", 4)
	b := h.Subscribe("user_1", 4)
	defer h.Unsubscribe(a)
	defer h.Unsubscribe(b)

	published, n := h.Publish(hub.Event{
		Channel: "user_1",
		Type:    "payment.updated",
		Data:    []byte(`{"status":"settled"}`),
	})
	if n != 2 {
		t.Fatalf("delivered=%d want 2", n)
	}
	if published.ID == "" {
		t.Fatal("expected event id")
	}

	for _, sub := range []*hub.Subscriber{a, b} {
		select {
		case ev := <-sub.C:
			if ev.Channel != "user_1" {
				t.Fatalf("channel=%q", ev.Channel)
			}
			if ev.Type != "payment.updated" {
				t.Fatalf("type=%q", ev.Type)
			}
			if ev.ID != published.ID {
				t.Fatalf("id=%q want %q", ev.ID, published.ID)
			}
		case <-time.After(time.Second):
			t.Fatal("timeout waiting for event")
		}
	}
}

func TestPublishIgnoresOtherChannels(t *testing.T) {
	h := hub.New()
	sub := h.Subscribe("user_a", 1)
	defer h.Unsubscribe(sub)

	_, n := h.Publish(hub.Event{Channel: "user_b", Type: "x", Data: []byte(`{}`)})
	if n != 0 {
		t.Fatalf("delivered=%d want 0", n)
	}
	if h.SubscriberCount("user_a") != 1 {
		t.Fatalf("subscriber count=%d", h.SubscriberCount("user_a"))
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := hub.New()
	sub := h.Subscribe("ch", 1)
	defer h.Unsubscribe(sub)

	// Fill the buffer.
	_, _ = h.Publish(hub.Event{Channel: "ch", Type: "one", Data: []byte(`1`)})
	// Second publish should drop for this sub, not block.
	done := make(chan int, 1)
	go func() {
		_, n := h.Publish(hub.Event{Channel: "ch", Type: "two", Data: []byte(`2`)})
		done <- n
	}()
	select {
	case n := <-done:
		if n != 0 {
			t.Fatalf("delivered=%d want 0 for full buffer", n)
		}
	case <-time.After(time.Second):
		t.Fatal("publish blocked on slow subscriber")
	}
}

func TestSubscribeHonorsLimit(t *testing.T) {
	h := hub.NewWithLimit(1)
	a := h.Subscribe("ch", 1)
	if a == nil {
		t.Fatal("first subscribe failed")
	}
	defer h.Unsubscribe(a)
	if b := h.Subscribe("ch", 1); b != nil {
		h.Unsubscribe(b)
		t.Fatal("expected subscribe to fail at limit")
	}
	h.Unsubscribe(a)
	c := h.Subscribe("ch", 1)
	if c == nil {
		t.Fatal("subscribe after unsubscribe failed")
	}
	h.Unsubscribe(c)
}

func TestSlowSubscriberDoesNotBlockOtherSubscriber(t *testing.T) {
	h := hub.New()
	slow := h.Subscribe("ch", 1)
	fast := h.Subscribe("ch", 4)
	defer h.Unsubscribe(slow)
	defer h.Unsubscribe(fast)

	_, _ = h.Publish(hub.Event{Channel: "ch", Type: "one", Data: []byte(`1`)})
	_, n := h.Publish(hub.Event{Channel: "ch", Type: "two", Data: []byte(`2`)})
	if n != 1 {
		t.Fatalf("delivered=%d want 1 (fast only)", n)
	}
	got := 0
	deadline := time.After(time.Second)
	for got < 2 {
		select {
		case <-fast.C:
			got++
		case <-deadline:
			t.Fatalf("fast subscriber got %d events", got)
		}
	}
}

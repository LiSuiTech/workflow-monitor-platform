package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func delivery(id string) Delivery {
	return Delivery{ID: id, DedupKey: "cam-01:person:third-party", Endpoint: "https://alerts.example.test/hook", Payload: json.RawMessage(`{"event_id":"evt-1"}`), MaxAttempts: 3}
}

func TestMemoryStoreEnforcesIDAndCooldown(t *testing.T) {
	store := NewMemoryStore()
	accepted, err := store.Enqueue(context.Background(), delivery("d1"), time.Minute)
	if err != nil || !accepted {
		t.Fatalf("first enqueue: accepted=%v err=%v", accepted, err)
	}
	accepted, _ = store.Enqueue(context.Background(), delivery("d1"), 0)
	if accepted {
		t.Fatal("same delivery ID accepted twice")
	}
	accepted, _ = store.Enqueue(context.Background(), delivery("d2"), time.Minute)
	if accepted {
		t.Fatal("active cooldown accepted another target delivery")
	}
}

type flakySender struct{ calls atomic.Int32 }

func (s *flakySender) Send(context.Context, Delivery) error {
	if s.calls.Add(1) == 1 {
		return errors.New("temporary outage")
	}
	return nil
}

func TestDispatcherRetriesAndSucceeds(t *testing.T) {
	store := NewMemoryStore()
	sender := &flakySender{}
	now := time.Unix(1000, 0)
	d := &Dispatcher{Store: store, Sender: sender, BaseDelay: time.Second, Now: func() time.Time { return now }}
	item := delivery("d1")
	item.NextAttemptAt = now
	if _, err := d.Enqueue(context.Background(), item, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.deliveries["d1"].Status; got != StatusPending || sender.calls.Load() != 1 {
		t.Fatalf("expected pending retry, status=%s calls=%d", got, sender.calls.Load())
	}
	now = now.Add(2 * time.Second)
	if _, err := d.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.deliveries["d1"].Status; got != StatusSucceeded || sender.calls.Load() != 2 {
		t.Fatalf("expected success, status=%s calls=%d", got, sender.calls.Load())
	}
}

func TestHTTPSenderSendsIdempotencyKey(t *testing.T) {
	var key string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	sender := &HTTPSender{Client: server.Client(), Policy: EndpointPolicy{AllowHTTP: true, AllowPrivate: true}}
	d := delivery("event-42")
	d.Endpoint = server.URL
	if err := sender.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if key != "event-42" {
		t.Fatalf("missing idempotency key %q", key)
	}
}

func TestHTTPSenderRejectsPrivateEndpointByDefault(t *testing.T) {
	sender := &HTTPSender{Policy: EndpointPolicy{AllowHTTP: true}}
	d := delivery("d1")
	d.Endpoint = "http://127.0.0.1/hook"
	if err := sender.Send(context.Background(), d); !IsPermanent(err) {
		t.Fatalf("expected permanent policy error, got %v", err)
	}
}

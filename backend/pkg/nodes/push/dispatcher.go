package push

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"time"
)

type Dispatcher struct {
	Store        Store
	Sender       Sender
	PollInterval time.Duration
	BatchSize    int
	BaseDelay    time.Duration
	MaxDelay     time.Duration
	Now          func() time.Time

	randMu sync.Mutex
	rand   *rand.Rand
}

func (d *Dispatcher) defaults() {
	if d.PollInterval <= 0 {
		d.PollInterval = time.Second
	}
	if d.BatchSize <= 0 {
		d.BatchSize = 20
	}
	if d.BaseDelay <= 0 {
		d.BaseDelay = time.Second
	}
	if d.MaxDelay <= 0 {
		d.MaxDelay = 5 * time.Minute
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.rand == nil {
		d.rand = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
}

func (d *Dispatcher) Enqueue(ctx context.Context, delivery Delivery, cooldown time.Duration) (bool, error) {
	d.defaults()
	return d.Store.Enqueue(ctx, delivery, cooldown)
}

func (d *Dispatcher) Run(ctx context.Context) error {
	if d.Store == nil || d.Sender == nil {
		return errors.New("push store and sender are required")
	}
	d.defaults()
	ticker := time.NewTicker(d.PollInterval)
	defer ticker.Stop()
	for {
		if _, err := d.RunOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (d *Dispatcher) RunOnce(ctx context.Context) (int, error) {
	d.defaults()
	deliveries, err := d.Store.ClaimDue(ctx, d.Now(), d.BatchSize)
	if err != nil {
		return 0, err
	}
	for _, delivery := range deliveries {
		if err := d.send(ctx, delivery); err != nil {
			return len(deliveries), err
		}
	}
	return len(deliveries), nil
}

func (d *Dispatcher) send(ctx context.Context, delivery Delivery) error {
	err := d.Sender.Send(ctx, delivery)
	if err == nil {
		return d.Store.MarkSucceeded(ctx, delivery.ID, d.Now())
	}
	message := err.Error()
	if IsPermanent(err) || delivery.Attempts >= delivery.MaxAttempts {
		return d.Store.MarkDead(ctx, delivery.ID, d.Now(), message)
	}
	return d.Store.MarkRetry(ctx, delivery.ID, d.Now().Add(d.backoff(delivery.Attempts, time.Duration(delivery.RetryIntervalMS)*time.Millisecond)), message)
}

func (d *Dispatcher) backoff(attempt int, configuredBase time.Duration) time.Duration {
	delay := configuredBase
	if delay <= 0 {
		delay = d.BaseDelay
	}
	for i := 1; i < attempt && delay < d.MaxDelay; i++ {
		delay *= 2
	}
	if delay > d.MaxDelay {
		delay = d.MaxDelay
	}
	d.randMu.Lock()
	jitter := time.Duration(d.rand.Int63n(int64(delay)/4 + 1))
	d.randMu.Unlock()
	return delay + jitter
}

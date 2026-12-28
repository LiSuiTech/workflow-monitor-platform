package push

import (
	"context"
	"sort"
	"sync"
	"time"
)

type MemoryStore struct {
	mu         sync.Mutex
	deliveries map[string]Delivery
	cooldowns  map[string]time.Time
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{deliveries: make(map[string]Delivery), cooldowns: make(map[string]time.Time)}
}

func (s *MemoryStore) Enqueue(_ context.Context, delivery Delivery, cooldown time.Duration) (bool, error) {
	if err := delivery.Validate(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.deliveries[delivery.ID]; exists {
		return false, nil
	}
	now := time.Now()
	if expiry, exists := s.cooldowns[delivery.DedupKey]; exists && expiry.After(now) {
		return false, nil
	}
	delivery.Status = StatusPending
	delivery.CreatedAt = now
	delivery.UpdatedAt = now
	if delivery.NextAttemptAt.IsZero() {
		delivery.NextAttemptAt = now
	}
	s.deliveries[delivery.ID] = clone(delivery)
	if cooldown > 0 {
		s.cooldowns[delivery.DedupKey] = now.Add(cooldown)
	}
	return true, nil
}

func (s *MemoryStore) ClaimDue(_ context.Context, now time.Time, limit int) ([]Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 20
	}
	ids := make([]string, 0)
	for id, delivery := range s.deliveries {
		if (delivery.Status == StatusPending || delivery.Status == StatusRunning) && !delivery.NextAttemptAt.After(now) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) > limit {
		ids = ids[:limit]
	}
	result := make([]Delivery, 0, len(ids))
	for _, id := range ids {
		delivery := s.deliveries[id]
		delivery.Status = StatusRunning
		delivery.Attempts++
		delivery.UpdatedAt = now
		s.deliveries[id] = delivery
		result = append(result, clone(delivery))
	}
	return result, nil
}

func (s *MemoryStore) MarkSucceeded(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delivery := s.deliveries[id]
	delivery.Status = StatusSucceeded
	delivery.CompletedAt = &at
	delivery.UpdatedAt = at
	delivery.LastError = ""
	s.deliveries[id] = delivery
	return nil
}

func (s *MemoryStore) MarkRetry(_ context.Context, id string, next time.Time, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delivery := s.deliveries[id]
	delivery.Status = StatusPending
	delivery.NextAttemptAt = next
	delivery.LastError = message
	delivery.UpdatedAt = time.Now()
	s.deliveries[id] = delivery
	return nil
}

func (s *MemoryStore) MarkDead(_ context.Context, id string, at time.Time, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delivery := s.deliveries[id]
	delivery.Status = StatusDead
	delivery.CompletedAt = &at
	delivery.UpdatedAt = at
	delivery.LastError = message
	s.deliveries[id] = delivery
	return nil
}

func clone(delivery Delivery) Delivery {
	delivery.Payload = append([]byte(nil), delivery.Payload...)
	if delivery.Headers != nil {
		delivery.Headers = map[string]string{}
		for key, value := range delivery.Headers {
			delivery.Headers[key] = value
		}
	}
	return delivery
}

package storage

import (
	"context"
	"fmt"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func (s *LocalStore) ListPushTargets(context.Context) ([]domain.PushTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	return append([]domain.PushTarget(nil), s.data.PushTargets...), nil
}

func (s *LocalStore) GetPushTarget(_ context.Context, id string) (*domain.PushTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	for i := range s.data.PushTargets {
		if s.data.PushTargets[i].ID == id {
			t := s.data.PushTargets[i]
			return &t, nil
		}
	}
	return nil, fmt.Errorf("push target %s not found", id)
}

func (s *LocalStore) SavePushTarget(_ context.Context, t *domain.PushTarget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	for i := range s.data.PushTargets {
		if s.data.PushTargets[i].ID == t.ID {
			s.data.PushTargets[i] = *t
			return s.persist()
		}
	}
	s.data.PushTargets = append(s.data.PushTargets, *t)
	return s.persist()
}

func (s *LocalStore) DeletePushTarget(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	out := s.data.PushTargets[:0]
	for _, t := range s.data.PushTargets {
		if t.ID != id {
			out = append(out, t)
		}
	}
	s.data.PushTargets = out
	return s.persist()
}

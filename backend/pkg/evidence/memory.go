package evidence

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// MemoryStore keeps uploaded objects in process memory for tests.
type MemoryStore struct {
	mu      sync.Mutex
	objects map[string]storedObject
}

type storedObject struct {
	ContentType string
	Data        []byte
	UploadedAt  time.Time
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{objects: map[string]storedObject{}}
}

func (s *MemoryStore) Enabled() bool { return true }

func (s *MemoryStore) Put(_ context.Context, key, contentType string, data []byte) error {
	if key == "" {
		return fmt.Errorf("empty object key")
	}
	cp := append([]byte(nil), data...)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = storedObject{ContentType: contentType, Data: cp, UploadedAt: time.Now().UTC()}
	return nil
}

func (s *MemoryStore) PresignGET(_ context.Context, key string, expiry time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.objects[key]; !ok {
		return "", fmt.Errorf("object %s not found", key)
	}
	if expiry <= 0 {
		expiry = time.Hour
	}
	return fmt.Sprintf("memory://%s?expiry_sec=%d", key, int(expiry.Seconds())), nil
}

func (s *MemoryStore) Get(key string) ([]byte, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[key]
	if !ok {
		return nil, "", false
	}
	return append([]byte(nil), obj.Data...), obj.ContentType, true
}

func (s *MemoryStore) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.objects))
	for k := range s.objects {
		out = append(out, k)
	}
	return out
}

// Package merge aligns algorithm results by decoded frame identity.
package merge

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
)

var ErrCapacity = errors.New("merge buffer capacity reached")

type AlgorithmResult struct {
	Frame       contracts.FrameRef `json:"frame"`
	AlgorithmID string             `json:"algorithm_id"`
	ModelID     string             `json:"model_id"`
	Detections  []domain.Detection `json:"detections"`
	Failure     string             `json:"failure,omitempty"`
}

type MergedFrame struct {
	Frame      contracts.FrameRef `json:"frame"`
	Detections []domain.Detection `json:"detections"`
	Received   []string           `json:"received_algorithms"`
	Missing    []string           `json:"missing_algorithms,omitempty"`
	Failures   map[string]string  `json:"algorithm_failures,omitempty"`
	Degraded   bool               `json:"degraded"`
}

type bucket struct {
	frame    contracts.FrameRef
	expected map[string]struct{}
	results  map[string]AlgorithmResult
	created  time.Time
	emitted  bool
}

type Merger struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	buckets map[string]*bucket
}

func NewMerger(ttl time.Duration, maxBufferedFrames int) *Merger {
	if ttl <= 0 {
		ttl = 750 * time.Millisecond
	}
	if maxBufferedFrames <= 0 {
		maxBufferedFrames = 256
	}
	return &Merger{ttl: ttl, max: maxBufferedFrames, now: time.Now, buckets: make(map[string]*bucket)}
}

// Add is idempotent for a completed frame. The bool is true exactly once, when
// a complete result becomes available for downstream rendering and evaluation.
func (m *Merger) Add(result AlgorithmResult, expectedAlgorithms []string) (MergedFrame, bool, error) {
	if err := validateResult(result, expectedAlgorithms); err != nil {
		return MergedFrame{}, false, err
	}
	key := result.Frame.Key()
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.buckets[key]
	if !ok {
		if len(m.buckets) >= m.max {
			m.pruneLocked()
		}
		if len(m.buckets) >= m.max {
			for key, existing := range m.buckets {
				if existing.emitted {
					delete(m.buckets, key)
				}
			}
		}
		if len(m.buckets) >= m.max {
			return MergedFrame{}, false, ErrCapacity
		}
		b = &bucket{frame: result.Frame, expected: stringSet(expectedAlgorithms), results: make(map[string]AlgorithmResult), created: m.now()}
		m.buckets[key] = b
	}
	if b.emitted {
		return MergedFrame{}, false, nil
	}
	if b.frame != result.Frame {
		return MergedFrame{}, false, fmt.Errorf("frame identity collision for %s", key)
	}
	if len(b.expected) != len(expectedAlgorithms) || !sameSet(b.expected, stringSet(expectedAlgorithms)) {
		return MergedFrame{}, false, fmt.Errorf("expected algorithm set changed for frame %s", key)
	}
	result.Detections = append([]domain.Detection(nil), result.Detections...)
	b.results[result.AlgorithmID] = result
	if len(b.results) != len(b.expected) {
		return MergedFrame{}, false, nil
	}
	merged := buildMerged(b, false)
	b.emitted = true
	return merged, true, nil
}

// FlushExpired emits timed-out frames once with explicit missing/degraded state.
func (m *Merger) FlushExpired() []MergedFrame {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := m.now().Add(-m.ttl)
	keys := make([]string, 0)
	for key, b := range m.buckets {
		if !b.emitted && b.created.Before(cutoff) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := make([]MergedFrame, 0, len(keys))
	for _, key := range keys {
		b := m.buckets[key]
		out = append(out, buildMerged(b, true))
		b.emitted = true
	}
	m.pruneLocked()
	return out
}

func (m *Merger) pruneLocked() {
	cutoff := m.now().Add(-2 * m.ttl)
	for key, b := range m.buckets {
		if b.emitted && b.created.Before(cutoff) {
			delete(m.buckets, key)
		}
	}
}

func buildMerged(b *bucket, timedOut bool) MergedFrame {
	merged := MergedFrame{Frame: b.frame, Failures: make(map[string]string), Degraded: timedOut}
	received := make([]string, 0, len(b.results))
	for algorithmID := range b.expected {
		result, ok := b.results[algorithmID]
		if !ok {
			merged.Missing = append(merged.Missing, algorithmID)
			merged.Degraded = true
			continue
		}
		received = append(received, algorithmID)
		if result.Failure != "" {
			merged.Failures[algorithmID] = result.Failure
			merged.Degraded = true
		}
		for _, detection := range result.Detections {
			detection.Algorithm = algorithmID
			detection.ModelID = result.ModelID
			merged.Detections = append(merged.Detections, detection)
		}
	}
	sort.Strings(received)
	sort.Strings(merged.Missing)
	merged.Received = received
	sort.Slice(merged.Detections, func(i, j int) bool {
		a, c := merged.Detections[i], merged.Detections[j]
		if a.Algorithm != c.Algorithm {
			return a.Algorithm < c.Algorithm
		}
		if a.Label != c.Label {
			return a.Label < c.Label
		}
		if a.BBox.X != c.BBox.X {
			return a.BBox.X < c.BBox.X
		}
		return a.BBox.Y < c.BBox.Y
	})
	if len(merged.Failures) == 0 {
		merged.Failures = nil
	}
	return merged
}

func validateResult(result AlgorithmResult, expected []string) error {
	if err := result.Frame.Validate(); err != nil {
		return err
	}
	if result.AlgorithmID == "" || result.ModelID == "" {
		return errors.New("algorithm_id and model_id are required")
	}
	if len(expected) == 0 {
		return errors.New("expected algorithm set is empty")
	}
	set := stringSet(expected)
	if len(set) != len(expected) {
		return errors.New("expected algorithm set contains duplicates")
	}
	if _, ok := set[result.AlgorithmID]; !ok {
		return fmt.Errorf("unexpected algorithm %q", result.AlgorithmID)
	}
	for _, detection := range result.Detections {
		if err := detection.Validate(); err != nil {
			return fmt.Errorf("algorithm %s: %w", result.AlgorithmID, err)
		}
	}
	return nil
}

func stringSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}

func sameSet(a, b map[string]struct{}) bool {
	for value := range a {
		if _, ok := b[value]; !ok {
			return false
		}
	}
	return true
}

package merge

import (
	"errors"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
)

func frame(id uint64) contracts.FrameRef {
	return contracts.FrameRef{WorkflowID: "wf-video", WorkflowVersion: 7, StreamID: "cam-01", FrameID: id, TimestampMS: 1700000000000 + int64(id), Width: 1920, Height: 1080}
}

func result(id uint64, algorithm string) AlgorithmResult {
	return AlgorithmResult{Frame: frame(id), AlgorithmID: algorithm, ModelID: "yolo-v1", Detections: []domain.Detection{{Label: "person", Confidence: .91, BBox: domain.BBox{X: .1, Y: .2, Width: .3, Height: .6}}}}
}

func TestAddAlignsOutOfOrderResultsAndEmitsOnce(t *testing.T) {
	m := NewMerger(time.Second, 8)
	if _, ready, err := m.Add(result(1, "fire"), []string{"person", "fire"}); err != nil || ready {
		t.Fatalf("first result: ready=%v err=%v", ready, err)
	}
	merged, ready, err := m.Add(result(1, "person"), []string{"fire", "person"})
	if err != nil || !ready {
		t.Fatalf("second result: ready=%v err=%v", ready, err)
	}
	if len(merged.Detections) != 2 || merged.Degraded || len(merged.Missing) != 0 {
		t.Fatalf("unexpected merged result: %+v", merged)
	}
	if merged.Detections[0].Algorithm != "fire" {
		t.Fatalf("results are not deterministic: %+v", merged.Detections)
	}
	if _, ready, err = m.Add(result(1, "person"), []string{"fire", "person"}); err != nil || ready {
		t.Fatalf("duplicate emitted again: ready=%v err=%v", ready, err)
	}
}

func TestAddRejectsChangedExpectedSet(t *testing.T) {
	m := NewMerger(time.Second, 8)
	_, _, _ = m.Add(result(1, "person"), []string{"person", "fire"})
	if _, _, err := m.Add(result(1, "fire"), []string{"fire", "vehicle"}); err == nil {
		t.Fatal("expected changed algorithm set to fail")
	}
}

func TestFlushExpiredMarksMissingAlgorithms(t *testing.T) {
	m := NewMerger(time.Second, 8)
	now := time.Unix(1000, 0)
	m.now = func() time.Time { return now }
	_, _, _ = m.Add(result(1, "person"), []string{"person", "fire"})
	now = now.Add(2 * time.Second)
	frames := m.FlushExpired()
	if len(frames) != 1 || !frames[0].Degraded || len(frames[0].Missing) != 1 || frames[0].Missing[0] != "fire" {
		t.Fatalf("unexpected timeout result: %+v", frames)
	}
	if again := m.FlushExpired(); len(again) != 0 {
		t.Fatalf("expired frame emitted twice: %+v", again)
	}
}

func TestCapacityFailsWithoutDroppingExistingFrame(t *testing.T) {
	m := NewMerger(time.Second, 1)
	_, _, _ = m.Add(result(1, "person"), []string{"person"})
	if _, _, err := m.Add(result(2, "person"), []string{"person"}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected capacity error, got %v", err)
	}
}

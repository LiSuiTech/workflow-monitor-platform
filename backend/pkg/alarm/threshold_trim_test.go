package alarm

import (
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestPerLabelThresholdTrimmedKeys(t *testing.T) {
	params := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{
		" 人 ": {Threshold: 0.8, ConsecutiveFrames: 2},
	}}
	dets := []domain.Detection{
		{Label: "人", Confidence: 0.7, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.1, Height: 0.1}},
	}
	if got := FilterByThreshold(dets, params, nil); len(got) != 0 {
		t.Fatalf("expected conf 0.7 filtered by trimmed per_label threshold 0.8, got %d", len(got))
	}
	dets[0].Confidence = 0.9
	tracker := NewConsecutiveTracker()
	if got := tracker.Accept(dets, params); len(got) != 0 {
		t.Fatalf("first frame should be held by consecutive_frames=2, got %d", len(got))
	}
	if got := tracker.Accept(dets, params); len(got) != 1 {
		t.Fatalf("second consecutive frame should pass, got %d", len(got))
	}
	if th, ok := LookupPerLabel(params.PerLabel, "人"); !ok || th.Threshold != 0.8 {
		t.Fatalf("LookupPerLabel trim mismatch: %+v ok=%v", th, ok)
	}
}

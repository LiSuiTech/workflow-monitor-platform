package alarm

import (
	"sync"
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestConsecutiveTrackerCountsFramesNotBoxes(t *testing.T) {
	tr := NewConsecutiveTracker()
	params := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{
		"小汽车": {Threshold: 0.5, ConsecutiveFrames: 2},
	}}
	twoCars := []domain.Detection{
		{Label: "小汽车", Confidence: 0.8, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.05, Height: 0.05}},
		{Label: "小汽车", Confidence: 0.7, BBox: domain.BBox{X: 0.4, Y: 0.4, Width: 0.05, Height: 0.05}},
	}
	if got := tr.Accept(twoCars, params); len(got) != 0 {
		t.Fatalf("frame 1 with 2 boxes must not satisfy consecutive_frames=2, got %d", len(got))
	}
	if got := tr.Accept(twoCars, params); len(got) != 2 {
		t.Fatalf("frame 2 should pass both boxes, got %d", len(got))
	}
}

func TestConsecutiveTrackerConcurrentAccept(t *testing.T) {
	tr := NewConsecutiveTracker()
	params := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{
		"小汽车": {Threshold: 0.5, ConsecutiveFrames: 1},
	}}
	dets := []domain.Detection{{Label: "小汽车", Confidence: 0.8, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.05, Height: 0.05}}}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				tr.Accept(dets, params)
			}
		}()
	}
	wg.Wait()
}

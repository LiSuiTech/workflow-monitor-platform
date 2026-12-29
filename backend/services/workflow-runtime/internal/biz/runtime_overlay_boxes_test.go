package biz

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func TestMergeOverlayBoxesHoldsAndUpdates(t *testing.T) {
	t0 := time.Now()
	car1 := domain.Detection{Label: "小汽车", Confidence: 0.8, BBox: domain.BBox{X: 0.20, Y: 0.30, Width: 0.03, Height: 0.06}}
	boxes := mergeOverlayBoxes(nil, []domain.Detection{car1}, t0)

	// 下一轮漏检，保持期内的框不消失。
	held := mergeOverlayBoxes(boxes, nil, t0.Add(500*time.Millisecond))
	if got := liveOverlayDetections(&liveFrame{overlayBoxes: held}, t0.Add(500*time.Millisecond)); len(got) != 1 {
		t.Fatalf("expected box held during brief miss, got %d", len(got))
	}

	// 下一轮同一辆车轻微移动：更新坐标且不产生重复框。
	moved := car1
	moved.BBox.X = 0.22
	boxes = mergeOverlayBoxes(held, []domain.Detection{moved}, t0.Add(time.Second))
	if len(boxes) != 1 || boxes[0].det.BBox.X != 0.22 {
		t.Fatalf("expected updated position without duplicate, got %+v", boxes)
	}

	// 超过保持时间未再检出则清除。
	boxes = mergeOverlayBoxes(boxes, nil, t0.Add(3500*time.Millisecond))
	if len(boxes) != 0 {
		t.Fatalf("expected expired boxes removed, got %d", len(boxes))
	}
}

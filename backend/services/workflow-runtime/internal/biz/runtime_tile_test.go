package biz

import (
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestTileRectsCoverFrameWithOverlap(t *testing.T) {
	rects := tileRects(1920, 1080, 3, 2, 0.15)
	if len(rects) != 6 {
		t.Fatalf("want 6 tiles, got %d", len(rects))
	}
	if rects[0].x1 != 0 || rects[0].y1 != 0 {
		t.Fatalf("first tile should start at origin: %+v", rects[0])
	}
	last := rects[len(rects)-1]
	if last.x2 != 1920 || last.y2 != 1080 {
		t.Fatalf("last tile should reach frame edge: %+v", last)
	}
}

func TestMapTileDetectionAndNMS(t *testing.T) {
	rect := pixelRect{0, 540, 640, 1080}
	det := domain.Detection{Label: "小汽车", Confidence: 0.68, BBox: domain.BBox{X: 0.45, Y: 0.42, Width: 0.10, Height: 0.18}}
	mapped := mapTileDetection(det, rect, 1920, 1080)
	if mapped.BBox.X < 0.14 || mapped.BBox.X > 0.16 {
		t.Fatalf("mapped x = %v, want about 0.15", mapped.BBox.X)
	}
	if mapped.BBox.Y < 0.70 || mapped.BBox.Y > 0.73 {
		t.Fatalf("mapped y = %v, want about 0.71", mapped.BBox.Y)
	}
	kept := nmsDetections([]domain.Detection{
		{Label: "小汽车", Confidence: 0.7, BBox: domain.BBox{X: 0.15, Y: 0.74, Width: 0.04, Height: 0.09}},
		{Label: "公交车", Confidence: 0.5, BBox: domain.BBox{X: 0.152, Y: 0.742, Width: 0.04, Height: 0.09}},
		{Label: "小汽车", Confidence: 0.6, BBox: domain.BBox{X: 0.40, Y: 0.74, Width: 0.04, Height: 0.09}},
		{Label: "cell phone", Confidence: 0.8, BBox: domain.BBox{X: 0.36, Y: 0.72, Width: 0.03, Height: 0.08}},
	}, 0.45)
	if len(kept) != 3 {
		t.Fatalf("expected overlap of car/bus to collapse, got %d", len(kept))
	}
	if !labelAllowed("小汽车", []string{"小汽车", "货车"}) || labelAllowed("cell phone", []string{"小汽车", "货车"}) {
		t.Fatal("label filter should keep configured vehicle labels only")
	}
	if shouldTileInfer(768, 432) || !shouldTileInfer(1920, 1080) || !shouldTileInfer(1280, 720) {
		t.Fatal("tiling should apply to 720p/1080p frames and not to 768x432 camera streams")
	}
}

func TestOverheadParkedVehicleRelabelShape(t *testing.T) {
	car := domain.Detection{Label: "cell phone", Confidence: 0.86, BBox: domain.BBox{X: 0.30, Y: 0.70, Width: 0.024, Height: 0.090}}
	if !looksLikeOverheadParkedVehicle(car) {
		t.Fatal("overhead parked car mislabeled as cell phone should be accepted")
	}
	partial := domain.Detection{Label: "cell phone", Confidence: 0.71, BBox: domain.BBox{X: 0.40, Y: 0.66, Width: 0.022, Height: 0.035}}
	if looksLikeOverheadParkedVehicle(partial) {
		t.Fatal("partial short box should not be relabeled")
	}
	square := domain.Detection{Label: "cell phone", Confidence: 0.36, BBox: domain.BBox{X: 0.50, Y: 0.66, Width: 0.020, Height: 0.019}}
	if looksLikeOverheadParkedVehicle(square) {
		t.Fatal("small square cell phone should not be relabeled")
	}
	low := car
	low.Confidence = 0.26
	if looksLikeOverheadParkedVehicle(low) {
		t.Fatal("low confidence cell phone should not be relabeled")
	}
	labels := tileRequestLabels([]string{"小汽车", "货车"})
	if len(labels) != 3 || labels[2] != "cell phone" {
		t.Fatalf("tile request should ask for cell phone, got %v", labels)
	}
	if !canRelabelAsCar([]string{"小汽车", "货车"}) || canRelabelAsCar([]string{"人"}) {
		t.Fatal("relabel only when 小汽车 is configured")
	}
}

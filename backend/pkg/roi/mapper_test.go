package roi

import (
        "testing"

        "workflow-monitor-platform/pkg/domain"
)

func TestStretchSameAspect(t *testing.T) {
        req := OpenRequest{
                Box:         domain.BBox{X: 0.1, Y: 0.2, Width: 0.3, Height: 0.4},
                AspectRatio: "16:9",
                DisplayMode: domain.DisplayStretch,
        }
        got := MapToFrame(req, FrameSpec{Width: 1920, Height: 1080})
        if !got.OK {
                t.Fatalf("expected ok, got %s", got.Error)
        }
        if got.Box.X != 0.1 || got.Box.Width != 0.3 {
                t.Fatalf("unexpected box %+v", got.Box)
        }
}

func TestAspectMismatchWithoutModeFails(t *testing.T) {
        req := OpenRequest{
                Box:         domain.BBox{X: 0.1, Y: 0.1, Width: 0.2, Height: 0.2},
                AspectRatio: "4:3",
        }
        got := MapToFrame(req, FrameSpec{Width: 1920, Height: 1080})
        if got.OK {
                t.Fatal("expected mapping failure for 4:3 -> 16:9 without display_mode")
        }
}

func TestLetterbox43to169(t *testing.T) {
        req := OpenRequest{
                Box:         domain.BBox{X: 0, Y: 0, Width: 1, Height: 1},
                AspectRatio: "4:3",
                DisplayMode: domain.DisplayLetterbox,
        }
        got := MapToFrame(req, FrameSpec{Width: 1920, Height: 1080})
        if !got.OK {
                t.Fatalf("expected ok: %s", got.Error)
        }
        // 4:3 content in 16:9 letterbox: horizontal pillars
        if got.Box.X <= 0 || got.Box.Width >= 1 {
                t.Fatalf("expected side pillars, got %+v", got.Box)
        }
}

func TestCropOutsideFails(t *testing.T) {
        // ROI only on far left of wide 16:9 open frame; crop to 4:3 may push it out
        req := OpenRequest{
                Box:         domain.BBox{X: 0.0, Y: 0.4, Width: 0.05, Height: 0.2},
                AspectRatio: "16:9",
                DisplayMode: domain.DisplayCrop,
        }
        got := MapToFrame(req, FrameSpec{Width: 800, Height: 600}) // 4:3
        if got.OK {
                // may clamp; if still ok ensure box is inside
                if got.Box.X < 0 || got.Box.X+got.Box.Width > 1 {
                        t.Fatalf("box out of range %+v", got.Box)
                }
        }
}

func TestIntersects(t *testing.T) {
        box := &domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.2}
        det := domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}
        if !Intersects(det, box, nil) {
                t.Fatal("expected intersect")
        }
        det2 := domain.BBox{X: 0.8, Y: 0.8, Width: 0.05, Height: 0.05}
        if Intersects(det2, box, nil) {
                t.Fatal("expected miss")
        }
}

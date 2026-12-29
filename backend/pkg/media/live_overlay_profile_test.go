package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestPreviewDownscaleDrawsOverlayAtOutputSize(t *testing.T) {
	width, height := 1920, 1080
	rgb := make([]byte, width*height*3)
	for i := 0; i < len(rgb); i += 3 {
		rgb[i], rgb[i+1], rgb[i+2] = 180, 180, 180
	}
	overlay := &LiveOverlay{
		ROIOpen: true,
		ROIBox:  &domain.BBox{X: 0.04, Y: 0.04, Width: 0.92, Height: 0.92},
		Detections: []domain.Detection{{
			Label: "小汽车", Confidence: 0.91,
			BBox: domain.BBox{X: 0.30, Y: 0.40, Width: 0.12, Height: 0.16},
		}},
	}
	hd, err := EncodeLiveJPEGProfile(rgb, width, height, overlay, 92, 0)
	if err != nil {
		t.Fatal(err)
	}
	smooth, err := EncodeLiveJPEGProfile(rgb, width, height, overlay, 92, 854)
	if err != nil {
		t.Fatal(err)
	}
	hdImg, err := jpeg.Decode(bytes.NewReader(hd))
	if err != nil {
		t.Fatal(err)
	}
	smImg, err := jpeg.Decode(bytes.NewReader(smooth))
	if err != nil {
		t.Fatal(err)
	}
	if hdImg.Bounds().Dx() != 1920 || smImg.Bounds().Dx() != 854 {
		t.Fatalf("unexpected sizes hd=%v smooth=%v", hdImg.Bounds(), smImg.Bounds())
	}
	hdH := blueBandHeight(hdImg)
	smH := blueBandHeight(smImg)
	t.Logf("label band height hd=%d smooth=%d", hdH, smH)
	if smH < hdH-4 {
		t.Fatalf("smooth label was scaled down: hd=%d smooth=%d", hdH, smH)
	}
	if dir := os.Getenv("WMP_OVERLAY_OUT"); dir != "" {
		_ = os.WriteFile(dir+"/overlay-original.jpg", hd, 0644)
		_ = os.WriteFile(dir+"/overlay-smooth.jpg", smooth, 0644)
	}
}

func blueBandHeight(img image.Image) int {
	b := img.Bounds()
	minY, maxY := b.Max.Y, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(bl>>8)
			if b8 > 140 && b8 > r8+40 && b8 > g8+20 && r8 < 120 {
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
				break
			}
		}
	}
	if maxY < minY {
		return 0
	}
	// Height of the first contiguous blue label band near the box top.
	start := -1
	best := 0
	run := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		blue := false
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(bl>>8)
			if b8 > 140 && b8 > r8+40 && b8 > g8+20 && r8 < 120 {
				blue = true
				break
			}
		}
		if blue {
			if start < 0 {
				start = y
			}
			run++
		} else if run > 0 {
			if run > best && run < 80 {
				best = run
			}
			run = 0
			start = -1
		}
	}
	if run > best && run < 80 {
		best = run
	}
	return best
}

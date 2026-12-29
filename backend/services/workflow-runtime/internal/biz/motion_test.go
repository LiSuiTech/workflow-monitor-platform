package biz

import (
	"math/rand"
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func naturalScene(w, h int) []byte {
	src := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			src[i] = byte(120 + x*60/w)
			src[i+1] = byte(110 + y*50/h)
			src[i+2] = 130
		}
	}
	rnd := rand.New(rand.NewSource(123))
	for k := 0; k < 160; k++ {
		x0 := rnd.Intn(w - 40)
		y0 := rnd.Intn(h - 40)
		rw, rh := 5+rnd.Intn(70), 5+rnd.Intn(60)
		c := [3]byte{byte(rnd.Intn(256)), byte(rnd.Intn(256)), byte(rnd.Intn(256))}
		for y := y0; y < y0+rh && y < h; y++ {
			for x := x0; x < x0+rw && x < w; x++ {
				i := (y*w + x) * 3
				src[i], src[i+1], src[i+2] = c[0], c[1], c[2]
			}
		}
	}
	return src
}

func TestEstimateCameraShiftLargeRegion(t *testing.T) {
	w, h := 1280, 720
	src := naturalScene(w, h)
	ox, oy := 48, -24
	dst := make([]byte, len(src))
	for y := 0; y < h; y++ {
		sy := y - oy
		if sy < 0 || sy >= h {
			continue
		}
		for x := 0; x < w; x++ {
			sx := x - ox
			if sx < 0 || sx >= w {
				continue
			}
			di, si := (y*w+x)*3, (sy*w+sx)*3
			copy(dst[di:di+3], src[si:si+3])
		}
	}
	dx, dy, ok := estimateCameraShiftPixels(src, dst, w, h)
	if !ok || absInt(dx-ox) > 8 || absInt(dy-oy) > 8 {
		t.Fatalf("shift=(%d,%d) ok=%v, want near (%d,%d)", dx, dy, ok, ox, oy)
	}
}

func TestEstimateCameraShiftRejectsFlatScene(t *testing.T) {
	w, h := 1280, 720
	flat := make([]byte, w*h*3)
	for i := range flat {
		flat[i] = 128
	}
	if _, _, ok := estimateCameraShiftPixels(flat, flat, w, h); ok {
		t.Fatal("flat textureless scene should not report reliable global shift")
	}
}

func TestDedupeOverlayBoxesRemovesNested(t *testing.T) {
	a := liveOverlayBox{det: domain.Detection{Label: "小汽车", Confidence: 0.8, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.04, Height: 0.06}}}
	b := liveOverlayBox{det: domain.Detection{Label: "小汽车", Confidence: 0.6, BBox: domain.BBox{X: 0.11, Y: 0.11, Width: 0.03, Height: 0.04}}}
	got := dedupeOverlayBoxes([]liveOverlayBox{a, b})
	if len(got) != 1 || got[0].det.Confidence != 0.8 {
		t.Fatalf("expected nested duplicate removed keeping high conf, got %+v", got)
	}
}

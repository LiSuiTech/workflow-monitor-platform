package biz

import (
	"math"
	"math/rand"
	"strconv"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

const tw, th = 480, 270

func testSync() *liveSync {
	l := newLiveSync()
	l.always, l.w, l.h, l.s, l.maxDelay = true, tw, th, 1, 0.6
	return l
}

func tAt(i int) float64 { return 100 + float64(i)*0.04 }

func feed(l *liveSync, from, to int) {
	for i := from; i <= to; i++ {
		l.push(strconv.Itoa(i+1), []byte{1}, nil, tAt(i), 0, 0, false)
	}
}

func car(cx, cy float64) domain.Detection {
	return domain.Detection{Label: "小汽车", Confidence: 0.8, BBox: domain.BBox{X: (cx - 10) / tw, Y: (cy - 6) / th, Width: 20.0 / tw, Height: 12.0 / th}}
}

func obsAt(l *liveSync, i int, lat float64, d ...domain.Detection) {
	l.observe(l.find(strconv.Itoa(i+1)), d, tAt(i)+lat)
}

func centerX(d domain.Detection) float64 { return (d.BBox.X + d.BBox.Width/2) * tw }

func TestTrackInterpolatesForShownFrame(t *testing.T) {
	l := testSync()
	feed(l, 0, 20)
	obsAt(l, 0, 0.1, car(100, 100))
	obsAt(l, 5, 0.1, car(110, 100))
	obsAt(l, 10, 0.1, car(120, 100))
	got := l.render(l.find("8")) // 第 7 帧，位于 5 和 10 之间 40%
	if len(got) != 1 || math.Abs(centerX(got[0])-114) > 0.5 {
		t.Fatalf("want x=114, got %+v", got)
	}
	feed(l, 21, 60)
	if d := l.latest().t - l.shown.t; math.Abs(d-0.3) > 0.05 {
		t.Fatalf("delay %.2f, want about 0.30", d)
	}
}

func TestTrackLinksFastNonOverlappingObject(t *testing.T) {
	l := testSync()
	feed(l, 0, 30)
	obsAt(l, 0, 0.1, car(100, 100), car(100, 200))
	obsAt(l, 8, 0.1, car(140, 100), car(100, 200)) // 位移两个车长，前后无重叠
	obsAt(l, 16, 0.1, car(180, 100), car(100, 200))
	if len(l.tracks) != 2 {
		t.Fatalf("want 2 tracks, got %d", len(l.tracks))
	}
	got := l.render(l.find("13"))
	if len(got) != 2 {
		t.Fatalf("want 2 boxes, got %d", len(got))
	}
	for _, d := range got {
		want := 100.0
		if d.BBox.Y*th < 150 {
			want = 160
		}
		if math.Abs(centerX(d)-want) > 0.5 {
			t.Fatalf("x=%.1f want %.1f", centerX(d), want)
		}
	}
}

func TestTrackDropsVanishedObject(t *testing.T) {
	l := testSync()
	feed(l, 0, 60)
	obsAt(l, 0, 0.1, car(200, 100))
	obsAt(l, 5, 0.1, car(200, 100))
	obsAt(l, 10, 0.1)
	if n := len(l.render(l.find("9"))); n != 1 {
		t.Fatalf("brief miss should be bridged, got %d", n)
	}
	obsAt(l, 15, 0.1)
	obsAt(l, 20, 0.1)
	if n := len(l.render(l.find("21"))); n != 0 {
		t.Fatalf("vanished object still shown: %d", n)
	}
	// 识别中断后框也会过期。
	obsAt(l, 25, 0.1, car(200, 100))
	if n := len(l.render(l.find("56"))); n != 0 {
		t.Fatalf("stale object still shown: %d", n)
	}
}

func TestTrackSlowInferenceFallsBackToLimitedExtrapolation(t *testing.T) {
	l := testSync()
	l.maxDelay = 0.4
	feed(l, 0, 70)
	obsAt(l, 0, 0.8, car(100, 100))
	obsAt(l, 10, 0.8, car(110, 100))
	obsAt(l, 30, 0.8, car(130, 100)) // 25 px/s
	if d := l.targetDelay(); d > 0.4+1e-9 {
		t.Fatalf("delay %.2f exceeds cap", d)
	}
	got := l.render(l.find("41"))
	if len(got) != 1 || math.Abs(centerX(got[0])-140) > 1 {
		t.Fatalf("want extrapolated x=140, got %+v", got)
	}
	got = l.render(l.find("61"))
	if len(got) != 1 || math.Abs(centerX(got[0])-(130+25*syncMaxExtrap)) > 1 {
		t.Fatalf("extrapolation not limited: %+v", got)
	}
}

func noiseGray(seed int64) *grayImg {
	r := rand.New(rand.NewSource(seed))
	g := &grayImg{w: tw, h: th, px: make([]byte, tw*th)}
	cells := make([]byte, (tw/6+1)*(th/6+1))
	r.Read(cells)
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			g.px[y*tw+x] = cells[(y/6)*(tw/6+1)+x/6]
		}
	}
	return g
}

func TestTrackSceneCutClearsState(t *testing.T) {
	a, b := noiseGray(1), noiseGray(2)
	if _, _, cut := cameraMotion(a, b, 0, 0); !cut {
		t.Fatal("scene cut not detected")
	}
	moved := &grayImg{w: tw, h: th, px: make([]byte, tw*th)}
	for y := 0; y < th; y++ {
		copy(moved.px[y*tw+3:y*tw+tw], a.px[y*tw:y*tw+tw-3])
	}
	dx, dy, cut := cameraMotion(a, moved, 0, 0)
	if cut || math.Abs(dx-3) > 0.5 || math.Abs(dy) > 0.5 {
		t.Fatalf("camera motion = %.1f,%.1f cut=%v", dx, dy, cut)
	}
	l := testSync()
	feed(l, 0, 10)
	obsAt(l, 0, 0.1, car(100, 100))
	obsAt(l, 5, 0.1, car(100, 100))
	shown := l.push("12", []byte{1}, b, tAt(11), 0, 0, true)
	if len(l.tracks) != 0 || len(l.frames) != 1 || shown.id != "12" {
		t.Fatal("state not cleared after cut")
	}
}

func TestTrackVisualFollowWithoutVelocity(t *testing.T) {
	bg, obj := noiseGray(3), noiseGray(4)
	for i := range bg.px {
		bg.px[i] = 90 + bg.px[i]/8
	}
	l := testSync()
	for i := 0; i <= 10; i++ {
		g := &grayImg{w: tw, h: th, px: append([]byte(nil), bg.px...)}
		x0 := 100 + 2*i
		for y := 0; y < 12; y++ {
			copy(g.px[(94+y)*tw+x0-10:(94+y)*tw+x0+10], obj.px[y*tw:y*tw+20])
		}
		l.push(strconv.Itoa(i+1), []byte{1}, g, tAt(i), 0, 0, false)
	}
	obsAt(l, 0, 0.2, car(100, 100))
	got := l.render(l.find("11"))
	if len(got) != 1 || math.Abs(centerX(got[0])-120) > 1.5 {
		t.Fatalf("want x=120, got %+v", got)
	}
}

func TestLiveSyncResetsOnReconnectAndRepublish(t *testing.T) {
	uc := &RuntimeUsecase{live: newLiveHub()}
	inst := &domain.WorkflowInstance{ID: "i", WorkflowID: "w", WorkflowVer: 1}
	meta := ports.FrameMeta{StreamID: "s", FrameID: "1", Width: 64, Height: 48, RGB: make([]byte, 64*48*3)}
	res := domain.FrameResult{Detections: []domain.Detection{car(240, 130)}}
	uc.rememberPreviewFrame(inst, "d", meta)
	item := uc.live.frames["i"]
	uc.overlayDetectionsNow(item, time.Now()) // 激活
	step := func(id string) {
		meta.FrameID = id
		uc.rememberPreviewFrame(inst, "d", meta)
	}
	count := func() int { return len(uc.overlayDetectionsNow(item, time.Now())) }
	step("2")
	uc.rememberLiveFrame(inst, "d", meta, res)
	if count() != 1 {
		t.Fatal("expected box")
	}
	old := meta
	meta.Generation = 1
	step("3")
	uc.rememberLiveFrame(inst, "d", old, res)
	if count() != 0 {
		t.Fatal("boxes survived reconnect")
	}
	uc.rememberLiveFrame(inst, "d", meta, res)
	step("4")
	next := *inst
	next.WorkflowVer = 2
	uc.rememberLiveFrame(&next, "d", meta, domain.FrameResult{})
	if count() != 0 {
		t.Fatal("boxes survived republish")
	}
	uc.resetLiveSync("i")
	if item.sync != nil {
		t.Fatal("sync not reset")
	}
}

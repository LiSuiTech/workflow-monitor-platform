package biz

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

var syncEpoch = time.Now()

func syncClock(t time.Time) float64 { return t.Sub(syncEpoch).Seconds() + 1000 }

func frameClock(meta ports.FrameMeta, now time.Time) float64 {
	if meta.TimestampMs > 0 {
		t := time.UnixMilli(meta.TimestampMs)
		if d := now.Sub(t); d > -time.Second && d < 5*time.Second {
			return syncClock(t)
		}
	}
	return syncClock(now)
}

func syncConfigKey(inst *domain.WorkflowInstance) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%d/%s", inst.WorkflowID, inst.WorkflowVer, strings.Join(inst.ActiveLabels, ","))
	for _, m := range []map[string]string{inst.ModelOverrides, inst.AlgorithmOverrides} {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString("|" + k + "=" + m[k])
		}
	}
	return b.String()
}

// syncPreview 把预览帧送入同步缓冲，返回应显示的帧。返回 nil 表示沿用旧的直出方式。
func syncPreview(l *liveSync, deviceID string, meta ports.FrameMeta, rgb []byte, now time.Time) *syncFrame {
	if meta.Width <= 0 || meta.Height <= 0 || len(rgb) != meta.Width*meta.Height*3 {
		return nil
	}
	wall := frameClock(meta, now)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.mixed {
		return nil
	}
	if l.device != "" && l.device != deviceID {
		// 同一实例多路设备共用一个预览位，无法建立单一时间轴。
		l.reset()
		l.mixed = true
		return nil
	}
	if l.w != meta.Width || l.h != meta.Height || l.stream != meta.StreamID || l.gen != meta.Generation {
		l.reset()
		l.w, l.h, l.s = meta.Width, meta.Height, trackScale(meta.Width)
		l.stream, l.gen = meta.StreamID, meta.Generation
	}
	l.device = deviceID
	if !l.active(wall) {
		if len(l.frames) > 0 {
			l.reset()
		}
		return nil
	}
	gray := makeGray(rgb, l.w, l.h, l.s)
	var dx, dy float64
	cut := false
	if prev := l.latest(); prev != nil && prev.gray != nil {
		dx, dy, cut = cameraMotion(prev.gray, gray, l.camVX, l.camVY)
	}
	return l.push(meta.FrameID, rgb, gray, wall, dx, dy, cut)
}

func syncObserve(l *liveSync, inst *domain.WorkflowInstance, deviceID string, meta ports.FrameMeta, dets []domain.Detection, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.mixed || len(l.frames) == 0 || l.device != deviceID {
		return
	}
	key := syncConfigKey(inst)
	if key != l.cfg {
		l.cfg = key
		l.tracks, l.rounds = nil, nil
		l.ver++
	}
	if meta.Generation != l.gen || meta.StreamID != l.stream {
		return
	}
	// 找不到对应帧说明它早于一次画面跳变或重置，丢弃这轮过期结果。
	if f := l.find(meta.FrameID); f != nil {
		l.observe(f, dets, syncClock(now))
	}
}

// syncView 返回当前显示帧及其对应的框。
func syncView(l *liveSync, now time.Time) (string, []byte, []domain.Detection, float64, bool) {
	if l == nil {
		return "", nil, nil, 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	c := syncClock(now)
	l.touch(c)
	if l.mixed || l.shown == nil || l.shown.rgb == nil {
		return "", nil, nil, 0, false
	}
	var dets []domain.Detection
	if c-l.lastWall < 2 {
		dets = l.render(l.shown)
	}
	return l.shown.id, l.shown.rgb, dets, l.latest().t - l.shown.t, true
}

func (uc *RuntimeUsecase) resetLiveSync(instanceID string) {
	if uc.live == nil {
		return
	}
	uc.live.mu.Lock()
	defer uc.live.mu.Unlock()
	if item := uc.live.frames[instanceID]; item != nil {
		item.sync = nil
		item.overlayBoxes = nil
		item.detRGB, item.detFrameID = nil, ""
		item.annSeq++
	}
}

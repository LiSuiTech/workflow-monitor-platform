package biz

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/media"
	"workflow-monitor-platform/pkg/ports"
	"workflow-monitor-platform/pkg/roi"
)

type liveDetection struct {
	Label      string      `json:"label"`
	Confidence float64     `json:"confidence"`
	BBox       domain.BBox `json:"bbox"`
	InROI      bool        `json:"in_roi"`
}

type liveSnapshot struct {
	InstanceID      string              `json:"instance_id"`
	Name            string              `json:"name"`
	Status          string              `json:"status"`
	DeviceID        string              `json:"device_id,omitempty"`
	FrameID         string              `json:"frame_id,omitempty"`
	Width           int                 `json:"width"`
	Height          int                 `json:"height"`
	ProcessedFrames uint64              `json:"processed_frames"`
	FPS             float64             `json:"fps"`
	PreviewFPS      float64             `json:"preview_fps,omitempty"`
	PreviewDelayMs  int                 `json:"preview_delay_ms,omitempty"`
	InferFPS        float64             `json:"infer_fps,omitempty"`
	ROIOpen         bool                `json:"roi_open"`
	DetectionCount  int                 `json:"detection_count"`
	Detections      []liveDetection     `json:"detections"`
	UpdatedAt       string              `json:"updated_at,omitempty"`
	HasFrame        bool                `json:"has_frame"`
	Alarms          []domain.AlarmEvent `json:"alarms"`
}

type liveOverlayBox struct {
	det      domain.Detection
	lastSeen time.Time
}

type liveFrame struct {
	deviceID          string
	frameID           string
	width             int
	height            int
	rgb               []byte
	sync              *liveSync
	overlayBoxes      []liveOverlayBox
	detRGB            []byte
	detFrameID        string
	shiftMu           sync.Mutex
	shiftDX           int
	shiftDY           int
	shiftRawSeq       uint64
	shiftDetFrame     string
	roiOpen           bool
	roiBox            *domain.BBox
	roiPoly           []domain.Point
	processed         uint64
	fps               float64 // inference fps
	previewFPS        float64
	previewDriven     bool
	updated           time.Time
	windowFrom        time.Time
	windowHits        int
	previewWindowFrom time.Time
	previewWindowHits int

	rawSeq        uint64
	annSeq        uint64
	cachedRawSeq  uint64
	cachedRawJPEG []byte
	cachedAnnSeq  uint64
	cachedAnnJPEG []byte
	profileJPEG   map[string]profileJPEG
	notify        chan struct{}
	encodeMu      sync.Mutex
	encodeLocks   map[string]*sync.Mutex
}

func (f *liveFrame) lockEncodeKey(key string) *sync.Mutex {
	f.encodeMu.Lock()
	defer f.encodeMu.Unlock()
	if f.encodeLocks == nil {
		f.encodeLocks = map[string]*sync.Mutex{}
	}
	m := f.encodeLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		f.encodeLocks[key] = m
	}
	return m
}

type liveHub struct {
	mu     sync.Mutex
	frames map[string]*liveFrame
}

func newLiveHub() *liveHub {
	return &liveHub{frames: map[string]*liveFrame{}}
}

func (f *liveFrame) broadcastLocked() {
	if f.notify != nil {
		close(f.notify)
	}
	f.notify = make(chan struct{})
}

func (uc *RuntimeUsecase) ensureLiveItemLocked(instanceID string, now time.Time) *liveFrame {
	item := uc.live.frames[instanceID]
	if item == nil {
		item = &liveFrame{
			windowFrom:        now,
			previewWindowFrom: now,
			notify:            make(chan struct{}),
		}
		uc.live.frames[instanceID] = item
	}
	return item
}

// rememberPreviewFrame updates the live RGB preview buffer at full preview FPS
// without waiting for throttled inference, keeping the latest detections and ROI
// overlay intact so MJPEG viewers see smooth video with real-time boxes.
func (uc *RuntimeUsecase) rememberPreviewFrame(inst *domain.WorkflowInstance, deviceID string, meta ports.FrameMeta) {
	if uc.live == nil || len(meta.RGB) == 0 {
		return
	}
	now := time.Now()
	rgb := append([]byte(nil), meta.RGB...)

	uc.live.mu.Lock()
	item := uc.ensureLiveItemLocked(inst.ID, now)
	if item.sync == nil {
		item.sync = newLiveSync()
	}
	ls := item.sync
	uc.live.mu.Unlock()
	frameID := meta.FrameID
	if shown := syncPreview(ls, deviceID, meta, rgb, now); shown != nil {
		frameID, rgb = shown.id, shown.rgb
	}

	uc.live.mu.Lock()
	defer uc.live.mu.Unlock()
	if !item.previewDriven && inst.ROIState != nil && !item.roiOpen && item.roiBox == nil && len(item.roiPoly) == 0 {
		item.roiOpen = inst.ROIState.Open
		item.roiBox = roiBoxOf(inst, meta)
		item.roiPoly = append([]domain.Point(nil), inst.ROIState.Polygon...)
	}
	item.previewDriven = true
	item.deviceID = deviceID
	item.frameID = frameID
	item.width = meta.Width
	item.height = meta.Height
	item.rgb = rgb
	item.previewWindowHits++
	elapsed := now.Sub(item.previewWindowFrom).Seconds()
	if elapsed >= 1 {
		item.previewFPS = float64(item.previewWindowHits) / elapsed
		item.previewWindowFrom = now
		item.previewWindowHits = 0
	}
	item.updated = now
	item.rawSeq++
	item.annSeq++
	item.broadcastLocked()
}

// rememberROIState pushes ROI open/close/box updates to the live overlay
// immediately so users see ROI changes on the stream without waiting for
// the next inference cycle.
func (uc *RuntimeUsecase) rememberROIState(inst *domain.WorkflowInstance) {
	if uc.live == nil || inst == nil {
		return
	}
	now := time.Now()
	uc.live.mu.Lock()
	defer uc.live.mu.Unlock()
	item := uc.live.frames[inst.ID]
	if item == nil {
		return
	}
	if inst.ROIState == nil || !inst.ROIState.Open {
		item.roiOpen = false
		item.roiBox = nil
		item.roiPoly = nil
	} else {
		item.roiOpen = true
		item.roiBox = roiBoxOf(inst, ports.FrameMeta{Width: item.width, Height: item.height})
		item.roiPoly = append([]domain.Point(nil), inst.ROIState.Polygon...)
	}
	item.updated = now
	item.annSeq++
	item.broadcastLocked()
}

func (uc *RuntimeUsecase) rememberLiveFrame(inst *domain.WorkflowInstance, deviceID string, meta ports.FrameMeta, res domain.FrameResult) {
	if uc.live == nil {
		return
	}
	now := time.Now()
	roiBox := roiBoxOf(inst, meta)
	dets := append([]domain.Detection(nil), res.Detections...)

	uc.live.mu.Lock()
	var ls *liveSync
	if cur := uc.live.frames[inst.ID]; cur != nil {
		ls = cur.sync
	}
	uc.live.mu.Unlock()
	if ls != nil {
		syncObserve(ls, inst, deviceID, meta, dets, now)
	}

	uc.live.mu.Lock()
	defer uc.live.mu.Unlock()
	item := uc.ensureLiveItemLocked(inst.ID, now)
	item.deviceID = deviceID
	if !item.previewDriven || len(item.rgb) == 0 {
		item.frameID = meta.FrameID
		item.width = meta.Width
		item.height = meta.Height
		item.rgb = append([]byte(nil), meta.RGB...)
		item.rawSeq++
	}
	// 把上一轮框先按两轮识别帧之间的整体镜头位移平移到新坐标系，再做关联匹配与去重。
	if len(item.detRGB) == meta.Width*meta.Height*3 && len(meta.RGB) == meta.Width*meta.Height*3 && item.detFrameID != "" && item.detFrameID != meta.FrameID && item.width > 0 {
		if sdx, sdy, ok := estimateCameraShiftPixels(item.detRGB, meta.RGB, meta.Width, meta.Height); ok {
			for i := range item.overlayBoxes {
				if shifted, ok := shiftBBoxPixels(item.overlayBoxes[i].det.BBox, float64(sdx), float64(sdy), item.width, item.height); ok {
					item.overlayBoxes[i].det.BBox = shifted
				}
			}
		}
	}
	item.overlayBoxes = mergeOverlayBoxes(item.overlayBoxes, dets, now)
	item.detRGB = meta.RGB
	item.detFrameID = meta.FrameID
	item.roiOpen = res.ROIOpen
	item.roiBox = roiBox
	if inst.ROIState != nil {
		item.roiPoly = append([]domain.Point(nil), inst.ROIState.Polygon...)
	} else {
		item.roiPoly = nil
	}
	item.processed++
	item.windowHits++
	elapsed := now.Sub(item.windowFrom).Seconds()
	if elapsed >= 1 {
		item.fps = float64(item.windowHits) / elapsed
		item.windowFrom = now
		item.windowHits = 0
	}
	item.updated = now
	item.annSeq++
	item.broadcastLocked()
}

func roiBoxOf(inst *domain.WorkflowInstance, meta ports.FrameMeta) *domain.BBox {
	if inst.ROIState == nil || !inst.ROIState.Open {
		return nil
	}
	if inst.ROIState.Source == "drone_open" || (inst.ROIState.AspectRatio != "" && meta.Width > 0) {
		mapped := roi.MapToFrame(roi.OpenRequest{
			Box:         derefROIBox(inst.ROIState.Box),
			Polygon:     inst.ROIState.Polygon,
			AspectRatio: inst.ROIState.AspectRatio,
			DisplayMode: inst.ROIState.DisplayMode,
			RefWidth:    inst.ROIState.RefWidth,
			RefHeight:   inst.ROIState.RefHeight,
		}, roi.FrameSpec{Width: meta.Width, Height: meta.Height, DisplayMode: frameDisplayMode(meta)})
		if mapped.OK && mapped.Box != nil {
			b := *mapped.Box
			return &b
		}
	}
	if inst.ROIState.Box != nil {
		b := *inst.ROIState.Box
		return &b
	}
	return nil
}

func derefROIBox(b *domain.BBox) domain.BBox {
	if b == nil {
		return domain.BBox{}
	}
	return *b
}

type profileJPEG struct {
	seq uint64
	jpg []byte
}

func (uc *RuntimeUsecase) encodeLiveItem(item *liveFrame, annotated bool) ([]byte, uint64, error) {
	return uc.encodeLiveItemProfile(item, annotated, "hd")
}

func (uc *RuntimeUsecase) encodeLiveItemProfile(item *liveFrame, annotated bool, profile string) ([]byte, uint64, error) {
	spec := media.ParseLivePreviewProfile(profile)
	cacheKey := spec.Name
	if annotated {
		cacheKey = "ann:" + spec.Name
	} else {
		cacheKey = "raw:" + spec.Name
	}
	// 不同码率/原始与标注画面使用各自独立的编码锁并行出图；
	// 同一 cacheKey 的多个观众共享同一把锁和缓存 JPEG，不重复编码。
	keyMu := item.lockEncodeKey(cacheKey)
	keyMu.Lock()
	defer keyMu.Unlock()

	uc.live.mu.Lock()
	if len(item.rgb) == 0 {
		uc.live.mu.Unlock()
		return nil, 0, fmt.Errorf("实例还没有可播放的画面")
	}
	var seq uint64
	if annotated {
		seq = item.annSeq
	} else {
		seq = item.rawSeq
	}
	if item.profileJPEG != nil {
		if cached, ok := item.profileJPEG[cacheKey]; ok && cached.seq == seq && len(cached.jpg) > 0 {
			jpg := cached.jpg
			uc.live.mu.Unlock()
			return jpg, seq, nil
		}
	}
	rgb := item.rgb
	ls := item.sync
	width, height := item.width, item.height
	roiOpen := item.roiOpen
	roiPoly := append([]domain.Point(nil), item.roiPoly...)
	var roiBox *domain.BBox
	if item.roiBox != nil {
		b := *item.roiBox
		roiBox = &b
	}
	uc.live.mu.Unlock()

	// 画面和框取自同一帧，避免两者之间插入新帧造成错位。
	_, syncRGB, syncDets, _, synced := syncView(ls, time.Now())
	if synced && len(syncRGB) == width*height*3 {
		rgb = syncRGB
	} else {
		synced = false
	}
	var overlay *media.LiveOverlay
	if annotated {
		if !synced {
			syncDets = uc.legacyOverlayDetections(item, time.Now())
		}
		overlay = &media.LiveOverlay{
			Detections: syncDets,
			ROIOpen:    roiOpen,
			ROIBox:     roiBox,
			ROIPolygon: roiPoly,
		}
	}

	jpg, err := media.EncodeLiveJPEGProfile(rgb, width, height, overlay, spec.Quality, spec.MaxWidth)
	if err != nil {
		return nil, 0, err
	}

	uc.live.mu.Lock()
	current := item.rawSeq
	if annotated {
		current = item.annSeq
	}
	if current == seq {
		if item.profileJPEG == nil {
			item.profileJPEG = map[string]profileJPEG{}
		}
		item.profileJPEG[cacheKey] = profileJPEG{seq: seq, jpg: jpg}
	}
	uc.live.mu.Unlock()
	return jpg, seq, nil
}

func (uc *RuntimeUsecase) LiveJPEG(instanceID string, annotated bool) ([]byte, error) {
	return uc.LiveJPEGProfile(instanceID, annotated, "hd")
}

func (uc *RuntimeUsecase) LiveJPEGProfile(instanceID string, annotated bool, profile string) ([]byte, error) {
	if uc.live == nil {
		return nil, fmt.Errorf("live hub is not configured")
	}
	uc.live.mu.Lock()
	item := uc.live.frames[instanceID]
	uc.live.mu.Unlock()
	if item == nil {
		return nil, fmt.Errorf("实例还没有可播放的画面")
	}
	jpg, _, err := uc.encodeLiveItemProfile(item, annotated, profile)
	return jpg, err
}

// LiveJPEGWait blocks until a newer frame (seq > lastSeq) is available or ctx is
// canceled, then returns the shared cached JPEG bytes and the new sequence number.
func (uc *RuntimeUsecase) LiveJPEGWait(ctx context.Context, instanceID string, annotated bool, lastSeq uint64) ([]byte, uint64, error) {
	return uc.LiveJPEGWaitProfile(ctx, instanceID, annotated, "hd", lastSeq)
}

func (uc *RuntimeUsecase) LiveJPEGWaitProfile(ctx context.Context, instanceID string, annotated bool, profile string, lastSeq uint64) ([]byte, uint64, error) {
	if uc.live == nil {
		return nil, lastSeq, fmt.Errorf("live hub is not configured")
	}
	for {
		uc.live.mu.Lock()
		item := uc.live.frames[instanceID]
		if item == nil || len(item.rgb) == 0 {
			uc.live.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, lastSeq, ctx.Err()
			case <-time.After(80 * time.Millisecond):
				continue
			}
		}
		var seq uint64
		if annotated {
			seq = item.annSeq
		} else {
			seq = item.rawSeq
		}
		if seq > lastSeq {
			uc.live.mu.Unlock()
			return uc.encodeLiveItemProfile(item, annotated, profile)
		}
		ch := item.notify
		uc.live.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, lastSeq, ctx.Err()
		case <-ch:
		}
	}
}

func (uc *RuntimeUsecase) LiveStatus(ctx context.Context, instanceID string) (*liveSnapshot, error) {
	inst, err := uc.GetInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	out := &liveSnapshot{
		InstanceID: inst.ID,
		Name:       inst.Name,
		Status:     string(inst.Status),
		Detections: []liveDetection{},
		Alarms:     []domain.AlarmEvent{},
	}
	if inst.ROIState != nil {
		out.ROIOpen = inst.ROIState.Open
	}
	if uc.live != nil {
		uc.live.mu.Lock()
		item := uc.live.frames[instanceID]
		roiOpen := false
		var roiBox *domain.BBox
		var roiPoly []domain.Point
		var ls *liveSync
		if item != nil {
			ls = item.sync
			out.DeviceID = item.deviceID
			out.FrameID = item.frameID
			out.Width = item.width
			out.Height = item.height
			out.ProcessedFrames = item.processed
			out.InferFPS = item.fps
			out.PreviewFPS = item.previewFPS
			if item.previewFPS > 0 {
				out.FPS = item.previewFPS
			} else {
				out.FPS = item.fps
			}
			roiOpen = item.roiOpen
			roiBox = item.roiBox
			roiPoly = item.roiPoly
			out.ROIOpen = item.roiOpen || out.ROIOpen
			out.HasFrame = len(item.rgb) > 0
			if !item.updated.IsZero() {
				out.UpdatedAt = item.updated.Format(time.RFC3339Nano)
			}
		}
		uc.live.mu.Unlock()
		if item != nil {
			id, _, dets, delay, synced := syncView(ls, time.Now())
			if synced {
				out.FrameID = id
				out.PreviewDelayMs = int(delay*1000 + 0.5)
			} else {
				dets = uc.legacyOverlayDetections(item, time.Now())
			}
			for _, det := range dets {
				hit := false
				if roiOpen {
					hit = roi.Intersects(det.BBox, roiBox, roiPoly)
					if roiBox == nil && len(roiPoly) == 0 {
						hit = true
					}
				}
				out.Detections = append(out.Detections, liveDetection{
					Label: det.Label, Confidence: det.Confidence, BBox: det.BBox, InROI: hit,
				})
			}
			out.DetectionCount = len(out.Detections)
		}
	}
	alarms, err := uc.ListAlarms(ctx, instanceID, 50)
	if err == nil {
		// 只展示本次启动后产生的告警，避免历史旧配置下的误报一直挂在右侧面板。
		for _, a := range alarms {
			if inst.StartedAt != nil && a.CreatedAt.Before(inst.StartedAt.Add(-5*time.Second)) {
				continue
			}
			out.Alarms = append(out.Alarms, a)
			if len(out.Alarms) >= 30 {
				break
			}
		}
	}
	return out, nil
}

// liveBoxHoldDuration 是识别偶发漏检时的画面保持时间（使用模型真实框坐标，不做位移猜测），
// 仅桥接短暂漏检；超过该时间仍未再次出现才从预览移除。不影响告警判定。
const liveBoxHoldDuration = 700 * time.Millisecond

// mergeOverlayBoxes 按同类标签和重叠度把新一轮识别结果关联到已有展示框上：
// 命中的更新为最新坐标与置信度，未命中的新目标追加，超时的旧框清除。
func mergeOverlayBoxes(existing []liveOverlayBox, dets []domain.Detection, now time.Time) []liveOverlayBox {
	fresh := make([]liveOverlayBox, 0, len(existing)+len(dets))
	for _, b := range existing {
		if now.Sub(b.lastSeen) <= liveBoxHoldDuration {
			fresh = append(fresh, b)
		}
	}
	used := make([]bool, len(fresh))
	for _, det := range dets {
		bestIdx, bestScore := -1, 0.0
		for i, b := range fresh {
			if used[i] {
				continue
			}
			score := overlayMatchScore(det.BBox, b.det.BBox)
			if score > 0 && b.det.Label == det.Label {
				score += 0.5
			}
			if score > bestScore {
				bestScore = score
				bestIdx = i
			}
		}
		if bestIdx >= 0 {
			fresh[bestIdx] = liveOverlayBox{det: det, lastSeen: now}
			used[bestIdx] = true
			continue
		}
		fresh = append(fresh, liveOverlayBox{det: det, lastSeen: now})
		used = append(used, true)
	}
	return dedupeOverlayBoxes(fresh)
}

// dedupeOverlayBoxes 去掉高度重叠或互相嵌套的重复框（例如相邻切片重复检出或保持期叠加出的重影框），保留高置信度框。
func dedupeOverlayBoxes(boxes []liveOverlayBox) []liveOverlayBox {
	sorted := append([]liveOverlayBox(nil), boxes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].det.Confidence > sorted[j].det.Confidence })
	keep := make([]liveOverlayBox, 0, len(sorted))
	for _, cand := range sorted {
		dup := false
		for _, prev := range keep {
			iou := boxIoU(cand.det.BBox, prev.det.BBox)
			if iou >= 0.35 || overlayContainment(cand.det.BBox, prev.det.BBox) >= 0.6 {
				dup = true
				break
			}
		}
		if !dup {
			keep = append(keep, cand)
		}
	}
	return keep
}

func overlayContainment(a, b domain.BBox) float64 {
	ix := minFloat(a.X+a.Width, b.X+b.Width) - maxFloat(a.X, b.X)
	iy := minFloat(a.Y+a.Height, b.Y+b.Height) - maxFloat(a.Y, b.Y)
	if ix <= 0 || iy <= 0 {
		return 0
	}
	areaA, areaB := a.Width*a.Height, b.Width*b.Height
	minArea := areaA
	if areaB < minArea {
		minArea = areaB
	}
	if minArea <= 0 {
		return 0
	}
	return (ix * iy) / minArea
}

func overlayMatchScore(a, b domain.BBox) float64 {
	ax2, ay2 := a.X+a.Width, a.Y+a.Height
	bx2, by2 := b.X+b.Width, b.Y+b.Height
	iw := minFloat(ax2, bx2) - maxFloat(a.X, b.X)
	ih := minFloat(ay2, by2) - maxFloat(a.Y, b.Y)
	if iw <= 0 || ih <= 0 {
		return 0
	}
	inter := iw * ih
	areaA, areaB := a.Width*a.Height, b.Width*b.Height
	minArea := areaA
	if areaB < minArea {
		minArea = areaB
	}
	if minArea <= 0 {
		return 0
	}
	overMin := inter / minArea
	union := areaA + areaB - inter
	iou := 0.0
	if union > 0 {
		iou = inter / union
	}
	// 关联阈值：IoU >= 0.2 或交集占较小框比例 >= 0.45 视为同一目标（跨标签类别抖动也合并，避免一车两框）。
	if iou >= 0.2 || overMin >= 0.45 {
		return overMin + iou
	}
	return 0
}

// liveOverlayDetections 返回当前仍应展示在预览上的框（调用方需持有 live.mu）。
func liveOverlayDetections(item *liveFrame, now time.Time) []domain.Detection {
	if item == nil || len(item.overlayBoxes) == 0 {
		return nil
	}
	out := make([]domain.Detection, 0, len(item.overlayBoxes))
	for _, b := range item.overlayBoxes {
		if now.Sub(b.lastSeen) <= liveBoxHoldDuration {
			out = append(out, b.det)
		}
	}
	return out
}

// overlayDetectionsNow 把最近一次识别得到的框按镜头整体位移平移到当前预览帧位置。
// 位移计算不持有 live.mu，并按预览帧 rawSeq 缓存；匹配失败按零偏移展示原框，绝不因匹配失败删框。
func (uc *RuntimeUsecase) overlayDetectionsNow(item *liveFrame, now time.Time) []domain.Detection {
	if uc == nil || uc.live == nil || item == nil {
		return nil
	}
	uc.live.mu.Lock()
	ls := item.sync
	uc.live.mu.Unlock()
	if _, _, dets, _, ok := syncView(ls, now); ok {
		return dets
	}
	return uc.legacyOverlayDetections(item, now)
}

func (uc *RuntimeUsecase) legacyOverlayDetections(item *liveFrame, now time.Time) []domain.Detection {
	uc.live.mu.Lock()
	boxes := liveOverlayDetections(item, now)
	detRGB, curRGB := item.detRGB, item.rgb
	width, height := item.width, item.height
	rawSeq, detFrameID, frameID := item.rawSeq, item.detFrameID, item.frameID
	uc.live.mu.Unlock()

	if len(boxes) == 0 {
		return nil
	}
	var dxPx, dyPx int
	if width > 0 && height > 0 && detFrameID != "" && detFrameID != frameID && len(detRGB) == width*height*3 && len(curRGB) == width*height*3 {
		item.shiftMu.Lock()
		if item.shiftRawSeq == rawSeq && item.shiftDetFrame == detFrameID {
			dxPx, dyPx = item.shiftDX, item.shiftDY
		} else {
			if dx, dy, ok := estimateCameraShiftPixels(detRGB, curRGB, width, height); ok {
				item.shiftDX, item.shiftDY = dx, dy
			} else {
				item.shiftDX, item.shiftDY = 0, 0
			}
			item.shiftRawSeq = rawSeq
			item.shiftDetFrame = detFrameID
			dxPx, dyPx = item.shiftDX, item.shiftDY
		}
		item.shiftMu.Unlock()
	}
	if dxPx == 0 && dyPx == 0 {
		return boxes
	}
	out := make([]domain.Detection, 0, len(boxes))
	for _, det := range boxes {
		if b, ok := shiftBBoxPixels(det.BBox, float64(dxPx), float64(dyPx), width, height); ok {
			det.BBox = b
			out = append(out, det)
		}
	}
	return out
}

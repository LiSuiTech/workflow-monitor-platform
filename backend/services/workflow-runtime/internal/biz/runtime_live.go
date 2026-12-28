package biz

import (
	"context"
	"fmt"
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
	InstanceID     string           `json:"instance_id"`
	Name           string           `json:"name"`
	Status         string           `json:"status"`
	DeviceID       string           `json:"device_id,omitempty"`
	FrameID        string           `json:"frame_id,omitempty"`
	Width          int              `json:"width"`
	Height         int              `json:"height"`
	ProcessedFrames uint64          `json:"processed_frames"`
	FPS            float64          `json:"fps"`
	ROIOpen        bool             `json:"roi_open"`
	DetectionCount int              `json:"detection_count"`
	Detections     []liveDetection  `json:"detections"`
	UpdatedAt      string           `json:"updated_at,omitempty"`
	HasFrame       bool             `json:"has_frame"`
	Alarms         []domain.AlarmEvent `json:"alarms"`
}

type liveFrame struct {
	deviceID   string
	frameID    string
	width      int
	height     int
	rgb        []byte
	detections []domain.Detection
	roiOpen    bool
	roiBox     *domain.BBox
	roiPoly    []domain.Point
	processed  uint64
	fps        float64
	updated    time.Time
	windowFrom time.Time
	windowHits int
}

type liveHub struct {
	mu     sync.Mutex
	frames map[string]*liveFrame
}

func newLiveHub() *liveHub {
	return &liveHub{frames: map[string]*liveFrame{}}
}

func (uc *RuntimeUsecase) rememberLiveFrame(inst *domain.WorkflowInstance, deviceID string, meta ports.FrameMeta, res domain.FrameResult) {
	if uc.live == nil {
		return
	}
	now := time.Now()
	roiBox := roiBoxOf(inst, meta)
	dets := append([]domain.Detection(nil), res.Detections...)
	rgb := append([]byte(nil), meta.RGB...)

	uc.live.mu.Lock()
	defer uc.live.mu.Unlock()
	item := uc.live.frames[inst.ID]
	if item == nil {
		item = &liveFrame{windowFrom: now}
		uc.live.frames[inst.ID] = item
	}
	item.deviceID = deviceID
	item.frameID = meta.FrameID
	item.width = meta.Width
	item.height = meta.Height
	item.rgb = rgb
	item.detections = dets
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

func (uc *RuntimeUsecase) LiveJPEG(instanceID string, annotated bool) ([]byte, error) {
	if uc.live == nil {
		return nil, fmt.Errorf("live hub is not configured")
	}
	uc.live.mu.Lock()
	item := uc.live.frames[instanceID]
	if item == nil || len(item.rgb) == 0 {
		uc.live.mu.Unlock()
		return nil, fmt.Errorf("实例还没有可播放的画面")
	}
	rgb := append([]byte(nil), item.rgb...)
	width, height := item.width, item.height
	overlay := &media.LiveOverlay{
		Detections: append([]domain.Detection(nil), item.detections...),
		ROIOpen:    item.roiOpen,
		ROIPolygon: append([]domain.Point(nil), item.roiPoly...),
	}
	if item.roiBox != nil {
		b := *item.roiBox
		overlay.ROIBox = &b
	}
	uc.live.mu.Unlock()
	if !annotated {
		overlay = nil
	}
	return media.EncodeLiveJPEG(rgb, width, height, overlay)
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
		if item := uc.live.frames[instanceID]; item != nil {
			out.DeviceID = item.deviceID
			out.FrameID = item.frameID
			out.Width = item.width
			out.Height = item.height
			out.ProcessedFrames = item.processed
			out.FPS = item.fps
			out.ROIOpen = item.roiOpen || out.ROIOpen
			out.HasFrame = len(item.rgb) > 0
			if !item.updated.IsZero() {
				out.UpdatedAt = item.updated.Format(time.RFC3339Nano)
			}
			for _, det := range item.detections {
				hit := false
				if item.roiOpen {
					hit = roi.Intersects(det.BBox, item.roiBox, item.roiPoly)
					if item.roiBox == nil && len(item.roiPoly) == 0 {
						hit = true
					}
				}
				out.Detections = append(out.Detections, liveDetection{
					Label: det.Label, Confidence: det.Confidence, BBox: det.BBox, InROI: hit,
				})
			}
			out.DetectionCount = len(out.Detections)
		}
		uc.live.mu.Unlock()
	}
	alarms, err := uc.ListAlarms(ctx, instanceID, 30)
	if err == nil {
		out.Alarms = alarms
	}
	return out, nil
}


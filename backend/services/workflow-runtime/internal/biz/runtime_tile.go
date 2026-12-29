package biz

import (
	"context"
	"sort"
	"strings"
	"sync"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

const (
	tileMinWidth = 1280
	tileCols     = 3
	tileRows     = 3
	tileOverlap  = 0.15
	tileNMSIoU   = 0.45
)

type pixelRect struct {
	x1, y1, x2, y2 int
}

func tileRects(width, height, cols, rows int, overlap float64) []pixelRect {
	if width <= 0 || height <= 0 || cols <= 0 || rows <= 0 {
		return nil
	}
	tw := float64(width) / float64(cols)
	th := float64(height) / float64(rows)
	out := make([]pixelRect, 0, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			x1 := int(float64(c)*tw - overlap*tw)
			y1 := int(float64(r)*th - overlap*th)
			x2 := int(float64(c+1)*tw + overlap*tw)
			y2 := int(float64(r+1)*th + overlap*th)
			if x1 < 0 {
				x1 = 0
			}
			if y1 < 0 {
				y1 = 0
			}
			if x2 > width {
				x2 = width
			}
			if y2 > height {
				y2 = height
			}
			if x2-x1 < 2 || y2-y1 < 2 {
				continue
			}
			out = append(out, pixelRect{x1, y1, x2, y2})
		}
	}
	return out
}

func cropRGB(rgb []byte, width, height int, rect pixelRect) ([]byte, int, int, bool) {
	if width <= 0 || height <= 0 || len(rgb) != width*height*3 {
		return nil, 0, 0, false
	}
	cw := rect.x2 - rect.x1
	ch := rect.y2 - rect.y1
	if cw <= 0 || ch <= 0 {
		return nil, 0, 0, false
	}
	out := make([]byte, cw*ch*3)
	for y := 0; y < ch; y++ {
		src := ((rect.y1+y)*width + rect.x1) * 3
		dst := y * cw * 3
		copy(out[dst:dst+cw*3], rgb[src:src+cw*3])
	}
	return out, cw, ch, true
}

func mapTileDetection(det domain.Detection, rect pixelRect, width, height int) domain.Detection {
	cw := float64(rect.x2 - rect.x1)
	ch := float64(rect.y2 - rect.y1)
	x1 := (float64(rect.x1) + det.BBox.X*cw) / float64(width)
	y1 := (float64(rect.y1) + det.BBox.Y*ch) / float64(height)
	x2 := (float64(rect.x1) + (det.BBox.X+det.BBox.Width)*cw) / float64(width)
	y2 := (float64(rect.y1) + (det.BBox.Y+det.BBox.Height)*ch) / float64(height)
	det.BBox = domain.BBox{X: x1, Y: y1, Width: x2 - x1, Height: y2 - y1}
	return det
}

func boxIoU(a, b domain.BBox) float64 {
	ax2, ay2 := a.X+a.Width, a.Y+a.Height
	bx2, by2 := b.X+b.Width, b.Y+b.Height
	ix1, iy1 := maxFloat(a.X, b.X), maxFloat(a.Y, b.Y)
	ix2, iy2 := minFloat(ax2, bx2), minFloat(ay2, by2)
	iw, ih := ix2-ix1, iy2-iy1
	if iw <= 0 || ih <= 0 {
		return 0
	}
	inter := iw * ih
	union := a.Width*a.Height + b.Width*b.Height - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// nmsDetections suppresses overlapping boxes across labels so the same parked
// car is not kept twice when one tile calls it a car and another calls it a bus.
func nmsDetections(dets []domain.Detection, iouThreshold float64) []domain.Detection {
	sort.SliceStable(dets, func(i, j int) bool { return dets[i].Confidence > dets[j].Confidence })
	keep := make([]domain.Detection, 0, len(dets))
	for _, det := range dets {
		dup := false
		for _, prev := range keep {
			if boxIoU(det.BBox, prev.BBox) > iouThreshold || overlayContainment(det.BBox, prev.BBox) >= 0.65 {
				dup = true
				break
			}
		}
		if !dup {
			keep = append(keep, det)
		}
	}
	return keep
}

func labelAllowed(label string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, item := range allowed {
		if item == label {
			return true
		}
	}
	return false
}

func (uc *RuntimeUsecase) aerialTileScene(ctx context.Context, inst *domain.WorkflowInstance, deviceID string) bool {
	if deviceID != "" {
		if device, err := uc.store.GetDevice(ctx, deviceID); err == nil && device != nil {
			if device.Type == domain.DeviceDrone || strings.Contains(device.Name, "无人机") {
				return true
			}
		}
	}
	if inst != nil && inst.WorkflowID != "" {
		if wf, err := uc.store.GetWorkflow(ctx, inst.WorkflowID); err == nil && wf != nil && wf.DeviceType == domain.DeviceDrone {
			return true
		}
	}
	return false
}

func shouldTileInfer(width, height int) bool {
	return width >= tileMinWidth && height >= 720
}

// inferPlan runs one model. High-resolution frames (drone 1080p/720p) are also
// split into a 3x3 grid so small parked vehicles survive the 640 letterbox.
// Low-resolution camera streams keep the original single full-frame inference.
func (uc *RuntimeUsecase) inferPlan(ctx context.Context, plan ports.InferRequest) ([]domain.Detection, error) {
	full, err := uc.adapters.Inference.Infer(ctx, plan)
	if err != nil {
		return nil, err
	}
	if !plan.AerialTiles || !shouldTileInfer(plan.Width, plan.Height) {
		return full, nil
	}
	rects := tileRects(plan.Width, plan.Height, tileCols, tileRows, tileOverlap)
	type tileResult struct {
		dets []domain.Detection
		err  error
	}
	results := make([]tileResult, len(rects))

	// 串行跑 9 块切片需要约 1 秒，会让识别帧率掉到 1 FPS 以下、框间隔跳变。
	// 这里用有界并发同时推理，服务端模型信号量再做实际并发限流。
	const tileInferConcurrency = 4
	sem := make(chan struct{}, tileInferConcurrency)
	var wg sync.WaitGroup
	for i, rect := range rects {
		crop, cw, ch, ok := cropRGB(plan.RGB, plan.Width, plan.Height, rect)
		if !ok {
			continue
		}
		tilePlan := plan
		tilePlan.RGB = crop
		tilePlan.Width = cw
		tilePlan.Height = ch
		tilePlan.Geometry = nil
		// YOLO filters by requested labels before returning. Ask for cell phone
		// on tiles so overhead parked cars mislabeled as phones can be recovered.
		tilePlan.Labels = tileRequestLabels(plan.Labels)
		wg.Add(1)
		go func(idx int, req ports.InferRequest) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			dets, err := uc.adapters.Inference.Infer(ctx, req)
			results[idx] = tileResult{dets: dets, err: err}
		}(i, tilePlan)
	}
	wg.Wait()

	merged := append([]domain.Detection(nil), full...)
	var tileErr error
	for i, res := range results {
		if res.err != nil {
			tileErr = res.err
			continue
		}
		rect := rects[i]
		for _, det := range res.dets {
			mapped := mapTileDetection(det, rect, plan.Width, plan.Height)
			if isCellPhoneLabel(mapped.Label) {
				if !looksLikeOverheadParkedVehicle(mapped) || !canRelabelAsCar(plan.Labels) {
					continue
				}
				mapped.Label = "小汽车"
			} else if !labelAllowed(mapped.Label, plan.Labels) {
				continue
			}
			merged = append(merged, mapped)
		}
	}
	filtered := merged[:0]
	for _, det := range merged {
		if labelAllowed(det.Label, plan.Labels) {
			filtered = append(filtered, det)
		}
	}
	out := nmsDetections(filtered, tileNMSIoU)
	if len(out) == 0 && tileErr != nil && len(full) == 0 {
		return nil, tileErr
	}
	return out, nil
}

func isCellPhoneLabel(label string) bool {
	return label == "cell phone" || label == "cell_phone" || label == "手机"
}

func canRelabelAsCar(allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	return labelAllowed("小汽车", allowed)
}

func tileRequestLabels(labels []string) []string {
	if len(labels) == 0 {
		return labels
	}
	for _, label := range labels {
		if isCellPhoneLabel(label) {
			return labels
		}
	}
	out := append([]string(nil), labels...)
	return append(out, "cell phone")
}

// looksLikeOverheadParkedVehicle keeps high-resolution tile boxes that YOLO11n
// calls cell phone but whose size and aspect match a top-down parked car.
// Partial boxes and near-square objects are rejected.
func looksLikeOverheadParkedVehicle(det domain.Detection) bool {
	w, h := det.BBox.Width, det.BBox.Height
	if w <= 0 || h <= 0 || det.Confidence < 0.35 {
		return false
	}
	long, short := w, h
	if h < w {
		long, short = w, h
	} else {
		long, short = h, w
	}
	if long < 0.055 || long > 0.16 {
		return false
	}
	if short < 0.012 || short > 0.05 {
		return false
	}
	ratio := short / long
	return ratio >= 0.18 && ratio <= 0.48
}

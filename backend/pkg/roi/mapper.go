package roi

import (
	"fmt"
	"math"

	"workflow-monitor-platform/pkg/domain"
)

// FrameSpec 实际解码帧规格。
type FrameSpec struct {
	Width       int
	Height      int
	AspectRatio string // optional hint
	DisplayMode domain.DisplayMode
}

// OpenRequest 无人机开框请求中的参考画面信息。
type OpenRequest struct {
	Box         domain.BBox
	Polygon     []domain.Point
	AspectRatio string
	DisplayMode domain.DisplayMode
	RefWidth    int
	RefHeight   int
}

// MapResult ROI 映射结果。
type MapResult struct {
	OK      bool
	Box     *domain.BBox
	Polygon []domain.Point
	Error   string
}

// ParseAspect 解析 "16:9" / "4:3" / "1920:1080" 为宽高比。
func ParseAspect(s string) (float64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty aspect ratio")
	}
	var w, h float64
	if _, err := fmt.Sscanf(s, "%f:%f", &w, &h); err != nil {
		return 0, fmt.Errorf("invalid aspect ratio %q: %w", s, err)
	}
	if w <= 0 || h <= 0 {
		return 0, fmt.Errorf("invalid aspect ratio %q", s)
	}
	return w / h, nil
}

// MapToFrame 将开框时的归一化 ROI 映射到实际解码帧的归一化坐标。
// 规则：
// - 比例一致或 DisplayStretch：直接使用比例坐标
// - DisplayLetterbox：按黑边区域反算
// - DisplayCrop：按裁切视野映射
// - 无法可靠映射时返回失败，调用方应对该帧不识别、不告警
func MapToFrame(req OpenRequest, frame FrameSpec) MapResult {
	if frame.Width <= 0 || frame.Height <= 0 {
		return MapResult{OK: false, Error: "invalid frame size"}
	}
	frameAspect := float64(frame.Width) / float64(frame.Height)

	refAspect, err := refAspectOf(req, frameAspect)
	if err != nil {
		return MapResult{OK: false, Error: err.Error()}
	}

	// 开框请求声明的适配方式优先。解码器在未改变画面尺寸时仍会标成 letterbox，
	// 不能用这个默认值覆盖开框请求，也不能在双方都未声明时把比例不一致当成可映射。
	mode := req.DisplayMode
	if mode == "" {
		mode = frame.DisplayMode
	}
	if mode == "" {
		// 未声明适配方式时，仅允许近似同比例直接映射
		if almostEqual(refAspect, frameAspect, 0.02) {
			return copyOK(req)
		}
		return MapResult{OK: false, Error: "aspect mismatch without display_mode"}
	}

	switch mode {
	case domain.DisplayStretch:
		return copyOK(req)
	case domain.DisplayLetterbox:
		return mapLetterbox(req, refAspect, frameAspect)
	case domain.DisplayCrop:
		return mapCrop(req, refAspect, frameAspect)
	default:
		return MapResult{OK: false, Error: fmt.Sprintf("unknown display_mode %q", mode)}
	}
}

func refAspectOf(req OpenRequest, fallback float64) (float64, error) {
	if req.RefWidth > 0 && req.RefHeight > 0 {
		return float64(req.RefWidth) / float64(req.RefHeight), nil
	}
	if req.AspectRatio != "" {
		return ParseAspect(req.AspectRatio)
	}
	if fallback > 0 {
		return fallback, nil
	}
	return 0, fmt.Errorf("missing reference aspect")
}

func copyOK(req OpenRequest) MapResult {
	var box *domain.BBox
	if req.Box.Width > 0 && req.Box.Height > 0 {
		b := req.Box
		box = &b
	}
	poly := append([]domain.Point(nil), req.Polygon...)
	if box == nil && len(poly) == 0 {
		return MapResult{OK: false, Error: "empty roi"}
	}
	if !validNormBox(box) || !validNormPoly(poly) {
		return MapResult{OK: false, Error: "roi out of normalized range"}
	}
	return MapResult{OK: true, Box: box, Polygon: poly}
}

func mapLetterbox(req OpenRequest, refAspect, frameAspect float64) MapResult {
	// 开框画面以 letterbox 显示在帧中：有效内容居中，上下或左右有黑边。
	// 开框归一化坐标相对“内容区”，需映射到整帧归一化坐标。
	src := copyOK(req)
	if !src.OK {
		return src
	}
	if almostEqual(refAspect, frameAspect, 0.001) {
		return src
	}

	var scaleX, scaleY, offX, offY float64
	if refAspect > frameAspect {
		// 内容更宽，帧上下黑边
		scaleX = 1
		scaleY = frameAspect / refAspect
		offX = 0
		offY = (1 - scaleY) / 2
	} else {
		// 内容更高，帧左右黑边
		scaleY = 1
		scaleX = refAspect / frameAspect
		offY = 0
		offX = (1 - scaleX) / 2
	}

	return transform(src, scaleX, scaleY, offX, offY)
}

func mapCrop(req OpenRequest, refAspect, frameAspect float64) MapResult {
	// 开框画面被裁切填满帧：帧对应开框内容的中心裁切区域。
	src := copyOK(req)
	if !src.OK {
		return src
	}
	if almostEqual(refAspect, frameAspect, 0.001) {
		return src
	}

	var scaleX, scaleY, offX, offY float64
	if refAspect > frameAspect {
		// 开框更宽，左右被裁
		visibleW := frameAspect / refAspect
		scaleX = 1 / visibleW
		scaleY = 1
		offX = -(1 - visibleW) / 2 * scaleX
		offY = 0
	} else {
		visibleH := refAspect / frameAspect
		scaleY = 1 / visibleH
		scaleX = 1
		offY = -(1 - visibleH) / 2 * scaleY
		offX = 0
	}
	out := transform(src, scaleX, scaleY, offX, offY)
	if !out.OK {
		return out
	}
	// 裁切后若 ROI 完全落在可见区外，视为映射失败
	if out.Box != nil {
		if out.Box.X+out.Box.Width <= 0 || out.Box.Y+out.Box.Height <= 0 || out.Box.X >= 1 || out.Box.Y >= 1 {
			return MapResult{OK: false, Error: "roi outside cropped view"}
		}
		// clamp 到帧内
		clampBox(out.Box)
	}
	return out
}

func transform(src MapResult, scaleX, scaleY, offX, offY float64) MapResult {
	var box *domain.BBox
	if src.Box != nil {
		b := domain.BBox{
			X:      src.Box.X*scaleX + offX,
			Y:      src.Box.Y*scaleY + offY,
			Width:  src.Box.Width * scaleX,
			Height: src.Box.Height * scaleY,
		}
		box = &b
	}
	poly := make([]domain.Point, 0, len(src.Polygon))
	for _, p := range src.Polygon {
		poly = append(poly, domain.Point{X: p.X*scaleX + offX, Y: p.Y*scaleY + offY})
	}
	if !validNormBox(box) && len(poly) == 0 {
		return MapResult{OK: false, Error: "transformed roi invalid"}
	}
	return MapResult{OK: true, Box: box, Polygon: poly}
}

func validNormBox(b *domain.BBox) bool {
	if b == nil {
		return true
	}
	if b.Width <= 0 || b.Height <= 0 {
		return false
	}
	if b.X < -0.05 || b.Y < -0.05 || b.X+b.Width > 1.05 || b.Y+b.Height > 1.05 {
		// 允许轻微越界，严格校验在 clamp 前由调用场景处理
		return b.Width > 0 && b.Height > 0
	}
	return true
}

func validNormPoly(poly []domain.Point) bool {
	for _, p := range poly {
		if math.IsNaN(p.X) || math.IsNaN(p.Y) {
			return false
		}
	}
	return true
}

func clampBox(b *domain.BBox) {
	if b.X < 0 {
		b.Width += b.X
		b.X = 0
	}
	if b.Y < 0 {
		b.Height += b.Y
		b.Y = 0
	}
	if b.X+b.Width > 1 {
		b.Width = 1 - b.X
	}
	if b.Y+b.Height > 1 {
		b.Height = 1 - b.Y
	}
}

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

// Intersects 判断检测框中心点是否落在 ROI 内（矩形或多边形）。
func Intersects(det domain.BBox, roiBox *domain.BBox, roiPoly []domain.Point) bool {
	cx := det.X + det.Width/2
	cy := det.Y + det.Height/2
	if roiBox != nil {
		return cx >= roiBox.X && cx <= roiBox.X+roiBox.Width &&
			cy >= roiBox.Y && cy <= roiBox.Y+roiBox.Height
	}
	if len(roiPoly) >= 3 {
		return pointInPolygon(cx, cy, roiPoly)
	}
	return false
}

func pointInPolygon(x, y float64, poly []domain.Point) bool {
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		xi, yi := poly[i].X, poly[i].Y
		xj, yj := poly[j].X, poly[j].Y
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

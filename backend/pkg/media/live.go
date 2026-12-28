package media

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"workflow-monitor-platform/pkg/domain"
)

//go:embed fonts/NotoSansSC-Regular.otf
var cjkFontBytes []byte

var (
	fontOnce sync.Once
	cjkFace  font.Face
	fontErr  error
	// fontMu guards cjkFace: a font.Face is not safe for concurrent use, and
	// several live MJPEG streams plus alarm snapshots render labels in parallel.
	fontMu sync.Mutex
)

func loadFace(size float64) (font.Face, error) {
	fontOnce.Do(func() {
		parsed, err := opentype.Parse(cjkFontBytes)
		if err != nil {
			fontErr = err
			return
		}
		cjkFace, fontErr = opentype.NewFace(parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	})
	return cjkFace, fontErr
}

// Category colors keep the same object type the same color across the live
// view and alarm snapshots.
var (
	colorPerson     = color.RGBA{R: 34, G: 197, B: 94, A: 255}   // 行人：绿色
	colorMotor      = color.RGBA{R: 37, G: 99, B: 235, A: 255}   // 机动车：蓝色
	colorNonMotor   = color.RGBA{R: 249, G: 115, B: 22, A: 255}  // 非机动车：橙色
	colorOtherClass = color.RGBA{R: 168, G: 85, B: 247, A: 255}  // 其它类别：紫色
)

var (
	personLabels = map[string]bool{
		"人": true, "行人": true, "人员": true, "person": true, "pedestrian": true,
	}
	// Checked before motor vehicles so that "非机动车" is not matched by "机动车".
	nonMotorLabels = map[string]bool{
		"自行车": true, "电动车": true, "摩托车": true, "电动车/摩托车": true, "非机动车": true,
		"bicycle": true, "motorcycle": true, "motorbike": true,
	}
	motorLabels = map[string]bool{
		"小汽车": true, "汽车": true, "轿车": true, "车": true, "机动车": true, "货车": true, "卡车": true,
		"公交车": true, "巴士": true, "car": true, "truck": true, "bus": true, "van": true,
	}
)

func colorFor(label string) color.RGBA {
	key := strings.ToLower(strings.TrimSpace(label))
	switch {
	case personLabels[key]:
		return colorPerson
	case nonMotorLabels[key]:
		return colorNonMotor
	case motorLabels[key]:
		return colorMotor
	default:
		return colorOtherClass
	}
}

// DrawLabeledDetections draws category-colored boxes with a Chinese label and a
// two-decimal confidence on an RGB frame (used for alarm snapshots).
func DrawLabeledDetections(rgb []byte, width, height int, detections []domain.Detection) error {
	if width <= 0 || height <= 0 || len(rgb) != width*height*3 {
		return fmt.Errorf("RGB buffer does not match frame dimensions")
	}
	img := rgbToRGBA(rgb, width, height)
	drawDetectionBoxes(img, width, height, detections)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			o := img.PixOffset(x, y)
			i := (y*width + x) * 3
			rgb[i], rgb[i+1], rgb[i+2] = img.Pix[o], img.Pix[o+1], img.Pix[o+2]
		}
	}
	return nil
}

func drawDetectionBoxes(img *image.RGBA, width, height int, detections []domain.Detection) {
	for _, det := range detections {
		x1 := int(det.BBox.X * float64(width))
		y1 := int(det.BBox.Y * float64(height))
		x2 := int((det.BBox.X + det.BBox.Width) * float64(width))
		y2 := int((det.BBox.Y + det.BBox.Height) * float64(height))
		c := colorFor(det.Label)
		strokeRect(img, image.Rect(x1, y1, x2, y2), c, 3)
		label := fmt.Sprintf("%s %.2f", det.Label, det.Confidence)
		tw := textWidth(label)
		ty := y1 - 4
		if ty < 20 {
			ty = y1 + 20
		}
		lx := x1
		if lx+tw+8 > width {
			lx = width - tw - 8
		}
		if lx < 0 {
			lx = 0
		}
		fillRect(img, image.Rect(lx, ty-18, lx+tw+8, ty+6), c)
		drawText(img, lx+4, ty, label, color.White)
	}
}

func rgbToRGBA(rgb []byte, width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 3
			o := img.PixOffset(x, y)
			img.Pix[o] = rgb[i]
			img.Pix[o+1] = rgb[i+1]
			img.Pix[o+2] = rgb[i+2]
			img.Pix[o+3] = 255
		}
	}
	return img
}

func strokeRect(img *image.RGBA, rect image.Rectangle, c color.RGBA, thickness int) {
	bounds := img.Bounds()
	rect = rect.Intersect(bounds)
	if rect.Empty() {
		return
	}
	for n := 0; n < thickness; n++ {
		r := image.Rect(rect.Min.X+n, rect.Min.Y+n, rect.Max.X-n, rect.Max.Y-n)
		if r.Empty() {
			return
		}
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetRGBA(x, r.Min.Y, c)
			img.SetRGBA(x, r.Max.Y-1, c)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			img.SetRGBA(r.Min.X, y, c)
			img.SetRGBA(r.Max.X-1, y, c)
		}
	}
}

func fillRect(img *image.RGBA, rect image.Rectangle, c color.RGBA) {
	rect = rect.Intersect(img.Bounds())
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func blendRect(img *image.RGBA, rect image.Rectangle, c color.RGBA, alpha float64) {
	rect = rect.Intersect(img.Bounds())
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			o := img.PixOffset(x, y)
			img.Pix[o] = uint8(float64(img.Pix[o])*(1-alpha) + float64(c.R)*alpha)
			img.Pix[o+1] = uint8(float64(img.Pix[o+1])*(1-alpha) + float64(c.G)*alpha)
			img.Pix[o+2] = uint8(float64(img.Pix[o+2])*(1-alpha) + float64(c.B)*alpha)
		}
	}
}

func drawText(img *image.RGBA, x, y int, text string, c color.Color) {
	face, err := loadFace(18)
	if err != nil || face == nil {
		return
	}
	fontMu.Lock()
	defer fontMu.Unlock()
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(text)
}

func textWidth(text string) int {
	face, err := loadFace(18)
	if err != nil || face == nil {
		return len([]rune(text)) * 10
	}
	fontMu.Lock()
	defer fontMu.Unlock()
	return font.MeasureString(face, text).Ceil()
}

// LiveOverlay describes boxes drawn on the browser live view.
type LiveOverlay struct {
	Detections []domain.Detection
	ROIOpen    bool
	ROIBox     *domain.BBox
	ROIPolygon []domain.Point
}

// EncodeLiveJPEG renders a raw or annotated JPEG for the live monitor.
func EncodeLiveJPEG(rgb []byte, width, height int, overlay *LiveOverlay) ([]byte, error) {
	if width <= 0 || height <= 0 || len(rgb) != width*height*3 {
		return nil, fmt.Errorf("RGB buffer does not match frame dimensions")
	}
	img := rgbToRGBA(rgb, width, height)
	if overlay != nil {
		if overlay.ROIOpen {
			roiColor := color.RGBA{R: 250, G: 204, B: 21, A: 255}
			if overlay.ROIBox != nil && overlay.ROIBox.Width > 0 && overlay.ROIBox.Height > 0 {
				x1 := int(overlay.ROIBox.X * float64(width))
				y1 := int(overlay.ROIBox.Y * float64(height))
				x2 := int((overlay.ROIBox.X + overlay.ROIBox.Width) * float64(width))
				y2 := int((overlay.ROIBox.Y + overlay.ROIBox.Height) * float64(height))
				rect := image.Rect(x1, y1, x2, y2)
				blendRect(img, rect, roiColor, 0.16)
				strokeRect(img, rect, roiColor, 3)
				label := "ROI ON"
				tw := textWidth(label)
				lx, ly := x1+6, y1+22
				if ly < 22 {
					ly = 22
				}
				fillRect(img, image.Rect(lx-4, ly-18, lx+tw+6, ly+6), color.RGBA{R: 113, G: 63, B: 18, A: 255})
				drawText(img, lx, ly, label, color.White)
			} else if len(overlay.ROIPolygon) >= 3 {
				drawPolygon(img, overlay.ROIPolygon, width, height, roiColor)
			} else {
				strokeRect(img, img.Bounds(), roiColor, 4)
				drawText(img, 12, 28, "ROI ON", color.White)
			}
		}
		drawDetectionBoxes(img, width, height, overlay.Detections)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawPolygon(img *image.RGBA, poly []domain.Point, width, height int, c color.RGBA) {
	for i := 0; i < len(poly); i++ {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		drawLine(img, int(a.X*float64(width)), int(a.Y*float64(height)), int(b.X*float64(width)), int(b.Y*float64(height)), c)
	}
	if len(poly) > 0 {
		drawText(img, int(poly[0].X*float64(width))+6, int(poly[0].Y*float64(height))+22, "ROI ON", color.White)
	}
}

func drawLine(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	dx := abs(x1 - x0)
	dy := -abs(y1 - y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for {
		if image.Pt(x0, y0).In(img.Bounds()) {
			img.SetRGBA(x0, y0, c)
		}
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}


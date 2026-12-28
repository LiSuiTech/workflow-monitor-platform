package media

import (
	"errors"
	"hash/fnv"
	"image"
	"image/color"

	"workflow-monitor-platform/pkg/contracts"
)

// DrawDetections renders algorithm-owned boxes on an already decoded RGB frame.
// Labels and scores remain in MergedFrame metadata and can be rendered by the
// frontend or an encoder overlay without changing detection semantics.
func DrawDetections(rgb []byte, width, height int, detections []contracts.AnnotatedDetection) error {
	if width <= 0 || height <= 0 || len(rgb) != width*height*3 {
		return errors.New("RGB buffer does not match frame dimensions")
	}
	bounds := image.Rect(0, 0, width, height)
	canvas := image.NewRGBA(bounds)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 3
			canvas.SetRGBA(x, y, color.RGBA{R: rgb[i], G: rgb[i+1], B: rgb[i+2], A: 255})
		}
	}
	for _, detection := range detections {
		if err := detection.Validate(); err != nil {
			return err
		}
		x1, y1, x2, y2 := detection.Box.Pixels(width, height)
		rect := image.Rect(x1, y1, x2, y2).Intersect(bounds)
		if rect.Empty() {
			continue
		}
		paintRect(canvas, rect, algorithmColor(detection.AlgorithmID), 2)
	}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 3
			c := canvas.RGBAAt(x, y)
			rgb[i], rgb[i+1], rgb[i+2] = c.R, c.G, c.B
		}
	}
	return nil
}

func algorithmColor(algorithm string) color.RGBA {
	h := fnv.New32a()
	_, _ = h.Write([]byte(algorithm))
	value := h.Sum32()
	return color.RGBA{R: uint8(64 + value%160), G: uint8(64 + (value>>8)%160), B: uint8(64 + (value>>16)%160), A: 255}
}

func paintRect(canvas *image.RGBA, rect image.Rectangle, c color.RGBA, thickness int) {
	for n := 0; n < thickness; n++ {
		r := image.Rect(rect.Min.X+n, rect.Min.Y+n, rect.Max.X-n, rect.Max.Y-n)
		if r.Empty() {
			return
		}
		for x := r.Min.X; x < r.Max.X; x++ {
			canvas.SetRGBA(x, r.Min.Y, c)
			canvas.SetRGBA(x, r.Max.Y-1, c)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			canvas.SetRGBA(r.Min.X, y, c)
			canvas.SetRGBA(r.Max.X-1, y, c)
		}
	}
}

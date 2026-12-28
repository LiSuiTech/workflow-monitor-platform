package evidence

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/media"
	"workflow-monitor-platform/pkg/ports"
)

func EncodeJPEG(rgb []byte, width, height int, quality int) ([]byte, error) {
	if width <= 0 || height <= 0 || len(rgb) != width*height*3 {
		return nil, fmt.Errorf("invalid RGB buffer")
	}
	if quality <= 0 || quality > 100 {
		quality = 85
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 3
			img.SetRGBA(x, y, color.RGBA{R: rgb[i], G: rgb[i+1], B: rgb[i+2], A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func AnnotateRGB(meta ports.FrameMeta, detections []domain.Detection) ([]byte, error) {
	if len(meta.RGB) == 0 {
		return nil, fmt.Errorf("frame has no RGB bytes")
	}
	rgb := append([]byte(nil), meta.RGB...)
	converted := make([]contracts.AnnotatedDetection, 0, len(detections))
	for _, d := range detections {
		item, err := ports.DetectionToContracts(d)
		if err != nil {
			continue
		}
		converted = append(converted, item)
	}
	if err := media.DrawDetections(rgb, meta.Width, meta.Height, converted); err != nil {
		return nil, err
	}
	return rgb, nil
}

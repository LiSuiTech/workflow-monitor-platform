package media

import (
	"image/color"
	"sync"
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestColorForCategory(t *testing.T) {
	cases := map[string]color.RGBA{
		"人": colorPerson, "person": colorPerson,
		"小汽车": colorMotor, "货车": colorMotor, "公交车": colorMotor, "car": colorMotor, "机动车": colorMotor,
		"自行车": colorNonMotor, "电动车/摩托车": colorNonMotor, "非机动车": colorNonMotor, "bicycle": colorNonMotor,
		"狗": colorOtherClass,
	}
	for label, want := range cases {
		if got := colorFor(label); got != want {
			t.Errorf("colorFor(%q) = %v, want %v", label, got, want)
		}
	}
}

func TestConcurrentLabelRendering(t *testing.T) {
	width, height := 320, 180
	rgb := make([]byte, width*height*3)
	dets := []domain.Detection{
		{Label: "小汽车", Confidence: 0.876, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.3, Height: 0.3}},
		{Label: "自行车", Confidence: 0.654, BBox: domain.BBox{X: 0.5, Y: 0.4, Width: 0.2, Height: 0.3}},
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.8, Y: 0.2, Width: 0.1, Height: 0.4}},
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				if _, err := EncodeLiveJPEG(rgb, width, height, &LiveOverlay{Detections: dets, ROIOpen: true}); err != nil {
					t.Error(err)
					return
				}
				buf := append([]byte(nil), rgb...)
				if err := DrawLabeledDetections(buf, width, height, dets); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

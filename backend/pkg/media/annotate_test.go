package media

import (
	"testing"

	"workflow-monitor-platform/pkg/contracts"
)

func TestDrawDetectionsChangesOnlyValidFrame(t *testing.T) {
	rgb := make([]byte, 10*10*3)
	detections := []contracts.AnnotatedDetection{{Detection: contracts.Detection{Label: "person", Confidence: .9, Box: contracts.Box{X1: .2, Y1: .2, X2: .8, Y2: .8}}, AlgorithmID: "person"}}
	if err := DrawDetections(rgb, 10, 10, detections); err != nil {
		t.Fatal(err)
	}
	changed := false
	for _, value := range rgb {
		if value != 0 {
			changed = true
			break
		}
	}
	if !changed {
		t.Fatal("expected box pixels to be drawn")
	}
	bad := append([]contracts.AnnotatedDetection(nil), detections...)
	bad[0].Box.X2 = 2
	if err := DrawDetections(rgb, 10, 10, bad); err == nil {
		t.Fatal("expected invalid normalized box to fail")
	}
}

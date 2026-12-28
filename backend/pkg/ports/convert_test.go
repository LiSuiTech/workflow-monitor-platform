package ports_test

import (
	"math"
	"testing"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

func TestFrameIDLosslessAndStrict(t *testing.T) {
	const max = "18446744073709551615"
	id, err := ports.ParseFrameID(max)
	if err != nil || id != math.MaxUint64 {
		t.Fatalf("max uint64 conversion failed: id=%d err=%v", id, err)
	}
	formatted, err := ports.FormatFrameID(id)
	if err != nil || formatted != max {
		t.Fatalf("format failed: %q %v", formatted, err)
	}
	for _, invalid := range []string{"", "0", "-1", "1.5", "+1", " 1", "18446744073709551616"} {
		if _, err := ports.ParseFrameID(invalid); err == nil {
			t.Fatalf("expected %q to fail", invalid)
		}
	}
	if _, err := ports.FormatFrameID(0); err == nil {
		t.Fatal("zero frame id must fail")
	}
}

func TestDetectionBBoxConversion(t *testing.T) {
	input := contracts.Detection{Label: "人", Confidence: 0.42, Box: contracts.Box{X1: 0.1, Y1: 0.2, X2: 0.4, Y2: 0.8}}
	got, err := ports.DetectionFromContracts(input, "person", "yolo")
	if err != nil {
		t.Fatal(err)
	}
	want := domain.BBox{X: 0.1, Y: 0.2, Width: 0.3, Height: 0.6}
	if math.Abs(got.BBox.Width-want.Width) > 1e-9 || math.Abs(got.BBox.Height-want.Height) > 1e-9 || got.BBox.X != want.X || got.BBox.Y != want.Y {
		t.Fatalf("unexpected bbox: %+v", got.BBox)
	}
	roundTrip, err := ports.DetectionToContracts(got)
	if err != nil {
		t.Fatal(err)
	}
	if roundTrip.Box != input.Box || roundTrip.AlgorithmID != "person" || roundTrip.ModelID != "yolo" {
		t.Fatalf("unexpected round trip: %+v", roundTrip)
	}
	for _, invalid := range []contracts.Box{
		{X1: 0.4, Y1: 0.2, X2: 0.4, Y2: 0.8},
		{X1: -0.1, Y1: 0.2, X2: 0.4, Y2: 0.8},
		{X1: 0.1, Y1: 0.2, X2: 1.1, Y2: 0.8},
		{X1: math.NaN(), Y1: 0.2, X2: 0.4, Y2: 0.8},
	} {
		input.Box = invalid
		if _, err := ports.DetectionFromContracts(input, "", ""); err == nil {
			t.Fatalf("expected invalid box to fail: %+v", invalid)
		}
	}
}

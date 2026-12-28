package alarm

import (
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestServerMetricAnomalyNotFilteredByMetricThreshold(t *testing.T) {
	dets := []domain.Detection{
		{Label: "node_load1", Confidence: 0.8, Algorithm: "servermon"},
		{Label: "人", Confidence: 0.4},
	}
	params := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{
		"node_load1": {Threshold: 8},
		"人":          {Threshold: 0.5},
	}}
	out := FilterByThreshold(dets, params, nil)
	if len(out) != 1 || out[0].Label != "node_load1" {
		t.Fatalf("server anomaly should pass metric-value threshold, video detection below confidence should not: %+v", out)
	}
}

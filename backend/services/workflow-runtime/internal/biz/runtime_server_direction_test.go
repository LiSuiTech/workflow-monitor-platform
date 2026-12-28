package biz

import (
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestServerMetricThresholdsKeepsDirection(t *testing.T) {
	graph := domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource},
		{ID: "m", Type: domain.NodeLabelDetect, Name: "指标检测", Params: map[string]any{
			"detect_kind": "server_metric",
			"per_label": map[string]any{
				"up":                             map[string]any{"threshold": 1, "direction": "below", "consecutive_frames": 1},
				"node_filesystem_avail_bytes":    map[string]any{"threshold": 1000, "direction": "below"},
				"node_cpu_seconds_total":         map[string]any{"threshold": 0.9, "direction": "above"},
				"legacy_cpu":                     map[string]any{"threshold": 0.6},
			},
		}},
	}}
	rules, err := serverMetricThresholds(graph)
	if err != nil {
		t.Fatal(err)
	}
	if r := rules["up"]; r.Threshold != 1 || !domain.MetricDirectionBelow(r.Direction) {
		t.Fatalf("up direction lost: %+v", r)
	}
	if r := rules["node_filesystem_avail_bytes"]; !domain.MetricDirectionBelow(r.Direction) {
		t.Fatalf("disk direction lost: %+v", r)
	}
	if r := rules["node_cpu_seconds_total"]; domain.MetricDirectionBelow(r.Direction) || r.Direction != "above" {
		t.Fatalf("cpu direction wrong: %+v", r)
	}
	if r := rules["legacy_cpu"]; r.Direction != "" || r.Threshold != 0.6 {
		t.Fatalf("legacy rule changed: %+v", r)
	}

	// 发布时生成的 threshold 节点复制了 per_label，方向也要保留。
	published := domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
		{ID: "m__threshold", Type: domain.NodeThreshold, Params: map[string]any{"per_label": map[string]any{
			"up": map[string]any{"threshold": 1, "direction": "below"},
		}}},
	}}
	rules, err = serverMetricThresholds(published)
	if err != nil {
		t.Fatal(err)
	}
	if r := rules["up"]; !domain.MetricDirectionBelow(r.Direction) {
		t.Fatalf("published threshold node lost direction: %+v", r)
	}
}

package engine

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func TestWorkflowConfigControlsLabelsAndThresholds(t *testing.T) {
	graph := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Params: map[string]any{}},
			{ID: "det", Type: domain.NodeLabelDetect, Params: map[string]any{
				"labels": []string{"小汽车", "货车", "公交车"},
				"per_label": map[string]any{
					"小汽车": map[string]any{"threshold": 0.5, "consecutive_frames": 1},
				},
			}},
		},
		Edges: []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "det"}},
	}
	raw := []domain.Detection{
		{Label: "人", Confidence: 0.9},
		{Label: "小汽车", Confidence: 0.3},
		{Label: "小汽车", Confidence: 0.7},
		{Label: "货车", Confidence: 0.95},
		{Label: "公交车", Confidence: 0.95},
		{Label: "node_load1", Confidence: 0.2, Algorithm: "servermon"},
	}
	run := func(id string, active []string) []domain.Detection {
		s := NewScheduler()
		inst := &domain.WorkflowInstance{ID: id, WorkflowID: "wf", Status: domain.InstanceRunning, ScopeOpen: true, GraphSnapshot: graph, ActiveLabels: active}
		res, err := s.Process(ProcessFrameInput{
			Instance: inst, DeviceID: "cam", FrameID: "1", Timestamp: time.Now().UTC(),
			FrameWidth: 1920, FrameHeight: 1080, RawDetections: raw,
			DefaultThresholds: map[string]float64{"人": 0.35, "货车": 0.4, "公交车": 0.4},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.Detections
	}
	labels := func(dets []domain.Detection) map[string]int {
		m := map[string]int{}
		for _, d := range dets {
			m[d.Label]++
		}
		return m
	}
	got := labels(run("wf-all", []string{"人", "小汽车", "货车", "公交车"}))
	if got["人"] != 0 {
		t.Fatalf("task label 人 is not configured on the detect node and must be dropped, got %#v", got)
	}
	if got["小汽车"] != 1 {
		t.Fatalf("小汽车 should keep only confidence >= configured 0.5, got %#v", got)
	}
	if got["货车"] != 0 || got["公交车"] != 0 {
		t.Fatalf("labels without a configured threshold must not use defaults, got %#v", got)
	}
	if got["node_load1"] != 1 {
		t.Fatalf("servermon detections must pass, got %#v", got)
	}
	narrowed := labels(run("wf-narrow", []string{"货车"}))
	if narrowed["小汽车"] != 0 || narrowed["货车"] != 0 {
		t.Fatalf("task labels narrow within configured labels, got %#v", narrowed)
	}

	det := graph.Nodes[1]
	if got := effectiveInferLabels(det, []string{"人", "小汽车"}); len(got) != 1 || got[0] != "小汽车" {
		t.Fatalf("infer labels = %#v, want [小汽车]", got)
	}
	if got := effectiveInferLabels(domain.WorkflowNode{Type: domain.NodeLabelDetect, Params: map[string]any{}}, []string{"人"}); len(got) != 0 {
		t.Fatalf("node without labels must not adopt task labels, got %#v", got)
	}
}

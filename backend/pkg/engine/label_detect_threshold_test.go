package engine

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func detectGraph(algorithmID, modelID string, perLabel map[string]any) domain.WorkflowGraph {
	params := map[string]any{"algorithm_id": algorithmID, "model_id": modelID, "labels": []string{"人", "小汽车"}}
	if perLabel != nil {
		params["per_label"] = perLabel
	}
	return domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Params: map[string]any{}},
			{ID: "det", Type: domain.NodeLabelDetect, Params: params},
		},
		Edges: []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "det"}},
	}
}

func runDetect(t *testing.T, id string, graph domain.WorkflowGraph, dets []domain.Detection, alg, model map[string]map[string]float64) []domain.Detection {
	t.Helper()
	s := NewScheduler()
	inst := &domain.WorkflowInstance{ID: id, WorkflowID: "wf-" + id, Status: domain.InstanceRunning, ScopeOpen: true, GraphSnapshot: graph}
	res, err := s.Process(ProcessFrameInput{
		Instance: inst, DeviceID: "cam", FrameID: "1", Timestamp: time.Now().UTC(),
		FrameWidth: 1920, FrameHeight: 1080, RawDetections: dets,
		AlgorithmDefaults: alg, ModelDefaults: model,
		DefaultThresholds: map[string]float64{"人": 0.5, "小汽车": 0.25},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.Detections
}

func TestLabelDetectRequiresConfiguredThreshold(t *testing.T) {
	alg := map[string]map[string]float64{
		"traffic": {"小汽车": 0.25, "货车": 0.4},
		"person":  {"人": 0.5},
	}
	model := map[string]map[string]float64{
		"yolo": {"人": 0.35, "小汽车": 0.4},
	}
	raw := []domain.Detection{
		{Label: "小汽车", Confidence: 0.26, BBox: domain.BBox{X: 0.2, Y: 0.2, Width: 0.1, Height: 0.1}},
		{Label: "小汽车", Confidence: 0.20, BBox: domain.BBox{X: 0.4, Y: 0.2, Width: 0.1, Height: 0.1}},
		{Label: "人", Confidence: 0.28, BBox: domain.BBox{X: 0.5, Y: 0.5, Width: 0.05, Height: 0.1}},
		{Label: "人", Confidence: 0.36, BBox: domain.BBox{X: 0.6, Y: 0.5, Width: 0.05, Height: 0.1}},
	}
	got := runDetect(t, "fallback", detectGraph("traffic", "yolo", nil), raw, alg, model)
	if len(got) != 0 {
		t.Fatalf("detect node without per_label must not fall back to algorithm/model defaults, got %#v", got)
	}

	node := runDetect(t, "node", detectGraph("traffic", "yolo", map[string]any{
		"小汽车": map[string]any{"threshold": 0.5, "consecutive_frames": 1},
	}), []domain.Detection{
		{Label: "小汽车", Confidence: 0.36, BBox: domain.BBox{X: 0.2, Y: 0.2, Width: 0.1, Height: 0.1}},
		{Label: "小汽车", Confidence: 0.62, BBox: domain.BBox{X: 0.4, Y: 0.2, Width: 0.1, Height: 0.1}},
	}, alg, model)
	if len(node) != 1 || node[0].Confidence < 0.5 {
		t.Fatalf("node per_label 0.5 should drop 0.36, got %#v", node)
	}
}

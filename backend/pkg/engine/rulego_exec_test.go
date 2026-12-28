package engine_test

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
)

func testGraph() domain.WorkflowGraph {
	return domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "v1", Type: domain.NodeVideoIn, Name: "视频", Params: map[string]any{}},
			{ID: "t1", Type: domain.NodeThreshold, Name: "阈值", Params: map[string]any{
				"per_label": map[string]any{"人": map[string]any{"threshold": 0.6, "consecutive_frames": 1}},
			}},
			{ID: "r1", Type: domain.NodeROI, Name: "ROI", Params: map[string]any{"source": "drone_open"}},
			{ID: "g1", Type: domain.NodeAlarmGate, Name: "门控", Params: map[string]any{"require_scope_open": true}},
		},
		Edges: []domain.WorkflowEdge{
			{ID: "e1", Source: "v1", Target: "t1"},
			{ID: "e2", Source: "t1", Target: "r1"},
			{ID: "e3", Source: "r1", Target: "g1"},
		},
	}
}

func TestRuntimeGoesThroughRuleGo(t *testing.T) {
	sched := engine.NewScheduler()
	inst := &domain.WorkflowInstance{
		ID:            "inst-rulego",
		WorkflowID:    "wf1",
		Status:        domain.InstanceRunning,
		GraphSnapshot: testGraph(),
		ROIState: &domain.ROIRuntimeState{
			Open: true, Source: "drone_open",
			Box: &domain.BBox{X: 0.2, Y: 0.2, Width: 0.4, Height: 0.4},
			AspectRatio: "16:9", DisplayMode: domain.DisplayStretch,
		},
	}
	sched.Register(inst)

	res, payload, err := sched.ProcessWithTrace(engine.ProcessFrameInput{
		Instance:   inst,
		DeviceID:   "d1",
		FrameID:    "f1",
		Timestamp:  time.Now().UTC(),
		FrameWidth: 1920, FrameHeight: 1080,
		RawDetections: []domain.Detection{
			{Label: "人", Confidence: 0.95, BBox: domain.BBox{X: 0.3, Y: 0.3, Width: 0.05, Height: 0.05}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !payload.ViaRuleGo {
		t.Fatal("expected ViaRuleGo=true")
	}
	if len(payload.ExecPath) < 3 {
		t.Fatalf("exec path too short: %v", payload.ExecPath)
	}
	joined := ""
	for _, p := range payload.ExecPath {
		joined += p + ","
	}
	for _, need := range []string{"wm/threshold", "wm/roi"} {
		if !contains(payload.ExecPath, need) {
			t.Fatalf("missing %s in path %v", need, payload.ExecPath)
		}
	}
	// 顺序应与连线一致：threshold 在 roi 前，roi 在 alarm_gate 前
	if idxOf(payload.ExecPath, "wm/threshold") > idxOf(payload.ExecPath, "wm/roi") {
		t.Fatalf("threshold should run before roi: %v", payload.ExecPath)
	}
	if idxOf(payload.ExecPath, "wm/roi") > idxOf(payload.ExecPath, "wm/alarm_gate") {
		t.Fatalf("roi should run before alarm_gate: %v", payload.ExecPath)
	}
	if len(res.Alarms) != 1 {
		t.Fatalf("expected 1 alarm via RuleGo, got %d path=%v", len(res.Alarms), payload.ExecPath)
	}
}

func TestRuleGoOrderFollowsEdges(t *testing.T) {
	// 故意把 ROI 放在阈值前面
	g := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "r1", Type: domain.NodeROI, Name: "ROI", Params: map[string]any{"source": "drone_open"}},
			{ID: "t1", Type: domain.NodeThreshold, Name: "阈值", Params: map[string]any{
				"per_label": map[string]any{"人": map[string]any{"threshold": 0.9, "consecutive_frames": 1}},
			}},
			{ID: "g1", Type: domain.NodeAlarmGate, Name: "门控", Params: map[string]any{"require_scope_open": true}},
		},
		Edges: []domain.WorkflowEdge{
			{ID: "e1", Source: "r1", Target: "t1"},
			{ID: "e2", Source: "t1", Target: "g1"},
		},
	}
	sched := engine.NewScheduler()
	inst := &domain.WorkflowInstance{
		ID: "inst-order", WorkflowID: "wf2", Status: domain.InstanceRunning, GraphSnapshot: g,
		ROIState: &domain.ROIRuntimeState{
			Open: true, Source: "drone_open",
			Box: &domain.BBox{X: 0.1, Y: 0.1, Width: 0.5, Height: 0.5},
			AspectRatio: "16:9", DisplayMode: domain.DisplayStretch,
		},
	}
	sched.Register(inst)
	_, payload, err := sched.ProcessWithTrace(engine.ProcessFrameInput{
		Instance: inst, DeviceID: "d1", FrameID: "f1", Timestamp: time.Now().UTC(),
		FrameWidth: 1920, FrameHeight: 1080,
		RawDetections: []domain.Detection{
			{Label: "人", Confidence: 0.95, BBox: domain.BBox{X: 0.2, Y: 0.2, Width: 0.05, Height: 0.05}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if idxOf(payload.ExecPath, "wm/roi") > idxOf(payload.ExecPath, "wm/threshold") {
		t.Fatalf("edges say roi before threshold, got %v", payload.ExecPath)
	}
}

func contains(ss []string, x string) bool {
	for _, s := range ss {
		if s == x {
			return true
		}
	}
	return false
}

func idxOf(ss []string, x string) int {
	for i, s := range ss {
		if s == x {
			return i
		}
	}
	return 1 << 30
}

package engine

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func TestForcedAlarmPolicyWithoutAlarmGateNode(t *testing.T) {
	s := NewScheduler()
	inst := &domain.WorkflowInstance{
		ID:         "inst-policy",
		WorkflowID: "wf-policy",
		Status:     domain.InstanceRunning,
		ScopeOpen:  false,
		GraphSnapshot: domain.WorkflowGraph{
			Nodes: []domain.WorkflowNode{
				{ID: "in", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{"decode_fps": 5}},
				{ID: "det", Type: domain.NodeLabelDetect, Name: "检测", Params: map[string]any{
					"labels": []string{"人"},
					"per_label": map[string]any{"人": map[string]any{"threshold": 0.1, "consecutive_frames": 1}},
				}},
				{ID: "roi", Type: domain.NodeROI, Name: "ROI", Params: map[string]any{"source": "camera_fixed", "default_open": false}},
				{ID: "push", Type: domain.NodeDataPush, Name: "推送", Params: map[string]any{"content": "image", "cooldown_sec": 30}},
			},
			Edges: []domain.WorkflowEdge{
				{ID: "e1", Source: "in", Target: "det"},
				{ID: "e2", Source: "det", Target: "roi"},
				{ID: "e3", Source: "roi", Target: "push"},
			},
		},
	}
	raw := []domain.Detection{{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.2}, TrackID: "t1"}}

	res1, err := s.Process(ProcessFrameInput{Instance: inst, DeviceID: "cam1", FrameID: "1", Timestamp: time.Now().UTC(), RawDetections: raw, FrameWidth: 1280, FrameHeight: 720})
	if err != nil {
		t.Fatal(err)
	}
	if len(res1.Alarms) != 0 {
		t.Fatalf("scope closed should not alarm, got %d", len(res1.Alarms))
	}

	inst.ScopeOpen = true
	inst.ROIState = &domain.ROIRuntimeState{Open: true, Source: "camera_fixed", Box: &domain.BBox{X: 0.1, Y: 0.1, Width: 0.5, Height: 0.5}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch}
	res2, err := s.Process(ProcessFrameInput{Instance: inst, DeviceID: "cam1", FrameID: "2", Timestamp: time.Now().UTC(), RawDetections: raw, FrameWidth: 1280, FrameHeight: 720})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Alarms) != 1 {
		t.Fatalf("open scope should alarm once, got %d", len(res2.Alarms))
	}

	res3, err := s.Process(ProcessFrameInput{Instance: inst, DeviceID: "cam1", FrameID: "3", Timestamp: time.Now().UTC(), RawDetections: raw, FrameWidth: 1280, FrameHeight: 720})
	if err != nil {
		t.Fatal(err)
	}
	if len(res3.Alarms) != 0 {
		t.Fatalf("cooldown from data_push should suppress, got %d", len(res3.Alarms))
	}
}

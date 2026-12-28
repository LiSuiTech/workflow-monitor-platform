package engine_test

import (
        "testing"

        "workflow-monitor-platform/pkg/domain"
        "workflow-monitor-platform/pkg/engine"
        "workflow-monitor-platform/pkg/ports"
)

func TestModelBatchSameModelOnce(t *testing.T) {
        p := engine.NewFrameProcessor()
        reqs := p.Planner.Plan([]ports.InferNodeRef{
                {NodeID: "n1", AlgorithmID: "a1", ModelID: "m1", Labels: []string{"人"}},
                {NodeID: "n2", AlgorithmID: "a2", ModelID: "m1", Labels: []string{"车"}},
                {NodeID: "n3", AlgorithmID: "a3", ModelID: "m2", Labels: []string{"火"}},
        }, nil, nil)
        if len(reqs) != 2 {
                t.Fatalf("expected 2 model batches, got %d", len(reqs))
        }
}

func TestRuleGoCompile(t *testing.T) {
        wf := domain.Workflow{
                ID:   "wf-test",
                Name: "test",
                Graph: domain.WorkflowGraph{
                        Nodes: []domain.WorkflowNode{
                                {ID: "t1", Type: domain.NodeThreshold, Name: "th", Params: map[string]any{"per_label": map[string]any{}}},
                                {ID: "r1", Type: domain.NodeROI, Name: "roi", Params: map[string]any{"source": "drone_open"}},
                                {ID: "g1", Type: domain.NodeAlarmGate, Name: "gate", Params: map[string]any{"require_scope_open": true}},
                        },
                        Edges: []domain.WorkflowEdge{
                                {ID: "e1", Source: "t1", Target: "r1"},
                                {ID: "e2", Source: "r1", Target: "g1"},
                        },
                },
        }
        eng, err := engine.CompileRuleEngine(wf)
        if err != nil {
                t.Fatal(err)
        }
        if eng == nil {
                t.Fatal("nil engine")
        }
}

func TestProcessFrameROIClosed(t *testing.T) {
        p := engine.NewFrameProcessor()
        inst := &domain.WorkflowInstance{
                ID:         "i1",
                WorkflowID: "w1",
                Status:     domain.InstanceRunning,
                GraphSnapshot: domain.WorkflowGraph{
                        Nodes: []domain.WorkflowNode{
                                {ID: "t1", Type: domain.NodeThreshold, Name: "th", Params: map[string]any{
                                        "per_label": map[string]any{"人": map[string]any{"threshold": 0.5, "consecutive_frames": 1}},
                                }},
                        },
                },
        }
        res, err := p.ProcessFrame(engine.ProcessFrameInput{
                Instance: inst,
                DeviceID: "d1",
                FrameID:  "f1",
                RawDetections: []domain.Detection{
                        {Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.1, Height: 0.1}},
                },
                FrameWidth: 1920, FrameHeight: 1080,
        })
        if err != nil {
                t.Fatal(err)
        }
        if len(res.Detections) != 1 {
                t.Fatal("expected display detection")
        }
        if len(res.Alarms) != 0 {
                t.Fatal("no ROI open => no alarm")
        }
}

package engine

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func multiBranchTestGraph(aType, bType domain.NodeType, aParams, bParams map[string]any) domain.WorkflowGraph {
	return domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Params: map[string]any{}},
			{ID: "mr", Type: domain.NodeMultiRule, Params: map[string]any{
				"match_mode": "all",
				"rules": []any{
					map[string]any{"id": "a", "name": "规则A", "priority": 1, "logic": "AND", "conditions": []any{
						map[string]any{"field": "temperature", "operator": ">=", "value": 80},
					}},
					map[string]any{"id": "b", "name": "规则B", "priority": 2, "logic": "AND", "conditions": []any{
						map[string]any{"field": "temperature", "operator": ">=", "value": 50},
					}},
				},
			}},
			{ID: "na", Type: aType, Params: aParams},
			{ID: "nb", Type: bType, Params: bParams},
		},
		Edges: []domain.WorkflowEdge{
			{ID: "e-in", Source: "in", Target: "mr"},
			{ID: "e-a", Source: "mr", Target: "na", SourceHandle: "rule_a"},
			{ID: "e-b", Source: "mr", Target: "nb", SourceHandle: "rule_b"},
		},
	}
}

func multiBranchInput(inst *domain.WorkflowInstance, frameID string) ProcessFrameInput {
	b := func() domain.BBox { return domain.BBox{X: 0.2, Y: 0.2, Width: 0.05, Height: 0.05} }
	return ProcessFrameInput{
		Instance: inst, DeviceID: "d1", FrameID: frameID, Timestamp: time.Now().UTC(),
		FrameWidth: 1280, FrameHeight: 720,
		RawDetections: []domain.Detection{
			{Label: "人", Confidence: 0.9, BBox: b()},
			{Label: "车", Confidence: 0.85, BBox: b()},
		},
		Metadata: map[string]any{"model_output": map[string]any{"temperature": 90.0}},
	}
}

func TestMultiBranchOnEndMergeResults(t *testing.T) {
	graph := multiBranchTestGraph(
		domain.NodeConditionFilter, domain.NodeConditionFilter,
		map[string]any{"filter_kind": "category", "allow_labels": []string{"人"}},
		map[string]any{"filter_kind": "category", "allow_labels": []string{"车"}},
	)
	sched := NewScheduler()
	inst := &domain.WorkflowInstance{ID: "inst-multi-merge", WorkflowID: "wf-multi", Status: domain.InstanceRunning, GraphSnapshot: graph}
	sched.Register(inst)
	defer sched.Unregister(inst.ID)

	for i := 0; i < 5; i++ {
		res, p, err := sched.ProcessWithTrace(multiBranchInput(inst, "f1"))
		if err != nil {
			t.Fatalf("multi branch process: %v", err)
		}
		labels := map[string]bool{}
		for _, d := range res.Detections {
			labels[d.Label] = true
		}
		if len(labels) != 2 || !labels["人"] || !labels["车"] {
			t.Fatalf("expected merged detections from both branches (人,车), got %+v exec=%v", labels, p.ExecPath)
		}
	}
}

func TestMultiBranchPartialFailureKeepsSuccessResults(t *testing.T) {
	if pythonBinary() == "" {
		t.Skip("python3 not installed")
	}
	graph := multiBranchTestGraph(
		domain.NodePythonPost, domain.NodeConditionFilter,
		map[string]any{"script": "def main(inputs):\n    raise ValueError('branch a boom')\n", "exec_mode": "script"},
		map[string]any{"filter_kind": "category", "allow_labels": []string{"车"}},
	)
	sched := NewScheduler()
	inst := &domain.WorkflowInstance{ID: "inst-multi-partial-fail", WorkflowID: "wf-multi", Status: domain.InstanceRunning, GraphSnapshot: graph}
	sched.Register(inst)
	defer sched.Unregister(inst.ID)

	res, p, err := sched.ProcessWithTrace(multiBranchInput(inst, "f2"))
	if err != nil {
		t.Fatalf("one branch failed but the other succeeded; runner must not return top-level error: %v", err)
	}
	if len(res.Detections) != 1 || res.Detections[0].Label != "车" {
		t.Fatalf("expected surviving branch detections (车), got %+v", res.Detections)
	}
	branchErrs, ok := p.Metadata["rule_branch_errors"].([]string)
	if !ok || len(branchErrs) == 0 {
		t.Fatalf("expected partial branch error recorded in metadata, got %#v", p.Metadata["rule_branch_errors"])
	}
}

func TestBuildInferPlanSkipsOrphanLabelDetect(t *testing.T) {
	graph := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Params: map[string]any{}},
			{ID: "d-connected", Type: domain.NodeLabelDetect, Params: map[string]any{"model_id": "m-connected", "labels": []string{"人"}}},
			{ID: "d-orphan", Type: domain.NodeLabelDetect, Params: map[string]any{"model_id": "m-orphan", "labels": []string{"车"}}},
		},
		Edges: []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "d-connected"}},
	}
	inst := &domain.WorkflowInstance{ID: "inst-plan", GraphSnapshot: graph}
	plans := NewFrameProcessor().BuildInferPlan(inst, nil)
	if len(plans) != 1 || plans[0].ModelID != "m-connected" {
		t.Fatalf("expected only connected label_detect in infer plan, got %+v", plans)
	}
}

package biz_test

import (
	"context"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

func TestApplyPublishedWorkflowUpdatesRunningOnly(t *testing.T) {
	store, rt := setupRT(t)
	wf := seedPublishedWF(t, store)
	ctx := context.Background()

	running, err := rt.StartInstance(ctx, wf.ID, nil, "running-building")
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := rt.CreateInstance(ctx, wf.ID, nil, "stopped-building", false)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != domain.InstanceStopped {
		t.Fatalf("expected stopped, got %s", stopped.Status)
	}

	if err := rt.CloseROI(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	if err := rt.SetLabels(ctx, running.ID, []string{"小汽车", "货车"}); err != nil {
		t.Fatal(err)
	}
	running, err = rt.GetInstance(ctx, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeDevices := append([]string(nil), running.DeviceIDs...)

	next := clonePublished(t, store, wf, 3, map[string]any{
		"小汽车": map[string]any{"threshold": 0.5, "consecutive_frames": 2},
		"货车":  map[string]any{"threshold": 0.5, "consecutive_frames": 2},
	})
	if next.Version != 3 {
		t.Fatalf("published version = %d", next.Version)
	}

	updated, err := rt.ApplyPublishedWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d, want 1", updated)
	}

	got, err := rt.GetInstance(ctx, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.InstanceRunning || got.WorkflowVer != 3 {
		t.Fatalf("running instance status=%s version=%d", got.Status, got.WorkflowVer)
	}
	if got.ROIState == nil || got.ROIState.Open {
		t.Fatalf("ROI state changed: %+v", got.ROIState)
	}
	if len(got.ActiveLabels) != 2 || got.ActiveLabels[0] != "小汽车" || got.ActiveLabels[1] != "货车" {
		t.Fatalf("labels changed: %v", got.ActiveLabels)
	}
	if len(got.DeviceIDs) != len(beforeDevices) {
		t.Fatalf("devices changed: before=%v after=%v", beforeDevices, got.DeviceIDs)
	}
	for i := range beforeDevices {
		if got.DeviceIDs[i] != beforeDevices[i] {
			t.Fatalf("devices changed: before=%v after=%v", beforeDevices, got.DeviceIDs)
		}
	}
	if !detectHasPerLabel(got.GraphSnapshot, "小汽车") {
		t.Fatalf("snapshot missing per_label: %+v", got.GraphSnapshot)
	}

	still, err := store.GetInstance(ctx, stopped.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Status != domain.InstanceStopped {
		t.Fatalf("stopped instance started: %s", still.Status)
	}
	if still.WorkflowVer == 3 {
		t.Fatalf("stopped instance snapshot was updated to v3")
	}
}

func TestResumeRunningInstancesAdoptsPublishedAndLeavesStopped(t *testing.T) {
	store, rt := setupRT(t)
	wf := seedPublishedWF(t, store)
	ctx := context.Background()
	running, err := rt.StartInstance(ctx, wf.ID, nil, "resume-running")
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := rt.CreateInstance(ctx, wf.ID, nil, "resume-stopped", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.CloseROI(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	clonePublished(t, store, wf, 3, map[string]any{
		"小汽车": map[string]any{"threshold": 0.5, "consecutive_frames": 2},
	})
	if err := rt.ResumeRunningInstances(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := rt.GetInstance(ctx, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.InstanceRunning || got.WorkflowVer != 3 {
		t.Fatalf("resume status=%s version=%d", got.Status, got.WorkflowVer)
	}
	if got.ROIState == nil || got.ROIState.Open {
		t.Fatalf("resume reopened ROI: %+v", got.ROIState)
	}
	still, err := store.GetInstance(ctx, stopped.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Status != domain.InstanceStopped {
		t.Fatalf("resume started stopped instance: %s", still.Status)
	}
}

func clonePublished(t *testing.T, store storage.Store, wf *domain.Workflow, version int, perLabel map[string]any) *domain.WorkflowVersion {
	t.Helper()
	graph := wf.Graph
	nodes := make([]domain.WorkflowNode, len(graph.Nodes))
	copy(nodes, graph.Nodes)
	for i := range nodes {
		if nodes[i].Type != domain.NodeLabelDetect {
			continue
		}
		params := map[string]any{}
		for k, v := range nodes[i].Params {
			params[k] = v
		}
		params["labels"] = []string{"小汽车", "货车"}
		params["per_label"] = perLabel
		nodes[i].Params = params
	}
	now := time.Now().UTC()
	ver := &domain.WorkflowVersion{
		ID: wf.ID + "-v" + string(rune('0'+version)), WorkflowID: wf.ID, Version: version,
		Name: wf.Name, Graph: domain.WorkflowGraph{Nodes: nodes, Edges: graph.Edges}, PublishedAt: now,
	}
	if err := store.SaveWorkflowVersion(context.Background(), ver); err != nil {
		t.Fatal(err)
	}
	wf.Version = version
	wf.Status = domain.WorkflowPublished
	wf.Graph = ver.Graph
	if err := store.SaveWorkflow(context.Background(), wf); err != nil {
		t.Fatal(err)
	}
	return ver
}

func detectHasPerLabel(graph domain.WorkflowGraph, label string) bool {
	for _, n := range graph.Nodes {
		if n.Type != domain.NodeLabelDetect || n.Params == nil {
			continue
		}
		raw, ok := n.Params["per_label"].(map[string]any)
		if !ok {
			continue
		}
		if _, ok := raw[label]; ok {
			return true
		}
	}
	return false
}

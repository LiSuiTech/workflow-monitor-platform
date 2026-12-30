package biz_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

func withNodeParam(g domain.WorkflowGraph, nodeID, key string, val any) domain.WorkflowGraph {
	out := g
	out.Nodes = append([]domain.WorkflowNode(nil), g.Nodes...)
	out.Edges = append([]domain.WorkflowEdge(nil), g.Edges...)
	for i := range out.Nodes {
		if out.Nodes[i].ID == nodeID {
			params := map[string]any{}
			for k, v := range out.Nodes[i].Params {
				params[k] = v
			}
			params[key] = val
			out.Nodes[i].Params = params
		}
	}
	return out
}

func TestStartInstanceIgnoresDraftSnapshotAndDeletedWorkflow(t *testing.T) {
	store, rt := setupRT(t)
	defer rt.Close()
	wf := seedPublishedWF(t, store)
	ctx := context.Background()

	// 抬高 wf.Version 并保存未发布草稿快照（即便 wf.Status 仍为 published，也不能把草稿快照发给运行实例）。
	draftGraph := withNodeParam(wf.Graph, "d1", "labels", []string{"自行车"})
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{
		ID: uuid.NewString(), WorkflowID: wf.ID, Version: 3, Graph: draftGraph,
	}); err != nil {
		t.Fatal(err)
	}
	wf.Version = 3
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "must-use-published-v2")
	if err != nil {
		t.Fatal(err)
	}
	if inst.WorkflowVer != 2 {
		t.Fatalf("instance must use published snapshot version 2, got %d", inst.WorkflowVer)
	}

	// 未发布且从未发布过的草稿不能启动。
	now := time.Now().UTC()
	wfDraft := &domain.Workflow{ID: uuid.NewString(), Name: "never-published", Version: 1, Status: domain.WorkflowDraft, Graph: wf.Graph}
	if err := store.SaveWorkflow(ctx, wfDraft); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.StartInstance(ctx, wfDraft.ID, []string{"cam1"}, "draft"); err == nil {
		t.Fatal("never-published draft workflow must not start")
	}

	// 主表已删除的流程，即便残留版本快照也不能启动。
	orphanWfID := uuid.NewString()
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{
		ID: uuid.NewString(), WorkflowID: orphanWfID, Version: 1, Graph: wf.Graph, PublishedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.StartInstance(ctx, orphanWfID, []string{"cam1"}, "orphan"); err == nil {
		t.Fatal("orphan version snapshot without workflow row must not start")
	}
	if err := store.DeleteWorkflow(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "after-delete"); err == nil {
		t.Fatal("deleted workflow must not start instances")
	}
}

func TestStartWorkersFailureCleansUpRegistrationAndZeroWorkersFails(t *testing.T) {
	store, rt := setupRT(t)
	defer rt.Close()
	ctx := context.Background()

	// 设备存在但没有可拉流地址 -> startWorkers 中途失败。
	wf := seedPublishedWF(t, store)
	if err := store.SaveDevice(ctx, &domain.Device{ID: "cam1", Type: domain.DeviceCamera, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := rt.SetAdapters(biz.RuntimeAdapters{
		Decoder:   &fakeVideoDecoder{frames: make(chan ports.FrameMeta, 1)},
		Inference: &fakeInference{confidence: 0.95},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "bad-stream"); err == nil {
		t.Fatal("expected startWorkers error for device missing stream URL")
	}
	items, err := store.ListInstances(ctx)
	if err != nil || len(items) != 1 || items[0].Status != domain.InstanceFailed {
		t.Fatalf("instance must be persisted as failed after worker start failure: %+v err=%v", items, err)
	}
	// 失败后 uc.workers 不能残留占位，SetAdapters 应能立即重新设置。
	if err := rt.SetAdapters(biz.RuntimeAdapters{
		Decoder:   &fakeVideoDecoder{frames: make(chan ports.FrameMeta, 1)},
		Inference: &fakeInference{confidence: 0.95},
	}); err != nil {
		t.Fatalf("SetAdapters failed due to leaked worker registration: %v", err)
	}

	// 无任何输入设备可启动（started == 0）时返回明确错误而非空转。
	now := time.Now().UTC()
	wfZero := &domain.Workflow{
		ID: uuid.NewString(), Name: "zero-input", Version: 1, Status: domain.WorkflowPublished, PublishedAt: &now,
		Graph: domain.WorkflowGraph{
			Nodes: []domain.WorkflowNode{{ID: "vin", Type: domain.NodeVideoIn, Params: map[string]any{}}},
		},
	}
	if err := store.SaveWorkflow(ctx, wfZero); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{
		ID: uuid.NewString(), WorkflowID: wfZero.ID, Version: 1, Graph: wfZero.Graph, PublishedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.StartInstance(ctx, wfZero.ID, nil, "zero-workers"); err == nil || !strings.Contains(err.Error(), "no enabled input workers started") {
		t.Fatalf("expected no enabled input workers started error, got %v", err)
	}
	if err := rt.SetAdapters(biz.RuntimeAdapters{Inference: &fakeInference{confidence: 0.95}}); err != nil {
		t.Fatalf("workers leaked after zero-worker failure: %v", err)
	}
}

func TestAdoptPublishedVersionRollsBackWhenNewWorkerStartFails(t *testing.T) {
	store, rt, wf, ann := setupWorkerRuntime(t)
	ctx := context.Background()
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "adopt-rollback")
	if err != nil {
		t.Fatal(err)
	}
	if !waitFrames(ann, 0, 3*time.Second) {
		t.Fatal("worker produced no frames before v3 publish")
	}

	origGraph := wf.Graph
	brokenGraph := withNodeParam(origGraph, "v1", "decode_fps", "not-a-number")
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{
		ID: wf.ID + "-v3-bad", WorkflowID: wf.ID, Version: 3, Name: wf.Name, Graph: brokenGraph, PublishedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	wf.Version = 3
	wf.Graph = brokenGraph
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}

	if _, err := rt.ApplyPublishedWorkflow(ctx, wf.ID); err == nil {
		t.Fatal("expected ApplyPublishedWorkflow error when v3 workers fail to start")
	}
	got, err := rt.GetInstance(ctx, inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorkflowVer != 2 || got.Status != domain.InstanceRunning {
		t.Fatalf("instance must stay on old running version 2 after failed adoption, got ver=%d status=%s", got.WorkflowVer, got.Status)
	}
	for _, n := range got.GraphSnapshot.Nodes {
		if n.ID == "v1" && n.Params["decode_fps"] == "not-a-number" {
			t.Fatal("instance snapshot was overwritten with broken v3 graph")
		}
	}
	before := ann.calls.Load()
	if !waitFrames(ann, before, 3*time.Second) {
		t.Fatal("old workers were not restored after failed adoption")
	}

	// 修复 v3 后重新应用可以成功（未被 WorkflowVer >= ver 条件永久跳过）。
	goodGraph := withNodeParam(origGraph, "d1", "per_label", map[string]any{"人": map[string]any{"threshold": 0.55, "consecutive_frames": 1}})
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{
		ID: wf.ID + "-v3-good", WorkflowID: wf.ID, Version: 3, Name: wf.Name, Graph: goodGraph, PublishedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ApplyPublishedWorkflow(ctx, wf.ID); err != nil {
		t.Fatalf("retry apply v3 after fix failed: %v", err)
	}
	got, _ = rt.GetInstance(ctx, inst.ID)
	if got.WorkflowVer != 3 || got.Status != domain.InstanceRunning {
		t.Fatalf("expected instance adopted v3 after fix, got ver=%d status=%s", got.WorkflowVer, got.Status)
	}
}

func TestSwitchModelValidationAndCopyOnWrite(t *testing.T) {
	store, rt := setupRT(t)
	defer rt.Close()
	wf := seedPublishedWF(t, store)
	ctx := context.Background()

	m1 := &domain.Model{ID: uuid.NewString(), Name: "m1", Version: "1", Enabled: true}
	m2 := &domain.Model{ID: uuid.NewString(), Name: "m2", Version: "2", Enabled: true}
	mOff := &domain.Model{ID: uuid.NewString(), Name: "off", Version: "1", Enabled: false}
	for _, m := range []*domain.Model{m1, m2, mOff} {
		if err := store.SaveModel(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	alg2 := &domain.Algorithm{ID: uuid.NewString(), Name: "alg2", Enabled: true, ModelID: m2.ID}
	if err := store.SaveAlgorithm(ctx, alg2); err != nil {
		t.Fatal(err)
	}

	inst, err := rt.StartInstance(ctx, wf.ID, nil, "switch-model")
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.SwitchModel(ctx, inst.ID, "d1", mOff.ID); err == nil {
		t.Fatal("switching to disabled model must be rejected")
	}
	if err := rt.SwitchModel(ctx, inst.ID, "missing-target-id", m1.ID); err == nil {
		t.Fatal("switching with unknown target_id must be rejected")
	}
	if err := rt.SwitchModel(ctx, inst.ID, "d1", m1.ID); err != nil {
		t.Fatal(err)
	}
	s1, err := rt.GetInstance(ctx, inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.SwitchModel(ctx, inst.ID, "d1", m2.ID); err != nil {
		t.Fatal(err)
	}
	if s1.ModelOverrides["d1"] != m1.ID {
		t.Fatalf("SwitchModel mutated shared map in place: got %s want %s", s1.ModelOverrides["d1"], m1.ID)
	}
	// 算法 ID 也可作为 ModelOverrides target（与 BuildInferPlan/planner 支持一致）。
	if err := rt.SwitchModel(ctx, inst.ID, alg2.ID, m2.ID); err != nil {
		t.Fatalf("algorithm id target for SwitchModel should be supported: %v", err)
	}
	alg1 := &domain.Algorithm{ID: uuid.NewString(), Name: "alg1", Enabled: true, ModelID: m1.ID}
	if err := store.SaveAlgorithm(ctx, alg1); err != nil {
		t.Fatal(err)
	}
	if err := rt.SwitchAlgorithm(ctx, inst.ID, "d1", alg1.ID); err != nil {
		t.Fatal(err)
	}
	s2, _ := rt.GetInstance(ctx, inst.ID)
	if err := rt.SwitchAlgorithm(ctx, inst.ID, "d1", alg2.ID); err != nil {
		t.Fatal(err)
	}
	if s2.AlgorithmOverrides["d1"] != alg1.ID {
		t.Fatalf("SwitchAlgorithm mutated shared map in place: got %s want %s", s2.AlgorithmOverrides["d1"], alg1.ID)
	}

	// 跨流程切换清空 ModelOverrides / AlgorithmOverrides。
	wf2 := seedPublishedWF(t, store)
	switched, err := rt.SwitchWorkflow(ctx, inst.ID, wf2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(switched.ModelOverrides) != 0 || len(switched.AlgorithmOverrides) != 0 {
		t.Fatalf("cross-workflow switch must clear overrides, got model=%v alg=%v", switched.ModelOverrides, switched.AlgorithmOverrides)
	}
}

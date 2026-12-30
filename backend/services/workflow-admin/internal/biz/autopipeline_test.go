package biz

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

func TestAutoPipelineSaveDefaultsAndPersist(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv("WMP_TRAINING_STATE_DIR", dir)

	autoRT.mu.Lock()
	autoRT.pipelines = map[string]AutoPipeline{}
	autoRT.runs = map[string]AutoPipelineRun{}
	autoRT.cancels = map[string]context.CancelFunc{}
	autoRT.loaded = false
	autoRT.mu.Unlock()

	store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	uc := NewAdminUsecase(store)

	if _, err := uc.SaveAutoPipeline(context.Background(), AutoPipeline{Name: "无效"}, ""); err == nil {
		t.Fatal("expected error when no data source enabled")
	}
	p, err := uc.SaveAutoPipeline(context.Background(), AutoPipeline{
		Name: "无人机自动闭环", SourceAlarms: true, WorkflowID: "wf-1",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Epochs != 15 || p.Batch != 16 || p.ExportImgsz != 960 || p.AlarmMaxSamples != 200 || p.BaseModel != "yolo11s.pt" {
		t.Fatalf("defaults not normalized: %+v", p)
	}
	if len(p.LabelMapping) != 6 {
		t.Fatalf("expected default 6 labels, got %v", p.LabelMapping)
	}

	// 新实例读取同一状态文件，验证落盘持久化
	loaded := NewAdminUsecase(store).ListAutoPipelines(context.Background())
	plist := loaded["pipelines"].([]AutoPipeline)
	if len(plist) != 1 || plist[0].ID != p.ID {
		t.Fatalf("pipeline not persisted to disk: %v", plist)
	}
}

func TestApplyModelToWorkflowAddsMissingLabelsAndThresholds(t *testing.T) {
	store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	uc := NewAdminUsecase(store)
	ctx := context.Background()

	graph := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{"decode_fps": 10}},
			{ID: "det", Type: domain.NodeLabelDetect, Name: "目标检测", Params: map[string]any{
				"labels": []any{"小汽车"},
				"per_label": map[string]any{
					"小汽车": map[string]any{"threshold": 0.42, "consecutive_frames": 1},
				},
			}},
		},
		Edges: []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "det"}},
	}
	wf, err := uc.SaveWorkflow(ctx, &domain.Workflow{Name: "测试自动绑定流程", Graph: graph, DeviceType: domain.DeviceDrone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.PublishWorkflow(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}

	modelID := "1d03dfb6-24c3-4a29-820c-6322c53c3ec6"
	lm := map[string]string{"car": "小汽车", "motorcycle": "电动车/摩托车"}
	ths := map[string]float64{"小汽车": 0.42, "电动车/摩托车": 0.25}
	ver, err := uc.applyModelToWorkflow(ctx, wf.ID, modelID, lm, ths, true)
	if err != nil {
		t.Fatal(err)
	}
	if ver <= wf.Version {
		t.Fatalf("expected published version bump, got %d", ver)
	}
	updated, err := uc.GetWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	var det *domain.WorkflowNode
	for i := range updated.Graph.Nodes {
		if updated.Graph.Nodes[i].ID == "det" {
			det = &updated.Graph.Nodes[i]
		}
	}
	if det == nil || det.Params["model_id"] != modelID {
		t.Fatalf("model_id not set on detect node: %+v", det)
	}
	lmParams, _ := det.Params["labels"].([]any)
	foundEBike := false
	for _, v := range lmParams {
		if v == "电动车/摩托车" {
			foundEBike = true
		}
	}
	if !foundEBike {
		t.Fatalf("电动车/摩托车 not added to labels: %v", det.Params["labels"])
	}
	per := det.Params["per_label"].(map[string]any)
	eb := per["电动车/摩托车"].(map[string]any)
	if eb["threshold"].(float64) != 0.25 {
		t.Fatalf("ebike threshold wrong: %v", eb)
	}
	car := per["小汽车"].(map[string]any)
	if car["threshold"].(float64) != 0.42 {
		t.Fatalf("existing car threshold overwritten unexpectedly: %v", car)
	}
}

func TestRunAutoPipelineCleanupDoesNotDeadlockMutex(t *testing.T) {
	t.Setenv("WMP_TRAINING_STATE_DIR", t.TempDir())
	store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	uc := NewAdminUsecase(store)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		// run ID 不在 state 中，r0.PipelineID 为空导致流水线不存在，走 fail 提前返回路径验证 defer 清理。
		uc.runAutoPipeline(ctx, "nonexistent-run-test", func() {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("runAutoPipeline deadlocked mutex on cleanup")
	}
	// 验证后续加锁操作正常完成
	_ = uc.ListAutoPipelines(context.Background())
}

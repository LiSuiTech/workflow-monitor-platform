package biz

import (
	"context"
	"path/filepath"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

func TestValidateGraph_NewPostProcNodes(t *testing.T) {
	g := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Name: "视频输入组件", Params: map[string]any{}},
			{ID: "crop", Type: domain.NodeROICrop, Name: "区域裁剪组件", Params: map[string]any{}},
			{ID: "det", Type: domain.NodeLabelDetect, Name: "视觉大模型检测组件", Params: map[string]any{"paradigm": "vlm_detect"}},
			{ID: "cf", Type: domain.NodeConditionFilter, Name: "类别过滤组件", Params: map[string]any{"filter_kind": "category"}},
			{ID: "vlm", Type: domain.NodeVLMVerify, Name: "VLM复判", Params: map[string]any{}},
			{ID: "cnt", Type: domain.NodeCountStat, Name: "区域计数统计组件", Params: map[string]any{"min_count": 2}},
			{ID: "py", Type: domain.NodePythonPost, Name: "Python后处理组件", Params: map[string]any{}},
			{ID: "push", Type: domain.NodeDataPush, Name: "事件上报组件", Params: map[string]any{}},
			{ID: "stream", Type: domain.NodeAnnotatedStream, Name: "视频编码推流组件", Params: map[string]any{}},
		},
		Edges: []domain.WorkflowEdge{
			{ID: "e1", Source: "in", Target: "crop"},
			{ID: "e2", Source: "crop", Target: "det"},
			{ID: "e3", Source: "det", Target: "cf"},
			{ID: "e4", Source: "cf", Target: "vlm"},
			{ID: "e5", Source: "vlm", Target: "cnt"},
			{ID: "e6", Source: "cnt", Target: "py"},
			{ID: "e7", Source: "py", Target: "push"},
			{ID: "e8", Source: "py", Target: "stream"},
		},
	}
	if err := validateGraph(g); err != nil {
		t.Fatalf("expected valid graph with new postproc nodes, got error: %v", err)
	}
}

func TestWorkflowVersionManagement(t *testing.T) {
	ctx := context.Background()
	st, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	uc := NewAdminUsecase(st)

	wf, err := uc.SaveWorkflow(ctx, &domain.Workflow{
		Name:       "版本测试流程",
		DeviceType: domain.DeviceDrone,
		Graph: domain.WorkflowGraph{
			Nodes: []domain.WorkflowNode{
				{ID: "in", Type: domain.NodeInputSource, Name: "视频输入", Params: map[string]any{}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	v1, err := uc.CreateWorkflowVersion(ctx, wf.ID, "默认版本", "初始编排", nil)
	if err != nil {
		t.Fatalf("CreateWorkflowVersion v1: %v", err)
	}
	g2 := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Name: "视频输入", Params: map[string]any{}},
			{ID: "vlm", Type: domain.NodeVLMVerify, Name: "VLM复判", Params: map[string]any{}},
		},
		Edges: []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "vlm"}},
	}
	v2, err := uc.CreateWorkflowVersion(ctx, wf.ID, "视频版本", "加入VLM复判", &g2)
	if err != nil {
		t.Fatalf("CreateWorkflowVersion v2: %v", err)
	}

	list, err := uc.ListWorkflowVersions(ctx, wf.ID)
	if err != nil || len(list) != 2 || !list[0].IsCurrent || list[0].ID != v2.ID {
		t.Fatalf("unexpected version list: %+v, err=%v", list, err)
	}

	// 不能删除当前版本
	if err := uc.DeleteWorkflowVersion(ctx, wf.ID, v2.ID); err == nil {
		t.Fatalf("expected error deleting current version")
	}

	// 重命名 v1
	renamed, err := uc.UpdateWorkflowVersion(ctx, wf.ID, v1.ID, "基础版本", "说明更新")
	if err != nil || renamed.Name != "基础版本" {
		t.Fatalf("UpdateWorkflowVersion failed: %+v, err=%v", renamed, err)
	}

	// 切换回 v1
	switchedWF, _, err := uc.SwitchWorkflowVersion(ctx, wf.ID, v1.ID)
	if err != nil || len(switchedWF.Graph.Nodes) != 1 {
		t.Fatalf("SwitchWorkflowVersion failed: %+v, err=%v", switchedWF, err)
	}

	// 现在可以删除非当前的 v2
	if err := uc.DeleteWorkflowVersion(ctx, wf.ID, v2.ID); err != nil {
		t.Fatalf("DeleteWorkflowVersion v2 failed: %v", err)
	}
}

func TestPublishKeepsDetectThresholdAndVersionSaveDraftsGraphChange(t *testing.T) {
	ctx := context.Background()
	st, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	uc := NewAdminUsecase(st)
	graph := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "n-input", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{"decode_fps": 5}},
			{ID: "n-detect", Type: domain.NodeLabelDetect, Name: "目标检测", Params: map[string]any{
				"labels": []string{"人"},
				"per_label": map[string]any{"人": map[string]any{"threshold": 0.6, "consecutive_frames": 2}},
			}},
			{ID: "n-push", Type: domain.NodeDataPush, Name: "事件上报", Params: map[string]any{"content": "both"}},
		},
		Edges: []domain.WorkflowEdge{
			{ID: "e1", Source: "n-input", Target: "n-detect"},
			{ID: "e2", Source: "n-detect", Target: "n-push"},
		},
	}
	wf, err := uc.SaveWorkflow(ctx, &domain.Workflow{Name: "行人发布", Graph: graph})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := uc.PublishWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if pub.Status != domain.WorkflowPublished {
		t.Fatalf("status %s", pub.Status)
	}
	for _, n := range pub.Graph.Nodes {
		if n.Type == domain.NodeThreshold {
			t.Fatalf("publish inserted threshold node %s", n.ID)
		}
	}
	detect := pub.Graph.Nodes[1]
	pl, _ := detect.Params["per_label"].(map[string]any)
	person, _ := pl["人"].(map[string]any)
	if person["threshold"] != 0.6 {
		t.Fatalf("threshold changed: %#v", person)
	}

	pub.Name = "行人发布-改名"
	renamed, err := uc.SaveWorkflow(ctx, pub)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Status != domain.WorkflowPublished {
		t.Fatalf("rename should stay published, got %s", renamed.Status)
	}

	same, err := uc.CreateWorkflowVersion(ctx, wf.ID, "相同图", "", &graph)
	if err != nil {
		t.Fatal(err)
	}
	_ = same
	afterSame, err := uc.GetWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterSame.Status != domain.WorkflowPublished {
		t.Fatalf("saving unchanged graph should stay published, got %s", afterSame.Status)
	}

	changed := cloneGraph(graph)
	changed.Nodes[1].Params["labels"] = []string{"人", "自行车"}
	if _, err := uc.CreateWorkflowVersion(ctx, wf.ID, "改图", "", &changed); err != nil {
		t.Fatal(err)
	}
	afterChange, err := uc.GetWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterChange.Status != domain.WorkflowDraft {
		t.Fatalf("saving changed graph should become draft, got %s", afterChange.Status)
	}
}

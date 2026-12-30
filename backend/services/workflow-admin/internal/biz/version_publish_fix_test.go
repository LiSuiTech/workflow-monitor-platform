package biz

import (
	"context"
	"path/filepath"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

func versionTestGraph(label string) domain.WorkflowGraph {
	return domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "n-input", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{}},
			{ID: "n-detect", Type: domain.NodeLabelDetect, Name: "检测", Params: map[string]any{
				"labels": []string{label}, "per_label": map[string]any{label: map[string]any{"threshold": 0.5, "consecutive_frames": 1}},
			}},
			{ID: "n-push", Type: domain.NodeDataPush, Name: "推送", Params: map[string]any{"endpoint": "http://example/push"}},
		},
		Edges: []domain.WorkflowEdge{
			{ID: "e1", Source: "n-input", Target: "n-detect"},
			{ID: "e2", Source: "n-detect", Target: "n-push"},
		},
	}
}

func TestDraftVersionNotPublishedAndPublishMonotonic(t *testing.T) {
	ctx := context.Background()
	st, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	uc := NewAdminUsecase(st)
	g1 := versionTestGraph("人")
	wf, err := uc.SaveWorkflow(ctx, &domain.Workflow{Name: "发布顺序", Graph: g1})
	if err != nil {
		t.Fatal(err)
	}

	// 未发布流程先保存草稿版本快照：published_at 应为空，GetLatestPublishedVersion 查不到。
	draft1, err := uc.CreateWorkflowVersion(ctx, wf.ID, "草稿1", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !draft1.PublishedAt.IsZero() {
		t.Fatalf("draft snapshot must have zero PublishedAt, got %v", draft1.PublishedAt)
	}
	if _, err := st.GetLatestPublishedVersion(ctx, wf.ID); err == nil {
		t.Fatal("unpublished draft snapshot must not be returned by GetLatestPublishedVersion")
	}

	pub1, err := uc.PublishWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pub1.Version <= draft1.Version {
		t.Fatalf("publish version %d must exceed existing draft snapshot version %d", pub1.Version, draft1.Version)
	}
	latestPub, err := st.GetLatestPublishedVersion(ctx, wf.ID)
	if err != nil || latestPub.Version != pub1.Version || latestPub.PublishedAt.IsZero() {
		t.Fatalf("latest published version mismatch: %+v err=%v", latestPub, err)
	}

	// 保存更高的草稿版本后，最新已发布版本仍不变。
	gDraft := versionTestGraph("车")
	draft2, err := uc.CreateWorkflowVersion(ctx, wf.ID, "草稿2", "", &gDraft)
	if err != nil {
		t.Fatal(err)
	}
	latestPub, err = st.GetLatestPublishedVersion(ctx, wf.ID)
	if err != nil || latestPub.Version != pub1.Version {
		t.Fatalf("draft snapshot leaked into latest published: %+v err=%v", latestPub, err)
	}
	// 原草稿快照未被后续发布覆盖
	gotDraft1, err := st.GetWorkflowVersion(ctx, wf.ID, draft1.Version)
	if err != nil || !gotDraft1.PublishedAt.IsZero() {
		t.Fatalf("draft1 snapshot overwritten: %+v err=%v", gotDraft1, err)
	}

	// 回退到旧版本后再发布：新版本号取历史最大快照版本 + 1，且新版本立即成为最新已发布版本。
	versions, err := uc.ListWorkflowVersions(ctx, wf.ID)
	if err != nil || len(versions) == 0 {
		t.Fatalf("list versions: %v", err)
	}
	oldest := versions[len(versions)-1]
	if _, _, err := uc.SwitchWorkflowVersion(ctx, wf.ID, oldest.ID); err != nil {
		t.Fatal(err)
	}
	pub2, err := uc.PublishWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pub2.Version <= draft2.Version {
		t.Fatalf("publish after rollback must be > %d, got %d", draft2.Version, pub2.Version)
	}
	latestPub, err = st.GetLatestPublishedVersion(ctx, wf.ID)
	if err != nil || latestPub.Version != pub2.Version {
		t.Fatalf("GetLatestPublishedVersion after publish got %+v err=%v, want v%d", latestPub, err, pub2.Version)
	}

	// 最新已发布快照受保护：即使 SwitchWorkflowVersion 把 wf.Version 切到别的版本也不能删。
	if _, _, err := uc.SwitchWorkflowVersion(ctx, wf.ID, oldest.ID); err != nil {
		t.Fatal(err)
	}
	if err := uc.DeleteWorkflowVersion(ctx, wf.ID, latestPub.ID); err == nil {
		t.Fatal("deleting latest published snapshot must be rejected")
	}

	// DeleteWorkflow 清理版本快照与绑定关系。
	if err := st.SaveWorkflowBinding(ctx, &domain.WorkflowBinding{ID: "b1", WorkflowID: wf.ID, NodeID: "n-input", DeviceID: "dev1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := uc.DeleteWorkflow(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	vers, err := st.ListWorkflowVersions(ctx, wf.ID)
	if err != nil || len(vers) != 0 {
		t.Fatalf("versions not cleaned on DeleteWorkflow: %d err=%v", len(vers), err)
	}
	bindings, err := st.ListWorkflowBindings(ctx, wf.ID)
	if err != nil || len(bindings) != 0 {
		t.Fatalf("bindings not cleaned on DeleteWorkflow: %d err=%v", len(bindings), err)
	}
}

func TestValidateGraphDuplicateEdgeWithSourceHandle(t *testing.T) {
	base := domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeInputSource, Params: map[string]any{}},
			{ID: "mr", Type: domain.NodeMultiRule, Params: map[string]any{}},
			{ID: "push", Type: domain.NodeDataPush, Params: map[string]any{}},
		},
	}
	okEdges := []domain.WorkflowEdge{
		{ID: "e0", Source: "in", Target: "mr"},
		{ID: "e1", Source: "mr", Target: "push", SourceHandle: "rule_a"},
		{ID: "e2", Source: "mr", Target: "push", SourceHandle: "rule_b"},
	}
	g1 := base
	g1.Edges = okEdges
	if err := validateGraph(g1); err != nil {
		t.Fatalf("different source handles to same target must be allowed: %v", err)
	}
	g2 := base
	g2.Edges = append(append([]domain.WorkflowEdge(nil), okEdges...), domain.WorkflowEdge{ID: "e3", Source: "mr", Target: "push", SourceHandle: " rule_a "})
	if err := validateGraph(g2); err == nil {
		t.Fatal("duplicate edge from the same source_handle must be rejected")
	}
}

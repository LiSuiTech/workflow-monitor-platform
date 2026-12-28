package biz_test

import (
        "context"
        "path/filepath"
        "testing"

        "workflow-monitor-platform/pkg/domain"
        "workflow-monitor-platform/pkg/storage"
        "workflow-monitor-platform/services/workflow-admin/internal/biz"
)

func asNumber(v any) float64 {
        switch n := v.(type) {
        case float64:
                return n
        case int:
                return float64(n)
        case int64:
                return float64(n)
        default:
                return -1
        }
}

func TestNodeParamsPersistedPerNode(t *testing.T) {
        store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
        if err != nil {
                t.Fatal(err)
        }
        admin := biz.NewAdminUsecase(store)
        ctx := context.Background()
        wf, err := admin.SaveWorkflow(ctx, &domain.Workflow{
                Name: "params",
                Graph: domain.WorkflowGraph{
                        Nodes: []domain.WorkflowNode{
                                {ID: "n-in", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{"decode_fps": 5}},
                                {ID: "n-d1", Type: domain.NodeLabelDetect, Name: "检测1", Params: map[string]any{
                                        "labels": []string{"人"},
                                        "per_label": map[string]any{"人": map[string]any{"threshold": 0.7, "consecutive_frames": 2}},
                                }},
                                {ID: "n-d2", Type: domain.NodeLabelDetect, Name: "检测2", Params: map[string]any{
                                        "labels": []string{"车"},
                                        "per_label": map[string]any{"车": map[string]any{"threshold": 0.3, "consecutive_frames": 1}},
                                }},
                                {ID: "p1", Type: domain.NodeDataPush, Name: "push", Params: map[string]any{
                                        "content": "both", "video_before_sec": 5, "video_after_sec": 3, "endpoint": "http://x", "cooldown_sec": 30,
                                }},
                        },
                        Edges: []domain.WorkflowEdge{
                                {ID: "e1", Source: "n-in", Target: "n-d1"},
                                {ID: "e2", Source: "n-in", Target: "n-d2"},
                                {ID: "e3", Source: "n-d1", Target: "p1"},
                        },
                },
        })
        if err != nil {
                t.Fatal(err)
        }
        got, err := admin.GetWorkflow(ctx, wf.ID)
        if err != nil {
                t.Fatal(err)
        }
        byID := map[string]domain.WorkflowNode{}
        for _, n := range got.Graph.Nodes {
                byID[n.ID] = n
        }
        p0 := byID["n-d1"].Params["per_label"].(map[string]any)
        p1 := byID["n-d2"].Params["per_label"].(map[string]any)
        if _, ok := p0["人"]; !ok {
                t.Fatal("missing 人 params")
        }
        if _, ok := p1["车"]; !ok {
                t.Fatal("missing 车 params")
        }
        if asNumber(byID["p1"].Params["video_before_sec"]) != 5 {
                t.Fatalf("push params not saved: %#v", byID["p1"].Params["video_before_sec"])
        }
}

func TestPublishAndRebindModel(t *testing.T) {
        store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
        if err != nil {
                t.Fatal(err)
        }
        admin := biz.NewAdminUsecase(store)
        ctx := context.Background()
        m1, err := admin.CreateModel(ctx, &domain.Model{Name: "m1", Version: "1", Framework: "onnx", LabelMapping: map[string]string{"person": "人"}, DefaultThresholds: map[string]float64{"人": 0.5}})
        if err != nil {
                t.Fatal(err)
        }
        m2, err := admin.CreateModel(ctx, &domain.Model{Name: "m2", Version: "2", Framework: "onnx", LabelMapping: map[string]string{"person": "人"}, DefaultThresholds: map[string]float64{"人": 0.6}})
        if err != nil {
                t.Fatal(err)
        }
        a, err := admin.CreateAlgorithm(ctx, &domain.Algorithm{Name: "人员", Code: "person", Labels: []string{"人"}, ModelID: m1.ID})
        if err != nil {
                t.Fatal(err)
        }
        a2, err := admin.RebindModel(ctx, a.ID, m2.ID)
        if err != nil {
                t.Fatal(err)
        }
        if a2.ModelID != m2.ID {
                t.Fatal("rebind failed")
        }
        wf, err := admin.SaveWorkflow(ctx, &domain.Workflow{
                Name: "pub",
                Graph: domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
                        {ID: "n-in", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{"decode_fps": 5}},
                        {ID: "n-push", Type: domain.NodeDataPush, Name: "数据推送", Params: map[string]any{"content": "image", "cooldown_sec": 30}},
                }, Edges: []domain.WorkflowEdge{{ID: "e1", Source: "n-in", Target: "n-push"}}},
        })
        if err != nil {
                t.Fatal(err)
        }
        pub, err := admin.PublishWorkflow(ctx, wf.ID)
        if err != nil {
                t.Fatal(err)
        }
        if pub.Status != domain.WorkflowPublished || pub.Version < 2 {
                t.Fatalf("publish status=%s ver=%d", pub.Status, pub.Version)
        }
}

func TestPublishKeepsVersionSnapshot(t *testing.T) {
	store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	admin := biz.NewAdminUsecase(store)
	ctx := context.Background()
	wf, err := admin.SaveWorkflow(ctx, &domain.Workflow{
		Name: "snap",
		Graph: domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
			{ID: "n-in", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{"decode_fps": 5}},
			{ID: "n-push", Type: domain.NodeDataPush, Name: "数据推送", Params: map[string]any{"content": "image", "cooldown_sec": 30, "per_label": map[string]any{}}},
		}, Edges: []domain.WorkflowEdge{{ID: "e1", Source: "n-in", Target: "n-push"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := admin.PublishWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	// edit after publish
	pub.Name = "snap-edited"
	pub.Graph.Nodes[1].Params = map[string]any{"content": "image", "cooldown_sec": 15}
	edited, err := admin.SaveWorkflow(ctx, pub)
	if err != nil {
		t.Fatal(err)
	}
	if edited.Status != domain.WorkflowDraft {
		t.Fatalf("expected draft after edit, got %s", edited.Status)
	}
	vers, err := admin.ListWorkflowVersions(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(vers) == 0 {
		t.Fatal("published version snapshot missing")
	}
	if vers[0].Name != "snap" {
		t.Fatalf("snapshot name overwritten: %s", vers[0].Name)
	}
}

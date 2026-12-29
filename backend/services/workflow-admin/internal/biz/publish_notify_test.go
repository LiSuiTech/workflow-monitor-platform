package biz

import (
	"context"
	"path/filepath"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

type recordingNotifier struct {
	ids []string
}

func (r *recordingNotifier) NotifyWorkflowPublished(_ context.Context, workflowID string) error {
	r.ids = append(r.ids, workflowID)
	return nil
}

func TestPublishNotifiesRunningInstances(t *testing.T) {
	ctx := context.Background()
	st, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	uc := NewAdminUsecase(st)
	note := &recordingNotifier{}
	uc.SetPublishedWorkflowNotifier(note)
	wf, err := uc.SaveWorkflow(ctx, &domain.Workflow{
		Name: "publish-sync",
		Graph: domain.WorkflowGraph{
			Nodes: []domain.WorkflowNode{
				{ID: "n-input", Type: domain.NodeInputSource, Name: "输入源", Params: map[string]any{}},
				{ID: "n-detect", Type: domain.NodeLabelDetect, Name: "目标检测", Params: map[string]any{
					"labels": []string{"小汽车"},
					"per_label": map[string]any{"小汽车": map[string]any{"threshold": 0.5, "consecutive_frames": 2}},
				}},
			},
			Edges: []domain.WorkflowEdge{{ID: "e1", Source: "n-input", Target: "n-detect"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := uc.PublishWorkflow(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pub.Status != domain.WorkflowPublished {
		t.Fatalf("status %s", pub.Status)
	}
	if len(note.ids) != 1 || note.ids[0] != wf.ID {
		t.Fatalf("notifier calls = %v", note.ids)
	}
}

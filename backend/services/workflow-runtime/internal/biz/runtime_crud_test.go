package biz_test

import (
	"context"
	"strings"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

func TestInstanceCRUDAndRestartInPlace(t *testing.T) {
	store, rt := setupRT(t)
	wf := seedPublishedWF(t, store)
	ctx := context.Background()

	saved, err := rt.CreateInstance(ctx, wf.ID, nil, "crud-test", false)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != domain.InstanceStopped || saved.StartedAt != nil {
		t.Fatalf("expected stopped instance, got %s started=%v", saved.Status, saved.StartedAt)
	}

	name := "crud-test-renamed"
	edited, err := rt.UpdateInstance(ctx, saved.ID, biz.InstanceUpdate{Name: &name, WorkflowID: &wf.ID})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Name != name || edited.ID != saved.ID || edited.Status != domain.InstanceStopped {
		t.Fatalf("edit mismatch: %+v", edited)
	}

	started, err := rt.RestartInstance(ctx, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.ID != saved.ID || started.Status != domain.InstanceRunning {
		t.Fatalf("restart mismatch: %+v", started)
	}
	if _, err := rt.UpdateInstance(ctx, saved.ID, biz.InstanceUpdate{Name: &name}); err == nil || !strings.Contains(err.Error(), "请先停止任务后再编辑") {
		t.Fatalf("expected edit rejection while running, got %v", err)
	}
	if err := rt.DeleteInstance(ctx, saved.ID); err == nil || !strings.Contains(err.Error(), "请先停止任务后再删除") {
		t.Fatalf("expected delete rejection while running, got %v", err)
	}
	if _, err := rt.StopInstance(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if err := rt.DeleteInstance(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetInstance(ctx, saved.ID); err == nil {
		t.Fatal("instance should be deleted")
	}
	list, err := rt.ListInstances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list {
		if it.ID == saved.ID {
			t.Fatal("deleted instance still listed")
		}
	}

	// 缺省 auto_start 行为：StartInstance 仍然立即启动
	running, err := rt.StartInstance(ctx, wf.ID, nil, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if running.Status != domain.InstanceRunning {
		t.Fatalf("StartInstance should run, got %s", running.Status)
	}
	_, _ = rt.StopInstance(ctx, running.ID)
}

package storage_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

func TestPostgresAndRedisIfAvailable(t *testing.T) {
	dsn := env("POSTGRES_DSN", "postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable")
	redisAddr := env("REDIS_ADDR", "127.0.0.1:6379")

	store, err := storage.NewPostgresStore(dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer store.Close()

	state, err := storage.NewRedisState(redisAddr)
	if err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	defer state.Close()

	ctx := context.Background()
	m := &domain.Model{
		ID: uuid.NewString(), Name: "pg-model", Version: "1", Framework: "onnx",
		LabelMapping: map[string]string{"person": "人"}, DefaultThresholds: map[string]float64{"人": 0.5},
		Enabled: true, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := store.SaveModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetModel(ctx, m.ID)
	if err != nil || got.Name != m.Name {
		t.Fatalf("get model: %v %#v", err, got)
	}

	wf := &domain.Workflow{
		ID: uuid.NewString(), Name: "pg-wf", Version: 1, Status: domain.WorkflowDraft,
		Graph: domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
			{ID: "g1", Type: domain.NodeAlarmGate, Name: "g", Params: map[string]any{"require_scope_open": true}},
		}},
	}
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	ver := &domain.WorkflowVersion{
		ID: uuid.NewString(), WorkflowID: wf.ID, Version: 2, Name: wf.Name,
		Graph: wf.Graph, PublishedAt: time.Now().UTC(),
	}
	if err := store.SaveWorkflowVersion(ctx, ver); err != nil {
		t.Fatal(err)
	}
	latest, err := store.GetLatestPublishedVersion(ctx, wf.ID)
	if err != nil || latest.Version != 2 {
		t.Fatalf("latest version: %v %#v", err, latest)
	}

	inst := &domain.WorkflowInstance{
		ID: uuid.NewString(), WorkflowID: wf.ID, WorkflowVer: 2, Name: "rt",
		Status: domain.InstanceRunning, DeviceIDs: []string{"d1"},
		GraphSnapshot: wf.Graph, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := state.PutInstanceState(ctx, inst); err != nil {
		t.Fatal(err)
	}
	loaded, err := state.GetInstanceState(ctx, inst.ID)
	if err != nil || loaded.Name != "rt" {
		t.Fatalf("redis state: %v %#v", err, loaded)
	}
	if err := state.SetLabels(ctx, inst.ID, []string{"人"}); err != nil {
		t.Fatal(err)
	}
	loaded, _ = state.GetInstanceState(ctx, inst.ID)
	if len(loaded.ActiveLabels) != 1 || loaded.ActiveLabels[0] != "人" {
		t.Fatalf("labels not set: %#v", loaded.ActiveLabels)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

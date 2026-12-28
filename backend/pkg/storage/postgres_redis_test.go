package storage_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"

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
	t.Cleanup(func() { _ = store.Close() })

	state, err := storage.NewRedisState(redisAddr)
	if err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	t.Cleanup(func() { _ = state.Close() })

	ctx := context.Background()
	modelID, workflowID, instanceID := uuid.NewString(), uuid.NewString(), uuid.NewString()

	// Register before writing so cleanup also runs when the test fails partway through.
	// Cleanup callbacks run last-in, first-out, before the stores are closed.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := state.DeleteInstanceState(cleanupCtx, instanceID); err != nil {
			t.Errorf("cleanup redis instance %s: %v", instanceID, err)
		}
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Errorf("cleanup open postgres: %v", err)
			return
		}
		defer db.Close()
		tx, err := db.BeginTx(cleanupCtx, nil)
		if err != nil {
			t.Errorf("cleanup begin transaction: %v", err)
			return
		}
		defer tx.Rollback()
		// Delete only this test run's records, children before parents.
		steps := []struct {
			query string
			id    string
		}{
			{"DELETE FROM workflow_instances WHERE id=$1", instanceID},
			{"DELETE FROM workflow_instances WHERE workflow_id=$1", workflowID},
			{"DELETE FROM workflow_bindings WHERE workflow_id=$1", workflowID},
			{"DELETE FROM workflow_versions WHERE workflow_id=$1", workflowID},
			{"DELETE FROM workflows WHERE id=$1", workflowID},
			{"DELETE FROM models WHERE id=$1", modelID},
		}
		for _, step := range steps {
			if _, err := tx.ExecContext(cleanupCtx, step.query, step.id); err != nil {
				t.Errorf("cleanup postgres (%s): %v", step.query, err)
				return
			}
		}
		if err := tx.Commit(); err != nil {
			t.Errorf("cleanup commit: %v", err)
		}
	})
	m := &domain.Model{
		ID: modelID, Name: "pg-model", Version: "1", Framework: "onnx",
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
		ID: workflowID, Name: "pg-wf", Version: 1, Status: domain.WorkflowDraft,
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
		ID: instanceID, WorkflowID: wf.ID, WorkflowVer: 2, Name: "rt",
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

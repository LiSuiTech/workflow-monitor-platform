package biz_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/adapters/kimi"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/correlation"
	"workflow-monitor-platform/pkg/nodes/servermon"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

func setupServerRuntime(t *testing.T, open bool, hosts []string, useDeps bool, dependencies []correlation.Dependency) (*biz.RuntimeUsecase, *domain.WorkflowInstance, *fakePusher) {
	t.Helper()
	store, rt := setupRT(t)
	ctx := context.Background()
	now := time.Now().UTC()
	wf := &domain.Workflow{
		ID: uuid.NewString(), Name: "server-monitor", Version: 1, Status: domain.WorkflowPublished, PublishedAt: &now,
		Graph: domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
			{ID: "in", Type: domain.NodeLogMetricIn, Params: map[string]any{"device_id": "server", "items": []string{"cpu"}, "collect_interval_ms": 1000}},
			{ID: "threshold", Type: domain.NodeThreshold, Params: map[string]any{"per_label": map[string]any{"cpu": map[string]any{"threshold": 0.6, "consecutive_frames": 1}}}},
			{ID: "scope", Type: domain.NodeMonitorScope, Params: map[string]any{"hosts": hosts, "services": []string{"*"}, "default_open": open}},
			{ID: "correlate", Type: domain.NodeFaultCorrelate, Params: map[string]any{"window_sec": 60, "use_dependencies": useDeps}},
			{ID: "gate", Type: domain.NodeAlarmGate, Params: map[string]any{"require_scope_open": true}},
			{ID: "push", Type: domain.NodeDataPush, Params: map[string]any{"endpoint": "https://example.test/alarm", "content": "image"}},
		}, Edges: []domain.WorkflowEdge{
			{ID: "e1", Source: "in", Target: "threshold"}, {ID: "e2", Source: "threshold", Target: "scope"},
			{ID: "e3", Source: "scope", Target: "correlate"}, {ID: "e4", Source: "correlate", Target: "gate"},
			{ID: "e5", Source: "gate", Target: "push"},
		}},
	}
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{ID: uuid.NewString(), WorkflowID: wf.ID, Version: 1, Graph: wf.Graph, PublishedAt: now}); err != nil {
		t.Fatal(err)
	}
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"server"}, "server-test")
	if err != nil {
		t.Fatal(err)
	}
	pusher := &fakePusher{}
	if err := rt.SetAdapters(biz.RuntimeAdapters{
		ServerCollector: &kimi.ServerCollector{},
		FaultCorrelator: &kimi.FaultCorrelator{Dependencies: dependencies},
		Pusher:          pusher,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt, inst, pusher
}

func cpuSample(host, service string) map[string]any {
	return map[string]any{"sample": servermon.Sample{
		Host: host, Service: service, CollectedAt: time.Now().UTC(), Metrics: map[string]float64{"cpu": 95},
	}}
}

func TestServerMonitorScopeControlsOnlyAlarms(t *testing.T) {
	tests := []struct {
		name       string
		open       bool
		hosts      []string
		wantAlarms int
	}{
		{name: "scope closed keeps display", open: false, hosts: []string{"db"}, wantAlarms: 0},
		{name: "wrong host cannot alarm", open: true, hosts: []string{"app"}, wantAlarms: 0},
		{name: "matching host alarms once", open: true, hosts: []string{"db"}, wantAlarms: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt, inst, pusher := setupServerRuntime(t, tt.open, tt.hosts, false, nil)
			res, _, err := rt.ProcessServerSample(context.Background(), inst.ID, "server", cpuSample("db", "postgres"))
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Detections) != 1 || len(res.Alarms) != tt.wantAlarms || pusher.count() != tt.wantAlarms {
				t.Fatalf("unexpected result: detections=%d alarms=%d pushes=%d", len(res.Detections), len(res.Alarms), pusher.count())
			}
			if tt.wantAlarms == 1 {
				pusher.mu.Lock()
				evidence := pusher.alarms[0].Evidence
				pusher.mu.Unlock()
				if evidence["host"] != "db" || evidence["service"] != "postgres" || evidence["metric"] != "cpu" {
					t.Fatalf("alarm evidence is incomplete: %+v", evidence)
				}
			}
		})
	}
}

func TestFaultCorrelationRequiresRegisteredDependency(t *testing.T) {
	dependencies := []correlation.Dependency{{DependentHost: "app", DependentService: "api", DependsOnHost: "db", DependsOnService: "postgres"}}
	for _, tt := range []struct {
		name      string
		useDeps   bool
		wantCause bool
	}{
		{name: "concurrent only without dependency use", useDeps: false, wantCause: false},
		{name: "registered dependency supplies cause", useDeps: true, wantCause: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt, inst, _ := setupServerRuntime(t, true, []string{"*"}, tt.useDeps, dependencies)
			if _, _, err := rt.ProcessServerSample(context.Background(), inst.ID, "db", cpuSample("db", "postgres")); err != nil {
				t.Fatal(err)
			}
			_, groups, err := rt.ProcessServerSample(context.Background(), inst.ID, "app", cpuSample("app", "api"))
			if err != nil {
				t.Fatal(err)
			}
			if len(groups) != 1 || len(groups[0].Events) != 2 {
				t.Fatalf("expected one two-event incident: %+v", groups)
			}
			if (groups[0].CauseHint != "") != tt.wantCause {
				t.Fatalf("unexpected cause hint: %q", groups[0].CauseHint)
			}
		})
	}
}

type fakeServerCollector struct {
	calls atomic.Int32
	mu    sync.Mutex
	items [][]string
}

func (f *fakeServerCollector) Collect(_ context.Context, deviceID string, items []string) (map[string]any, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.items = append(f.items, append([]string(nil), items...))
	f.mu.Unlock()
	return cpuSample(deviceID, "api"), nil
}
func (f *fakeServerCollector) Evaluate(_ context.Context, _ string, _ map[string]any, _ map[string]domain.MetricRule) ([]domain.Detection, error) {
	return nil, nil
}

func TestServerWorkerStartsAndStopsWithInstance(t *testing.T) {
	store, rt := setupRT(t)
	ctx := context.Background()
	now := time.Now().UTC()
	wf := &domain.Workflow{ID: uuid.NewString(), Name: "server-worker", Version: 1, Status: domain.WorkflowPublished, PublishedAt: &now, Graph: domain.WorkflowGraph{
		Nodes: []domain.WorkflowNode{{ID: "in", Type: domain.NodeLogMetricIn, Params: map[string]any{"device_id": "server", "items": []string{"cpu"}, "collect_interval_ms": 20}}},
	}}
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{ID: uuid.NewString(), WorkflowID: wf.ID, Version: 1, Graph: wf.Graph, PublishedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDevice(ctx, &domain.Device{ID: "server", Type: domain.DeviceServer, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	collector := &fakeServerCollector{}
	if err := rt.SetAdapters(biz.RuntimeAdapters{ServerCollector: collector}); err != nil {
		t.Fatal(err)
	}
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"server"}, "worker")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for collector.calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if collector.calls.Load() < 2 {
		t.Fatal("server worker did not poll periodically")
	}
	if _, err := rt.StopInstance(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	stopped := collector.calls.Load()
	time.Sleep(70 * time.Millisecond)
	if collector.calls.Load() != stopped {
		t.Fatalf("server worker kept polling after stop: before=%d after=%d", stopped, collector.calls.Load())
	}
	rt.Close()
}

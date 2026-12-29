package biz_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
	"workflow-monitor-platform/pkg/storage"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

// sharedDecoder gives every subscription its own channel fed by one generator.
type sharedDecoder struct {
	mu   sync.Mutex
	subs []chan ports.FrameMeta
	stop chan struct{}
}

func newSharedDecoder() *sharedDecoder {
	d := &sharedDecoder{stop: make(chan struct{})}
	go func() {
		t := time.NewTicker(15 * time.Millisecond)
		defer t.Stop()
		n := 0
		for {
			select {
			case <-d.stop:
				return
			case <-t.C:
				n++
				f := testFrame(fmt.Sprintf("%d", n))
				d.mu.Lock()
				for _, ch := range d.subs {
					select {
					case ch <- f:
					default:
					}
				}
				d.mu.Unlock()
			}
		}
	}()
	return d
}

func (d *sharedDecoder) EnsureStream(context.Context, string, string, float64) (string, error) {
	return "s", nil
}
func (d *sharedDecoder) SubscribeFrames(context.Context, string) (<-chan ports.FrameMeta, error) {
	ch := make(chan ports.FrameMeta, 2)
	d.mu.Lock()
	d.subs = append(d.subs, ch)
	d.mu.Unlock()
	return ch, nil
}
func (d *sharedDecoder) CloseStream(context.Context, string) error { return nil }

type slowInference struct{ calls atomic.Int64 }

func (s *slowInference) Infer(ctx context.Context, req ports.InferRequest) ([]domain.Detection, error) {
	s.calls.Add(1)
	time.Sleep(time.Duration(300+time.Now().UnixNano()%400) * time.Millisecond)
	return []domain.Detection{{Label: "人", Confidence: 0.95, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}}}, nil
}
func (s *slowInference) WarmModel(context.Context, string) error { return nil }

func setupWorkerRuntime(t *testing.T) (storage.Store, *biz.RuntimeUsecase, *domain.Workflow, *slowInference) {
	t.Helper()
	store, rt := setupRT(t)
	wf := seedPublishedWF(t, store)
	ctx := context.Background()
	models, _ := store.ListModels(ctx)
	algorithms, _ := store.ListAlgorithms(ctx)
	for i := range wf.Graph.Nodes {
		if wf.Graph.Nodes[i].Type == domain.NodeLabelDetect {
			wf.Graph.Nodes[i].Params["algorithm_id"] = algorithms[0].ID
			wf.Graph.Nodes[i].Params["model_id"] = models[0].ID
		}
	}
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	versions, _ := store.ListWorkflowVersions(ctx, wf.ID)
	for _, version := range versions {
		version.Graph = wf.Graph
		if err := store.SaveWorkflowVersion(ctx, &version); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveDevice(ctx, &domain.Device{ID: "cam1", Type: domain.DeviceCamera, StreamURL: "rtsp://camera/live", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	ann := &slowInference{}
	dec := newSharedDecoder()
	t.Cleanup(func() { close(dec.stop) })
	if err := rt.SetAdapters(biz.RuntimeAdapters{Decoder: dec, Inference: ann, OnError: func(err error) { t.Logf("worker error: %v", err) }}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return store, rt, wf, ann
}

func waitFrames(ann *slowInference, before int64, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ann.calls.Load() > before {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func withTimeout(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Errorf("%s did not finish within %s (deadlock)", what, d)
	}
}

func TestApplyPublishedWhileFramesFlowKeepsPipelineAlive(t *testing.T) {
	store, rt, wf, ann := setupWorkerRuntime(t)
	ctx := context.Background()
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "publish-live")
	if err != nil {
		t.Fatal(err)
	}
	if !waitFrames(ann, 0, 3*time.Second) {
		t.Fatal("worker produced no frames before publish")
	}
	for v := 3; v <= 30; v++ {
		clonePublished(t, store, wf, v, map[string]any{"人": map[string]any{"threshold": 0.5, "consecutive_frames": 1}})
		withTimeout(t, 5*time.Second, fmt.Sprintf("apply v%d", v), func() {
			if _, err := rt.ApplyPublishedWorkflow(ctx, wf.ID); err != nil {
				t.Errorf("apply v%d: %v", v, err)
			}
		})
		before := ann.calls.Load()
		if !waitFrames(ann, before, 3*time.Second) {
			got, _ := rt.GetInstance(ctx, inst.ID)
			t.Fatalf("pipeline stalled after applying v%d (instance version %d)", v, got.WorkflowVer)
		}
	}
	got, _ := rt.GetInstance(ctx, inst.ID)
	if got.WorkflowVer != 30 || got.Status != domain.InstanceRunning {
		t.Fatalf("instance status=%s version=%d, want running v30", got.Status, got.WorkflowVer)
	}
}

func TestRapidPublishWithConcurrentWatcherEndsOnLatest(t *testing.T) {
	store, rt, wf, ann := setupWorkerRuntime(t)
	ctx := context.Background()
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "rapid-publish")
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := rt.CreateInstance(ctx, wf.ID, []string{"cam1"}, "rapid-stopped", false)
	if err != nil {
		t.Fatal(err)
	}
	if !waitFrames(ann, 0, 3*time.Second) {
		t.Fatal("worker produced no frames before publish")
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go rt.WatchPublishedWorkflows(wctx, 50*time.Millisecond)

	var wg sync.WaitGroup
	for v := 3; v <= 8; v++ {
		clonePublished(t, store, wf, v, map[string]any{"人": map[string]any{"threshold": 0.5, "consecutive_frames": 1}})
		wg.Add(1)
		go func(v int) {
			defer wg.Done()
			withTimeout(t, 8*time.Second, fmt.Sprintf("apply v%d", v), func() {
				_, _ = rt.ApplyPublishedWorkflow(ctx, wf.ID)
			})
		}(v)
		time.Sleep(20 * time.Millisecond)
	}
	withTimeout(t, 10*time.Second, "concurrent applies", func() { wg.Wait() })

	deadline := time.Now().Add(5 * time.Second)
	var got *domain.WorkflowInstance
	for time.Now().Before(deadline) {
		got, _ = rt.GetInstance(ctx, inst.ID)
		if got.WorkflowVer == 8 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.WorkflowVer != 8 || got.Status != domain.InstanceRunning {
		t.Fatalf("running instance status=%s version=%d, want running v8", got.Status, got.WorkflowVer)
	}
	before := ann.calls.Load()
	if !waitFrames(ann, before, 3*time.Second) {
		t.Fatal("pipeline stalled after rapid publishes")
	}
	still, _ := store.GetInstance(ctx, stopped.ID)
	if still.Status != domain.InstanceStopped {
		t.Fatalf("stopped instance changed to %s", still.Status)
	}
}

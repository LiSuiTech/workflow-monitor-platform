package biz_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
	"workflow-monitor-platform/pkg/roi"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

type fakeInference struct {
	mu         sync.Mutex
	calls      map[string]int
	confidence float64
}

func (f *fakeInference) Infer(_ context.Context, req ports.InferRequest) ([]domain.Detection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[req.ModelID]++
	if f.confidence <= 0 {
		return nil, nil
	}
	return []domain.Detection{{Label: "人", Confidence: f.confidence, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}, ModelID: req.ModelID}}, nil
}
func (f *fakeInference) WarmModel(context.Context, string) error { return nil }
func (f *fakeInference) count(model string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[model]
}

type fakeAnnotator struct {
	mu     sync.Mutex
	frames int
	last   []domain.Detection
}

func (f *fakeAnnotator) Publish(_ context.Context, _ ports.FrameMeta, detections []domain.Detection, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.frames++
	f.last = append([]domain.Detection(nil), detections...)
	return nil
}
func (f *fakeAnnotator) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.frames
}

type fakePusher struct {
	mu     sync.Mutex
	alarms []domain.AlarmEvent
	params []domain.DataPushParams
}

func (f *fakePusher) Push(_ context.Context, alarm domain.AlarmEvent, params domain.DataPushParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alarms = append(f.alarms, alarm)
	f.params = append(f.params, params)
	return nil
}
func (f *fakePusher) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.alarms) }

func testFrame(id string) ports.FrameMeta {
	return ports.FrameMeta{
		StreamID: "cam-1", FrameID: id, TimestampMs: time.Now().UnixMilli(), Width: 1920, Height: 1080, RGB: make([]byte, 1920*1080*3),
		Geometry: contracts.FrameGeometry{SourceWidth: 1920, SourceHeight: 1080, ContentWidth: 1920, ContentHeight: 1080, ScaleX: 1, ScaleY: 1, DisplayMode: "stretch"},
	}
}

func setupIntegratedRuntime(t *testing.T) (*biz.RuntimeUsecase, *domain.WorkflowInstance, *fakeInference, *fakeAnnotator, *fakePusher, string) {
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
	wf.Graph.Nodes = append(wf.Graph.Nodes, domain.WorkflowNode{ID: "stream1", Type: domain.NodeAnnotatedStream, Name: "标注流", Params: map[string]any{}})
	wf.Graph.Edges = append(wf.Graph.Edges, domain.WorkflowEdge{ID: "e-stream", Source: "d1", Target: "stream1"})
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
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "integrated")
	if err != nil {
		t.Fatal(err)
	}
	inference := &fakeInference{confidence: 0.95}
	annotator := &fakeAnnotator{}
	pusher := &fakePusher{}
	if err := rt.SetAdapters(biz.RuntimeAdapters{Inference: inference, Annotator: annotator, Pusher: pusher}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt, inst, inference, annotator, pusher, models[0].ID
}

func TestRealFramePathROIOpenHitCloseAndPush(t *testing.T) {
	rt, inst, inference, annotator, pusher, modelID := setupIntegratedRuntime(t)
	ctx := context.Background()
	res, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Detections) != 1 || len(res.Alarms) != 0 || pusher.count() != 0 {
		t.Fatalf("ROI closed must display without alarm: %+v pushes=%d", res, pusher.count())
	}
	_, err = rt.OpenROI(ctx, inst.ID, roi.OpenRequest{Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}
	res, err = rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("2"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Alarms) != 1 || pusher.count() != 1 {
		t.Fatalf("ROI hit must alarm and push once: %+v pushes=%d", res, pusher.count())
	}
	if annotator.frames != 2 || inference.count(modelID) != 2 {
		t.Fatalf("unexpected inference/annotation calls: infer=%d annotate=%d", inference.count(modelID), annotator.frames)
	}
	if err := rt.CloseROI(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	res, err = rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("3"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Alarms) != 0 || pusher.count() != 1 {
		t.Fatalf("closed ROI must stop alarm and push: %+v pushes=%d", res, pusher.count())
	}
}

func TestRealFrameThresholdAndMappingFailureCannotAlarm(t *testing.T) {
	rt, inst, inference, _, pusher, _ := setupIntegratedRuntime(t)
	ctx := context.Background()
	_, err := rt.OpenROI(ctx, inst.ID, roi.OpenRequest{Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}
	inference.confidence = 0.55
	res, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Detections) != 0 || len(res.Alarms) != 0 || pusher.count() != 0 {
		t.Fatalf("N4 must filter low score: %+v", res)
	}
	_, err = rt.OpenROI(ctx, inst.ID, roi.OpenRequest{Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "invalid"}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}
	inference.confidence = 0.95
	res, err = rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("2"))
	if err != nil {
		t.Fatal(err)
	}
	if res.MappingOK || len(res.Alarms) != 0 || pusher.count() != 0 {
		t.Fatalf("mapping failure must suppress alarms: %+v", res)
	}
}

type fakeVideoDecoder struct {
	frames chan ports.FrameMeta
	mu     sync.Mutex
	closes int
}

func (f *fakeVideoDecoder) EnsureStream(context.Context, string, string, float64) (string, error) {
	return "subscription", nil
}
func (f *fakeVideoDecoder) SubscribeFrames(context.Context, string) (<-chan ports.FrameMeta, error) {
	return f.frames, nil
}
func (f *fakeVideoDecoder) CloseStream(context.Context, string) error {
	f.mu.Lock()
	f.closes++
	f.mu.Unlock()
	return nil
}
func (f *fakeVideoDecoder) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closes
}

func TestStartInstanceRunsVideoWorkerAndStopCleansUp(t *testing.T) {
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
	wf.Graph.Nodes = append(wf.Graph.Nodes, domain.WorkflowNode{ID: "stream1", Type: domain.NodeAnnotatedStream, Name: "标注流", Params: map[string]any{}})
	wf.Graph.Edges = append(wf.Graph.Edges, domain.WorkflowEdge{ID: "e-stream", Source: "d1", Target: "stream1"})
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
	decoder := &fakeVideoDecoder{frames: make(chan ports.FrameMeta, 1)}
	inference := &fakeInference{confidence: 0.95}
	annotator := &fakeAnnotator{}
	workerErrors := make(chan error, 4)
	if err := rt.SetAdapters(biz.RuntimeAdapters{Decoder: decoder, Inference: inference, Annotator: annotator, OnError: func(err error) {
		select {
		case workerErrors <- err:
		default:
		}
	}}); err != nil {
		t.Fatal(err)
	}
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "worker-lifecycle")
	if err != nil {
		t.Fatal(err)
	}
	decoder.frames <- testFrame("1")
	deadline := time.Now().Add(2 * time.Second)
	for annotator.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if annotator.count() != 1 {
		select {
		case workerErr := <-workerErrors:
			t.Fatalf("video worker failed: %v", workerErr)
		default:
			t.Fatal("video worker did not process and annotate the decoded frame")
		}
	}
	if _, err := rt.StopInstance(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	if decoder.closeCount() != 1 {
		t.Fatalf("subscription cleanup count = %d, want 1", decoder.closeCount())
	}
	rt.Close()
}

package biz_test

import (
        "context"
        "path/filepath"
        "testing"
        "time"

        "github.com/google/uuid"

        "workflow-monitor-platform/pkg/domain"
        "workflow-monitor-platform/pkg/roi"
        "workflow-monitor-platform/pkg/storage"
        "workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

func setupRT(t *testing.T) (storage.Store, *biz.RuntimeUsecase) {
        t.Helper()
        store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
        if err != nil {
                t.Fatal(err)
        }
        return store, biz.NewRuntimeUsecase(store, storage.NewMemoryState())
}

func seedPublishedWF(t *testing.T, store storage.Store) *domain.Workflow {
        t.Helper()
        ctx := context.Background()
        model := &domain.Model{
                ID: uuid.NewString(), Name: "yolo", Version: "1", Framework: "onnx",
                LabelMapping: map[string]string{"person": "人"}, DefaultThresholds: map[string]float64{"人": 0.4},
                CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
        }
        if err := store.SaveModel(ctx, model); err != nil {
                t.Fatal(err)
        }
        alg := &domain.Algorithm{
                ID: uuid.NewString(), Name: "人员", Code: "person", Labels: []string{"人"}, ModelID: model.ID,
                DefaultThresholds: map[string]float64{"人": 0.5}, Enabled: true,
        }
        if err := store.SaveAlgorithm(ctx, alg); err != nil {
                t.Fatal(err)
        }
        now := time.Now().UTC()
        wf := &domain.Workflow{
                ID: uuid.NewString(), Name: "cam-person", Version: 2, Status: domain.WorkflowPublished,
                PublishedAt: &now,
                Graph: domain.WorkflowGraph{
                        Nodes: []domain.WorkflowNode{
                                {ID: "v1", Type: domain.NodeVideoIn, Name: "视频", Params: map[string]any{"device_id": "cam1"}},
                                {ID: "d1", Type: domain.NodeLabelDetect, Name: "检测", Params: map[string]any{"labels": []string{"人"}}},
                                {ID: "t1", Type: domain.NodeThreshold, Name: "阈值", Params: map[string]any{
                                        "per_label": map[string]any{"人": map[string]any{"threshold": 0.6, "consecutive_frames": 1}},
                                }},
                                {ID: "r1", Type: domain.NodeROI, Name: "ROI", Params: map[string]any{"source": "drone_open", "default_open": false}},
                                {ID: "g1", Type: domain.NodeAlarmGate, Name: "门控", Params: map[string]any{"require_scope_open": true}},
                                {ID: "p1", Type: domain.NodeDataPush, Name: "推送", Params: map[string]any{
                                        "content": "image", "endpoint": "http://example/push", "video_before_sec": 2, "video_after_sec": 1,
                                }},
                        },
                        Edges: []domain.WorkflowEdge{
                                {ID: "e1", Source: "v1", Target: "d1"},
                                {ID: "e2", Source: "d1", Target: "t1"},
                                {ID: "e3", Source: "t1", Target: "r1"},
                                {ID: "e4", Source: "r1", Target: "g1"},
                                {ID: "e5", Source: "g1", Target: "p1"},
                        },
                },
        }
        if err := store.SaveWorkflow(ctx, wf); err != nil {
                t.Fatal(err)
        }
        if err := store.SaveWorkflowVersion(ctx, &domain.WorkflowVersion{
                ID: uuid.NewString(), WorkflowID: wf.ID, Version: wf.Version, Name: wf.Name,
                Graph: wf.Graph, PublishedAt: now,
        }); err != nil {
                t.Fatal(err)
        }
        return wf
}

func TestThresholdFromWorkflowNodeNotAPI(t *testing.T) {
        store, rt := setupRT(t)
        wf := seedPublishedWF(t, store)
        ctx := context.Background()
        inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "i1")
        if err != nil {
                t.Fatal(err)
        }
        res, err := rt.IngestDetections(ctx, inst.ID, "cam1", 1920, 1080, []domain.Detection{
                {Label: "人", Confidence: 0.55, BBox: domain.BBox{X: 0.3, Y: 0.3, Width: 0.1, Height: 0.1}},
        })
        if err != nil {
                t.Fatal(err)
        }
        if len(res.Detections) != 0 {
                t.Fatalf("threshold should filter 0.55")
        }
        res2, err := rt.IngestDetections(ctx, inst.ID, "cam1", 1920, 1080, []domain.Detection{
                {Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.3, Y: 0.3, Width: 0.1, Height: 0.1}},
        })
        if err != nil {
                t.Fatal(err)
        }
        if len(res2.Detections) != 1 || len(res2.Alarms) != 0 {
                t.Fatalf("ROI closed: detect=%d alarm=%d", len(res2.Detections), len(res2.Alarms))
        }
}

func TestROIOpenHitThenCloseStopsAlarm(t *testing.T) {
        store, rt := setupRT(t)
        wf := seedPublishedWF(t, store)
        ctx := context.Background()
        inst, err := rt.StartInstance(ctx, wf.ID, []string{"drone1"}, "i2")
        if err != nil {
                t.Fatal(err)
        }
        req := roi.OpenRequest{Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch}
        if _, err := rt.OpenROI(ctx, inst.ID, req, "drone_open"); err != nil {
                t.Fatal(err)
        }
        res, err := rt.IngestDetections(ctx, inst.ID, "drone1", 1920, 1080, []domain.Detection{
                {Label: "人", Confidence: 0.95, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}},
        })
        if err != nil {
                t.Fatal(err)
        }
        if len(res.Alarms) != 1 {
                t.Fatalf("expected alarm, got %d", len(res.Alarms))
        }
        if err := rt.CloseROI(ctx, inst.ID); err != nil {
                t.Fatal(err)
        }
        res2, err := rt.IngestDetections(ctx, inst.ID, "drone1", 1920, 1080, []domain.Detection{
                {Label: "人", Confidence: 0.95, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}},
        })
        if err != nil {
                t.Fatal(err)
        }
        if len(res2.Alarms) != 0 {
                t.Fatal("close ROI must stop alarms")
        }
}

func TestAspectMismatchNoAlarm(t *testing.T) {
        store, rt := setupRT(t)
        wf := seedPublishedWF(t, store)
        ctx := context.Background()
        inst, err := rt.StartInstance(ctx, wf.ID, []string{"drone1"}, "i3")
        if err != nil {
                t.Fatal(err)
        }
        req := roi.OpenRequest{Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.2}, AspectRatio: "4:3"}
        if _, err := rt.OpenROI(ctx, inst.ID, req, "drone_open"); err != nil {
                t.Fatal(err)
        }
        res, err := rt.IngestDetections(ctx, inst.ID, "drone1", 1920, 1080, []domain.Detection{
                {Label: "人", Confidence: 0.95, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}},
        })
        if err != nil {
                t.Fatal(err)
        }
        if res.MappingOK || len(res.Alarms) != 0 {
                t.Fatalf("mappingOK=%v alarms=%d err=%s", res.MappingOK, len(res.Alarms), res.MappingError)
        }
}

func TestParallelInstances(t *testing.T) {
        store, rt := setupRT(t)
        wf := seedPublishedWF(t, store)
        ctx := context.Background()
        i1, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "a")
        if err != nil {
                t.Fatal(err)
        }
        i2, err := rt.StartInstance(ctx, wf.ID, []string{"cam2"}, "b")
        if err != nil {
                t.Fatal(err)
        }
        if i1.ID == i2.ID {
                t.Fatal("distinct instances required")
        }
        list, err := rt.ListInstances(ctx)
        if err != nil {
                t.Fatal(err)
        }
        n := 0
        for _, inst := range list {
                if inst.Status == domain.InstanceRunning {
                        n++
                }
        }
        if n < 2 {
                t.Fatalf("running=%d", n)
        }
}

package biz_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/roi"
	"workflow-monitor-platform/pkg/storage"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

func startWithGateCooldown(t *testing.T, cooldownSec int) (*biz.RuntimeUsecase, *domain.WorkflowInstance, *fakeInference, *fakePusher, storage.Store) {
	t.Helper()
	store, rt := setupRT(t)
	wf := seedPublishedWF(t, store)
	ctx := context.Background()
	models, _ := store.ListModels(ctx)
	algorithms, _ := store.ListAlgorithms(ctx)
	for i := range wf.Graph.Nodes {
		switch wf.Graph.Nodes[i].Type {
		case domain.NodeLabelDetect:
			wf.Graph.Nodes[i].Params["algorithm_id"] = algorithms[0].ID
			wf.Graph.Nodes[i].Params["model_id"] = models[0].ID
		case domain.NodeDataPush:
			wf.Graph.Nodes[i].Params["content"] = "both"
			wf.Graph.Nodes[i].Params["image_source"] = "original"
			wf.Graph.Nodes[i].Params["video_before_sec"] = 1
			wf.Graph.Nodes[i].Params["video_after_sec"] = 1
			wf.Graph.Nodes[i].Params["cooldown_sec"] = cooldownSec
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
	inst, err := rt.StartInstance(ctx, wf.ID, []string{"cam1"}, "cooldown-"+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	inference := &fakeInference{confidence: 0.95}
	pusher := &fakePusher{}
	if err := rt.SetAdapters(biz.RuntimeAdapters{Inference: inference, Annotator: &fakeAnnotator{}, Pusher: pusher}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt, inst, inference, pusher, store
}

func TestAlarmCooldownAcrossFrames(t *testing.T) {
	rt, inst, inference, pusher, _ := startWithGateCooldown(t, 30)
	ctx := context.Background()
	_, err := rt.OpenROI(ctx, inst.ID, roi.OpenRequest{
		Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch,
	}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}

	res1, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("101"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res1.Alarms) != 1 || pusher.count() != 1 {
		t.Fatalf("first hit should alarm, alarms=%d push=%d", len(res1.Alarms), pusher.count())
	}

	res2, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("102"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Alarms) != 0 || pusher.count() != 1 {
		t.Fatalf("within cooldown should suppress, alarms=%d push=%d", len(res2.Alarms), pusher.count())
	}

	inference.confidence = 0
	if _, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("103")); err != nil {
		t.Fatal(err)
	}
	inference.confidence = 0.95
	res4, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("104"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res4.Alarms) != 1 || pusher.count() != 2 {
		t.Fatalf("reappearance should alarm, alarms=%d push=%d", len(res4.Alarms), pusher.count())
	}

	res5, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("105"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res5.Alarms) != 0 {
		t.Fatalf("still within cooldown after reappearance, got %d", len(res5.Alarms))
	}
	if err := rt.CloseROI(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	_, err = rt.OpenROI(ctx, inst.ID, roi.OpenRequest{
		Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch,
	}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}
	res6, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("106"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res6.Alarms) != 1 || pusher.count() != 3 {
		t.Fatalf("after close/open should alarm again, alarms=%d push=%d", len(res6.Alarms), pusher.count())
	}
}

func TestEvidenceAttachedOnAlarm(t *testing.T) {
	rt, inst, _, pusher, _ := startWithGateCooldown(t, 0)
	ctx := context.Background()
	store := evidence.NewMemoryStore()
	attacher := evidence.NewAttacher(store, evidence.NewRingBuffer())
	if err := rt.SetAdapters(biz.RuntimeAdapters{
		Inference: &fakeInference{confidence: 0.95},
		Annotator: &fakeAnnotator{},
		Pusher:    pusher,
		Evidence:  attacher,
	}); err != nil {
		t.Fatal(err)
	}
	_, err := rt.OpenROI(ctx, inst.ID, roi.OpenRequest{
		Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch,
	}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", testFrame("201"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Alarms) != 1 {
		t.Fatalf("expected alarm, got %d", len(res.Alarms))
	}
	alarms, err := rt.ListAlarms(ctx, inst.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(alarms) == 0 {
		t.Fatal("no saved alarms")
	}
	ev := alarms[0].Evidence
	img, _ := ev["image_object"].(string)
	if img == "" {
		t.Fatalf("expected image_object in evidence, got %#v", ev)
	}
	if _, _, ok := store.Get(img); !ok {
		t.Fatalf("image not in memory store: %s", img)
	}
	if asInt(ev["video_before_sec"]) != 1 || asInt(ev["video_after_sec"]) != 1 {
		t.Fatalf("video duration fields missing: %#v", ev)
	}
}

func asInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return -1
	}
}

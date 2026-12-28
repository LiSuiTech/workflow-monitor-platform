package biz_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/ports"
	"workflow-monitor-platform/pkg/roi"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

func stampedFrame(id string, ts int64) ports.FrameMeta {
	f := testFrame(id)
	f.TimestampMs = ts
	return f
}

func clipFrames(t *testing.T, data []byte) int {
	t.Helper()
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("ffprobe output %q: %v", out, err)
	}
	return n
}

func clipKeys(store *evidence.MemoryStore) []string {
	var out []string
	for _, k := range store.Keys() {
		if strings.HasSuffix(k, "/clip.mp4") {
			out = append(out, k)
		}
	}
	return out
}

func bizAdapters(pusher *fakePusher, att *evidence.Attacher) biz.RuntimeAdapters {
	return biz.RuntimeAdapters{Inference: &fakeInference{confidence: 0.95}, Annotator: &fakeAnnotator{}, Pusher: pusher, Evidence: att}
}

func openBox(t *testing.T, rt *biz.RuntimeUsecase, id string) {
	t.Helper()
	_, err := rt.OpenROI(context.Background(), id, roi.OpenRequest{
		Box: domain.BBox{X: 0.2, Y: 0.2, Width: 0.3, Height: 0.3}, AspectRatio: "16:9", DisplayMode: domain.DisplayStretch,
	}, "drone_open")
	if err != nil {
		t.Fatal(err)
	}
}

// video_before_sec=1, video_after_sec=1, frames every 200ms.
func TestAlarmClipCollectsFramesAfterAlarm(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	rt, inst, _, pusher, _ := startWithGateCooldown(t, 30)
	ctx := context.Background()
	mem := evidence.NewMemoryStore()
	att := evidence.NewAttacher(mem, evidence.NewRingBuffer())
	if err := rt.SetAdapters(bizAdapters(pusher, att)); err != nil {
		t.Fatal(err)
	}
	base := int64(1_000_000)
	for i := 0; i < 5; i++ { // history before the alarm
		if _, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", stampedFrame(strconv.Itoa(300+i), base+int64(i*200))); err != nil {
			t.Fatal(err)
		}
	}
	// History above was recorded with the ROI closed (no alarms); open it now.
	openBox(t, rt, inst.ID)
	alarmTs := base + 1000
	res, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", stampedFrame("310", alarmTs))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Alarms) != 1 {
		t.Fatalf("expected one gate alarm, got %d", len(res.Alarms))
	}
	if pusher.count() != 1 {
		t.Fatalf("push must not wait for the after-window, pushes=%d", pusher.count())
	}
	alarms, _ := rt.ListAlarms(ctx, inst.ID, 10)
	alarmID := alarms[0].ID
	key := evidence.ObjectKey(alarms[0].WorkflowID, inst.ID, alarmID, "clip.mp4")
	if alarms[0].Evidence["video_object"] != key || alarms[0].Evidence["video_after_pending"] != true {
		t.Fatalf("alarm evidence should reserve clip key: %#v", alarms[0].Evidence)
	}
	if !strings.HasPrefix(key, "alarms/"+alarms[0].WorkflowID+"/"+inst.ID+"/"+alarmID+"/") {
		t.Fatalf("unexpected key %s", key)
	}
	if _, _, ok := mem.Get(key); ok {
		t.Fatal("clip uploaded before after-window finished")
	}

	for i := 1; i <= 5; i++ { // +200..+1000, still within cooldown => no new alarms
		r, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", stampedFrame(strconv.Itoa(310+i), alarmTs+int64(i*200)))
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Alarms) != 0 {
			t.Fatalf("cooldown should suppress frame %d", i)
		}
	}
	att.WaitUploads()
	data, _, ok := mem.Get(key)
	if !ok {
		t.Fatalf("clip not uploaded after after-window: %v", mem.Keys())
	}
	// before window (alarm-1000, alarm] = 5 history? history frames are base..base+800 plus alarm at base+1000.
	// (alarm-1000, alarm] => base+200,400,600,800 and alarm = 5; after => 5 frames. total 10.
	if n := clipFrames(t, data); n != 10 {
		t.Fatalf("clip should contain before+current+after = 10 frames, got %d", n)
	}
	if keys := clipKeys(mem); len(keys) != 1 {
		t.Fatalf("suppressed alarms must not create clips: %v", keys)
	}
	if pusher.count() != 1 {
		t.Fatalf("unexpected pushes %d", pusher.count())
	}
}

func TestStopInstanceFinalizesPendingClip(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	rt, inst, _, pusher, _ := startWithGateCooldown(t, 30)
	ctx := context.Background()
	mem := evidence.NewMemoryStore()
	att := evidence.NewAttacher(mem, evidence.NewRingBuffer())
	if err := rt.SetAdapters(bizAdapters(pusher, att)); err != nil {
		t.Fatal(err)
	}
	openBox(t, rt, inst.ID)
	res, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", stampedFrame("401", 2_000_000))
	if err != nil || len(res.Alarms) != 1 {
		t.Fatalf("alarm expected: %v %d", err, len(res.Alarms))
	}
	if _, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", stampedFrame("402", 2_000_200)); err != nil {
		t.Fatal(err)
	}
	if len(clipKeys(mem)) != 0 {
		t.Fatal("clip should still be pending")
	}
	if _, err := rt.StopInstance(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	att.WaitUploads()
	keys := clipKeys(mem)
	if len(keys) != 1 {
		t.Fatalf("stopping the instance should finalize the pending clip, got %v", keys)
	}
	data, _, _ := mem.Get(keys[0])
	if n := clipFrames(t, data); n != 2 {
		t.Fatalf("partial clip should hold alarm frame + 1 later frame, got %d", n)
	}
}

func TestClosedROIDoesNotStoreEvidence(t *testing.T) {
	rt, inst, _, pusher, _ := startWithGateCooldown(t, 0)
	ctx := context.Background()
	mem := evidence.NewMemoryStore()
	att := evidence.NewAttacher(mem, evidence.NewRingBuffer())
	if err := rt.SetAdapters(bizAdapters(pusher, att)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		res, err := rt.ProcessVideoFrame(ctx, inst.ID, "cam1", stampedFrame(strconv.Itoa(501+i), 3_000_000+int64(i*200)))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Alarms) != 0 {
			t.Fatal("ROI closed must not alarm")
		}
	}
	if _, err := rt.StopInstance(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	att.WaitUploads()
	if len(mem.Keys()) != 0 || pusher.count() != 0 {
		t.Fatalf("no gate alarm => no evidence, keys=%v pushes=%d", mem.Keys(), pusher.count())
	}
}

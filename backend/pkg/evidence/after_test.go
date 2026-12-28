package evidence

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

func clipFrameCount(t *testing.T, data []byte) int {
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

func sample(i int, ts int64) ports.FrameMeta {
	rgb := make([]byte, 4*4*3)
	for j := range rgb {
		rgb[j] = byte(i * 20)
	}
	return ports.FrameMeta{StreamID: "s1", FrameID: fmt.Sprintf("f%d", i), TimestampMs: ts, Width: 4, Height: 4, RGB: rgb}
}

// fps 5 => one frame every 200ms. before=1s keeps 5 frames up to the alarm,
// after=1s collects frames in (alarm, alarm+1000ms].
func TestClipIncludesFramesAfterAlarm(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	store := NewMemoryStore()
	att := NewAttacher(store, NewRingBuffer())
	var meta ports.FrameMeta
	for i := 1; i <= 5; i++ {
		meta = sample(i, int64(i*200))
		att.ObserveFrame(meta, 1, 1, 5)
	}
	alarm := domain.AlarmEvent{ID: "a1", WorkflowID: "w1", InstanceID: "i1"}
	fields, err := att.Attach(context.Background(), AttachInput{
		Alarm: alarm, Meta: &meta,
		Push: domain.DataPushParams{Content: "both", ImageSource: "original", VideoBeforeSec: 1, VideoAfterSec: 1},
		FPS:  5,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := ObjectKey("w1", "i1", "a1", "clip.mp4")
	if fields["video_object"] != key || fields["video_after_pending"] != true {
		t.Fatalf("expected reserved clip key and pending flag: %#v", fields)
	}
	if _, _, ok := store.Get(key); ok {
		t.Fatal("clip must not be uploaded before the after-window is collected")
	}
	if att.PendingClips() != 1 {
		t.Fatalf("pending=%d", att.PendingClips())
	}
	// Other streams must not feed this clip.
	other := sample(99, 1200)
	other.StreamID = "s2"
	att.ObserveFrame(other, 1, 1, 5)

	for i := 6; i <= 10; i++ { // 1200..2000
		att.ObserveFrame(sample(i, int64(i*200)), 1, 1, 5)
	}
	if att.PendingClips() != 0 {
		t.Fatalf("clip should be finalized at alarm+after, pending=%d", att.PendingClips())
	}
	att.ObserveFrame(sample(11, 2200), 1, 1, 5) // beyond window, ignored
	att.WaitUploads()
	data, ct, ok := store.Get(key)
	if !ok || ct != "video/mp4" {
		t.Fatalf("clip not uploaded: ok=%v ct=%s keys=%v", ok, ct, store.Keys())
	}
	if n := clipFrameCount(t, data); n != 10 {
		t.Fatalf("clip should hold 5 before/current + 5 after frames, got %d", n)
	}
	if _, _, ok := store.Get(ObjectKey("w1", "i1", "a1", "original.jpg")); !ok {
		t.Fatal("image should still be uploaded at alarm time")
	}
}

func TestClipAfterFallsBackToFrameCountWhenTimestampsStall(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	store := NewMemoryStore()
	att := NewAttacher(store, NewRingBuffer())
	meta := sample(1, 1000)
	att.ObserveFrame(meta, 0, 1, 3)
	fields, err := att.Attach(context.Background(), AttachInput{
		Alarm: domain.AlarmEvent{ID: "a2", WorkflowID: "w1", InstanceID: "i1"}, Meta: &meta,
		Push: domain.DataPushParams{Content: "video", VideoBeforeSec: 0, VideoAfterSec: 1}, FPS: 3,
	})
	if err != nil || fields["video_after_pending"] != true {
		t.Fatalf("attach: %v %#v", err, fields)
	}
	for i := 2; i <= 4; i++ { // same timestamp, 1s * 3fps = 3 frames
		att.ObserveFrame(sample(i, 1000), 0, 1, 3)
	}
	att.WaitUploads()
	data, _, ok := store.Get(ObjectKey("w1", "i1", "a2", "clip.mp4"))
	if !ok {
		t.Fatal("clip not uploaded after frame-count fallback")
	}
	if n := clipFrameCount(t, data); n != 4 {
		t.Fatalf("want current + 3 after frames, got %d", n)
	}
}

func TestFlushInstanceUploadsPartialAfterClip(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	store := NewMemoryStore()
	att := NewAttacher(store, NewRingBuffer())
	meta := sample(1, 1000)
	att.ObserveFrame(meta, 0, 5, 5)
	if _, err := att.Attach(context.Background(), AttachInput{
		Alarm: domain.AlarmEvent{ID: "a3", WorkflowID: "w1", InstanceID: "i1"}, Meta: &meta,
		Push: domain.DataPushParams{Content: "video", VideoAfterSec: 5}, FPS: 5,
	}); err != nil {
		t.Fatal(err)
	}
	att.ObserveFrame(sample(2, 1200), 0, 5, 5)
	att.FlushInstance("other")
	if att.PendingClips() != 1 {
		t.Fatal("flush of another instance must not touch this clip")
	}
	att.FlushInstance("i1")
	att.WaitUploads()
	data, _, ok := store.Get(ObjectKey("w1", "i1", "a3", "clip.mp4"))
	if !ok {
		t.Fatal("partial clip not uploaded on flush")
	}
	if n := clipFrameCount(t, data); n != 2 {
		t.Fatalf("want current + 1 collected after frame, got %d", n)
	}
}

func TestNoAfterSecUploadsClipImmediately(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	store := NewMemoryStore()
	att := NewAttacher(store, NewRingBuffer())
	meta := sample(1, 1000)
	att.ObserveFrame(meta, 1, 0, 5)
	fields, err := att.Attach(context.Background(), AttachInput{
		Alarm: domain.AlarmEvent{ID: "a4", WorkflowID: "w1", InstanceID: "i1"}, Meta: &meta,
		Push: domain.DataPushParams{Content: "video", VideoBeforeSec: 1, VideoAfterSec: 0}, FPS: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fields["video_after_pending"] != nil {
		t.Fatalf("no after window expected: %#v", fields)
	}
	if _, _, ok := store.Get(ObjectKey("w1", "i1", "a4", "clip.mp4")); !ok {
		t.Fatalf("clip should be uploaded immediately: %#v", fields)
	}
}

func TestDisabledStoreDoesNotScheduleAfterClip(t *testing.T) {
	att := NewAttacher(NoopStore{}, NewRingBuffer())
	meta := sample(1, 1000)
	att.ObserveFrame(meta, 1, 1, 5)
	fields, err := att.Attach(context.Background(), AttachInput{
		Alarm: domain.AlarmEvent{ID: "a5", WorkflowID: "w1", InstanceID: "i1"}, Meta: &meta,
		Push: domain.DataPushParams{Content: "both", VideoAfterSec: 1}, FPS: 5,
	})
	if err != nil || fields != nil {
		t.Fatalf("disabled store should skip: %v %#v", err, fields)
	}
	if att.PendingClips() != 0 {
		t.Fatal("disabled store must not keep pending clips")
	}
}

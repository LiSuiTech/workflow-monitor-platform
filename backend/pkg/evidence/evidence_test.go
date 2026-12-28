package evidence

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

func TestObjectKeyAndMemoryUpload(t *testing.T) {
	store := NewMemoryStore()
	ring := NewRingBuffer()
	attacher := NewAttacher(store, ring)
	var meta ports.FrameMeta
	for i := 0; i < 5; i++ {
		meta = ports.FrameMeta{
			StreamID: "s1", FrameID: fmt.Sprintf("%d", i+1), TimestampMs: int64((i + 1) * 200),
			Width: 4, Height: 4, RGB: make([]byte, 4*4*3),
		}
		attacher.ObserveFrame(meta, 1, 1, 5)
	}
	alarm := domain.AlarmEvent{ID: "a1", WorkflowID: "w1", InstanceID: "i1", DeviceID: "d1", Label: "人", CreatedAt: time.Now().UTC()}
	fields, err := attacher.Attach(context.Background(), AttachInput{
		Alarm: alarm, Meta: &meta, Push: domain.DataPushParams{
			Content: "both", ImageSource: "original", VideoBeforeSec: 1, VideoAfterSec: 1,
		}, FPS: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fields["image_object"] == nil {
		t.Fatalf("missing image_object: %#v", fields)
	}
	key, _ := fields["image_object"].(string)
	if !strings.HasPrefix(key, "alarms/w1/i1/a1/") {
		t.Fatalf("unexpected key %s", key)
	}
	if fields["video_before_sec"] != 1 || fields["video_after_sec"] != 1 {
		t.Fatalf("video duration params not recorded: %#v", fields)
	}
	if ExpectedFrameCount(1, 1, 5) != 10 {
		t.Fatalf("expected frame count helper wrong: %d", ExpectedFrameCount(1, 1, 5))
	}
	if _, _, ok := store.Get(key); !ok {
		t.Fatal("image not stored")
	}
}

func TestNoopStoreSkipsUpload(t *testing.T) {
	attacher := NewAttacher(NoopStore{}, NewRingBuffer())
	meta := ports.FrameMeta{StreamID: "s1", FrameID: "1", TimestampMs: 1000, Width: 2, Height: 2, RGB: make([]byte, 12)}
	fields, err := attacher.Attach(context.Background(), AttachInput{
		Alarm: domain.AlarmEvent{ID: "a1", WorkflowID: "w", InstanceID: "i"}, Meta: &meta,
		Push: domain.DataPushParams{Content: "image", ImageSource: "original"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if fields != nil {
		t.Fatalf("noop should skip, got %#v", fields)
	}
}

func TestMissingRGBSkipsWithNote(t *testing.T) {
	attacher := NewAttacher(NewMemoryStore(), NewRingBuffer())
	meta := ports.FrameMeta{StreamID: "s1", FrameID: "1", TimestampMs: 1000, Width: 2, Height: 2}
	fields, err := attacher.Attach(context.Background(), AttachInput{
		Alarm: domain.AlarmEvent{ID: "a1", WorkflowID: "w", InstanceID: "i"}, Meta: &meta,
		Push: domain.DataPushParams{Content: "image"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if fields["evidence_skipped"] != "frame_rgb_unavailable" {
		t.Fatalf("got %#v", fields)
	}
}

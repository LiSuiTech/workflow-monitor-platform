package kimi

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/media"
	"workflow-monitor-platform/pkg/ports"
)

type fakeFrameDecoder struct {
	frames chan media.Frame
	closed chan struct{}
	once   sync.Once
}

func (d *fakeFrameDecoder) ReadFrame() (media.Frame, error) {
	frame, ok := <-d.frames
	if !ok {
		return media.Frame{}, io.EOF
	}
	return frame, nil
}
func (d *fakeFrameDecoder) Close() error {
	d.once.Do(func() { close(d.closed) })
	return nil
}

func TestSharedDecoderPublishesToIndependentSubscriptions(t *testing.T) {
	manager := NewFFmpegVideoDecoder()
	defer manager.Close()
	manager.probe = func(context.Context, string) (int, int, error) { return 2, 1, nil }
	var starts atomic.Int32
	decoder := &fakeFrameDecoder{frames: make(chan media.Frame, 1), closed: make(chan struct{})}
	manager.factory = func(context.Context, media.DecoderConfig) (frameDecoder, error) {
		starts.Add(1)
		return decoder, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, err := manager.EnsureStream(ctx, "cam-1", "rtsp://camera/live", 15)
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.EnsureStream(ctx, "cam-1", "rtsp://camera/live", 15)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || starts.Load() != 1 {
		t.Fatalf("decoder was not shared: starts=%d handles=%q %q", starts.Load(), first, second)
	}
	firstFrames, err := manager.SubscribeFrames(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	secondFrames, err := manager.SubscribeFrames(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	geometry := contracts.FrameGeometry{SourceWidth: 2, SourceHeight: 1, ContentWidth: 2, ContentHeight: 1, ScaleX: 1, ScaleY: 1, DisplayMode: "stretch"}
	decoder.frames <- media.Frame{Ref: contracts.FrameRef{WorkflowID: "shared", WorkflowVersion: 1, StreamID: "stream", FrameID: 1, TimestampMS: time.Now().UnixMilli(), Width: 2, Height: 1, Geometry: &geometry}, RGB: make([]byte, 6)}
	for name, ch := range map[string]<-chan ports.FrameMeta{"first": firstFrames, "second": secondFrames} {
		select {
		case frame := <-ch:
			if frame.FrameID != "1" || len(frame.RGB) != 6 {
				t.Fatalf("%s received %+v", name, frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s subscriber timed out", name)
		}
	}
	if err := manager.CloseStream(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-firstFrames; ok {
		t.Fatal("first subscription should be closed")
	}
	select {
	case _, ok := <-secondFrames:
		if !ok {
			t.Fatal("closing first subscription closed second")
		}
	case <-time.After(100 * time.Millisecond):
	}
	close(decoder.frames)
}

func TestDecoderRejectsInvalidStreamConfig(t *testing.T) {
	manager := NewFFmpegVideoDecoder()
	defer manager.Close()
	if _, err := manager.EnsureStream(context.Background(), "cam", "", 15); err == nil {
		t.Fatal("empty stream URL must fail")
	}
}

func TestImmediateResubscribeCannotBeRemovedByRetiredStream(t *testing.T) {
	manager := NewFFmpegVideoDecoder()
	defer manager.Close()
	manager.probe = func(context.Context, string) (int, int, error) { return 2, 1, nil }
	var mu sync.Mutex
	var decoders []*fakeFrameDecoder
	manager.factory = func(context.Context, media.DecoderConfig) (frameDecoder, error) {
		mu.Lock()
		defer mu.Unlock()
		decoder := &fakeFrameDecoder{frames: make(chan media.Frame, 1), closed: make(chan struct{})}
		decoders = append(decoders, decoder)
		return decoder, nil
	}
	ctx := context.Background()
	first, err := manager.EnsureStream(ctx, "cam", "rtsp://camera/live", 15)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.CloseStream(ctx, first); err != nil {
		t.Fatal(err)
	}
	second, err := manager.EnsureStream(ctx, "cam", "rtsp://camera/live", 15)
	if err != nil {
		t.Fatal(err)
	}
	frames, err := manager.SubscribeFrames(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(decoders) != 2 {
		mu.Unlock()
		t.Fatalf("expected a replacement decoder, got %d", len(decoders))
	}
	oldDecoder, newDecoder := decoders[0], decoders[1]
	mu.Unlock()
	close(oldDecoder.frames)
	geometry := contracts.FrameGeometry{SourceWidth: 2, SourceHeight: 1, ContentWidth: 2, ContentHeight: 1, ScaleX: 1, ScaleY: 1, DisplayMode: "stretch"}
	newDecoder.frames <- media.Frame{Ref: contracts.FrameRef{WorkflowID: "shared", WorkflowVersion: 1, StreamID: "stream", FrameID: 2, TimestampMS: time.Now().UnixMilli(), Width: 2, Height: 1, Geometry: &geometry}, RGB: make([]byte, 6)}
	select {
	case frame, ok := <-frames:
		if !ok || frame.FrameID != "2" {
			t.Fatalf("replacement subscription was removed by retired stream: %+v ok=%v", frame, ok)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replacement subscriber timed out")
	}
	if err := manager.CloseStream(ctx, second); err != nil {
		t.Fatal(err)
	}
	close(newDecoder.frames)
}

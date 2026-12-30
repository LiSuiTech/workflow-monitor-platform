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
)

// stallingDecoder 输出给定帧后一直阻塞，直到被关闭，模拟 ffmpeg 存活但不出帧。
type stallingDecoder struct {
	frames chan media.Frame
	closed chan struct{}
	once   sync.Once
}

func (d *stallingDecoder) ReadFrame() (media.Frame, error) {
	select {
	case f := <-d.frames:
		return f, nil
	default:
	}
	select {
	case f := <-d.frames:
		return f, nil
	case <-d.closed:
		return media.Frame{}, io.ErrClosedPipe
	}
}
func (d *stallingDecoder) Close() error { d.once.Do(func() { close(d.closed) }); return nil }

func newStallingDecoder(n int) *stallingDecoder {
	d := &stallingDecoder{frames: make(chan media.Frame, n), closed: make(chan struct{})}
	g := contracts.FrameGeometry{SourceWidth: 2, SourceHeight: 1, ContentWidth: 2, ContentHeight: 1, ScaleX: 1, ScaleY: 1, DisplayMode: "stretch"}
	for i := 1; i <= n; i++ {
		d.frames <- media.Frame{Ref: contracts.FrameRef{WorkflowID: "shared", WorkflowVersion: 1, StreamID: "stream", FrameID: uint64(i), TimestampMS: time.Now().UnixMilli(), Width: 2, Height: 1, Geometry: &g}, RGB: make([]byte, 6)}
	}
	return d
}

func TestDecoderReconnectsWhenFramesStall(t *testing.T) {
	m := NewFFmpegVideoDecoder()
	defer m.Close()
	m.buffer = 8
	m.stallTimeout, m.startupTimeout, m.retryDelay = 150*time.Millisecond, 150*time.Millisecond, 10*time.Millisecond
	m.probe = func(context.Context, string) (int, int, error) { return 2, 1, nil }
	first, second := newStallingDecoder(2), newStallingDecoder(1)
	var starts atomic.Int32
	m.factory = func(context.Context, media.DecoderConfig) (frameDecoder, error) {
		switch starts.Add(1) {
		case 1:
			return first, nil
		case 2:
			return second, nil
		}
		return newStallingDecoder(0), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, err := m.EnsureStream(ctx, "cam", "rtsp://camera/live", 100)
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := m.SubscribeFrames(ctx, h)
	for i, want := range []struct {
		id  string
		gen uint64
	}{{"1", 0}, {"2", 0}, {"3", 1}} {
		select {
		case f, ok := <-ch:
			if !ok || f.FrameID != want.id || f.Generation != want.gen {
				t.Fatalf("frame %d = %q gen %d ok=%v, want %+v", i, f.FrameID, f.Generation, ok, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("frame %d never arrived", i)
		}
	}
	select {
	case <-first.closed:
	default:
		t.Fatal("stalled decoder was not closed")
	}
	cancel()
	select {
	case <-second.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement decoder leaked after unsubscribe")
	}
}

func TestDecoderDoesNotReconnectLocalFile(t *testing.T) {
	m := NewFFmpegVideoDecoder()
	defer m.Close()
	m.probe = func(context.Context, string) (int, int, error) { return 2, 1, nil }
	d := &fakeFrameDecoder{frames: make(chan media.Frame), closed: make(chan struct{})}
	m.factory = func(context.Context, media.DecoderConfig) (frameDecoder, error) { return d, nil }
	h, err := m.EnsureStream(context.Background(), "cam", "/videos/a.mp4", 25)
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := m.SubscribeFrames(context.Background(), h)
	close(d.frames)
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("unexpected frame")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("file stream should end at EOF")
	}
}

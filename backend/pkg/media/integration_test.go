package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func requireFFmpeg(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
}

func TestFFmpegDecodesRealFrames(t *testing.T) {
	requireFFmpeg(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config := DecoderConfig{Binary: "ffmpeg", InputFormat: "lavfi", Source: "testsrc=size=2x2:rate=2", WorkflowID: "wf", WorkflowVersion: 1, StreamID: "synthetic", FPS: 2, Width: 2, Height: 2}
	decoder, err := StartDecoder(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	for i := 0; i < 2; i++ {
		frame, err := decoder.ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		if frame.Ref.FrameID != uint64(i+1) || len(frame.RGB) != 12 {
			t.Fatalf("unexpected decoded frame: %+v", frame.Ref)
		}
	}
}

func TestFFmpegEncodesRealVideo(t *testing.T) {
	requireFFmpeg(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output := filepath.Join(t.TempDir(), "annotated.flv")
	encoder, err := StartEncoder(ctx, EncoderConfig{Binary: "ffmpeg", Width: 16, Height: 16, FPS: 5, Output: output})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		frame := make([]byte, 16*16*3)
		for j := range frame {
			frame[j] = uint8(i * 20)
		}
		if err := encoder.WriteFrame(frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(output)
	if err != nil || info.Size() == 0 {
		t.Fatalf("encoded video is empty: info=%v err=%v", info, err)
	}
}

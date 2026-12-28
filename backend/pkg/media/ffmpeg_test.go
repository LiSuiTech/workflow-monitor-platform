package media

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func testConfig() DecoderConfig {
	return DecoderConfig{Source: "rtsp://camera.local/live", WorkflowID: "wf", WorkflowVersion: 3, StreamID: "cam-1", FPS: 12.5, Width: 2, Height: 1}
}

func TestDecoderArgsUsesSingleRawRGBOutput(t *testing.T) {
	args := strings.Join(testConfig().Args(), " ")
	for _, expected := range []string{"-rtsp_transport tcp", "fps=12.5,scale=2:1", "-pix_fmt rgb24", "-f rawvideo pipe:1"} {
		if !strings.Contains(args, expected) {
			t.Fatalf("missing %q in %s", expected, args)
		}
	}
}

func TestFrameReaderAssignsMonotonicIdentity(t *testing.T) {
	input := bytes.Repeat([]byte{127}, 12)
	reader := NewFrameReader(bytes.NewReader(input), testConfig())
	first, err := reader.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	second, err := reader.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	if first.Ref.FrameID != 1 || second.Ref.FrameID != 2 || first.Ref.WorkflowVersion != 3 || len(second.RGB) != 6 {
		t.Fatalf("unexpected frames: %+v %+v", first.Ref, second.Ref)
	}
	if _, err := reader.ReadFrame(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

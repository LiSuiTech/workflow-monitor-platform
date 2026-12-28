package inference

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	inferencev1 "workflow-monitor-platform/api/gen/inference/v1"
	"workflow-monitor-platform/pkg/contracts"
)

type fakeServer struct {
	inferencev1.UnimplementedInferenceServiceServer
	badIdentity bool
}

func (s *fakeServer) Infer(_ context.Context, request *inferencev1.InferRequest) (*inferencev1.InferResponse, error) {
	frameID := request.FrameId
	requestID := request.RequestId
	if s.badIdentity {
		frameID++
	}
	return &inferencev1.InferResponse{RequestId: requestID, ModelId: request.ModelId, ModelVersion: "1", ExecutionProvider: "CPUExecutionProvider", FrameId: frameID, InferenceTimeMs: 3, Detections: []*inferencev1.Detection{{Label: "person", Confidence: .9, Box: &inferencev1.BoundingBox{X1: .1, Y1: .2, X2: .4, Y2: .8}}}}, nil
}

func setup(t *testing.T, badIdentity bool) (*Client, func()) {
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	inferencev1.RegisterInferenceServiceServer(server, &fakeServer{badIdentity: badIdentity})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.DialContext(context.Background(), "bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	return NewClient(conn), func() { _ = conn.Close(); server.Stop(); _ = listener.Close() }
}

func TestClientValidatesResponseAndDetections(t *testing.T) {
	client, closeServer := setup(t, false)
	defer closeServer()
	frame := contracts.FrameRef{WorkflowID: "wf", WorkflowVersion: 1, StreamID: "cam", FrameID: 42, TimestampMS: 1, Width: 1, Height: 1}
	result, err := client.Infer(context.Background(), frame, "general", []byte{0, 0, 0}, inferencev1.PixelFormat_PIXEL_FORMAT_RGB24, []string{"person"}, .5, .5)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Detections) != 1 || result.Detections[0].Label != "person" || result.ModelVersion != "1" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestClientRejectsMismatchedFrame(t *testing.T) {
	client, closeServer := setup(t, true)
	defer closeServer()
	client.Timeout = time.Second
	frame := contracts.FrameRef{WorkflowID: "wf", WorkflowVersion: 1, StreamID: "cam", FrameID: 42, TimestampMS: 1, Width: 1, Height: 1}
	if _, err := client.Infer(context.Background(), frame, "general", []byte{0, 0, 0}, inferencev1.PixelFormat_PIXEL_FORMAT_RGB24, nil, .5, .5); err == nil {
		t.Fatal("expected identity mismatch to fail")
	}
}

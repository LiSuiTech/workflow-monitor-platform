package kimi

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
	"workflow-monitor-platform/pkg/inference"
	"workflow-monitor-platform/pkg/ports"
)

type recordingInferenceServer struct {
	inferencev1.UnimplementedInferenceServiceServer
	confidence float32
	warmed     string
}

func (s *recordingInferenceServer) Infer(_ context.Context, req *inferencev1.InferRequest) (*inferencev1.InferResponse, error) {
	s.confidence = req.ConfidenceThreshold
	return &inferencev1.InferResponse{
		RequestId: req.RequestId, ModelId: req.ModelId, ModelVersion: "1", FrameId: req.FrameId,
		Detections: []*inferencev1.Detection{{Label: "人", Confidence: 0.12, Box: &inferencev1.BoundingBox{X1: 0.1, Y1: 0.2, X2: 0.4, Y2: 0.8}}},
	}, nil
}

func (s *recordingInferenceServer) WarmModel(_ context.Context, req *inferencev1.WarmModelRequest) (*inferencev1.ModelInfo, error) {
	s.warmed = req.ModelId
	return &inferencev1.ModelInfo{ModelId: req.ModelId, Loaded: true}, nil
}

func TestGRPCInferencePreservesLowScoresForWorkflowThreshold(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	recorder := &recordingInferenceServer{}
	inferencev1.RegisterInferenceServiceServer(server, recorder)
	go server.Serve(listener)
	defer server.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := grpc.DialContext(ctx, "bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	adapter := &GRPCInferService{Client: inference.NewClient(conn)}
	geometry := contracts.FrameGeometry{SourceWidth: 2, SourceHeight: 1, ContentWidth: 2, ContentHeight: 1, ScaleX: 1, ScaleY: 1, DisplayMode: "stretch"}
	detections, err := adapter.Infer(ctx, ports.InferRequest{
		WorkflowID: "wf", WorkflowVersion: 3, ModelID: "yolo", StreamID: "stream", FrameID: "1",
		TimestampMs: time.Now().UnixMilli(), Width: 2, Height: 1, RGB: make([]byte, 6), Geometry: &geometry,
	})
	if err != nil {
		t.Fatal(err)
	}
	if recorder.confidence != 0 {
		t.Fatalf("workflow threshold leaked into inference: %f", recorder.confidence)
	}
	if len(detections) != 1 || detections[0].Confidence < 0.119 || detections[0].Confidence > 0.121 {
		t.Fatalf("low-score candidate was lost: %+v", detections)
	}
	if err := adapter.WarmModel(ctx, "yolo"); err != nil || recorder.warmed != "yolo" {
		t.Fatalf("warm model failed: warmed=%q err=%v", recorder.warmed, err)
	}
}

type labelMappingServer struct {
	inferencev1.UnimplementedInferenceServiceServer
	gotLabels []string
}

func (s *labelMappingServer) Infer(_ context.Context, req *inferencev1.InferRequest) (*inferencev1.InferResponse, error) {
	s.gotLabels = append([]string(nil), req.Labels...)
	return &inferencev1.InferResponse{
		RequestId: req.RequestId, ModelId: req.ModelId, ModelVersion: "1", FrameId: req.FrameId,
		Detections: []*inferencev1.Detection{{Label: "helmet", Confidence: 0.88, Box: &inferencev1.BoundingBox{X1: 0.1, Y1: 0.2, X2: 0.4, Y2: 0.8}}},
	}, nil
}

func TestGRPCInferenceAppliesModelLabelMappingBothWays(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	rec := &labelMappingServer{}
	inferencev1.RegisterInferenceServiceServer(server, rec)
	go server.Serve(listener)
	defer server.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := grpc.DialContext(ctx, "bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	adapter := &GRPCInferService{Client: inference.NewClient(conn)}
	geometry := contracts.FrameGeometry{SourceWidth: 2, SourceHeight: 1, ContentWidth: 2, ContentHeight: 1, ScaleX: 1, ScaleY: 1, DisplayMode: "stretch"}
	dets, err := adapter.Infer(ctx, ports.InferRequest{
		WorkflowID: "wf", WorkflowVersion: 1, ModelID: "custom", StreamID: "s", FrameID: "1",
		TimestampMs: time.Now().UnixMilli(), Width: 2, Height: 1, RGB: make([]byte, 6), Geometry: &geometry,
		Labels:       []string{"安全帽", "自定义未映射"},
		LabelMapping: map[string]string{"helmet": "安全帽"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.gotLabels) != 2 || rec.gotLabels[0] != "helmet" || rec.gotLabels[1] != "自定义未映射" {
		t.Fatalf("request labels not translated to model labels: %v", rec.gotLabels)
	}
	if len(dets) != 1 || dets[0].Label != "安全帽" {
		t.Fatalf("response label not mapped to platform label: %+v", dets)
	}
}

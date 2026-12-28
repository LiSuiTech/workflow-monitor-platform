package kimi

import (
	"context"
	"fmt"

	inferencev1 "workflow-monitor-platform/api/gen/inference/v1"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/inference"
	"workflow-monitor-platform/pkg/ports"
)

// GRPCInferService adapts model-pooled inference to the platform port. Workflow
// thresholds are deliberately not forwarded: N4 alone performs confidence
// filtering after all raw model candidates have returned.
type GRPCInferService struct {
	Client       *inference.Client
	IOUThreshold float32
}

func (s *GRPCInferService) Infer(ctx context.Context, req ports.InferRequest) ([]domain.Detection, error) {
	if s.Client == nil {
		return nil, fmt.Errorf("inference client is required")
	}
	frame, err := ports.FrameRefFromRequest(req)
	if err != nil {
		return nil, err
	}
	iou := s.IOUThreshold
	if iou == 0 {
		iou = 0.45
	}
	result, err := s.Client.Infer(ctx, frame, req.ModelID, req.RGB, inferencev1.PixelFormat_PIXEL_FORMAT_RGB24, req.Labels, 0, iou)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Detection, 0, len(result.Detections))
	for _, item := range result.Detections {
		converted, err := ports.DetectionFromContracts(item, "", req.ModelID)
		if err != nil {
			return nil, err
		}
		out = append(out, converted)
	}
	return out, nil
}

func (s *GRPCInferService) WarmModel(ctx context.Context, modelID string) error {
	if s.Client == nil {
		return fmt.Errorf("inference client is required")
	}
	return s.Client.WarmModel(ctx, modelID)
}

var _ ports.InferService = (*GRPCInferService)(nil)

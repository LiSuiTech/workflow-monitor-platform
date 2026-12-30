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
	labels := labelsForModel(req.Labels, req.LabelMapping)
	result, err := s.Client.Infer(ctx, frame, req.ModelID, req.RGB, inferencev1.PixelFormat_PIXEL_FORMAT_RGB24, labels, 0, iou)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Detection, 0, len(result.Detections))
	for _, item := range result.Detections {
		converted, err := ports.DetectionFromContracts(item, "", req.ModelID)
		if err != nil {
			return nil, err
		}
		if zh, ok := req.LabelMapping[converted.Label]; ok && zh != "" {
			converted.Label = zh
		}
		out = append(out, converted)
	}
	return out, nil
}

// labelsForModel 把节点配置的平台中文标签反解为模型原始类别名（例如 安全帽 -> helmet），
// 找不到反解的标签保持原样。推理服务返回英文原标签后再由 LabelMapping 映射回平台标签。
func labelsForModel(labels []string, mapping map[string]string) []string {
	if len(labels) == 0 || len(mapping) == 0 {
		return labels
	}
	rev := make(map[string]string, len(mapping))
	for modelLabel, platformLabel := range mapping {
		if modelLabel != "" && platformLabel != "" {
			if _, exists := rev[platformLabel]; !exists {
				rev[platformLabel] = modelLabel
			}
		}
	}
	out := make([]string, len(labels))
	for i, l := range labels {
		if m, ok := rev[l]; ok {
			out[i] = m
		} else {
			out[i] = l
		}
	}
	return out
}

func (s *GRPCInferService) WarmModel(ctx context.Context, modelID string) error {
	if s.Client == nil {
		return fmt.Errorf("inference client is required")
	}
	return s.Client.WarmModel(ctx, modelID)
}

var _ ports.InferService = (*GRPCInferService)(nil)

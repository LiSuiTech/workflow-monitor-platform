package ports

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
)

// ParseFrameID converts the platform string identity without passing through a
// float, preserving the full uint64 range used by the inference protocol.
func ParseFrameID(value string) (uint64, error) {
	if value == "" || strings.TrimSpace(value) != value {
		return 0, fmt.Errorf("frame_id must be a non-empty decimal string")
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("frame_id %q is not an unsigned decimal integer", value)
		}
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("frame_id %q is outside the valid range [1, 2^64-1]", value)
	}
	return id, nil
}

func FormatFrameID(value uint64) (string, error) {
	if value == 0 {
		return "", fmt.Errorf("frame_id must be positive")
	}
	return strconv.FormatUint(value, 10), nil
}

func FrameRefFromRequest(req InferRequest) (contracts.FrameRef, error) {
	frameID, err := ParseFrameID(req.FrameID)
	if err != nil {
		return contracts.FrameRef{}, err
	}
	ref := contracts.FrameRef{
		WorkflowID: req.WorkflowID, WorkflowVersion: req.WorkflowVersion,
		StreamID: req.StreamID, FrameID: frameID, TimestampMS: req.TimestampMs,
		Width: req.Width, Height: req.Height, Geometry: req.Geometry,
	}
	if err := ref.Validate(); err != nil {
		return contracts.FrameRef{}, err
	}
	return ref, nil
}

func FrameRefFromMeta(meta FrameMeta, workflowID string, workflowVersion uint64) (contracts.FrameRef, error) {
	geometry := meta.Geometry
	return FrameRefFromRequest(InferRequest{
		WorkflowID: workflowID, WorkflowVersion: workflowVersion,
		StreamID: meta.StreamID, FrameID: meta.FrameID, TimestampMs: meta.TimestampMs,
		Width: meta.Width, Height: meta.Height, Geometry: &geometry,
	})
}

func DetectionFromContracts(input contracts.Detection, algorithmID, modelID string) (domain.Detection, error) {
	if err := input.Validate(); err != nil {
		return domain.Detection{}, err
	}
	return domain.Detection{
		Label: input.Label, Confidence: input.Confidence,
		BBox:    domain.BBox{X: input.Box.X1, Y: input.Box.Y1, Width: input.Box.X2 - input.Box.X1, Height: input.Box.Y2 - input.Box.Y1},
		TrackID: input.TrackID, Algorithm: algorithmID, ModelID: modelID,
	}, nil
}

func DetectionToContracts(input domain.Detection) (contracts.AnnotatedDetection, error) {
	if strings.TrimSpace(input.Label) == "" || math.IsNaN(input.Confidence) || math.IsInf(input.Confidence, 0) || input.Confidence < 0 || input.Confidence > 1 {
		return contracts.AnnotatedDetection{}, fmt.Errorf("invalid detection label or confidence")
	}
	box := contracts.Box{X1: input.BBox.X, Y1: input.BBox.Y, X2: input.BBox.X + input.BBox.Width, Y2: input.BBox.Y + input.BBox.Height}
	detection := contracts.Detection{Label: input.Label, Confidence: input.Confidence, Box: box, TrackID: input.TrackID}
	if err := detection.Validate(); err != nil {
		return contracts.AnnotatedDetection{}, err
	}
	return contracts.AnnotatedDetection{Detection: detection, AlgorithmID: input.Algorithm, ModelID: input.ModelID}, nil
}

func FrameMetaFromFrame(frame contracts.FrameRef, rgb []byte) (FrameMeta, error) {
	if err := frame.Validate(); err != nil {
		return FrameMeta{}, err
	}
	if frame.Geometry == nil {
		return FrameMeta{}, fmt.Errorf("decoded frame geometry is required")
	}
	frameID, err := FormatFrameID(frame.FrameID)
	if err != nil {
		return FrameMeta{}, err
	}
	return FrameMeta{
		StreamID: frame.StreamID, FrameID: frameID, TimestampMs: frame.TimestampMS,
		Width: frame.Width, Height: frame.Height, RGB: rgb, Geometry: *frame.Geometry,
	}, nil
}

func TimeFromUnixMilli(value int64) time.Time { return time.UnixMilli(value).UTC() }

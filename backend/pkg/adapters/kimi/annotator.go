package kimi

import (
	"context"
	"fmt"
	"sync"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/media"
	"workflow-monitor-platform/pkg/ports"
)

// MergeAnnotator renders the already merged and thresholded platform results.
// It never evaluates ROI or creates alarms.
type MergeAnnotator struct {
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	fps      float64
	output   func(streamID string) string
	encoders map[string]*media.Encoder
}

func NewMergeAnnotator(output func(streamID string) string, fps float64) *MergeAnnotator {
	ctx, cancel := context.WithCancel(context.Background())
	if fps <= 0 {
		fps = 15
	}
	return &MergeAnnotator{ctx: ctx, cancel: cancel, fps: fps, output: output, encoders: map[string]*media.Encoder{}}
}

func (a *MergeAnnotator) Publish(_ context.Context, frame ports.FrameMeta, detections []domain.Detection, draw bool) error {
	if a.output == nil {
		return fmt.Errorf("annotated stream output is not configured")
	}
	if len(frame.RGB) != frame.Width*frame.Height*3 {
		return fmt.Errorf("RGB buffer does not match frame dimensions")
	}
	rgb := append([]byte(nil), frame.RGB...)
	if draw {
		converted := make([]contracts.AnnotatedDetection, 0, len(detections))
		for _, detection := range detections {
			item, err := ports.DetectionToContracts(detection)
			if err != nil {
				return err
			}
			converted = append(converted, item)
		}
		if err := media.DrawDetections(rgb, frame.Width, frame.Height, converted); err != nil {
			return err
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	key := fmt.Sprintf("%s/%dx%d", frame.StreamID, frame.Width, frame.Height)
	encoder := a.encoders[key]
	if encoder == nil {
		output := a.output(frame.StreamID)
		if output == "" {
			return fmt.Errorf("annotated stream output is empty for %s", frame.StreamID)
		}
		var err error
		encoder, err = media.StartEncoder(a.ctx, media.EncoderConfig{Width: frame.Width, Height: frame.Height, FPS: a.fps, Output: output, Format: "flv"})
		if err != nil {
			return err
		}
		a.encoders[key] = encoder
	}
	return encoder.WriteFrame(rgb)
}

func (a *MergeAnnotator) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancel()
	var first error
	for key, encoder := range a.encoders {
		if err := encoder.Close(); err != nil && first == nil {
			first = err
		}
		delete(a.encoders, key)
	}
	return first
}

var _ ports.MergeAnnotator = (*MergeAnnotator)(nil)

// Package contracts contains the versioned data contracts shared by workflow nodes.
package contracts

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

var ErrInvalidContract = errors.New("invalid workflow contract")

// FrameGeometry describes how the source picture was transformed into the
// decoded frame. Offset is the content origin in output pixels: positive for
// letterbox padding and negative for center cropping.
type FrameGeometry struct {
	SourceWidth   int     `json:"source_width"`
	SourceHeight  int     `json:"source_height"`
	ContentWidth  int     `json:"content_width"`
	ContentHeight int     `json:"content_height"`
	ScaleX        float64 `json:"scale_x"`
	ScaleY        float64 `json:"scale_y"`
	OffsetX       int     `json:"offset_x"`
	OffsetY       int     `json:"offset_y"`
	DisplayMode   string  `json:"display_mode"`
}

func (g FrameGeometry) Validate() error {
	if g.SourceWidth <= 0 || g.SourceHeight <= 0 || g.ContentWidth <= 0 || g.ContentHeight <= 0 {
		return fmt.Errorf("%w: geometry dimensions must be positive", ErrInvalidContract)
	}
	if math.IsNaN(g.ScaleX) || math.IsNaN(g.ScaleY) || math.IsInf(g.ScaleX, 0) || math.IsInf(g.ScaleY, 0) || g.ScaleX <= 0 || g.ScaleY <= 0 {
		return fmt.Errorf("%w: geometry scale must be finite and positive", ErrInvalidContract)
	}
	switch g.DisplayMode {
	case "stretch", "crop", "letterbox":
	default:
		return fmt.Errorf("%w: unknown display mode %q", ErrInvalidContract, g.DisplayMode)
	}
	return nil
}

// FrameRef identifies one decoded frame. WorkflowVersion prevents results from
// a previous workflow release being merged into the current release.
type FrameRef struct {
	WorkflowID      string         `json:"workflow_id"`
	WorkflowVersion uint64         `json:"workflow_version"`
	StreamID        string         `json:"stream_id"`
	FrameID         uint64         `json:"frame_id"`
	TimestampMS     int64          `json:"timestamp_unix_ms"`
	Width           int            `json:"width"`
	Height          int            `json:"height"`
	Geometry        *FrameGeometry `json:"geometry,omitempty"`
}

func (f FrameRef) Validate() error {
	if strings.TrimSpace(f.WorkflowID) == "" || strings.TrimSpace(f.StreamID) == "" {
		return fmt.Errorf("%w: workflow_id and stream_id are required", ErrInvalidContract)
	}
	if f.WorkflowVersion == 0 || f.FrameID == 0 {
		return fmt.Errorf("%w: workflow_version and frame_id must be positive", ErrInvalidContract)
	}
	if f.TimestampMS <= 0 || f.Width <= 0 || f.Height <= 0 {
		return fmt.Errorf("%w: timestamp, width and height must be positive", ErrInvalidContract)
	}
	if f.Geometry != nil {
		if err := f.Geometry.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (f FrameRef) Key() string {
	return fmt.Sprintf("%s/%d/%s/%d", f.WorkflowID, f.WorkflowVersion, f.StreamID, f.FrameID)
}

// Box is a normalized XYXY rectangle. It is independent of decoded resolution.
type Box struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

func (b Box) Validate() error {
	values := []float64{b.X1, b.Y1, b.X2, b.Y2}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
			return fmt.Errorf("%w: box coordinates must be finite and within [0,1]", ErrInvalidContract)
		}
	}
	if b.X2 <= b.X1 || b.Y2 <= b.Y1 {
		return fmt.Errorf("%w: box must have positive area", ErrInvalidContract)
	}
	return nil
}

func (b Box) Pixels(width, height int) (x1, y1, x2, y2 int) {
	x1 = int(math.Round(b.X1 * float64(width)))
	y1 = int(math.Round(b.Y1 * float64(height)))
	x2 = int(math.Round(b.X2 * float64(width)))
	y2 = int(math.Round(b.Y2 * float64(height)))
	return
}

type Detection struct {
	Label      string            `json:"label"`
	Confidence float64           `json:"confidence"`
	Box        Box               `json:"box"`
	TrackID    string            `json:"track_id,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

func (d Detection) Validate() error {
	if strings.TrimSpace(d.Label) == "" {
		return fmt.Errorf("%w: detection label is required", ErrInvalidContract)
	}
	if math.IsNaN(d.Confidence) || math.IsInf(d.Confidence, 0) || d.Confidence < 0 || d.Confidence > 1 {
		return fmt.Errorf("%w: confidence must be within [0,1]", ErrInvalidContract)
	}
	return d.Box.Validate()
}

// AnnotatedDetection retains algorithm provenance after merging.
type AnnotatedDetection struct {
	Detection
	AlgorithmID string `json:"algorithm_id"`
	ModelID     string `json:"model_id"`
}

// Event is the transport-neutral envelope used for observations and alerts.
type Event struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"`
	OccurredAt      time.Time       `json:"occurred_at"`
	WorkflowID      string          `json:"workflow_id"`
	WorkflowVersion uint64          `json:"workflow_version"`
	Subject         string          `json:"subject"`
	Payload         json.RawMessage `json:"payload"`
}

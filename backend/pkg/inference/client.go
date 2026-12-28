// Package inference provides the Go client for the model-pooled inference API.
package inference

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	inferencev1 "workflow-monitor-platform/api/gen/inference/v1"
	"workflow-monitor-platform/pkg/contracts"
)

type Result struct {
	ModelID           string
	ModelVersion      string
	ExecutionProvider string
	InferenceTimeMS   int64
	Detections        []contracts.Detection
}

type Client struct {
	conn    *grpc.ClientConn
	api     inferencev1.InferenceServiceClient
	Timeout time.Duration
}

// Dial uses an insecure channel and is intended for a trusted private network.
// Production callers can use NewClient with a TLS-configured connection.
func Dial(address string) (*Client, error) {
	conn, err := grpc.Dial(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return NewClient(conn), nil
}

func NewClient(conn *grpc.ClientConn) *Client {
	return &Client{conn: conn, api: inferencev1.NewInferenceServiceClient(conn), Timeout: 5 * time.Second}
}

func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *Client) Infer(ctx context.Context, frame contracts.FrameRef, modelID string, rgb []byte, format inferencev1.PixelFormat, labels []string, confidence, iou float32) (Result, error) {
	if err := frame.Validate(); err != nil {
		return Result{}, err
	}
	if modelID == "" || len(rgb) != frame.Width*frame.Height*3 {
		return Result{}, errors.New("model_id and correctly sized RGB frame are required")
	}
	if confidence < 0 || confidence > 1 || iou <= 0 || iou > 1 {
		return Result{}, errors.New("invalid confidence or IoU threshold")
	}
	if _, ok := ctx.Deadline(); !ok && c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	requestID, err := newRequestID()
	if err != nil {
		return Result{}, err
	}
	response, err := c.api.Infer(ctx, &inferencev1.InferRequest{
		RequestId: requestID, WorkflowId: frame.WorkflowID, WorkflowVersion: frame.WorkflowVersion,
		StreamId: frame.StreamID, FrameId: frame.FrameID, TimestampUnixMs: frame.TimestampMS,
		ModelId: modelID, FrameData: rgb, PixelFormat: format, Width: int32(frame.Width), Height: int32(frame.Height),
		Labels: labels, ConfidenceThreshold: confidence, IouThreshold: iou,
	})
	if err != nil {
		return Result{}, fmt.Errorf("infer model %s: %w", modelID, err)
	}
	if response.RequestId != requestID || response.FrameId != frame.FrameID || response.ModelId != modelID {
		return Result{}, errors.New("inference response identity does not match request")
	}
	result := Result{ModelID: response.ModelId, ModelVersion: response.ModelVersion, ExecutionProvider: response.ExecutionProvider, InferenceTimeMS: response.InferenceTimeMs}
	for _, item := range response.Detections {
		detection := contracts.Detection{Label: item.Label, Confidence: float64(item.Confidence), Attributes: item.Attributes}
		if item.Box != nil {
			detection.Box = contracts.Box{X1: float64(item.Box.X1), Y1: float64(item.Box.Y1), X2: float64(item.Box.X2), Y2: float64(item.Box.Y2)}
		}
		if err := detection.Validate(); err != nil {
			return Result{}, fmt.Errorf("invalid detection from model %s: %w", modelID, err)
		}
		result.Detections = append(result.Detections, detection)
	}
	return result, nil
}

func (c *Client) WarmModel(ctx context.Context, modelID string) error {
	if modelID == "" {
		return errors.New("model_id is required")
	}
	if _, ok := ctx.Deadline(); !ok && c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	info, err := c.api.WarmModel(ctx, &inferencev1.WarmModelRequest{ModelId: modelID})
	if err != nil {
		return fmt.Errorf("warm model %s: %w", modelID, err)
	}
	if info.ModelId != modelID || !info.Loaded {
		return errors.New("inference service did not confirm the loaded model")
	}
	return nil
}

func newRequestID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

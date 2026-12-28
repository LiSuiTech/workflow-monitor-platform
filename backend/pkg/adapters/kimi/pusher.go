package kimi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/push"
	"workflow-monitor-platform/pkg/ports"
)

// DataPusher maps N11 node parameters directly onto a durable delivery. It is
// called only for alarms emitted by N10 and never performs its own ROI gating.
type DataPusher struct {
	Dispatcher *push.Dispatcher
}

func (p *DataPusher) Push(ctx context.Context, alarm domain.AlarmEvent, params domain.DataPushParams) error {
	if p.Dispatcher == nil {
		return fmt.Errorf("push dispatcher is required")
	}
	if alarm.ID == "" {
		return fmt.Errorf("alarm id is required")
	}
	if strings.TrimSpace(params.Endpoint) == "" {
		return fmt.Errorf("data_push endpoint required")
	}
	if params.Content == "" {
		params.Content = "image"
	}
	if params.Content != "image" && params.Content != "video" && params.Content != "both" {
		return fmt.Errorf("unsupported data_push content %q", params.Content)
	}
	if params.ImageSource == "" {
		params.ImageSource = "annotated"
	}
	if params.ImageSource != "original" && params.ImageSource != "annotated" {
		return fmt.Errorf("unsupported image_source %q", params.ImageSource)
	}
	if params.RetryCount < 0 || params.RetryIntervalMs < 0 || params.CooldownSec < 0 || params.VideoBeforeSec < 0 || params.VideoAfterSec < 0 {
		return fmt.Errorf("data_push retry, cooldown and video durations cannot be negative")
	}
	if params.RetryIntervalMs == 0 {
		params.RetryIntervalMs = 1000
	}
	extra := map[string]any{}
	for _, key := range params.ExtraFields {
		if value, ok := alarm.Evidence[key]; ok {
			extra[key] = value
		}
	}
	payload, err := json.Marshal(map[string]any{
		"alarm": alarm, "content": params.Content, "image_source": params.ImageSource,
		"video_before_sec": params.VideoBeforeSec, "video_after_sec": params.VideoAfterSec,
		"extra_fields": extra,
	})
	if err != nil {
		return err
	}
	delivery := push.Delivery{
		ID:       "delivery-" + alarm.ID,
		DedupKey: fmt.Sprintf("%s/%s/%s/%s", alarm.InstanceID, alarm.DeviceID, alarm.Label, params.Endpoint),
		Endpoint: params.Endpoint, Payload: payload, MaxAttempts: params.RetryCount + 1,
		RetryIntervalMS: int64(params.RetryIntervalMs),
	}
	_, err = p.Dispatcher.Enqueue(ctx, delivery, time.Duration(params.CooldownSec)*time.Second)
	return err
}

var _ ports.DataPusher = (*DataPusher)(nil)

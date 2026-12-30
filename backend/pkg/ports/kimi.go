package ports

import (
	"context"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
)

// 本文件定义与 Kimi 负责模块的对接接口。
// 本仓库提供清晰契约与可替换的 noop/stub 实现，不实现真实视频/推理/推送。

// VideoDecoder P8 视频接入与解码。同一路视频只解码一次。
type VideoDecoder interface {
	// EnsureStream 确保设备码流已接入并开始解码，返回流句柄。
	EnsureStream(ctx context.Context, deviceID, streamURL string, decodeFPS float64) (streamID string, err error)
	// SubscribeFrames 订阅解码帧元数据（实际帧字节由对接方提供通道）。
	SubscribeFrames(ctx context.Context, streamID string) (<-chan FrameMeta, error)
	CloseStream(ctx context.Context, streamID string) error
}

// FrameMeta 解码帧元信息。
type FrameMeta struct {
	StreamID    string                  `json:"stream_id"`
	FrameID     string                  `json:"frame_id"`
	TimestampMs int64                   `json:"timestamp_ms"`
	Width       int                     `json:"width"`
	Height      int                     `json:"height"`
	RGB         []byte                  `json:"-"`
	Geometry    contracts.FrameGeometry `json:"geometry"`
	// Generation 在解码器每次自动重连后递增，预览据此清空轨迹。
	Generation uint64 `json:"-"`
}

// InferRequest 推理请求。按模型聚合，同一模型只推理一次。
type InferRequest struct {
	WorkflowID      string                   `json:"workflow_id"`
	WorkflowVersion uint64                   `json:"workflow_version"`
	ModelID         string                   `json:"model_id"`
	AlgorithmIDs    []string                 `json:"algorithm_ids"`
	StreamID        string                   `json:"stream_id"`
	FrameID         string                   `json:"frame_id"`
	Labels          []string                 `json:"labels"` // 需要的平台标签；推理侧按模型标签映射过滤
	LabelMapping    map[string]string        `json:"label_mapping,omitempty"` // 模型英文类别 -> 平台标签，用于请求标签反解与返回标签映射
	TimestampMs     int64                    `json:"timestamp_ms"`
	Width           int                      `json:"width"`
	Height          int                      `json:"height"`
	RGB             []byte                   `json:"-"`
	Geometry        *contracts.FrameGeometry `json:"geometry,omitempty"`
	AerialTiles     bool `json:"-"`
}

// InferService P9 推理。按模型加载，不按算法拆服务。
type InferService interface {
	Infer(ctx context.Context, req InferRequest) ([]domain.Detection, error)
	// WarmModel 预加载模型实例。
	WarmModel(ctx context.Context, modelID string) error
}

// MergeAnnotator P10 结果合并与标注流。
type MergeAnnotator interface {
	Publish(ctx context.Context, frame FrameMeta, detections []domain.Detection, draw bool) error
}

// ServerCollector P11 服务器采集与判断。
type ServerCollector interface {
	Collect(ctx context.Context, deviceID string, items []string) (map[string]any, error)
	Evaluate(ctx context.Context, deviceID string, metrics map[string]any, thresholds map[string]domain.MetricRule) ([]domain.Detection, error)
}

// FaultCorrelator P12 故障关联。
type FaultCorrelator interface {
	Correlate(ctx context.Context, windowSec int, useDeps bool, events []domain.AlarmEvent) ([]FaultGroup, error)
}

// FaultGroup 一次故障归纳。
type FaultGroup struct {
	ID        string              `json:"id"`
	Summary   string              `json:"summary"`
	Events    []domain.AlarmEvent `json:"events"`
	CauseHint string              `json:"cause_hint,omitempty"` // 无依赖时为空，仅并列
}

// DataPusher P14 / N11 数据推送执行。参数结构由 admin 保存，执行在此接口。
type DataPusher interface {
	Push(ctx context.Context, alarm domain.AlarmEvent, params domain.DataPushParams) error
}

// ModelBatchPlanner 同一模型只推理一次的调度辅助。
// runtime 在每帧收集所有启用算法节点后调用 Plan，得到按模型聚合的请求。
type ModelBatchPlanner interface {
	Plan(nodes []InferNodeRef, activeLabels []string, overrides map[string]string) []InferRequest
}

// InferNodeRef 算法节点引用。
type InferNodeRef struct {
	NodeID      string
	AlgorithmID string
	ModelID     string
	Labels      []string
}

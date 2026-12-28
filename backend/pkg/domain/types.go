package domain

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// DeviceType 设备类型。
type DeviceType string

const (
	DeviceCamera DeviceType = "camera"
	DeviceDrone  DeviceType = "drone"
	DeviceServer DeviceType = "server"
)

// DisplayMode 画面适配方式。用于 4:3 / 16:9 ROI 映射。
type DisplayMode string

const (
	DisplayStretch   DisplayMode = "stretch"
	DisplayCrop      DisplayMode = "crop"
	DisplayLetterbox DisplayMode = "letterbox"
)

// WorkflowStatus 流程状态。
type WorkflowStatus string

const (
	WorkflowDraft     WorkflowStatus = "draft"
	WorkflowPublished WorkflowStatus = "published"
)

// InstanceStatus 运行实例状态。
type InstanceStatus string

const (
	InstanceCreated InstanceStatus = "created"
	InstanceRunning InstanceStatus = "running"
	InstanceStopped InstanceStatus = "stopped"
	InstanceFailed  InstanceStatus = "failed"
)

// NodeType workflow 节点模块类型（对齐模块拆分 N1-N11）。
type NodeType string

const (
	NodeInputSource     NodeType = "input_source"       // 通用输入源
	NodeVideoIn         NodeType = "video_in"           // 兼容旧：视频接入
	NodeLogMetricIn     NodeType = "log_metric_in"      // 兼容旧：日志指标接入
	NodeLabelDetect     NodeType = "label_detect"       // N3
	NodeThreshold       NodeType = "threshold"          // N4
	NodeROI             NodeType = "roi"                // N5
	NodeMonitorScope    NodeType = "monitor_scope"      // N6
	NodeTrackRule       NodeType = "track_rule"         // N7
	NodeMerge           NodeType = "merge"              // N8
	NodeFaultCorrelate  NodeType = "fault_correlate"    // N9
	NodeAlarmGate       NodeType = "alarm_gate"         // N10
	NodeDataPush        NodeType = "data_push"          // N11
	NodeAnnotatedStream NodeType = "annotated_stream"   // 标注直播流输出
	NodeVLMVerify       NodeType = "vlm_verify"         // VLM 复判
	NodeROICrop         NodeType = "roi_crop"           // 区域裁剪
	NodePythonPost      NodeType = "python_post"        // Python 后处理
	NodeConditionFilter NodeType = "condition_filter"   // 条件过滤
	NodeCountStat       NodeType = "count_stat"         // 区域计数统计
	NodeMetricAnomaly   NodeType = "metric_anomaly"     // 时序异常推理（服务器监控）
	NodeLLMJudge        NodeType = "llm_judge"          // LLM 智能研判（服务器监控）
	NodeListFilter      NodeType = "list_filter"        // 列表条件过滤（服务器监控）
	NodeParamJudge      NodeType = "param_judge"        // 模型参数条件判断
	NodeDurationWindow  NodeType = "duration_window"    // 持续窗口 / 防抖
	NodeOpsWebhook      NodeType = "ops_webhook"        // 运维回调 / 处置触发
	NodeTrendForecast   NodeType = "trend_forecast"     // 趋势预测（服务器监控）
	NodeLogAnomaly      NodeType = "log_anomaly"        // 日志异常识别（服务器监控）
	NodeMetricThreshold NodeType = "metric_threshold"   // 指标阈值判断（服务器监控）
	NodeNoDataAlert     NodeType = "no_data_alert"      // 无数据告警（服务器监控）
	NodeSilenceWindow   NodeType = "silence_window"     // 静默或维护窗口（服务器监控）
	NodeSeverityMap     NodeType = "severity_map"       // 告警级别映射（服务器监控）
	NodeAlertRecovery   NodeType = "alert_recovery"     // 告警恢复通知（服务器监控）
	NodeTicketOutput    NodeType = "ticket_output"      // 工单输出（服务器监控）
	NodeSlidingWindow   NodeType = "sliding_window_agg" // 滑动窗口聚合（服务器监控）
	NodeMultiRule       NodeType = "multi_rule"         // 多规则判断 / 按规则分流
	NodeVLLMJudge       NodeType = "vllm_judge"         // vLLM 模型研判
	NodePromptCall      NodeType = "prompt_call"        // 选择模型/算法 + 提示词调用
)

// Point 归一化坐标，取值 0~1。
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// BBox 归一化矩形框。
type BBox struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Model 模型库条目。换模型不改 ROI；每模型自带标签映射与默认阈值。
type Model struct {
	ID                string             `json:"id"`
	Name              string             `json:"name"`
	Version           string             `json:"version"`
	Framework         string             `json:"framework"` // onnx / tensorrt / openvino
	URI               string             `json:"uri"`
	LabelMapping      map[string]string  `json:"label_mapping"`      // 模型类别名 -> 平台标签
	DefaultThresholds map[string]float64 `json:"default_thresholds"` // 平台标签 -> 默认阈值
	Description       string             `json:"description"`
	Enabled           bool               `json:"enabled"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`

	// 接入方式：local 本地部署 / api API 请求。为空按 local 处理（兼容旧数据）。
	AccessMode   string `json:"access_mode,omitempty"`
	DeployTarget string `json:"deploy_target,omitempty"` // 本地部署目标：本机或指定服务器
	LocalEndpoint string `json:"local_endpoint,omitempty"` // 本地服务地址（OpenAI 兼容 HTTP 或 gRPC）
	LocalProtocol string `json:"local_protocol,omitempty"` // openai / grpc
	APIBaseURL   string `json:"api_base_url,omitempty"`
	APIProtocol  string `json:"api_protocol,omitempty"` // openai
	APIModelName string `json:"api_model_name,omitempty"`
	APIKey       string `json:"api_key,omitempty"` // 只写入，不回显
	APIKeySet    bool   `json:"api_key_set"`
	DeployStatus string `json:"deploy_status,omitempty"` // 运行时计算：running/stopped/not_deployed/connected/failed/not_connected
	DeployError  string `json:"deploy_error,omitempty"`
}

// Algorithm 算法注册。绑定模型；换模型不重做 ROI。
type Algorithm struct {
	ID                string             `json:"id"`
	Name              string             `json:"name"`
	Code              string             `json:"code"`
	Labels            []string           `json:"labels"`
	ModelID           string             `json:"model_id"`
	DefaultThresholds map[string]float64 `json:"default_thresholds"`
	Enabled           bool               `json:"enabled"`
	Description       string             `json:"description"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

// Device 设备注册。
type Device struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Type         DeviceType      `json:"type"`
	StreamURL    string          `json:"stream_url,omitempty"`
	AspectRatio  string          `json:"aspect_ratio,omitempty"` // "4:3" / "16:9" / "W:H"
	DisplayMode  DisplayMode     `json:"display_mode,omitempty"`
	FrameWidth   int             `json:"frame_width,omitempty"`
	FrameHeight  int             `json:"frame_height,omitempty"`
	LogSource    string          `json:"log_source,omitempty"`
	MetricSource string          `json:"metric_source,omitempty"`
	Meta         map[string]any  `json:"meta,omitempty"`
	Enabled      bool            `json:"enabled"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	Channels     []DeviceChannel `json:"channels,omitempty"`
}

// DeviceChannel 设备通道。一个设备可以有多条 video/radar/log/metric 通道。
type DeviceChannel struct {
	ID         string         `json:"id"`
	DeviceID   string         `json:"device_id"`
	Name       string         `json:"name"`
	SourceType string         `json:"source_type"`
	Address    string         `json:"address"`
	Enabled    bool           `json:"enabled"`
	Params     map[string]any `json:"params,omitempty"`
}

// WorkflowNode 画布节点。参数随该 workflow 的该节点保存。
type WorkflowNode struct {
	ID       string         `json:"id"`
	Type     NodeType       `json:"type"`
	Name     string         `json:"name"`
	Params   map[string]any `json:"params"`
	Position Point          `json:"position"`
}

// WorkflowEdge 画布连线。
type WorkflowEdge struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	Target       string `json:"target"`
	SourceHandle string `json:"source_handle,omitempty"`
	TargetHandle string `json:"target_handle,omitempty"`
}

// WorkflowGraph 流程图。
type WorkflowGraph struct {
	Nodes []WorkflowNode `json:"nodes"`
	Edges []WorkflowEdge `json:"edges"`
	// Scene 编排场景：video（视频视觉）/ server（服务器监控）。为空时按设备类型与输入节点推断。
	Scene string `json:"scene,omitempty"`
}

// Workflow 编排定义与发布版本。
type Workflow struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	DeviceType  DeviceType     `json:"device_type,omitempty"`
	Version     int            `json:"version"`
	Status      WorkflowStatus `json:"status"`
	Graph       WorkflowGraph  `json:"graph"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	PublishedAt *time.Time     `json:"published_at,omitempty"`
}

// WorkflowBinding 通用 workflow 与设备的中间绑定。一条流程可绑多台同类型设备，形成组合。
type WorkflowBinding struct {
	ID         string     `json:"id"`
	WorkflowID string     `json:"workflow_id"`
	NodeID     string     `json:"node_id"`
	DeviceID   string     `json:"device_id"`
	Enabled    bool       `json:"enabled"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	DeviceName string     `json:"device_name,omitempty"`
	DeviceType DeviceType `json:"device_type,omitempty"`
}

// Skill 可复用技能包（节点组合模板）。
type Skill struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Nodes       []WorkflowNode `json:"nodes"`
	Edges       []WorkflowEdge `json:"edges"`
}

// Detection 单帧检测结果（推理侧产出，本仓库定义对接结构）。
type Detection struct {
	Label      string         `json:"label"`
	Confidence float64        `json:"confidence"`
	BBox       BBox           `json:"bbox"`
	TrackID    string         `json:"track_id,omitempty"`
	Algorithm  string         `json:"algorithm,omitempty"`
	ModelID    string         `json:"model_id,omitempty"`
	Evidence   map[string]any `json:"evidence,omitempty"`
}

func (b BBox) Validate() error {
	values := []float64{b.X, b.Y, b.Width, b.Height}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("bbox coordinates must be finite")
		}
	}
	if b.X < 0 || b.Y < 0 || b.Width <= 0 || b.Height <= 0 || b.X+b.Width > 1 || b.Y+b.Height > 1 {
		return fmt.Errorf("bbox must have positive area and stay within [0,1]")
	}
	return nil
}

func (d Detection) Validate() error {
	if strings.TrimSpace(d.Label) == "" || math.IsNaN(d.Confidence) || math.IsInf(d.Confidence, 0) || d.Confidence < 0 || d.Confidence > 1 {
		return fmt.Errorf("invalid detection label or confidence")
	}
	return d.BBox.Validate()
}

// FrameResult 一帧的识别与告警判定结果。
type FrameResult struct {
	InstanceID        string            `json:"instance_id"`
	FrameID           string            `json:"frame_id"`
	TimestampMs       int64             `json:"timestamp_ms"`
	Detections        []Detection       `json:"detections"` // 可展示的识别结果
	Alarms            []AlarmEvent      `json:"alarms"`     // 通过门控的告警
	ROIOpen           bool              `json:"roi_open"`
	ScopeOpen         bool              `json:"scope_open"`
	MappingOK         bool              `json:"mapping_ok"`
	MappingError      string            `json:"mapping_error,omitempty"`
	Degraded          bool              `json:"degraded"`
	AlgorithmFailures map[string]string `json:"algorithm_failures,omitempty"`
}

// AlarmEvent 告警事件。
type AlarmEvent struct {
	ID         string         `json:"id"`
	InstanceID string         `json:"instance_id"`
	WorkflowID string         `json:"workflow_id"`
	DeviceID   string         `json:"device_id"`
	Label      string         `json:"label"`
	TrackID    string         `json:"track_id,omitempty"`
	Confidence float64        `json:"confidence"`
	BBox       BBox           `json:"bbox"`
	ROIOpen    bool           `json:"roi_open"`
	ScopeOpen  bool           `json:"scope_open"`
	Evidence   map[string]any `json:"evidence,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// WorkflowInstance 运行实例。调度单位是实例，不是算法。
type WorkflowInstance struct {
	ID           string         `json:"id"`
	WorkflowID   string         `json:"workflow_id"`
	WorkflowVer  int            `json:"workflow_version"`
	Name         string         `json:"name"`
	Status       InstanceStatus `json:"status"`
	DeviceIDs    []string       `json:"device_ids"`
	ActiveLabels []string       `json:"active_labels"`
	// ModelOverrides: 节点或算法 ID -> 模型 ID，运行时切换模型
	ModelOverrides map[string]string `json:"model_overrides,omitempty"`
	// AlgorithmOverrides: 节点 ID -> 算法 ID
	AlgorithmOverrides map[string]string `json:"algorithm_overrides,omitempty"`
	ROIState           *ROIRuntimeState  `json:"roi_state,omitempty"`
	ScopeOpen          bool              `json:"scope_open"`
	GraphSnapshot      WorkflowGraph     `json:"graph_snapshot"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
	StartedAt          *time.Time        `json:"started_at,omitempty"`
	StoppedAt          *time.Time        `json:"stopped_at,omitempty"`
}

// ROIRuntimeState 运行时 ROI（开框/关框）。
type ROIRuntimeState struct {
	Open        bool        `json:"open"`
	Source      string      `json:"source"` // camera_fixed / drone_open
	Polygon     []Point     `json:"polygon,omitempty"`
	Box         *BBox       `json:"box,omitempty"`
	AspectRatio string      `json:"aspect_ratio,omitempty"`
	DisplayMode DisplayMode `json:"display_mode,omitempty"`
	RefWidth    int         `json:"ref_width,omitempty"`
	RefHeight   int         `json:"ref_height,omitempty"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

// WorkflowVersion 已发布版本快照。编辑草稿不会覆盖该快照。
type WorkflowVersion struct {
	ID          string        `json:"id"`
	WorkflowID  string        `json:"workflow_id"`
	Version     int           `json:"version"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Graph       WorkflowGraph `json:"graph"`
	PublishedAt time.Time     `json:"published_at"`
	IsCurrent   bool          `json:"is_current,omitempty"`
}

// PushTarget 可被数据推送节点检索选择的推送地址。
type PushTarget struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Enabled   bool      `json:"enabled"`
	Remark    string    `json:"remark,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// PrometheusConfig 平台级 Prometheus 连接，不按服务器设备重复填写。
type PrometheusConfig struct {
	BaseURL       string `json:"base_url"`
	Enabled       bool   `json:"enabled"`
	Remark        string `json:"remark,omitempty"`
	Reachable     bool   `json:"reachable"`
	StatusMessage string `json:"status_message,omitempty"`
}

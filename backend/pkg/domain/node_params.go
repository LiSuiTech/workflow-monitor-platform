package domain

// ThresholdParams N4 动态阈值。按标签配置，保存在 workflow 节点参数中。
type ThresholdParams struct {
	// PerLabel: 平台标签 -> 阈值配置
	PerLabel map[string]LabelThreshold `json:"per_label"`
}

// LabelThreshold 单标签阈值。
type LabelThreshold struct {
	Threshold         float64 `json:"threshold"`
	ConsecutiveFrames int     `json:"consecutive_frames"`
	// Direction 仅服务器指标检测使用：below 表示低于阈值算异常，above 表示高于阈值算异常。
	// 为空时按旧行为处理，即高于阈值算异常。
	Direction string `json:"direction,omitempty"`
}

// ROIParams N5 ROI 节点参数（编排时设置；运行时开关由接口控制）。
type ROIParams struct {
	Source      string      `json:"source"` // camera_fixed / drone_open
	Polygon     []Point     `json:"polygon,omitempty"`
	Box         *BBox       `json:"box,omitempty"`
	AspectRatio string      `json:"aspect_ratio,omitempty"`
	DisplayMode DisplayMode `json:"display_mode,omitempty"`
	// DefaultOpen: 摄像头固定 ROI 可默认打开；无人机通常默认关闭，等开框
	DefaultOpen bool `json:"default_open"`
}

// AlarmGateParams 旧告警门控参数（不再作为画布节点；仅兼容读取旧图）。
type AlarmGateParams struct {
	RequireScopeOpen bool `json:"require_scope_open"`
	// CooldownSec 已迁移到 data_push.cooldown_sec。
	CooldownSec int `json:"cooldown_sec"`
}

// DataPushParams N11 数据推送参数结构（执行留给对接方）。
type DataPushParams struct {
	Content         string   `json:"content"` // image / video / both
	VideoBeforeSec  int      `json:"video_before_sec"`
	VideoAfterSec   int      `json:"video_after_sec"`
	ImageSource     string   `json:"image_source"` // original / annotated
	Endpoint        string   `json:"endpoint"`
	RetryCount      int      `json:"retry_count"`
	RetryIntervalMs int      `json:"retry_interval_ms"`
	// CooldownSec 告警冷却秒数；在保存告警之前过滤。<=0 表示不按时间抑制。
	CooldownSec     int      `json:"cooldown_sec"`
	ExtraFields     []string `json:"extra_fields"`
}

// LabelDetectParams N3 标签检测节点参数（含动态阈值，编排页不再单独放阈值节点）。
type LabelDetectParams struct {
	AlgorithmID string                    `json:"algorithm_id"`
	ModelID     string                    `json:"model_id,omitempty"` // 可覆盖算法绑定模型
	Labels      []string                  `json:"labels,omitempty"`   // 空则使用运行时 active labels
	PerLabel    map[string]LabelThreshold `json:"per_label,omitempty"` // 各标签阈值与连续帧
	TileInfer   bool                      `json:"tile_infer,omitempty"` // 高分辨率画面网格切片增强（提升极小目标召回但降低帧率，默认关闭）
}

// InputSourceParams 通用输入源。不保存具体 device_id；设备经 workflow_bindings 绑定。
type InputSourceParams struct {
	DecodeFPS         float64  `json:"decode_fps,omitempty"`
	CollectIntervalMs int      `json:"collect_interval_ms,omitempty"`
	Items             []string `json:"items,omitempty"`
	// FaultWindowSec / FaultUseDependencies：服务器流程故障关联参数（原 fault_correlate 节点）。
	FaultWindowSec       int  `json:"fault_window_sec,omitempty"`
	FaultUseDependencies bool `json:"fault_use_dependencies,omitempty"`
	// AlarmCooldownSec 兼容字段：图中无数据推送时沿用旧告警门控冷却。
	AlarmCooldownSec int `json:"alarm_cooldown_sec,omitempty"`
}

// VideoInParams 兼容旧流程。DeviceID 仅兼容读取，编排不再要求填写。
type VideoInParams struct {
	DeviceID  string  `json:"device_id,omitempty"`
	StreamURL string  `json:"stream_url,omitempty"`
	DecodeFPS float64 `json:"decode_fps"`
}

// LogMetricInParams N2。多个节点可并行采集多台服务器。
type LogMetricInParams struct {
	DeviceID          string   `json:"device_id,omitempty"`
	DeviceIDs         []string `json:"device_ids,omitempty"`
	Items             []string `json:"items"`
	CollectIntervalMs int      `json:"collect_interval_ms"`
}

// FaultCorrelateParams 旧故障关联节点参数（不再作为画布节点；仅兼容读取旧图）。
type FaultCorrelateParams struct {
	WindowSec       int  `json:"window_sec"`
	UseDependencies bool `json:"use_dependencies"`
}

// MonitorScopeParams N6。
type MonitorScopeParams struct {
	Hosts       []string `json:"hosts"`
	Services    []string `json:"services"`
	DefaultOpen bool     `json:"default_open"`
}

// MetricRule 服务器指标判断规则。Direction 为 below 时低于 Threshold 算异常，否则高于 Threshold 算异常。
type MetricRule struct {
	Threshold float64 `json:"threshold"`
	Direction string  `json:"direction,omitempty"`
}

// MetricDirectionBelow 报告方向是否为「低于阈值算异常」。
func MetricDirectionBelow(direction string) bool {
	switch direction {
	case "below", "lt", "min", "low":
		return true
	}
	return false
}


// ROICropParams 区域裁剪组件参数。
type ROICropParams struct {
	Source      string      `json:"source,omitempty"`
	Box         *BBox       `json:"box,omitempty"`
	Polygon     []Point     `json:"polygon,omitempty"`
	Padding     float64     `json:"padding,omitempty"`
	DisplayMode DisplayMode `json:"display_mode,omitempty"`
	AspectRatio string      `json:"aspect_ratio,omitempty"`
	ImageID     string      `json:"image_id,omitempty"`
}

// VLMVerifyParams VLM 复判组件参数。
type VLMVerifyParams struct {
	Prompt         string   `json:"prompt,omitempty"`
	ModelID        string   `json:"model_id,omitempty"`
	Endpoint       string   `json:"endpoint,omitempty"`
	MinConf        float64  `json:"min_conf,omitempty"`
	MaxConf        float64  `json:"max_conf,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	TimeoutMs      int      `json:"timeout_ms,omitempty"`
	FallbackPolicy string   `json:"fallback_policy,omitempty"`
}

// PythonPostParams Python 后处理组件参数。
type PythonPostParams struct {
	Script        string   `json:"script,omitempty"`
	ExcludeLabels []string `json:"exclude_labels,omitempty"`
	MinArea       float64  `json:"min_area,omitempty"`
	MinCount      int      `json:"min_count,omitempty"`
	MaxCount      int      `json:"max_count,omitempty"`
	TimeoutMs     int      `json:"timeout_ms,omitempty"`
	ExecMode      string   `json:"exec_mode,omitempty"`
}

// ConditionFilterParams 条件过滤组件参数（类别/持续时间/重叠/文本）。
type ConditionFilterParams struct {
	FilterKind     string   `json:"filter_kind,omitempty"`
	AllowLabels    []string `json:"allow_labels,omitempty"`
	ExcludeLabels  []string `json:"exclude_labels,omitempty"`
	MinConf        float64  `json:"min_conf,omitempty"`
	MinDurationSec float64  `json:"min_duration_sec,omitempty"`
	MinFrames      int      `json:"min_frames,omitempty"`
	LabelA         string   `json:"label_a,omitempty"`
	LabelB         string   `json:"label_b,omitempty"`
	MinIoU         float64  `json:"min_iou,omitempty"`
	MaxIoU         float64  `json:"max_iou,omitempty"`
	Pattern        string   `json:"pattern,omitempty"`
	Negate         bool     `json:"negate,omitempty"`

	// ppe_wear
	PersonLabel     string  `json:"person_label,omitempty"`
	ItemLabel       string  `json:"item_label,omitempty"`
	MatchRegion     string  `json:"match_region,omitempty"`
	RegionTopRatio  float64 `json:"region_top_ratio,omitempty"`
	RegionY0Ratio   float64 `json:"region_y0_ratio,omitempty"`
	RegionY1Ratio   float64 `json:"region_y1_ratio,omitempty"`
	MinItemOverlap  float64 `json:"min_item_overlap,omitempty"`
	EmitMode        string  `json:"emit_mode,omitempty"`
	ResultLabel     string  `json:"result_label,omitempty"`
	SeverityHint    string  `json:"severity_hint,omitempty"`

	// proximity
	DistanceMode string  `json:"distance_mode,omitempty"`
	MaxDistance  float64 `json:"max_distance,omitempty"`
}

// CountStatParams 区域计数统计组件参数。
type CountStatParams struct {
	Labels   []string `json:"labels,omitempty"`
	MinCount int      `json:"min_count,omitempty"`
	MaxCount int      `json:"max_count,omitempty"`
	Mode     string   `json:"mode,omitempty"`
}

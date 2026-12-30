package engine

import (
	"encoding/json"
	"fmt"
	"sync"

	"strings"

	"github.com/google/uuid"
	"github.com/rulego/rulego"
	"github.com/rulego/rulego/api/types"

	"workflow-monitor-platform/pkg/alarm"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/roi"
)

func init() {
	_ = rulego.Registry.Register(&ThresholdNode{})
	_ = rulego.Registry.Register(&LabelDetectThresholdNode{})
	_ = rulego.Registry.Register(&ROIPassNode{})
	_ = rulego.Registry.Register(&AlarmGateNode{})
	_ = rulego.Registry.Register(&PassthroughNode{})
}

// FramePayload 在 RuleGo 消息 Data 中流转的帧处理载荷。
// 自定义组件按编排连线顺序依次改写该载荷。
type FramePayload struct {
	InstanceID        string                        `json:"instance_id"`
	WorkflowID        string                        `json:"workflow_id"`
	DeviceID          string                        `json:"device_id"`
	FrameID           string                        `json:"frame_id"`
	TimestampMs       int64                         `json:"timestamp_ms"`
	FrameWidth        int                           `json:"frame_width"`
	FrameHeight       int                           `json:"frame_height"`
	FrameDisplayMode  domain.DisplayMode            `json:"frame_display_mode"`
	RawDetections     []domain.Detection            `json:"raw_detections"`
	Detections        []domain.Detection            `json:"detections"`
	Alarms            []domain.AlarmEvent           `json:"alarms"`
	ROIOpen           bool                          `json:"roi_open"`
	ScopeOpen         bool                          `json:"scope_open"`
	MappingOK         bool                          `json:"mapping_ok"`
	MappingError      string                        `json:"mapping_error,omitempty"`
	ROIBox            *domain.BBox                  `json:"roi_box,omitempty"`
	ROIPolygon        []domain.Point                `json:"roi_polygon,omitempty"`
	ROIState          *domain.ROIRuntimeState       `json:"roi_state,omitempty"`
	DefaultThresholds map[string]float64            `json:"default_thresholds,omitempty"`
	AlgorithmDefaults map[string]map[string]float64 `json:"algorithm_defaults,omitempty"`
	ModelDefaults     map[string]map[string]float64 `json:"model_defaults,omitempty"`
	MonitorHosts      []string                      `json:"monitor_hosts,omitempty"`
	MonitorServices   []string                      `json:"monitor_services,omitempty"`
	CropROI           *domain.BBox                  `json:"crop_roi,omitempty"`
	CropPolygon       []domain.Point                `json:"crop_polygon,omitempty"`
	Metadata          map[string]any                `json:"metadata,omitempty"`
	// ExecPath 记录经过的 RuleGo 组件，证明运行时走规则链。
	ExecPath  []string `json:"exec_path"`
	ViaRuleGo bool     `json:"via_rulego"`
}

func appendPath(p *FramePayload, nodeType string) {
	p.ViaRuleGo = true
	p.ExecPath = append(p.ExecPath, nodeType)
}

func decodePayload(msg types.RuleMsg) (FramePayload, error) {
	var p FramePayload
	if err := json.Unmarshal([]byte(msg.Data), &p); err != nil {
		return p, err
	}
	return p, nil
}

func encodePayload(msg *types.RuleMsg, p FramePayload) {
	b, _ := json.Marshal(p)
	msg.Data = string(b)
	msg.DataType = types.JSON
}

// GraphToRuleChain 将平台 workflow 图转换为 RuleGo 规则链 DSL。
func GraphToRuleChain(wf domain.Workflow) ([]byte, error) {
	type nodeDSL struct {
		ID            string         `json:"id"`
		Type          string         `json:"type"`
		Name          string         `json:"name"`
		Configuration map[string]any `json:"configuration"`
	}
	type connDSL struct {
		FromId string `json:"fromId"`
		ToId   string `json:"toId"`
		Type   string `json:"type"`
	}
	nodes := make([]nodeDSL, 0, len(wf.Graph.Nodes))
	for _, n := range wf.Graph.Nodes {
		cfg := map[string]any{}
		for k, v := range n.Params {
			cfg[k] = v
		}
		cfg["__platform_node_type"] = string(n.Type)
		cfg["__node_id"] = n.ID
		nodes = append(nodes, nodeDSL{
			ID:            n.ID,
			Type:          mapNodeType(n.Type),
			Name:          n.Name,
			Configuration: cfg,
		})
	}
	conns := make([]connDSL, 0, len(wf.Graph.Edges))
	for _, e := range wf.Graph.Edges {
		rel := "Success"
		if h := strings.TrimSpace(e.SourceHandle); h != "" && h != "success" && h != "out" {
			rel = h
		}
		conns = append(conns, connDSL{FromId: e.Source, ToId: e.Target, Type: rel})
	}
	dsl := map[string]any{
		"ruleChain": map[string]any{
			"id":   wf.ID,
			"name": wf.Name,
		},
		"metadata": map[string]any{
			"nodes":       nodes,
			"connections": conns,
		},
	}
	return json.Marshal(dsl)
}

func mapNodeType(t domain.NodeType) string {
	switch t {
	case domain.NodeThreshold:
		return "wm/threshold"
	case domain.NodeLabelDetect:
		return "wm/label_detect"
	case domain.NodeROI:
		return "wm/roi"
	case domain.NodeAlarmGate:
		return "wm/alarm_gate"
	case domain.NodeROICrop:
		return "wm/roi_crop"
	case domain.NodeVLMVerify:
		return "wm/vlm_verify"
	case domain.NodePythonPost:
		return "wm/python_post"
	case domain.NodeConditionFilter:
		return "wm/condition_filter"
	case domain.NodeCountStat:
		return "wm/count_stat"
	case domain.NodeMetricAnomaly:
		return "wm/metric_anomaly"
	case domain.NodeLLMJudge:
		return "wm/llm_judge"
	case domain.NodeListFilter:
		return "wm/list_filter"
	case domain.NodeParamJudge:
		return "wm/param_judge"
	case domain.NodeDurationWindow:
		return "wm/duration_window"
	case domain.NodeFaultCorrelate:
		return "wm/fault_correlate"
	case domain.NodeOpsWebhook:
		return "wm/ops_webhook"
	case domain.NodeTrendForecast:
		return "wm/trend_forecast"
	case domain.NodeLogAnomaly:
		return "wm/log_anomaly"
	case domain.NodeMetricThreshold:
		return "wm/metric_threshold"
	case domain.NodeNoDataAlert:
		return "wm/no_data_alert"
	case domain.NodeSilenceWindow:
		return "wm/silence_window"
	case domain.NodeSeverityMap:
		return "wm/severity_map"
	case domain.NodeAlertRecovery:
		return "wm/alert_recovery"
	case domain.NodeTicketOutput:
		return "wm/ticket_output"
	case domain.NodeSlidingWindow:
		return "wm/sliding_window_agg"
	case domain.NodeMultiRule:
		return "wm/multi_rule"
	case domain.NodeVLLMJudge:
		return "wm/vllm_judge"
	case domain.NodePromptCall:
		return "wm/prompt_call"
	default:
		return "wm/passthrough"
	}
}

// CompileRuleEngine 编译已发布 workflow 为 RuleGo 引擎实例。
func CompileRuleEngine(wf domain.Workflow) (types.RuleEngine, error) {
	raw, err := GraphToRuleChain(wf)
	if err != nil {
		return nil, err
	}
	cfg := rulego.NewConfig()
	eng, err := rulego.New(wf.ID+"-"+uuid.NewString(), raw, rulego.WithConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("rulego compile: %w", err)
	}
	return eng, nil
}

// --- 实例级连续帧跟踪（供阈值组件使用） ---

var trackerRegistry sync.Map  // instanceID -> *alarm.ConsecutiveTracker
var cooldownRegistry sync.Map // instanceID -> *alarm.CooldownFilter

func trackerFor(instanceID string) *alarm.ConsecutiveTracker {
	if instanceID == "" {
		return alarm.NewConsecutiveTracker()
	}
	if v, ok := trackerRegistry.Load(instanceID); ok {
		return v.(*alarm.ConsecutiveTracker)
	}
	t := alarm.NewConsecutiveTracker()
	actual, _ := trackerRegistry.LoadOrStore(instanceID, t)
	return actual.(*alarm.ConsecutiveTracker)
}

func cooldownFor(instanceID string) *alarm.CooldownFilter {
	if instanceID == "" {
		return alarm.NewCooldownFilter()
	}
	if v, ok := cooldownRegistry.Load(instanceID); ok {
		return v.(*alarm.CooldownFilter)
	}
	f := alarm.NewCooldownFilter()
	actual, _ := cooldownRegistry.LoadOrStore(instanceID, f)
	return actual.(*alarm.CooldownFilter)
}

func nodeTrackerKey(instanceID, nodeID string) string {
	if nodeID == "" {
		return instanceID
	}
	return instanceID + "/" + nodeID
}

// ClearTracker 停止实例时清理连续帧与告警冷却状态（含各节点的子键）。
func ClearTracker(instanceID string) {
	trackerRegistry.Delete(instanceID)
	trackerRegistry.Range(func(key, _ any) bool {
		if k, ok := key.(string); ok && strings.HasPrefix(k, instanceID+"/") {
			trackerRegistry.Delete(key)
		}
		return true
	})
	durationRegistry.Delete(instanceID)
	if v, ok := cooldownRegistry.Load(instanceID); ok {
		v.(*alarm.CooldownFilter).ClearInstance(instanceID)
		cooldownRegistry.Delete(instanceID)
	}
}

// ClearAlarmCooldown 关框/重开框时清掉该实例冷却，算一次新的告警机会。
func ClearAlarmCooldown(instanceID string) {
	if v, ok := cooldownRegistry.Load(instanceID); ok {
		v.(*alarm.CooldownFilter).ClearInstance(instanceID)
	}
}

func configToJSON(c types.Configuration) []byte {
	clean := map[string]any{}
	for k, v := range c {
		switch k {
		case types.NodeConfigurationKeyChainCtx, types.NodeConfigurationKeySelfDefinition, types.NodeConfigurationKeyIsInitNetResource:
			continue
		default:
			// 跳过不可 JSON 序列化的运行时对象
			switch v.(type) {
			case string, bool, float64, int, int64, nil:
				clean[k] = v
			default:
				// 嵌套 map/slice 再走一遍 JSON 往返
				b, err := json.Marshal(v)
				if err == nil {
					var anyVal any
					if json.Unmarshal(b, &anyVal) == nil {
						clean[k] = anyVal
					}
				}
			}
		}
	}
	b, _ := json.Marshal(clean)
	return b
}

// --- RuleGo 自定义组件：真正执行规则 ---

// ThresholdNode 动态阈值：按节点参数过滤检测，并做连续命中帧判定。
type ThresholdNode struct {
	params     domain.ThresholdParams
	trackerKey string
}

func (n *ThresholdNode) Type() string    { return "wm/threshold" }
func (n *ThresholdNode) New() types.Node { return &ThresholdNode{} }
func (n *ThresholdNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	if id, ok := c["__node_id"].(string); ok {
		n.trackerKey = id
	}
	if n.params.PerLabel == nil {
		n.params.PerLabel = map[string]domain.LabelThreshold{}
	}
	n.params.PerLabel = normalizePerLabelKeys(n.params.PerLabel)
	return nil
}
func (n *ThresholdNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	src := p.Detections
	if len(src) == 0 {
		src = p.RawDetections
	}
	filtered := alarm.FilterByThreshold(src, n.params, p.DefaultThresholds)
	tracker := trackerFor(nodeTrackerKey(p.InstanceID, n.trackerKey))
	filtered = tracker.Accept(filtered, n.params)
	p.Detections = filtered
	appendPath(&p, "wm/threshold")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/threshold")
	ctx.TellSuccess(msg)
}
func (n *ThresholdNode) Destroy() {}

// ROIPassNode ROI：开框映射；映射失败则 MappingOK=false。
// 区域命中判定由 RuleChainRunner 强制告警策略执行（与 FrameProcessor 一致）。
type ROIPassNode struct {
	params domain.ROIParams
}

func (n *ROIPassNode) Type() string    { return "wm/roi" }
func (n *ROIPassNode) New() types.Node { return &ROIPassNode{} }
func (n *ROIPassNode) Init(_ types.Config, c types.Configuration) error {
	return json.Unmarshal(configToJSON(c), &n.params)
}
func (n *ROIPassNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	roiOpen := false
	var roiBox *domain.BBox
	var roiPoly []domain.Point

	if p.ROIState != nil && p.ROIState.Open {
		roiOpen = true
		if p.ROIState.Source == "drone_open" || (p.ROIState.AspectRatio != "" && p.FrameWidth > 0) {
			mapped := roi.MapToFrame(roi.OpenRequest{
				Box:         derefBox(p.ROIState.Box),
				Polygon:     p.ROIState.Polygon,
				AspectRatio: p.ROIState.AspectRatio,
				DisplayMode: p.ROIState.DisplayMode,
				RefWidth:    p.ROIState.RefWidth,
				RefHeight:   p.ROIState.RefHeight,
			}, roi.FrameSpec{
				Width:       p.FrameWidth,
				Height:      p.FrameHeight,
				DisplayMode: p.FrameDisplayMode,
			})
			if !mapped.OK {
				p.MappingOK = false
				p.MappingError = mapped.Error
				p.ROIOpen = true
				appendPath(&p, "wm/roi")
				encodePayload(&msg, p)
				msg.Metadata.PutValue("wm_last_node", "wm/roi")
				msg.Metadata.PutValue("mapping_ok", "false")
				ctx.TellSuccess(msg)
				return
			}
			roiBox = mapped.Box
			roiPoly = mapped.Polygon
		} else {
			roiBox = p.ROIState.Box
			roiPoly = p.ROIState.Polygon
		}
	}

	// 摄像头固定 ROI：运行态未带多边形时回落到节点参数
	if roiOpen && roiBox == nil && len(roiPoly) == 0 {
		if n.params.Box != nil {
			roiBox = n.params.Box
		}
		if len(n.params.Polygon) > 0 {
			roiPoly = n.params.Polygon
		}
	}

	p.ROIOpen = roiOpen
	p.ROIBox = roiBox
	p.ROIPolygon = roiPoly
	appendPath(&p, "wm/roi")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/roi")
	ctx.TellSuccess(msg)
}
func (n *ROIPassNode) Destroy() {}

// AlarmGateNode 兼容旧图中的告警门控节点：仅透传。
// 范围门控与冷却已改为 RuleChainRunner 强制规则，参数来自数据推送/兼容字段。
type AlarmGateNode struct {
	params domain.AlarmGateParams
}

func (n *AlarmGateNode) Type() string    { return "wm/alarm_gate" }
func (n *AlarmGateNode) New() types.Node { return &AlarmGateNode{} }
func (n *AlarmGateNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	n.params.RequireScopeOpen = true
	return nil
}
func (n *AlarmGateNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	appendPath(&p, "wm/alarm_gate")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/alarm_gate")
	ctx.TellSuccess(msg)
}
func (n *AlarmGateNode) Destroy() {}

// LabelDetectThresholdNode applies dynamic thresholds configured on the label_detect node.
// Node per_label wins. Unset labels use only the bound algorithm defaults, not other algorithms.
// If the node has no algorithm, use that node's model defaults.
type LabelDetectThresholdNode struct {
	params     domain.LabelDetectParams
	trackerKey string
}

func (n *LabelDetectThresholdNode) Type() string    { return "wm/label_detect" }
func (n *LabelDetectThresholdNode) New() types.Node { return &LabelDetectThresholdNode{} }
func (n *LabelDetectThresholdNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	if id, ok := c["__node_id"].(string); ok {
		n.trackerKey = id
	}
	if n.params.PerLabel == nil {
		n.params.PerLabel = map[string]domain.LabelThreshold{}
	}
	n.params.PerLabel = normalizePerLabelKeys(n.params.PerLabel)
	return nil
}
func (n *LabelDetectThresholdNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	src := p.Detections
	if len(src) == 0 && len(p.RawDetections) > 0 && len(p.ExecPath) == 0 {
		src = p.RawDetections
	}
	defaults := map[string]float64{}
	if n.params.AlgorithmID != "" {
		if m := p.AlgorithmDefaults[n.params.AlgorithmID]; m != nil {
			for k, v := range m {
				defaults[k] = v
			}
		}
	}
	if n.params.ModelID != "" {
		if m := p.ModelDefaults[n.params.ModelID]; m != nil {
			for k, v := range m {
				if _, ok := defaults[k]; !ok {
					defaults[k] = v
				}
			}
		}
	}
	params := domain.ThresholdParams{PerLabel: n.params.PerLabel}
	filtered := alarm.FilterByThreshold(src, params, defaults)
	tracker := trackerFor(nodeTrackerKey(p.InstanceID, n.trackerKey))
	filtered = tracker.Accept(filtered, params)
	p.Detections = filtered
	appendPath(&p, "wm/label_detect")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/label_detect")
	ctx.TellSuccess(msg)
}
func (n *LabelDetectThresholdNode) Destroy() {}

// PassthroughNode 对接占位（视频接入/推理/合并/推送等由对接方替换）。
type PassthroughNode struct {
	platformType string
}

func (n *PassthroughNode) Type() string    { return "wm/passthrough" }
func (n *PassthroughNode) New() types.Node { return &PassthroughNode{} }
func (n *PassthroughNode) Init(_ types.Config, c types.Configuration) error {
	if t, ok := c["__platform_node_type"].(string); ok {
		n.platformType = t
	}
	return nil
}
func (n *PassthroughNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		p = FramePayload{ViaRuleGo: true, MappingOK: true}
	}
	if len(p.Detections) == 0 && len(p.RawDetections) > 0 && len(p.ExecPath) == 0 {
		p.Detections = append([]domain.Detection(nil), p.RawDetections...)
	}
	hint := "wm/passthrough"
	if n.platformType != "" {
		hint = "wm/" + n.platformType
	}
	appendPath(&p, hint)
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", hint)
	ctx.TellSuccess(msg)
}
func (n *PassthroughNode) Destroy() {}

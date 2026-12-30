package engine

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/alarm"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
	"workflow-monitor-platform/pkg/roi"
)

// NodeParamsOf 从节点取出类型化参数。
func NodeParamsOf[T any](n domain.WorkflowNode) (T, error) {
	var zero T
	b, err := json.Marshal(n.Params)
	if err != nil {
		return zero, err
	}
	if err := json.Unmarshal(b, &zero); err != nil {
		return zero, err
	}
	return zero, nil
}

// FindNodes 按类型查找节点。
func FindNodes(g domain.WorkflowGraph, t domain.NodeType) []domain.WorkflowNode {
	out := make([]domain.WorkflowNode, 0)
	for _, n := range g.Nodes {
		if n.Type == t {
			out = append(out, n)
		}
	}
	return out
}

// ResolveAlarmCooldown 告警冷却秒数。
// 优先数据推送节点；否则兼容旧告警门控；再否则输入源 alarm_cooldown_sec；默认 30。
// 有数据推送时即使 cooldown_sec=0 也采用（表示不按时间抑制）。
func ResolveAlarmCooldown(g domain.WorkflowGraph) int {
	if pushes := FindNodes(g, domain.NodeDataPush); len(pushes) > 0 {
		p, err := NodeParamsOf[domain.DataPushParams](pushes[0])
		if err == nil {
			return p.CooldownSec
		}
		return 30
	}
	if gates := FindNodes(g, domain.NodeAlarmGate); len(gates) > 0 {
		p, err := NodeParamsOf[domain.AlarmGateParams](gates[0])
		if err == nil {
			return p.CooldownSec
		}
	}
	for _, n := range append(FindNodes(g, domain.NodeInputSource), FindNodes(g, domain.NodeVideoIn)...) {
		if n.Params == nil {
			continue
		}
		if v, ok := n.Params["alarm_cooldown_sec"]; ok {
			switch t := v.(type) {
			case float64:
				return int(t)
			case int:
				return t
			case int64:
				return int(t)
			case json.Number:
				i, _ := t.Int64()
				return int(i)
			}
		}
	}
	return 30
}

// ResolveFaultCorrelate 服务器故障关联参数。
// 优先输入源；否则兼容旧 fault_correlate 节点；默认 window=60。
func ResolveFaultCorrelate(g domain.WorkflowGraph) (windowSec int, useDeps bool, ok bool) {
	for _, n := range FindNodes(g, domain.NodeInputSource) {
		p, err := NodeParamsOf[domain.InputSourceParams](n)
		if err != nil {
			continue
		}
		if p.FaultWindowSec > 0 || paramBoolPresent(n.Params, "fault_use_dependencies") || paramPresent(n.Params, "fault_window_sec") {
			w := p.FaultWindowSec
			if w <= 0 {
				w = 60
			}
			return w, p.FaultUseDependencies, true
		}
	}
	nodes := FindNodes(g, domain.NodeFaultCorrelate)
	if len(nodes) == 0 {
		return 0, false, false
	}
	p, err := NodeParamsOf[domain.FaultCorrelateParams](nodes[0])
	if err != nil {
		return 0, false, false
	}
	w := p.WindowSec
	if w <= 0 {
		w = 60
	}
	return w, p.UseDependencies, true
}

func paramPresent(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func paramBoolPresent(m map[string]any, key string) bool {
	return paramPresent(m, key)
}

// FrameProcessor 逐帧处理核心：阈值 -> ROI 映射检查 -> 告警门控。
// 视频解码与推理由 ports 对接；此处保证平台规则完整可测。
type FrameProcessor struct {
	Planner ports.ModelBatchPlanner
}

func NewFrameProcessor() *FrameProcessor {
	return &FrameProcessor{Planner: ports.DefaultModelBatchPlanner{}}
}

// ProcessFrameInput 单帧输入。
type ProcessFrameInput struct {
	Instance         *domain.WorkflowInstance
	DeviceID         string
	FrameID          string
	Timestamp        time.Time
	FrameWidth       int
	FrameHeight      int
	FrameDisplayMode domain.DisplayMode
	// RawDetections 已由推理侧产出（或测试注入）
	RawDetections []domain.Detection
	// Defaults 模型/算法默认阈值
	DefaultThresholds map[string]float64
	AlgorithmDefaults map[string]map[string]float64
	ModelDefaults map[string]map[string]float64
	// Tracker 连续帧跟踪（按实例持有）
	Tracker         *alarm.ConsecutiveTracker
	MonitorHosts    []string
	MonitorServices []string
	// Metadata 输入侧附带的结构化数据（如服务器采集的 metrics / logs）。
	Metadata map[string]any
}

// ProcessFrame 执行阈值过滤与告警门控。
func (p *FrameProcessor) ProcessFrame(in ProcessFrameInput) (domain.FrameResult, error) {
	if in.Instance == nil {
		return domain.FrameResult{}, fmt.Errorf("nil instance")
	}
	inst := in.Instance
	hosts, services := monitorScopeFromGraph(inst.GraphSnapshot)
	if len(in.MonitorHosts) > 0 {
		hosts = in.MonitorHosts
	}
	if len(in.MonitorServices) > 0 {
		services = in.MonitorServices
	}
	res := domain.FrameResult{
		InstanceID:  inst.ID,
		FrameID:     in.FrameID,
		TimestampMs: in.Timestamp.UnixMilli(),
		MappingOK:   true,
	}

	// 1) 动态阈值（来自 workflow 节点参数，不来自外部接口）
	thNodes := FindNodes(inst.GraphSnapshot, domain.NodeThreshold)
	thParams := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{}}
	for _, n := range thNodes {
		tp, err := NodeParamsOf[domain.ThresholdParams](n)
		if err != nil {
			return res, fmt.Errorf("threshold node %s params: %w", n.ID, err)
		}
		for k, v := range tp.PerLabel {
			if tk := strings.TrimSpace(k); tk != "" {
				thParams.PerLabel[tk] = v
			}
		}
	}
	for _, n := range FindNodes(inst.GraphSnapshot, domain.NodeLabelDetect) {
		lp, err := NodeParamsOf[domain.LabelDetectParams](n)
		if err != nil {
			continue
		}
		for k, v := range lp.PerLabel {
			if tk := strings.TrimSpace(k); tk != "" {
				if _, exists := thParams.PerLabel[tk]; !exists {
					thParams.PerLabel[tk] = v
				}
			}
		}
	}
	filtered := alarm.FilterByThreshold(in.RawDetections, thParams, in.DefaultThresholds)
	if in.Tracker != nil {
		filtered = in.Tracker.Accept(filtered, thParams)
	}

	// 2) ROI 状态
	roiOpen := false
	var roiBox *domain.BBox
	var roiPoly []domain.Point
	if inst.ROIState != nil && inst.ROIState.Open {
		roiOpen = true
		// 开框映射
		if inst.ROIState.Source == "drone_open" || (inst.ROIState.AspectRatio != "" && in.FrameWidth > 0) {
			mapped := roi.MapToFrame(roi.OpenRequest{
				Box:         derefBox(inst.ROIState.Box),
				Polygon:     inst.ROIState.Polygon,
				AspectRatio: inst.ROIState.AspectRatio,
				DisplayMode: inst.ROIState.DisplayMode,
				RefWidth:    inst.ROIState.RefWidth,
				RefHeight:   inst.ROIState.RefHeight,
			}, roi.FrameSpec{
				Width:       in.FrameWidth,
				Height:      in.FrameHeight,
				DisplayMode: in.FrameDisplayMode,
			})
			if !mapped.OK {
				res.MappingOK = false
				res.MappingError = mapped.Error
				res.Detections = filtered // 展示策略：仍可带原检测，但门控不告警
				res.ROIOpen = true
				gate := alarm.Evaluate(alarm.GateInput{
					InstanceID:      inst.ID,
					WorkflowID:      inst.WorkflowID,
					DeviceID:        in.DeviceID,
					Detections:      filtered,
					ROIOpen:         true,
					ScopeOpen:       inst.ScopeOpen,
					MappingOK:       false,
					MonitorHosts:    hosts,
					MonitorServices: services,
					Now:             in.Timestamp,
				})
				res.Alarms = gate.Alarms
				return res, nil
			}
			roiBox = mapped.Box
			roiPoly = mapped.Polygon
		} else {
			roiBox = inst.ROIState.Box
			roiPoly = inst.ROIState.Polygon
		}
	}

	res.ROIOpen = roiOpen
	res.ScopeOpen = inst.ScopeOpen
	res.Detections = filtered

	gate := alarm.Evaluate(alarm.GateInput{
		InstanceID:      inst.ID,
		WorkflowID:      inst.WorkflowID,
		DeviceID:        in.DeviceID,
		Detections:      filtered,
		ROIOpen:         roiOpen,
		ScopeOpen:       inst.ScopeOpen,
		ROIBox:          roiBox,
		ROIPolygon:      roiPoly,
		MappingOK:       true,
		MonitorHosts:    hosts,
		MonitorServices: services,
		Now:             in.Timestamp,
	})
	res.Alarms = gate.Alarms
	return res, nil
}

func monitorScopeFromGraph(graph domain.WorkflowGraph) ([]string, []string) {
	var hosts, services []string
	for _, node := range FindNodes(graph, domain.NodeMonitorScope) {
		params, err := NodeParamsOf[domain.MonitorScopeParams](node)
		if err != nil {
			continue
		}
		hosts = append(hosts, params.Hosts...)
		services = append(services, params.Services...)
	}
	return hosts, services
}

func derefBox(b *domain.BBox) domain.BBox {
	if b == nil {
		return domain.BBox{}
	}
	return *b
}

// BuildInferPlan 为当前实例收集检测节点并按模型聚合。
func (p *FrameProcessor) BuildInferPlan(inst *domain.WorkflowInstance, algorithms map[string]domain.Algorithm) []ports.InferRequest {
	nodes := FindNodes(inst.GraphSnapshot, domain.NodeLabelDetect)
	// 只推理从输入源沿连线可达的 label_detect 节点，孤立放置未连线的检测节点不参与推理。
	inputs := append(append(FindNodes(inst.GraphSnapshot, domain.NodeInputSource), FindNodes(inst.GraphSnapshot, domain.NodeVideoIn)...), FindNodes(inst.GraphSnapshot, domain.NodeLogMetricIn)...)
	if len(inputs) > 0 {
		adj := map[string][]string{}
		for _, e := range inst.GraphSnapshot.Edges {
			adj[e.Source] = append(adj[e.Source], e.Target)
		}
		reachable := map[string]bool{}
		queue := make([]string, 0, len(inputs))
		for _, in := range inputs {
			if !reachable[in.ID] {
				reachable[in.ID] = true
				queue = append(queue, in.ID)
			}
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, next := range adj[cur] {
				if !reachable[next] {
					reachable[next] = true
					queue = append(queue, next)
				}
			}
		}
		kept := make([]domain.WorkflowNode, 0, len(nodes))
		for _, n := range nodes {
			if reachable[n.ID] {
				kept = append(kept, n)
			}
		}
		nodes = kept
	}
	refs := make([]ports.InferNodeRef, 0, len(nodes))
	for _, n := range nodes {
		lp, _ := NodeParamsOf[domain.LabelDetectParams](n)
		algorithmID := lp.AlgorithmID
		modelID := lp.ModelID
		if ov, ok := inst.AlgorithmOverrides[n.ID]; ok && ov != "" {
			algorithmID = ov
		}
		if a, ok := algorithms[algorithmID]; ok && !a.Enabled {
			continue
		}
		if modelID == "" {
			if a, ok := algorithms[lp.AlgorithmID]; ok {
				modelID = a.ModelID
				if ov, ok := inst.ModelOverrides[a.ID]; ok {
					modelID = ov
				}
			}
		}
		if ov, ok := inst.ModelOverrides[n.ID]; ok {
			modelID = ov
		}
		if ov, ok := inst.AlgorithmOverrides[n.ID]; ok {
			if a, ok2 := algorithms[ov]; ok2 {
				algorithmID = ov
				modelID = a.ModelID
			}
		}
		labels := effectiveInferLabels(n, inst.ActiveLabels)
		if len(labels) == 0 {
			labels = []string{noLabelRequested}
		}
		refs = append(refs, ports.InferNodeRef{
			NodeID:      n.ID,
			AlgorithmID: algorithmID,
			ModelID:     modelID,
			Labels:      labels,
		})
	}
	// 标签已按检测节点配置（任务标签只能收窄）算好，规划器不再用任务标签覆盖。
	return p.Planner.Plan(refs, nil, inst.ModelOverrides)
}

// Scheduler 多实例调度。逐帧处理走 RuleGo 规则链，不绕开。
type Scheduler struct {
	mu        sync.RWMutex
	instances map[string]*domain.WorkflowInstance
	runner    *RuleChainRunner
	trackers  map[string]*alarm.ConsecutiveTracker
}

func NewScheduler() *Scheduler {
	return &Scheduler{
		instances: map[string]*domain.WorkflowInstance{},
		runner:    NewRuleChainRunner(),
		trackers:  map[string]*alarm.ConsecutiveTracker{},
	}
}

func (s *Scheduler) Runner() *RuleChainRunner { return s.runner }

func (s *Scheduler) Register(inst *domain.WorkflowInstance) {
	cp := *inst
	s.mu.Lock()
	defer s.mu.Unlock()
	s.instances[inst.ID] = &cp
	s.trackers[inst.ID] = alarm.NewConsecutiveTracker()
}

func (s *Scheduler) Unregister(id string) {
	s.mu.Lock()
	delete(s.instances, id)
	delete(s.trackers, id)
	s.mu.Unlock()
	s.runner.Unregister(id)
}

func (s *Scheduler) Get(id string) (*domain.WorkflowInstance, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	inst, ok := s.instances[id]
	if !ok {
		return nil, false
	}
	cp := *inst
	return &cp, true
}

func (s *Scheduler) ListRunning() []*domain.WorkflowInstance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*domain.WorkflowInstance, 0)
	for _, inst := range s.instances {
		if inst.Status == domain.InstanceRunning {
			cp := *inst
			out = append(out, &cp)
		}
	}
	return out
}

func (s *Scheduler) Update(inst *domain.WorkflowInstance) {
	cp := *inst
	s.mu.Lock()
	s.instances[inst.ID] = &cp
	s.mu.Unlock()
}

// Process 通过 RuleGo 规则链处理一帧。
func (s *Scheduler) Process(in ProcessFrameInput) (domain.FrameResult, error) {
	if in.Instance == nil {
		return domain.FrameResult{}, fmt.Errorf("nil instance")
	}
	res, _, err := s.runner.Process(in)
	return res, err
}

// ProcessWithTrace 同 Process，额外返回 RuleGo 执行轨迹（测试用）。
func (s *Scheduler) ProcessWithTrace(in ProcessFrameInput) (domain.FrameResult, FramePayload, error) {
	return s.runner.Process(in)
}

// NewInstanceID 生成实例 ID。
func NewInstanceID() string { return uuid.NewString() }

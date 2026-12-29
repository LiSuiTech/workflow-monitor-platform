package engine

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/rulego/rulego/api/types"

	"workflow-monitor-platform/pkg/alarm"
	"workflow-monitor-platform/pkg/domain"
)

// RuleChainRunner 把已发布/实例快照 workflow 放到 RuleGo 规则链上逐帧执行。
// FrameProcessor 仅作为组件内部可复用的规则实现参考，运行时不得绕开本 Runner。
type RuleChainRunner struct {
	mu      sync.Mutex
	engines map[string]types.RuleEngine // instanceID -> engine
	graphs  map[string]string           // instanceID -> graph fingerprint
}

func NewRuleChainRunner() *RuleChainRunner {
	return &RuleChainRunner{
		engines: map[string]types.RuleEngine{},
		graphs:  map[string]string{},
	}
}

func graphFingerprint(g domain.WorkflowGraph) string {
	b, _ := json.Marshal(g)
	return string(b)
}

func (r *RuleChainRunner) ensure(inst *domain.WorkflowInstance) (types.RuleEngine, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fp := graphFingerprint(inst.GraphSnapshot)
	if eng, ok := r.engines[inst.ID]; ok && r.graphs[inst.ID] == fp {
		return eng, nil
	}
	if old, ok := r.engines[inst.ID]; ok {
		old.Stop()
	}
	wf := domain.Workflow{
		ID:    inst.WorkflowID,
		Name:  inst.Name,
		Graph: inst.GraphSnapshot,
	}
	if wf.ID == "" {
		wf.ID = inst.ID
	}
	eng, err := CompileRuleEngine(wf)
	if err != nil {
		return nil, err
	}
	r.engines[inst.ID] = eng
	r.graphs[inst.ID] = fp
	return eng, nil
}

// Unregister 释放实例对应的规则引擎。
func (r *RuleChainRunner) Unregister(instanceID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if eng, ok := r.engines[instanceID]; ok {
		eng.Stop()
		delete(r.engines, instanceID)
		delete(r.graphs, instanceID)
	}
	ClearTracker(instanceID)
	ClearServerNodeState(instanceID)
}

// Process 通过 RuleGo 规则链处理一帧。返回结果中 ViaRuleGo/ExecPath 可证明走了规则链。
func (r *RuleChainRunner) Process(in ProcessFrameInput) (domain.FrameResult, FramePayload, error) {
	empty := domain.FrameResult{}
	if in.Instance == nil {
		return empty, FramePayload{}, fmt.Errorf("nil instance")
	}
	inst := in.Instance
	eng, err := r.ensure(inst)
	if err != nil {
		return empty, FramePayload{}, err
	}

	ts := in.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	hosts, services := monitorScopeFromGraph(inst.GraphSnapshot)
	if len(in.MonitorHosts) > 0 {
		hosts = in.MonitorHosts
	}
	if len(in.MonitorServices) > 0 {
		services = in.MonitorServices
	}
	// 先按流程配置限定识别标签和阈值，直播框、实时检测和告警都来自这里的结果。
	rawDetections := FilterByWorkflowConfig(inst.GraphSnapshot, inst.ActiveLabels, in.RawDetections)
	payload := FramePayload{
		InstanceID:        inst.ID,
		WorkflowID:        inst.WorkflowID,
		DeviceID:          in.DeviceID,
		FrameID:           in.FrameID,
		TimestampMs:       ts.UnixMilli(),
		FrameWidth:        in.FrameWidth,
		FrameHeight:       in.FrameHeight,
		FrameDisplayMode:  in.FrameDisplayMode,
		RawDetections:     append([]domain.Detection(nil), rawDetections...),
		Detections:        append([]domain.Detection(nil), rawDetections...),
		Alarms:            nil,
		ROIOpen:           inst.ROIState != nil && inst.ROIState.Open,
		ScopeOpen:         inst.ScopeOpen,
		MappingOK:         true,
		ROIState:          inst.ROIState,
		DefaultThresholds: in.DefaultThresholds,
		AlgorithmDefaults: in.AlgorithmDefaults,
		ModelDefaults: in.ModelDefaults,
		MonitorHosts:      hosts,
		MonitorServices:   services,
		ViaRuleGo:         false,
		ExecPath:          nil,
	}
	if len(in.Metadata) > 0 {
		payload.Metadata = map[string]any{}
		for k, v := range in.Metadata {
			payload.Metadata[k] = v
		}
	}
	raw, _ := json.Marshal(payload)
	msg := types.NewMsg(0, "WM_FRAME", types.JSON, types.NewMetadata(), string(raw))

	var (
		finalMsg types.RuleMsg
		finalErr error
		done     = make(chan struct{})
		once     sync.Once
	)
	eng.OnMsgAndWait(msg, types.WithOnEnd(func(_ types.RuleContext, m types.RuleMsg, err error, _ string) {
		once.Do(func() {
			finalMsg = m
			finalErr = err
			close(done)
		})
	}))
	<-done
	if finalErr != nil {
		return empty, FramePayload{}, finalErr
	}

	outPayload, err := decodePayload(finalMsg)
	if err != nil {
		return empty, FramePayload{}, fmt.Errorf("decode rulego result: %w", err)
	}
	if !outPayload.ViaRuleGo || len(outPayload.ExecPath) == 0 {
		return empty, outPayload, fmt.Errorf("frame did not pass through RuleGo components")
	}

	// 强制告警策略：不论图中是否还有 alarm_gate 节点，都只在范围打开且命中时告警，并在保存前按冷却过滤。
	now := time.UnixMilli(outPayload.TimestampMs).UTC()
	if outPayload.TimestampMs == 0 {
		now = time.Now().UTC()
	}
	gate := alarm.Evaluate(alarm.GateInput{
		InstanceID:      outPayload.InstanceID,
		WorkflowID:      outPayload.WorkflowID,
		DeviceID:        outPayload.DeviceID,
		// 尚未返回复判结果的目标仍用于展示（预览画框），但不参与告警。
			Detections:      FilterVLMPendingForAlarm(outPayload.Detections),
		ROIOpen:         outPayload.ROIOpen,
		ScopeOpen:       outPayload.ScopeOpen,
		ROIBox:          outPayload.ROIBox,
		ROIPolygon:      outPayload.ROIPolygon,
		MappingOK:       outPayload.MappingOK,
		MonitorHosts:    outPayload.MonitorHosts,
		MonitorServices: outPayload.MonitorServices,
		Now:             now,
	})
	cooldownSec := ResolveAlarmCooldown(inst.GraphSnapshot)
	outPayload.Alarms = cooldownFor(inst.ID).Filter(inst.ID, outPayload.DeviceID, gate.Alarms, cooldownSec, now)
	appendPath(&outPayload, "wm/alarm_policy")

	res := domain.FrameResult{
		InstanceID:   inst.ID,
		FrameID:      in.FrameID,
		TimestampMs:  outPayload.TimestampMs,
		Detections:   outPayload.Detections,
		Alarms:       outPayload.Alarms,
		ROIOpen:      outPayload.ROIOpen,
		ScopeOpen:    outPayload.ScopeOpen,
		MappingOK:    outPayload.MappingOK,
		MappingError: outPayload.MappingError,
	}
	return res, outPayload, nil
}

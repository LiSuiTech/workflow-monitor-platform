package engine

import (
	"encoding/json"
	"errors"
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

	// 规则链可能有多个叶子分支：收集全部 OnEnd 回调，在 OnMsgAndWait 返回后统一合并。
	// RuleGo 中各分支 OnEnd 回调在 childDone 之前同步执行完，因此 OnMsgAndWait 返回后回调已全部结束。
	type endOutcome struct {
		msg types.RuleMsg
		err error
	}
	var (
		cbMu     sync.Mutex
		outcomes []endOutcome
	)
	eng.OnMsgAndWait(msg, types.WithOnEnd(func(_ types.RuleContext, m types.RuleMsg, err error, _ string) {
		cbMu.Lock()
		outcomes = append(outcomes, endOutcome{msg: m, err: err})
		cbMu.Unlock()
	}))
	cbMu.Lock()
	collected := append([]endOutcome(nil), outcomes...)
	cbMu.Unlock()
	if len(collected) == 0 {
		return empty, FramePayload{}, fmt.Errorf("rulego execution finished without end callback")
	}

	payloads := make([]FramePayload, 0, len(collected))
	branchErrs := make([]error, 0)
	for _, oc := range collected {
		if oc.err != nil {
			branchErrs = append(branchErrs, oc.err)
			continue
		}
		p, derr := decodePayload(oc.msg)
		if derr != nil {
			branchErrs = append(branchErrs, fmt.Errorf("decode rulego result: %w", derr))
			continue
		}
		payloads = append(payloads, p)
	}
	if len(payloads) == 0 {
		return empty, FramePayload{}, errors.Join(branchErrs...)
	}
	outPayload := mergeBranchPayloads(payloads)
	if !outPayload.ViaRuleGo || len(outPayload.ExecPath) == 0 {
		return empty, outPayload, fmt.Errorf("frame did not pass through RuleGo components")
	}
	if len(branchErrs) > 0 {
		// 部分分支失败时仍保留成功分支的检测/告警：分支错误记录到 metadata，不返回顶层 error 中断后续推送。
		errTexts := make([]string, 0, len(branchErrs))
		for _, e := range branchErrs {
			errTexts = append(errTexts, e.Error())
		}
		ensureMeta(&outPayload)["rule_branch_errors"] = errTexts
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

// mergeBranchPayloads 合并多分支终态载荷：Detections/Alarms 合并去重，ExecPath 按序合并去重，Metadata 合并。
func mergeBranchPayloads(payloads []FramePayload) FramePayload {
	// 以 annotated_stream 汇点收尾的是标注直播旁路，其 Detections 是旁路分叉处的未过滤结果，
	// 主链路有其它终态分支时不把旁路载荷当主基准或混入旁路 Detections；若全是直播旁路（纯推流图）则照常返回。
	detPayloads := make([]FramePayload, 0, len(payloads))
	for _, p := range payloads {
		if len(p.ExecPath) > 0 && p.ExecPath[len(p.ExecPath)-1] == "wm/annotated_stream" {
			continue
		}
		detPayloads = append(detPayloads, p)
	}
	if len(detPayloads) == 0 {
		detPayloads = payloads
	}

	out := detPayloads[0]
	out.Detections = append([]domain.Detection(nil), out.Detections...)
	out.Alarms = append([]domain.AlarmEvent(nil), out.Alarms...)
	meta := make(map[string]any, len(out.Metadata))
	for k, v := range out.Metadata {
		meta[k] = v
	}
	out.Metadata = meta

	execPath := append([]string(nil), detPayloads[0].ExecPath...)
	viaRuleGo := out.ViaRuleGo
	mappingOK, mappingErr := out.MappingOK, out.MappingError
	for i := 1; i < len(detPayloads); i++ {
		p := detPayloads[i]
		out.Detections = append(out.Detections, p.Detections...)
		out.Alarms = append(out.Alarms, p.Alarms...)
		if !p.MappingOK {
			mappingOK = false
			if mappingErr == "" {
				mappingErr = p.MappingError
			}
		}
	}
	// ExecPath、Metadata、ViaRuleGo 覆盖全部成功分支（含直播旁路），证明各分支均走过规则链。
	for _, p := range payloads {
		execPath = append(execPath, p.ExecPath...)
		viaRuleGo = viaRuleGo || p.ViaRuleGo
		for k, v := range p.Metadata {
			if _, exists := out.Metadata[k]; !exists {
				out.Metadata[k] = v
			}
		}
	}
	out.ExecPath = dedupStrings(execPath)
	out.ViaRuleGo = viaRuleGo
	out.MappingOK = mappingOK
	out.MappingError = mappingErr
	out.Detections = dedupDetections(out.Detections)
	out.Alarms = dedupAlarms(out.Alarms)
	return out
}

func dedupStrings(in []string) []string {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func dedupDetections(in []domain.Detection) []domain.Detection {
	if len(in) < 2 {
		return in
	}
	seen := map[string]bool{}
	out := make([]domain.Detection, 0, len(in))
	for _, d := range in {
		b, _ := json.Marshal(d)
		key := string(b)
		if !seen[key] {
			seen[key] = true
			out = append(out, d)
		}
	}
	return out
}

func dedupAlarms(in []domain.AlarmEvent) []domain.AlarmEvent {
	if len(in) < 2 {
		return in
	}
	seen := map[string]bool{}
	out := make([]domain.AlarmEvent, 0, len(in))
	for _, a := range in {
		keyAlarm := a
		keyAlarm.ID = "" // 同一目标不同分支生成的告警 ID 不同，按业务字段去重、保留首个 ID
		b, _ := json.Marshal(keyAlarm)
		key := string(b)
		if !seen[key] {
			seen[key] = true
			out = append(out, a)
		}
	}
	return out
}

package biz

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
)

// applyGraphDefaults 按流程快照里的 ROI / 监控范围节点初始化实例的告警开关默认值。
func applyGraphDefaults(inst *domain.WorkflowInstance, graph domain.WorkflowGraph, now time.Time) {
	for _, n := range graph.Nodes {
		if n.Type != domain.NodeROI {
			continue
		}
		p, err := engine.NodeParamsOf[domain.ROIParams](n)
		if err != nil {
			continue
		}
		if p.Source == "camera_fixed" && p.DefaultOpen {
			inst.ROIState = &domain.ROIRuntimeState{
				Open: true, Source: "camera_fixed", Polygon: p.Polygon, Box: p.Box,
				AspectRatio: p.AspectRatio, DisplayMode: p.DisplayMode, UpdatedAt: now,
			}
		}
		if p.Source == "" && p.DefaultOpen {
			inst.ROIState = &domain.ROIRuntimeState{
				Open: true, Source: "camera_fixed", Polygon: p.Polygon, Box: p.Box, UpdatedAt: now,
			}
		}
	}
	for _, n2 := range graph.Nodes {
		if n2.Type == domain.NodeMonitorScope {
			mp, _ := engine.NodeParamsOf[domain.MonitorScopeParams](n2)
			inst.ScopeOpen = mp.DefaultOpen
		}
	}
}

// resolveDevices 未显式指定设备时，使用流程「绑定设备」中启用的设备组合。
func (uc *RuntimeUsecase) resolveDevices(ctx context.Context, wfID string, deviceIDs []string) ([]string, error) {
	resolved := []string{}
	seen := map[string]bool{}
	for _, id := range deviceIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		// 仅当设备库可用且明确查不到时拒绝；保持对历史数据的兼容。
		if devs, lerr := uc.store.ListDevices(ctx); lerr == nil && len(devs) > 0 {
			found := false
			for _, d := range devs {
				if d.ID == id {
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("设备 %s 不存在", id)
			}
		}
		seen[id] = true
		resolved = append(resolved, id)
	}
	if len(resolved) == 0 {
		bindings, berr := uc.store.ListWorkflowBindings(ctx, wfID)
		if berr != nil {
			return nil, berr
		}
		for _, b := range bindings {
			if b.Enabled && b.DeviceID != "" && !seen[b.DeviceID] {
				seen[b.DeviceID] = true
				resolved = append(resolved, b.DeviceID)
			}
		}
	}
	return resolved, nil
}

func (uc *RuntimeUsecase) disabledDeviceReason(ctx context.Context, deviceIDs []string) (string, error) {
	if len(deviceIDs) == 0 {
		return "", nil
	}
	devs, err := uc.store.ListDevices(ctx)
	if err != nil {
		return "", err
	}
	byID := map[string]domain.Device{}
	for _, d := range devs {
		byID[d.ID] = d
	}
	for _, id := range deviceIDs {
		d, ok := byID[id]
		if ok && !d.Enabled {
			name := d.Name
			if name == "" {
				name = id
			}
			return "设备「" + name + "」已停用，无法启动任务", nil
		}
	}
	return "", nil
}

// StopInstancesUsingDisabledDevices 在运行时启动时，把设备已停用但仍标记为运行中的任务停掉，不重新拉流。
func (uc *RuntimeUsecase) StopInstancesUsingDisabledDevices(ctx context.Context) error {
	items, err := uc.store.ListInstances(ctx)
	if err != nil {
		return err
	}
	for i := range items {
		inst := items[i]
		if inst.Status != domain.InstanceRunning {
			continue
		}
		reason, err := uc.disabledDeviceReason(ctx, inst.DeviceIDs)
		if err != nil {
			return err
		}
		if reason == "" {
			continue
		}
		if _, err := uc.StopInstance(ctx, inst.ID); err != nil {
			return err
		}
	}
	return nil
}

// CreateInstance 新建任务。autoStart 为 true 时创建后立即启动（与原有行为一致）；
// 为 false 时仅保存为 stopped 状态，不拉流、不推理。
func (uc *RuntimeUsecase) CreateInstance(ctx context.Context, workflowID string, deviceIDs []string, name string, autoStart bool) (*domain.WorkflowInstance, error) {
	if strings.TrimSpace(workflowID) == "" {
		return nil, fmt.Errorf("请选择流程")
	}
	wfID, wfVer, graph, err := uc.resolvePublished(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	resolvedDevices, err := uc.resolveDevices(ctx, wfID, deviceIDs)
	if err != nil {
		return nil, err
	}
	if autoStart {
		if reason, derr := uc.disabledDeviceReason(ctx, resolvedDevices); derr != nil {
			return nil, derr
		} else if reason != "" {
			return nil, fmt.Errorf("%s", reason)
		}
	}
	now := time.Now().UTC()
	inst := &domain.WorkflowInstance{
		ID:            uuid.NewString(),
		WorkflowID:    wfID,
		WorkflowVer:   wfVer,
		Name:          name,
		Status:        domain.InstanceRunning,
		DeviceIDs:     resolvedDevices,
		ActiveLabels:  nil,
		GraphSnapshot: cloneGraph(graph),
		CreatedAt:     now,
		UpdatedAt:     now,
		ScopeOpen:     false,
	}
	applyGraphDefaults(inst, graph, now)
	if !autoStart {
		inst.Status = domain.InstanceStopped
		if err := uc.store.SaveInstance(ctx, inst); err != nil {
			return nil, err
		}
		return inst, nil
	}
	inst.StartedAt = &now
	if err := uc.store.SaveInstance(ctx, inst); err != nil {
		return nil, err
	}
	_ = uc.state.PutInstanceState(ctx, inst)
	uc.scheduler.Register(inst)
	if err := uc.startWorkers(inst); err != nil {
		uc.stopWorkers(inst.ID)
		inst.Status = domain.InstanceFailed
		inst.UpdatedAt = time.Now().UTC()
		_ = uc.store.SaveInstance(ctx, inst)
		_ = uc.state.DeleteInstanceState(ctx, inst.ID)
		uc.scheduler.Unregister(inst.ID)
		return nil, err
	}
	return inst, nil
}

// InstanceUpdate 编辑任务的可选字段（nil 表示不修改）。
type InstanceUpdate struct {
	Name       *string
	WorkflowID *string
	DeviceIDs  *[]string
}

func editableStatus(st domain.InstanceStatus) bool {
	return st == domain.InstanceStopped || st == domain.InstanceFailed || st == domain.InstanceCreated
}

// UpdateInstance 编辑已停止/失败的任务：名称、流程（同步最新已发布版本与快照）、绑定设备。
func (uc *RuntimeUsecase) UpdateInstance(ctx context.Context, id string, upd InstanceUpdate) (*domain.WorkflowInstance, error) {
	inst, err := uc.store.GetInstance(ctx, id)
	if err != nil {
		return nil, err
	}
	if inst.Status == domain.InstanceRunning {
		return nil, fmt.Errorf("请先停止任务后再编辑")
	}
	if !editableStatus(inst.Status) {
		return nil, fmt.Errorf("当前状态 %s 不允许编辑", inst.Status)
	}
	if upd.Name != nil {
		inst.Name = strings.TrimSpace(*upd.Name)
	}
	workflowChanged := false
	if upd.WorkflowID != nil && strings.TrimSpace(*upd.WorkflowID) != "" {
		wfID, wfVer, graph, err := uc.resolvePublished(ctx, strings.TrimSpace(*upd.WorkflowID))
		if err != nil {
			return nil, err
		}
		workflowChanged = wfID != inst.WorkflowID
		inst.WorkflowID = wfID
		inst.WorkflowVer = wfVer
		inst.GraphSnapshot = cloneGraph(graph)
		if workflowChanged {
			inst.ROIState = nil
			inst.ScopeOpen = false
			inst.ModelOverrides = nil
			inst.AlgorithmOverrides = nil
			inst.ActiveLabels = nil
			applyGraphDefaults(inst, graph, time.Now().UTC())
		}
	}
	if upd.DeviceIDs != nil {
		devs, err := uc.resolveDevices(ctx, inst.WorkflowID, *upd.DeviceIDs)
		if err != nil {
			return nil, err
		}
		inst.DeviceIDs = devs
	} else if workflowChanged {
		devs, err := uc.resolveDevices(ctx, inst.WorkflowID, nil)
		if err != nil {
			return nil, err
		}
		inst.DeviceIDs = devs
	}
	inst.UpdatedAt = time.Now().UTC()
	if err := uc.store.SaveInstance(ctx, inst); err != nil {
		return nil, err
	}
	_ = uc.state.DeleteInstanceState(ctx, id)
	return inst, nil
}

// RestartInstance 原地重新启动已停止/失败的任务，复用原记录 ID。
func (uc *RuntimeUsecase) RestartInstance(ctx context.Context, id string) (*domain.WorkflowInstance, error) {
	inst, err := uc.store.GetInstance(ctx, id)
	if err != nil {
		return nil, err
	}
	if inst.Status == domain.InstanceRunning {
		return nil, fmt.Errorf("任务已在运行中")
	}
	if !editableStatus(inst.Status) {
		return nil, fmt.Errorf("当前状态 %s 不允许启动", inst.Status)
	}
	wfID, wfVer, graph, err := uc.resolvePublished(ctx, inst.WorkflowID)
	if err != nil {
		return nil, err
	}
	graphChanged := wfVer != inst.WorkflowVer
	inst.WorkflowID = wfID
	inst.WorkflowVer = wfVer
	inst.GraphSnapshot = cloneGraph(graph)
	if len(inst.DeviceIDs) == 0 {
		devs, derr := uc.resolveDevices(ctx, wfID, nil)
		if derr != nil {
			return nil, derr
		}
		inst.DeviceIDs = devs
	}
	if reason, derr := uc.disabledDeviceReason(ctx, inst.DeviceIDs); derr != nil {
		return nil, derr
	} else if reason != "" {
		return nil, fmt.Errorf("%s", reason)
	}
	now := time.Now().UTC()
	if inst.StartedAt == nil || (graphChanged && inst.ROIState == nil) {
		applyGraphDefaults(inst, graph, now)
	}
	inst.Status = domain.InstanceRunning
	inst.StartedAt = &now
	inst.StoppedAt = nil
	inst.UpdatedAt = now
	if err := uc.store.SaveInstance(ctx, inst); err != nil {
		return nil, err
	}
	_ = uc.state.PutInstanceState(ctx, inst)
	uc.scheduler.Register(inst)
	if err := uc.startWorkers(inst); err != nil {
		uc.stopWorkers(inst.ID)
		inst.Status = domain.InstanceFailed
		inst.UpdatedAt = time.Now().UTC()
		_ = uc.store.SaveInstance(ctx, inst)
		_ = uc.state.DeleteInstanceState(ctx, inst.ID)
		uc.scheduler.Unregister(inst.ID)
		return nil, err
	}
	return inst, nil
}

// DeleteInstance 删除已停止/失败的任务记录，并清理 Redis 运行态；历史告警记录保留。
func (uc *RuntimeUsecase) DeleteInstance(ctx context.Context, id string) error {
	inst, err := uc.store.GetInstance(ctx, id)
	if err != nil {
		return err
	}
	if inst.Status == domain.InstanceRunning {
		return fmt.Errorf("请先停止任务后再删除")
	}
	uc.stopWorkers(id)
	uc.scheduler.Unregister(id)
	if err := uc.store.DeleteInstance(ctx, id); err != nil {
		return err
	}
	_ = uc.state.DeleteInstanceState(ctx, id)
	return nil
}

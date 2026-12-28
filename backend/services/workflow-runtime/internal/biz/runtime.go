package biz

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
	"workflow-monitor-platform/pkg/nodes/merge"
	"workflow-monitor-platform/pkg/roi"
	"workflow-monitor-platform/pkg/storage"
)

// RuntimeUsecase P6/P7 + N4/N5/N10 运行时控制与调度。
type RuntimeUsecase struct {
	store     storage.Store
	state     storage.RuntimeState
	scheduler *engine.Scheduler
	processor *engine.FrameProcessor

	adapters   RuntimeAdapters
	workerCtx  context.Context
	cancel     context.CancelFunc
	workerMu   sync.Mutex
	workers    map[string]*instanceWorker
	frameLocks map[string]*sync.Mutex
	mergers    map[string]*merge.Merger
	live       *liveHub
}

func NewRuntimeUsecase(store storage.Store, state storage.RuntimeState) *RuntimeUsecase {
	ctx, cancel := context.WithCancel(context.Background())
	return &RuntimeUsecase{
		store: store, state: state, scheduler: engine.NewScheduler(), processor: engine.NewFrameProcessor(),
		workerCtx: ctx, cancel: cancel, workers: map[string]*instanceWorker{},
		frameLocks: map[string]*sync.Mutex{}, mergers: map[string]*merge.Merger{}, live: newLiveHub(),
	}
}

func (uc *RuntimeUsecase) Scheduler() *engine.Scheduler { return uc.scheduler }

func (uc *RuntimeUsecase) resolvePublished(ctx context.Context, workflowID string) (id string, ver int, graph domain.WorkflowGraph, err error) {
	if v, e := uc.store.GetLatestPublishedVersion(ctx, workflowID); e == nil && v != nil {
		return v.WorkflowID, v.Version, v.Graph, nil
	}
	wf, e := uc.store.GetWorkflow(ctx, workflowID)
	if e != nil {
		return "", 0, domain.WorkflowGraph{}, e
	}
	if wf.Status != domain.WorkflowPublished {
		return "", 0, domain.WorkflowGraph{}, fmt.Errorf("workflow %s is not published", workflowID)
	}
	return wf.ID, wf.Version, wf.Graph, nil
}

// StartInstance 从已发布 workflow 版本快照创建并启动实例。
func (uc *RuntimeUsecase) StartInstance(ctx context.Context, workflowID string, deviceIDs []string, name string) (*domain.WorkflowInstance, error) {
	wfID, wfVer, graph, err := uc.resolvePublished(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	resolvedDevices := append([]string(nil), deviceIDs...)
	if len(resolvedDevices) == 0 {
		bindings, berr := uc.store.ListWorkflowBindings(ctx, wfID)
		if berr != nil {
			return nil, berr
		}
		for _, b := range bindings {
			if b.Enabled && b.DeviceID != "" {
				resolvedDevices = append(resolvedDevices, b.DeviceID)
			}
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
		StartedAt:     &now,
		ScopeOpen:     false,
	}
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
		uc.scheduler.Unregister(inst.ID)
		return nil, err
	}
	return inst, nil
}

func (uc *RuntimeUsecase) StopInstance(ctx context.Context, id string) (*domain.WorkflowInstance, error) {
	uc.stopWorkers(id)
	inst, err := uc.store.GetInstance(ctx, id)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	inst.Status = domain.InstanceStopped
	inst.StoppedAt = &now
	inst.UpdatedAt = now
	if err := uc.store.SaveInstance(ctx, inst); err != nil {
		return nil, err
	}
	_ = uc.state.PutInstanceState(ctx, inst)
	_ = uc.state.DeleteInstanceState(ctx, id)
	uc.scheduler.Unregister(id)
	return inst, nil
}

func (uc *RuntimeUsecase) ListInstances(ctx context.Context) ([]domain.WorkflowInstance, error) {
	return uc.store.ListInstances(ctx)
}

func (uc *RuntimeUsecase) GetInstance(ctx context.Context, id string) (*domain.WorkflowInstance, error) {
	if inst, err := uc.state.GetInstanceState(ctx, id); err == nil {
		return inst, nil
	}
	return uc.store.GetInstance(ctx, id)
}

func (uc *RuntimeUsecase) ListAlarms(ctx context.Context, instanceID string, limit int) ([]domain.AlarmEvent, error) {
	return uc.store.ListAlarms(ctx, instanceID, limit)
}

// SetLabels P6：运行时设置检测标签/监控项。不设置阈值。
func (uc *RuntimeUsecase) SetLabels(ctx context.Context, instanceID string, labels []string) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	inst.ActiveLabels = append([]string(nil), labels...)
	inst.UpdatedAt = time.Now().UTC()
	if err := uc.persist(ctx, inst); err != nil {
		return err
	}
	return uc.state.SetLabels(ctx, instanceID, labels)
}

func (uc *RuntimeUsecase) OpenROI(ctx context.Context, instanceID string, req roi.OpenRequest, source string) (*domain.ROIRuntimeState, error) {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if source == "" {
		source = "drone_open"
	}
	if req.Box.Width <= 0 && req.Box.Height <= 0 && len(req.Polygon) == 0 {
		return nil, fmt.Errorf("roi box or polygon required")
	}
	st := &domain.ROIRuntimeState{
		Open: true, Source: source, Polygon: req.Polygon,
		AspectRatio: req.AspectRatio, DisplayMode: req.DisplayMode,
		RefWidth: req.RefWidth, RefHeight: req.RefHeight, UpdatedAt: time.Now().UTC(),
	}
	if req.Box.Width > 0 && req.Box.Height > 0 {
		b := req.Box
		st.Box = &b
	}
	inst.ROIState = st
	inst.UpdatedAt = st.UpdatedAt
	if err := uc.persist(ctx, inst); err != nil {
		return nil, err
	}
	_ = uc.state.SetROI(ctx, instanceID, st)
	engine.ClearAlarmCooldown(instanceID)
	return st, nil
}

func (uc *RuntimeUsecase) CloseROI(ctx context.Context, instanceID string) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if inst.ROIState == nil {
		inst.ROIState = &domain.ROIRuntimeState{Open: false, UpdatedAt: now}
	} else {
		inst.ROIState.Open = false
		inst.ROIState.UpdatedAt = now
	}
	inst.UpdatedAt = now
	if err := uc.persist(ctx, inst); err != nil {
		return err
	}
	engine.ClearAlarmCooldown(instanceID)
	return uc.state.SetROI(ctx, instanceID, inst.ROIState)
}

func (uc *RuntimeUsecase) SetScope(ctx context.Context, instanceID string, open bool) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	inst.ScopeOpen = open
	inst.UpdatedAt = time.Now().UTC()
	if err := uc.persist(ctx, inst); err != nil {
		return err
	}
	return uc.state.SetScopeOpen(ctx, instanceID, open)
}

func (uc *RuntimeUsecase) SwitchWorkflow(ctx context.Context, instanceID, workflowID string) (*domain.WorkflowInstance, error) {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	wfID, wfVer, graph, err := uc.resolvePublished(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	inst.WorkflowID = wfID
	inst.WorkflowVer = wfVer
	inst.GraphSnapshot = cloneGraph(graph)
	inst.UpdatedAt = time.Now().UTC()
	if err := uc.persist(ctx, inst); err != nil {
		return nil, err
	}
	uc.stopWorkers(instanceID)
	if err := uc.startWorkers(inst); err != nil {
		return nil, err
	}
	return inst, nil
}

func (uc *RuntimeUsecase) SwitchModel(ctx context.Context, instanceID, targetID, modelID string) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	if _, err := uc.store.GetModel(ctx, modelID); err != nil {
		return err
	}
	if inst.ModelOverrides == nil {
		inst.ModelOverrides = map[string]string{}
	}
	inst.ModelOverrides[targetID] = modelID
	inst.UpdatedAt = time.Now().UTC()
	if err := uc.persist(ctx, inst); err != nil {
		return err
	}
	return uc.state.SetModelOverrides(ctx, instanceID, inst.ModelOverrides)
}

func (uc *RuntimeUsecase) SwitchAlgorithm(ctx context.Context, instanceID, nodeID, algorithmID string) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	if _, err := uc.store.GetAlgorithm(ctx, algorithmID); err != nil {
		return err
	}
	if inst.AlgorithmOverrides == nil {
		inst.AlgorithmOverrides = map[string]string{}
	}
	inst.AlgorithmOverrides[nodeID] = algorithmID
	inst.UpdatedAt = time.Now().UTC()
	return uc.persist(ctx, inst)
}

// IngestDetections 供测试与对接：注入一帧检测结果，走 RuleGo 规则链（阈值/ROI/告警门控）。
func (uc *RuntimeUsecase) IngestDetections(ctx context.Context, instanceID, deviceID string, frameW, frameH int, dets []domain.Detection) (domain.FrameResult, error) {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return domain.FrameResult{}, err
	}
	defaults := map[string]float64{}
	algs, _ := uc.store.ListAlgorithms(ctx)
	for _, a := range algs {
		for k, v := range a.DefaultThresholds {
			defaults[k] = v
		}
	}
	models, _ := uc.store.ListModels(ctx)
	for _, m := range models {
		for k, v := range m.DefaultThresholds {
			if _, ok := defaults[k]; !ok {
				defaults[k] = v
			}
		}
	}
	res, err := uc.scheduler.Process(engine.ProcessFrameInput{
		Instance:          inst,
		DeviceID:          deviceID,
		FrameID:           uuid.NewString(),
		Timestamp:         time.Now().UTC(),
		FrameWidth:        frameW,
		FrameHeight:       frameH,
		RawDetections:     dets,
		DefaultThresholds: defaults,
	})
	if err != nil {
		return res, err
	}
	for i := range res.Alarms {
		_ = uc.store.SaveAlarm(ctx, &res.Alarms[i])
	}
	// 注入检测的告警同样写入持久化告警记录表（无视频帧，故没有抓拍图）。
	uc.recordAlarms(ctx, inst, res.Alarms, res.Detections)
	return res, nil
}

func (uc *RuntimeUsecase) mustRunning(ctx context.Context, id string) (*domain.WorkflowInstance, error) {
	inst, err := uc.GetInstance(ctx, id)
	if err != nil {
		return nil, err
	}
	if inst.Status != domain.InstanceRunning {
		return nil, fmt.Errorf("instance %s is not running", id)
	}
	uc.scheduler.Update(inst)
	return inst, nil
}

func (uc *RuntimeUsecase) persist(ctx context.Context, inst *domain.WorkflowInstance) error {
	if err := uc.store.SaveInstance(ctx, inst); err != nil {
		return err
	}
	_ = uc.state.PutInstanceState(ctx, inst)
	uc.scheduler.Update(inst)
	return nil
}

func cloneGraph(g domain.WorkflowGraph) domain.WorkflowGraph {
	nodes := make([]domain.WorkflowNode, len(g.Nodes))
	copy(nodes, g.Nodes)
	for i := range nodes {
		if nodes[i].Params != nil {
			cp := map[string]any{}
			for k, v := range nodes[i].Params {
				cp[k] = v
			}
			nodes[i].Params = cp
		}
	}
	edges := make([]domain.WorkflowEdge, len(g.Edges))
	copy(edges, g.Edges)
	return domain.WorkflowGraph{Nodes: nodes, Edges: edges}
}

package biz

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	// reloadLocks serializes stopping/starting an instance's workers (publish
	// reload, switch workflow, stop). It is never held by frame processing, so
	// waiting for workers to exit cannot deadlock with a frame waiting on frameLock.
	reloadLocks map[string]*sync.Mutex
	mergers     map[string]*merge.Merger
	live        *liveHub

	cfgCacheMu       sync.Mutex
	cfgCacheAt       time.Time
	cfgCacheKey      string
	cachedAlgorithms []domain.Algorithm
	cachedDefaults   map[string]float64
	cachedAlgDef     map[string]map[string]float64
	cachedModelDef   map[string]map[string]float64
	cachedLabelMaps  map[string]map[string]string
	cachedAerial     bool
}

func NewRuntimeUsecase(store storage.Store, state storage.RuntimeState) *RuntimeUsecase {
	ctx, cancel := context.WithCancel(context.Background())
	return &RuntimeUsecase{
		store: store, state: state, scheduler: engine.NewScheduler(), processor: engine.NewFrameProcessor(),
		workerCtx: ctx, cancel: cancel, workers: map[string]*instanceWorker{},
		frameLocks: map[string]*sync.Mutex{}, reloadLocks: map[string]*sync.Mutex{}, mergers: map[string]*merge.Merger{}, live: newLiveHub(),
	}
}

func (uc *RuntimeUsecase) Scheduler() *engine.Scheduler { return uc.scheduler }

func (uc *RuntimeUsecase) resolvePublished(ctx context.Context, workflowID string) (id string, ver int, graph domain.WorkflowGraph, err error) {
	// 主表必须存在：流程删除后即使残留版本快照也不能再启动实例。
	wf, e := uc.store.GetWorkflow(ctx, workflowID)
	if e != nil {
		return "", 0, domain.WorkflowGraph{}, e
	}
	if wf == nil {
		return "", 0, domain.WorkflowGraph{}, fmt.Errorf("workflow %s not found", workflowID)
	}
	// 从未发布过的草稿（无 PublishedAt 且状态非 published）直接拒绝。
	if wf.Status != domain.WorkflowPublished && wf.PublishedAt == nil {
		return "", 0, domain.WorkflowGraph{}, fmt.Errorf("workflow %s is not published", workflowID)
	}
	// 只返回真正已发布的快照；工作副本处于草稿或版本号被未发布快照抬高时，也不使用草稿快照。
	if v, e := uc.store.GetLatestPublishedVersion(ctx, workflowID); e == nil && v != nil && !v.PublishedAt.IsZero() {
		return v.WorkflowID, v.Version, v.Graph, nil
	}
	if wf.Status != domain.WorkflowPublished {
		return "", 0, domain.WorkflowGraph{}, fmt.Errorf("workflow %s is not published", workflowID)
	}
	return wf.ID, wf.Version, wf.Graph, nil
}

// StartInstance 从已发布 workflow 版本快照创建并启动实例。
func (uc *RuntimeUsecase) StartInstance(ctx context.Context, workflowID string, deviceIDs []string, name string) (*domain.WorkflowInstance, error) {
	return uc.CreateInstance(ctx, workflowID, deviceIDs, name, true)
}

func (uc *RuntimeUsecase) StopInstance(ctx context.Context, id string) (*domain.WorkflowInstance, error) {
	reload := uc.reloadLock(id)
	reload.Lock()
	defer reload.Unlock()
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
	uc.rememberROIState(inst)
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
	uc.rememberROIState(inst)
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
	if _, err := uc.mustRunning(ctx, instanceID); err != nil {
		return nil, err
	}
	wfID, wfVer, graph, err := uc.resolvePublished(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	reload := uc.reloadLock(instanceID)
	reload.Lock()
	defer reload.Unlock()

	oldInst, err := uc.GetInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if oldInst.Status != domain.InstanceRunning {
		return nil, fmt.Errorf("instance %s is not running", instanceID)
	}
	next := *oldInst
	next.WorkflowID = wfID
	next.WorkflowVer = wfVer
	next.GraphSnapshot = cloneGraph(graph)
	if wfID != oldInst.WorkflowID {
		next.ModelOverrides = nil
		next.AlgorithmOverrides = nil
	}
	next.UpdatedAt = time.Now().UTC()

	// 先在临时快照上启动新 worker，成功后再持久化；失败则恢复原 worker，避免实例假运行或半更新。
	uc.stopWorkers(instanceID)
	if err := uc.startWorkers(&next); err != nil {
		if rbErr := uc.startWorkers(oldInst); rbErr != nil {
			failed := *oldInst
			failed.Status = domain.InstanceFailed
			failed.UpdatedAt = time.Now().UTC()
			_ = uc.persist(ctx, &failed)
			return nil, errors.Join(err, fmt.Errorf("rollback previous workflow workers: %w", rbErr))
		}
		return nil, err
	}
	if err := uc.persist(ctx, &next); err != nil {
		uc.stopWorkers(instanceID)
		_ = uc.startWorkers(oldInst)
		return nil, err
	}
	return &next, nil
}

func (uc *RuntimeUsecase) SwitchModel(ctx context.Context, instanceID, targetID, modelID string) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	m, err := uc.store.GetModel(ctx, modelID)
	if err != nil {
		return err
	}
	if m == nil || !m.Enabled {
		return fmt.Errorf("模型 %s 已停用，不能切换", modelID)
	}
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return fmt.Errorf("target_id is required")
	}
	// BuildInferPlan / ModelBatchPlanner 支持以节点 ID 或算法 ID 作为 ModelOverrides 的 key。
	validTarget := false
	for _, n := range inst.GraphSnapshot.Nodes {
		if n.ID == targetID {
			validTarget = true
			break
		}
	}
	if !validTarget {
		if a, aerr := uc.store.GetAlgorithm(ctx, targetID); aerr == nil && a != nil {
			validTarget = true
		}
	}
	if !validTarget {
		return fmt.Errorf("切换目标 %s 不在当前流程节点或算法中", targetID)
	}
	overrides := copyStringMap(inst.ModelOverrides)
	overrides[targetID] = modelID
	inst.ModelOverrides = overrides
	inst.UpdatedAt = time.Now().UTC()
	if err := uc.persist(ctx, inst); err != nil {
		return err
	}
	return uc.state.SetModelOverrides(ctx, instanceID, copyStringMap(overrides))
}

func (uc *RuntimeUsecase) SwitchAlgorithm(ctx context.Context, instanceID, nodeID, algorithmID string) error {
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return err
	}
	if _, err := uc.store.GetAlgorithm(ctx, algorithmID); err != nil {
		return err
	}
	overrides := copyStringMap(inst.AlgorithmOverrides)
	overrides[nodeID] = algorithmID
	inst.AlgorithmOverrides = overrides
	inst.UpdatedAt = time.Now().UTC()
	return uc.persist(ctx, inst)
}

func copyStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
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
	return domain.WorkflowGraph{Nodes: nodes, Edges: edges, Scene: g.Scene}
}

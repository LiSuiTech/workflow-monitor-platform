package biz

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
	"workflow-monitor-platform/pkg/storage"
)

// AdminUsecase P2/P3/P4/P5：算法、设备、模型、workflow 编排发布。
type AdminUsecase struct {
	store storage.Store
	publishedNotifier PublishedWorkflowNotifier
}

// PublishedWorkflowNotifier tells runtime that a workflow was published so
// running instances of that workflow can load the new version.
type PublishedWorkflowNotifier interface {
	NotifyWorkflowPublished(ctx context.Context, workflowID string) error
}

func (uc *AdminUsecase) SetPublishedWorkflowNotifier(n PublishedWorkflowNotifier) {
	uc.publishedNotifier = n
}

// Store 暴露底层存储，供告警记录等扩展查询使用。
func (uc *AdminUsecase) Store() storage.Store {
	return uc.store
}

func NewAdminUsecase(store storage.Store) *AdminUsecase {
	return &AdminUsecase{store: store}
}

func (uc *AdminUsecase) CreateModel(ctx context.Context, m *domain.Model) (*domain.Model, error) {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Name == "" {
		return nil, fmt.Errorf("model name required")
	}
	if m.LabelMapping == nil {
		m.LabelMapping = map[string]string{}
	}
	if m.DefaultThresholds == nil {
		m.DefaultThresholds = map[string]float64{}
	}
	m.Enabled = true
	normalizeAccess(m)
	if err := uc.store.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	r := RedactModel(*m)
	return &r, nil
}

func (uc *AdminUsecase) UpdateModel(ctx context.Context, m *domain.Model) (*domain.Model, error) {
	existing, err := uc.store.GetModel(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	if m.Name == "" {
		m.Name = existing.Name
	}
	if m.LabelMapping == nil {
		m.LabelMapping = existing.LabelMapping
	}
	if m.DefaultThresholds == nil {
		m.DefaultThresholds = existing.DefaultThresholds
	}
	m.CreatedAt = existing.CreatedAt
	if m.APIKey == "" {
		m.APIKey = existing.APIKey
	}
	if m.AccessMode == "" {
		m.AccessMode = existing.AccessMode
	}
	m.DeployStatus, m.DeployError = existing.DeployStatus, existing.DeployError
	normalizeAccess(m)
	if err := uc.store.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

func (uc *AdminUsecase) SetModelEnabled(ctx context.Context, id string, enabled bool) (*domain.Model, error) {
	m, err := uc.store.GetModel(ctx, id)
	if err != nil {
		return nil, err
	}
	m.Enabled = enabled
	if err := uc.store.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

func (uc *AdminUsecase) DeleteModel(ctx context.Context, id string) error {
	return uc.store.DeleteModel(ctx, id)
}

func (uc *AdminUsecase) ListModels(ctx context.Context) ([]domain.Model, error) {
	return uc.store.ListModels(ctx)
}

func (uc *AdminUsecase) GetModel(ctx context.Context, id string) (*domain.Model, error) {
	return uc.store.GetModel(ctx, id)
}

func (uc *AdminUsecase) CreateAlgorithm(ctx context.Context, a *domain.Algorithm) (*domain.Algorithm, error) {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.Name == "" || a.Code == "" {
		return nil, fmt.Errorf("algorithm name and code required")
	}
	if a.ModelID == "" {
		return nil, fmt.Errorf("algorithm must bind a model")
	}
	if _, err := uc.store.GetModel(ctx, a.ModelID); err != nil {
		return nil, fmt.Errorf("bind model: %w", err)
	}
	if a.DefaultThresholds == nil {
		a.DefaultThresholds = map[string]float64{}
	}
	a.Enabled = true
	if err := uc.store.SaveAlgorithm(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func (uc *AdminUsecase) UpdateAlgorithm(ctx context.Context, a *domain.Algorithm) (*domain.Algorithm, error) {
	existing, err := uc.store.GetAlgorithm(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if a.ModelID != "" {
		if _, err := uc.store.GetModel(ctx, a.ModelID); err != nil {
			return nil, err
		}
	} else {
		a.ModelID = existing.ModelID
	}
	if a.Name == "" {
		a.Name = existing.Name
	}
	if a.Code == "" {
		a.Code = existing.Code
	}
	if a.DefaultThresholds == nil {
		a.DefaultThresholds = existing.DefaultThresholds
	}
	a.CreatedAt = existing.CreatedAt
	a.Enabled = existing.Enabled
	if err := uc.store.SaveAlgorithm(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func (uc *AdminUsecase) SetAlgorithmEnabled(ctx context.Context, id string, enabled bool) (*domain.Algorithm, error) {
	a, err := uc.store.GetAlgorithm(ctx, id)
	if err != nil {
		return nil, err
	}
	a.Enabled = enabled
	if err := uc.store.SaveAlgorithm(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func (uc *AdminUsecase) DeleteAlgorithm(ctx context.Context, id string) error {
	return uc.store.DeleteAlgorithm(ctx, id)
}

func (uc *AdminUsecase) ListAlgorithms(ctx context.Context) ([]domain.Algorithm, error) {
	return uc.store.ListAlgorithms(ctx)
}

func (uc *AdminUsecase) RebindModel(ctx context.Context, algorithmID, modelID string) (*domain.Algorithm, error) {
	a, err := uc.store.GetAlgorithm(ctx, algorithmID)
	if err != nil {
		return nil, err
	}
	if _, err := uc.store.GetModel(ctx, modelID); err != nil {
		return nil, err
	}
	a.ModelID = modelID
	if err := uc.store.SaveAlgorithm(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func (uc *AdminUsecase) CreateDevice(ctx context.Context, d *domain.Device) (*domain.Device, error) {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	if d.Name == "" || d.Type == "" {
		return nil, fmt.Errorf("device name and type required")
	}
	if d.Type == "" {
		return nil, fmt.Errorf("device type required")
	}
	d.Enabled = true
	if err := uc.store.SaveDevice(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (uc *AdminUsecase) UpdateDevice(ctx context.Context, d *domain.Device) (*domain.Device, error) {
	existing, err := uc.store.GetDevice(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	if d.Name == "" {
		d.Name = existing.Name
	}
	if d.Type == "" {
		d.Type = existing.Type
	}
	if d.LogSource == "" {
		d.LogSource = existing.LogSource
	}
	if d.MetricSource == "" {
		d.MetricSource = existing.MetricSource
	}
	if d.Meta == nil {
		d.Meta = existing.Meta
	} else if existing.Meta != nil {
		merged := map[string]any{}
		for k, v := range existing.Meta {
			merged[k] = v
		}
		for k, v := range d.Meta {
			merged[k] = v
		}
		d.Meta = merged
	}
	d.CreatedAt = existing.CreatedAt
	d.Enabled = existing.Enabled
	if err := uc.store.SaveDevice(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (uc *AdminUsecase) SetDeviceEnabled(ctx context.Context, id string, enabled bool) (*domain.Device, error) {
	d, err := uc.store.GetDevice(ctx, id)
	if err != nil {
		return nil, err
	}
	d.Enabled = enabled
	if err := uc.store.SaveDevice(ctx, d); err != nil {
		return nil, err
	}
	if !enabled {
		if err := uc.stopRunningInstancesForDevice(ctx, id); err != nil {
			return d, err
		}
	}
	return d, nil
}

func runtimeBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("RUNTIME_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://workflow-runtime:8082"
}

func (uc *AdminUsecase) stopRunningInstancesForDevice(ctx context.Context, deviceID string) error {
	items, err := uc.store.ListInstances(ctx)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	var errs []string
	for _, inst := range items {
		if inst.Status != domain.InstanceRunning {
			continue
		}
		uses := false
		for _, id := range inst.DeviceIDs {
			if id == deviceID {
				uses = true
				break
			}
		}
		if !uses {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, runtimeBaseURL()+"/api/v1/instances/"+inst.ID+"/stop", nil)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 300 {
			errs = append(errs, fmt.Sprintf("停止任务 %s 失败：HTTP %d", inst.Name, resp.StatusCode))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("设备已停用，但停止关联任务失败：%s", strings.Join(errs, "；"))
	}
	return nil
}

func (uc *AdminUsecase) DeleteDevice(ctx context.Context, id string) error {
	return uc.store.DeleteDevice(ctx, id)
}

func (uc *AdminUsecase) ListDevices(ctx context.Context) ([]domain.Device, error) {
	return uc.store.ListDevices(ctx)
}

func (uc *AdminUsecase) GetDevice(ctx context.Context, id string) (*domain.Device, error) {
	return uc.store.GetDevice(ctx, id)
}

func (uc *AdminUsecase) SaveWorkflow(ctx context.Context, wf *domain.Workflow) (*domain.Workflow, error) {
	if wf.ID == "" {
		wf.ID = uuid.NewString()
	}
	if wf.Name == "" {
		return nil, fmt.Errorf("workflow name required")
	}
	if len(wf.Graph.Nodes) == 0 {
		id := "n-input-default"
		wf.Graph.Nodes = []domain.WorkflowNode{{
			ID: id, Type: domain.NodeInputSource, Name: "输入源",
			Params: map[string]any{"decode_fps": 5.0, "collect_interval_ms": 5000, "items": []any{}},
			Position: domain.Point{X: 80, Y: 160},
		}}
		wf.Graph.Edges = nil
	}
	if err := validateGraph(wf.Graph); err != nil {
		return nil, err
	}
	existing, err := uc.store.GetWorkflow(ctx, wf.ID)
	if err == nil && existing != nil {
		wf.Version = existing.Version
		wf.CreatedAt = existing.CreatedAt
		wf.PublishedAt = existing.PublishedAt
		// 编辑已发布流程：仅当流程内容（graph）发生变化时工作副本才回到 draft，
		// 只改名称/说明/设备类型等信息不影响已发布状态；已发布版本快照保留在 workflow_versions。
		if existing.Status == domain.WorkflowPublished {
			if graphChanged(existing.Graph, wf.Graph) {
				wf.Status = domain.WorkflowDraft
			} else {
				wf.Status = existing.Status
			}
		} else {
			wf.Status = existing.Status
		}
	} else {
		wf.Version = 1
		wf.Status = domain.WorkflowDraft
	}
	if err := uc.store.SaveWorkflow(ctx, wf); err != nil {
		return nil, err
	}
	return wf, nil
}

func (uc *AdminUsecase) PublishWorkflow(ctx context.Context, id string) (*domain.Workflow, error) {
	wf, err := uc.store.GetWorkflow(ctx, id)
	if err != nil {
		return nil, err
	}
	// Keep thresholds on the detection node. Do not insert an independent
	// threshold node: validation rejects those, and label_detect applies per_label.
	if err := validateGraph(wf.Graph); err != nil {
		return nil, err
	}
	if _, err := engine.GraphToRuleChain(*wf); err != nil {
		return nil, fmt.Errorf("rulego dsl: %w", err)
	}
	if _, err := engine.CompileRuleEngine(*wf); err != nil {
		return nil, fmt.Errorf("rulego compile: %w", err)
	}
	// 版本号取历史快照最大值与当前 wf.Version 的较大者 + 1：
	// SwitchWorkflowVersion 回退 wf.Version 后发布也不能覆盖已有快照。
	maxVer := wf.Version
	if existing, err := uc.store.ListWorkflowVersions(ctx, wf.ID); err == nil {
		for _, v := range existing {
			if v.Version > maxVer {
				maxVer = v.Version
			}
		}
	}
	wf.Status = domain.WorkflowPublished
	wf.Version = maxVer + 1
	now := time.Now().UTC()
	wf.PublishedAt = &now
	// 保存不可变已发布版本快照；先写快照再更新主表，避免主表指向不存在的版本快照。
	// 若快照写入失败，主表保持原状态不变；若主表写入失败，已发布快照已落库，
	// 运行时按 GetLatestPublishedVersion 仍能读到该已发布快照。
	ver := &domain.WorkflowVersion{
		ID:          uuid.NewString(),
		WorkflowID:  wf.ID,
		Version:     wf.Version,
		Name:        wf.Name,
		Description: wf.Description,
		Graph:       cloneGraph(wf.Graph),
		PublishedAt: now,
	}
	if err := uc.store.SaveWorkflowVersion(ctx, ver); err != nil {
		return nil, err
	}
	if err := uc.store.SaveWorkflow(ctx, wf); err != nil {
		return nil, err
	}
	// Running tasks of this workflow should use the version just published.
	// A notify failure must not undo a successful publish; runtime also
	// reconciles running instances against the latest published version.
	if uc.publishedNotifier != nil {
		_ = uc.publishedNotifier.NotifyWorkflowPublished(ctx, wf.ID)
	}
	return wf, nil
}

func (uc *AdminUsecase) DeleteWorkflow(ctx context.Context, id string) error {
	return uc.store.DeleteWorkflow(ctx, id)
}

func (uc *AdminUsecase) ListWorkflows(ctx context.Context) ([]domain.Workflow, error) {
	return uc.store.ListWorkflows(ctx)
}

func (uc *AdminUsecase) GetWorkflow(ctx context.Context, id string) (*domain.Workflow, error) {
	return uc.store.GetWorkflow(ctx, id)
}

func (uc *AdminUsecase) ListWorkflowVersions(ctx context.Context, id string) ([]domain.WorkflowVersion, error) {
	wf, err := uc.store.GetWorkflow(ctx, id)
	if err != nil {
		return nil, err
	}
	versions, err := uc.store.ListWorkflowVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range versions {
		versions[i].IsCurrent = versions[i].Version == wf.Version
	}
	return versions, nil
}

func (uc *AdminUsecase) CreateWorkflowVersion(ctx context.Context, workflowID, name, description string, graph *domain.WorkflowGraph) (*domain.WorkflowVersion, error) {
	wf, err := uc.store.GetWorkflow(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	targetGraph := wf.Graph
	if graph != nil && len(graph.Nodes) > 0 {
		if err := validateGraph(*graph); err != nil {
			return nil, err
		}
		targetGraph = cloneGraph(*graph)
	} else if err := validateGraph(targetGraph); err != nil {
		return nil, err
	}
	existing, _ := uc.store.ListWorkflowVersions(ctx, workflowID)
	maxVer := wf.Version
	for _, v := range existing {
		if v.Version > maxVer {
			maxVer = v.Version
		}
	}
	nextVer := maxVer + 1
	verName := strings.TrimSpace(name)
	if verName == "" {
		verName = fmt.Sprintf("版本 v%d", nextVer)
	}
	now := time.Now().UTC()
	// 草稿版本快照不写 PublishedAt（保持零值/NULL），GetLatestPublishedVersion 不会选中它。
	ver := &domain.WorkflowVersion{
		ID:          uuid.NewString(),
		WorkflowID:  wf.ID,
		Version:     nextVer,
		Name:        verName,
		Description: strings.TrimSpace(description),
		Graph:       cloneGraph(targetGraph),
		IsCurrent:   true, // 与 ListWorkflowVersions 一致：表示当前工作副本对应的版本号
	}
	if err := uc.store.SaveWorkflowVersion(ctx, ver); err != nil {
		return nil, err
	}
	graphDiffers := graphChanged(wf.Graph, targetGraph)
	wf.Graph = cloneGraph(targetGraph)
	wf.Version = nextVer
	wf.UpdatedAt = now
	if graphDiffers && wf.Status == domain.WorkflowPublished {
		wf.Status = domain.WorkflowDraft
	}
	if err := uc.store.SaveWorkflow(ctx, wf); err != nil {
		return nil, err
	}
	return ver, nil
}

func (uc *AdminUsecase) SwitchWorkflowVersion(ctx context.Context, workflowID, versionID string) (*domain.Workflow, *domain.WorkflowVersion, error) {
	wf, err := uc.store.GetWorkflow(ctx, workflowID)
	if err != nil {
		return nil, nil, err
	}
	ver, err := uc.store.GetWorkflowVersionByID(ctx, workflowID, versionID)
	if err != nil {
		return nil, nil, err
	}
	graphDiffers := graphChanged(wf.Graph, ver.Graph)
	wf.Graph = cloneGraph(ver.Graph)
	wf.Version = ver.Version
	wf.UpdatedAt = time.Now().UTC()
	if graphDiffers && wf.Status == domain.WorkflowPublished {
		wf.Status = domain.WorkflowDraft
	}
	if err := uc.store.SaveWorkflow(ctx, wf); err != nil {
		return nil, nil, err
	}
	ver.IsCurrent = true
	return wf, ver, nil
}

func (uc *AdminUsecase) UpdateWorkflowVersion(ctx context.Context, workflowID, versionID, name, description string) (*domain.WorkflowVersion, error) {
	verName := strings.TrimSpace(name)
	if verName == "" {
		return nil, fmt.Errorf("版本名称不能为空")
	}
	ver, err := uc.store.UpdateWorkflowVersionMeta(ctx, workflowID, versionID, verName, strings.TrimSpace(description))
	if err != nil {
		return nil, err
	}
	if wf, err := uc.store.GetWorkflow(ctx, workflowID); err == nil {
		ver.IsCurrent = ver.Version == wf.Version
	}
	return ver, nil
}

func (uc *AdminUsecase) DeleteWorkflowVersion(ctx context.Context, workflowID, versionID string) error {
	wf, err := uc.store.GetWorkflow(ctx, workflowID)
	if err != nil {
		return err
	}
	ver, err := uc.store.GetWorkflowVersionByID(ctx, workflowID, versionID)
	if err != nil {
		return err
	}
	if ver.Version == wf.Version {
		return fmt.Errorf("当前正在使用的版本不能删除")
	}
	// 保护最新已发布快照：即使 SwitchWorkflowVersion 回退了 wf.Version，也不能删掉运行实例引用的最新发布版本。
	if latestPub, lerr := uc.store.GetLatestPublishedVersion(ctx, workflowID); lerr == nil && latestPub != nil && latestPub.ID == ver.ID {
		return fmt.Errorf("当前已发布的最新版本不能删除")
	}
	versions, err := uc.store.ListWorkflowVersions(ctx, workflowID)
	if err != nil {
		return err
	}
	if len(versions) <= 1 {
		return fmt.Errorf("至少保留一个历史版本")
	}
	return uc.store.DeleteWorkflowVersion(ctx, workflowID, versionID)
}

func (uc *AdminUsecase) ListSkills(ctx context.Context) ([]domain.Skill, error) {
	skills, err := uc.store.ListSkills(ctx)
	if err != nil {
		return nil, err
	}
	if len(skills) == 0 {
		return DefaultSkills(), nil
	}
	return skills, nil
}

// graphChanged 比较两份流程图内容是否一致（忽略 JSON 序列化差异）。
func graphChanged(a, b domain.WorkflowGraph) bool {
	ab, err1 := json.Marshal(normalizeGraphForCompare(a))
	bb, err2 := json.Marshal(normalizeGraphForCompare(b))
	if err1 != nil || err2 != nil {
		return true
	}
	return string(ab) != string(bb)
}

func normalizeGraphForCompare(g domain.WorkflowGraph) domain.WorkflowGraph {
	out := cloneGraph(g)
	if out.Nodes == nil {
		out.Nodes = []domain.WorkflowNode{}
	}
	if out.Edges == nil {
		out.Edges = []domain.WorkflowEdge{}
	}
	for i := range out.Nodes {
		if out.Nodes[i].Params == nil {
			out.Nodes[i].Params = map[string]any{}
		}
	}
	return out
}

func validateGraph(g domain.WorkflowGraph) error {
	if len(g.Nodes) == 0 {
		return fmt.Errorf("流程必须包含节点")
	}
	ids := map[string]bool{}
	inputCount := 0
	for _, n := range g.Nodes {
		if n.ID == "" || n.Type == "" {
			return fmt.Errorf("节点必须包含 id 和 type")
		}
		if ids[n.ID] {
			return fmt.Errorf("存在重复节点 id：%s", n.ID)
		}
		ids[n.ID] = true
		if n.Params == nil {
			return fmt.Errorf("节点 %s 的 params 必须是对象", n.ID)
		}
		switch n.Type {
		case domain.NodeInputSource, domain.NodeVideoIn, domain.NodeLogMetricIn:
			inputCount++
		case domain.NodeThreshold:
			return fmt.Errorf("不允许使用独立阈值节点，请在检测节点内配置阈值")
		case domain.NodeAlarmGate:
			return fmt.Errorf("告警门控不是独立节点，请在数据推送中设置告警冷却")
		}
	}
	if inputCount == 0 {
		return fmt.Errorf("流程必须包含一个输入源")
	}
	if inputCount > 1 {
		return fmt.Errorf("一条流程只能有一个输入源")
	}

	pairSeen := map[string]bool{}
	adj := map[string][]string{}
	indeg := map[string]int{}
	for id := range ids {
		indeg[id] = 0
	}
	for _, e := range g.Edges {
		if !ids[e.Source] || !ids[e.Target] {
			return fmt.Errorf("连线引用了不存在的节点")
		}
		if e.Source == e.Target {
			return fmt.Errorf("不能连接到自身")
		}
		key := e.Source + "->" + e.Target + "\x00" + strings.TrimSpace(e.SourceHandle)
		if pairSeen[key] {
			return fmt.Errorf("存在重复连线")
		}
		pairSeen[key] = true

		var srcType, dstType domain.NodeType
		for _, n := range g.Nodes {
			if n.ID == e.Source {
				srcType = n.Type
			}
			if n.ID == e.Target {
				dstType = n.Type
			}
		}
		switch dstType {
		case domain.NodeInputSource, domain.NodeVideoIn, domain.NodeLogMetricIn:
			return fmt.Errorf("不能有指向输入源的连线")
		}
		if srcType == domain.NodeDataPush {
			return fmt.Errorf("不能从数据推送连出下游")
		}
		if srcType == domain.NodeAnnotatedStream {
			return fmt.Errorf("不能从标注直播流连出下游")
		}
		adj[e.Source] = append(adj[e.Source], e.Target)
		indeg[e.Target]++
	}

	// Kahn topological sort for cycle detection
	q := make([]string, 0)
	for id, d := range indeg {
		if d == 0 {
			q = append(q, id)
		}
	}
	seen := 0
	for len(q) > 0 {
		id := q[0]
		q = q[1:]
		seen++
		for _, t := range adj[id] {
			indeg[t]--
			if indeg[t] == 0 {
				q = append(q, t)
			}
		}
	}
	if seen != len(ids) {
		return fmt.Errorf("流程图中存在环路")
	}

	typeOf := map[string]domain.NodeType{}
	for _, n := range g.Nodes {
		typeOf[n.ID] = n.Type
	}
	parents := map[string][]string{}
	for _, e := range g.Edges {
		parents[e.Target] = append(parents[e.Target], e.Source)
	}
	var hasAlgoUpstream func(id string, seen map[string]bool) bool
	hasAlgoUpstream = func(id string, seen map[string]bool) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		if typeOf[id] == domain.NodeLabelDetect {
			return true
		}
		for _, p := range parents[id] {
			if hasAlgoUpstream(p, seen) {
				return true
			}
		}
		return false
	}
	for _, e := range g.Edges {
		if typeOf[e.Target] != domain.NodeLabelDetect {
			continue
		}
		if hasAlgoUpstream(e.Source, map[string]bool{}) {
			return fmt.Errorf("算法后面不能再接算法")
		}
	}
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

func DefaultSkills() []domain.Skill {
	return []domain.Skill{
		{
			ID: "skill-person", Name: "人员检测", Description: "标签检测（含动态阈值）",
			Nodes: []domain.WorkflowNode{
				{ID: "n-detect", Type: domain.NodeLabelDetect, Name: "人员检测", Params: map[string]any{
					"labels": []string{"人"},
					"per_label": map[string]any{"人": map[string]any{"threshold": 0.5, "consecutive_frames": 2}},
				}},
			},
		},
		{
			ID: "skill-vehicle", Name: "车辆检测", Description: "标签检测（含动态阈值）",
			Nodes: []domain.WorkflowNode{
				{ID: "n-detect", Type: domain.NodeLabelDetect, Name: "车辆检测", Params: map[string]any{
					"labels": []string{"车"},
					"per_label": map[string]any{"车": map[string]any{"threshold": 0.5, "consecutive_frames": 2}},
				}},
			},
		},
		{
			ID: "skill-fire", Name: "火焰检测", Description: "标签检测（含动态阈值）",
			Nodes: []domain.WorkflowNode{
				{ID: "n-detect", Type: domain.NodeLabelDetect, Name: "火焰检测", Params: map[string]any{
					"labels": []string{"火焰"},
					"per_label": map[string]any{"火焰": map[string]any{"threshold": 0.4, "consecutive_frames": 2}},
				}},
			},
		},
		{
			ID: "skill-roi", Name: "ROI 过滤", Description: "ROI 节点",
			Nodes: []domain.WorkflowNode{
				{ID: "n-roi", Type: domain.NodeROI, Name: "ROI", Params: map[string]any{"source": "camera_fixed", "default_open": false}},
			},
		},
		{
			ID: "skill-scope", Name: "监控范围", Description: "服务器监控范围",
			Nodes: []domain.WorkflowNode{
				{ID: "n-scope", Type: domain.NodeMonitorScope, Name: "监控范围", Params: map[string]any{"hosts": []string{}, "services": []string{}, "default_open": false}},
			},
		},
		{
			ID: "skill-alarm", Name: "告警推送", Description: "数据推送（含告警冷却）",
			Nodes: []domain.WorkflowNode{
				{ID: "n-push", Type: domain.NodeDataPush, Name: "数据推送", Params: map[string]any{
					"content": "both", "video_before_sec": 3, "video_after_sec": 2,
					"image_source": "annotated", "retry_count": 3, "retry_interval_ms": 1000, "cooldown_sec": 30,
					"extra_fields": []string{"label", "confidence", "device", "roi_status", "occurred_at"},
				}},
			},
		},
	}
}

func expandDetectThresholds(g domain.WorkflowGraph) domain.WorkflowGraph {
	g = cloneGraph(g)
	extraNodes := make([]domain.WorkflowNode, 0)
	newEdges := make([]domain.WorkflowEdge, 0, len(g.Edges)+8)
	rewireFrom := map[string]string{}

	for _, n := range g.Nodes {
		if n.Type != domain.NodeLabelDetect {
			continue
		}
		raw, ok := n.Params["per_label"]
		if !ok || raw == nil {
			continue
		}
		pl, ok := raw.(map[string]any)
		if !ok || len(pl) == 0 {
			continue
		}
		thID := n.ID + "__threshold"
		exists := false
		for _, x := range g.Nodes {
			if x.ID == thID {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		extraNodes = append(extraNodes, domain.WorkflowNode{
			ID: thID, Type: domain.NodeThreshold, Name: n.Name + "-阈值",
			Params: map[string]any{"per_label": pl},
			Position: domain.Point{X: n.Position.X + 180, Y: n.Position.Y},
		})
		rewireFrom[n.ID] = thID
		newEdges = append(newEdges, domain.WorkflowEdge{ID: n.ID + "__to_th", Source: n.ID, Target: thID})
	}

	for _, e := range g.Edges {
		if next, ok := rewireFrom[e.Source]; ok {
			e.Source = next
		}
		newEdges = append(newEdges, e)
	}
	g.Nodes = append(g.Nodes, extraNodes...)
	g.Edges = newEdges
	return g
}

func (uc *AdminUsecase) ListWorkflowBindings(ctx context.Context, workflowID string) ([]domain.WorkflowBinding, error) {
	if workflowID == "" {
		return nil, fmt.Errorf("workflow_id required")
	}
	if _, err := uc.store.GetWorkflow(ctx, workflowID); err != nil {
		return nil, err
	}
	return uc.store.ListWorkflowBindings(ctx, workflowID)
}

func (uc *AdminUsecase) CreateWorkflowBinding(ctx context.Context, workflowID, nodeID, deviceID string, enabled *bool) (*domain.WorkflowBinding, error) {
	wf, err := uc.store.GetWorkflow(ctx, workflowID)
	if err != nil { return nil, err }
	dev, err := uc.store.GetDevice(ctx, deviceID)
	if err != nil { return nil, err }
	if wf.DeviceType != "" && dev.Type != wf.DeviceType {
		return nil, fmt.Errorf("device type %s does not match workflow device_type %s", dev.Type, wf.DeviceType)
	}
	if wf.DeviceType == "" {
		// 首次绑定可回填流程设备类型
		wf.DeviceType = dev.Type
		if _, err := uc.SaveWorkflow(ctx, wf); err != nil {
			return nil, err
		}
	}
	// 若未指定 node_id，绑定到第一个输入源节点
	if nodeID == "" {
		for _, n := range wf.Graph.Nodes {
			if n.Type == domain.NodeInputSource || n.Type == domain.NodeVideoIn || n.Type == domain.NodeLogMetricIn {
				nodeID = n.ID
				break
			}
		}
	}
	existing, _ := uc.store.ListWorkflowBindings(ctx, workflowID)
	for _, b := range existing {
		if b.DeviceID == deviceID {
			return nil, fmt.Errorf("device %s already bound to this workflow", deviceID)
		}
	}
	en := true
	if enabled != nil { en = *enabled }
	now := time.Now().UTC()
	b := &domain.WorkflowBinding{
		ID: uuid.NewString(), WorkflowID: workflowID, NodeID: nodeID, DeviceID: deviceID,
		Enabled: en, CreatedAt: now, UpdatedAt: now,
		DeviceName: dev.Name, DeviceType: dev.Type,
	}
	if err := uc.store.SaveWorkflowBinding(ctx, b); err != nil { return nil, err }
	return b, nil
}

func (uc *AdminUsecase) UpdateWorkflowBinding(ctx context.Context, id string, nodeID *string, enabled *bool) (*domain.WorkflowBinding, error) {
	b, err := uc.store.GetWorkflowBinding(ctx, id)
	if err != nil { return nil, err }
	if nodeID != nil { b.NodeID = *nodeID }
	if enabled != nil { b.Enabled = *enabled }
	b.UpdatedAt = time.Now().UTC()
	if err := uc.store.SaveWorkflowBinding(ctx, b); err != nil { return nil, err }
	return uc.store.GetWorkflowBinding(ctx, id)
}

func (uc *AdminUsecase) DeleteWorkflowBinding(ctx context.Context, id string) error {
	return uc.store.DeleteWorkflowBinding(ctx, id)
}

func (uc *AdminUsecase) SaveROIImage(ctx context.Context, contentType string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("图片内容为空")
	}
	if len(data) > 8<<20 {
		return "", fmt.Errorf("图片不能超过 8MB")
	}
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
	default:
		return "", fmt.Errorf("仅支持 jpg/png/webp/gif 图片")
	}
	id := uuid.NewString()
	if err := uc.store.SaveROIImage(ctx, id, contentType, data); err != nil {
		return "", err
	}
	return id, nil
}

func (uc *AdminUsecase) GetROIImage(ctx context.Context, id string) (string, []byte, error) {
	return uc.store.GetROIImage(ctx, id)
}

const prometheusSettingKey = "prometheus"

func (uc *AdminUsecase) GetPrometheusConfig(ctx context.Context) (*domain.PrometheusConfig, error) {
	raw, err := uc.store.GetPlatformSetting(ctx, prometheusSettingKey)
	if err != nil {
		return nil, err
	}
	cfg := &domain.PrometheusConfig{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), cfg)
	}
	uc.fillPrometheusStatus(cfg)
	return cfg, nil
}

func (uc *AdminUsecase) SavePrometheusConfig(ctx context.Context, in *domain.PrometheusConfig) (*domain.PrometheusConfig, error) {
	if in == nil {
		return nil, fmt.Errorf("prometheus config required")
	}
	cfg := &domain.PrometheusConfig{
		BaseURL: strings.TrimRight(strings.TrimSpace(in.BaseURL), "/"),
		Enabled: in.Enabled,
		Remark:  strings.TrimSpace(in.Remark),
	}
	b, _ := json.Marshal(cfg)
	if err := uc.store.SetPlatformSetting(ctx, prometheusSettingKey, string(b)); err != nil {
		return nil, err
	}
	uc.fillPrometheusStatus(cfg)
	return cfg, nil
}

func (uc *AdminUsecase) TestPrometheusConfig(ctx context.Context, in *domain.PrometheusConfig) (*domain.PrometheusConfig, error) {
	cfg := &domain.PrometheusConfig{}
	if in != nil && strings.TrimSpace(in.BaseURL) != "" {
		cfg.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
		cfg.Enabled = in.Enabled
		cfg.Remark = strings.TrimSpace(in.Remark)
	} else {
		existing, err := uc.GetPrometheusConfig(ctx)
		if err != nil {
			return nil, err
		}
		cfg = existing
	}
	uc.fillPrometheusStatus(cfg)
	return cfg, nil
}

func (uc *AdminUsecase) fillPrometheusStatus(cfg *domain.PrometheusConfig) {
	if cfg == nil {
		return
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.Reachable = false
		cfg.StatusMessage = "未配置 Prometheus"
		return
	}
	if !cfg.Enabled {
		cfg.Reachable = false
		cfg.StatusMessage = "已保存但未启用"
		return
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(cfg.BaseURL + "/-/healthy")
	if err != nil {
		res2, err2 := client.Get(cfg.BaseURL + "/api/v1/status/runtimeinfo")
		if err2 != nil {
			cfg.Reachable = false
			cfg.StatusMessage = "连不上 Prometheus: " + err.Error()
			return
		}
		defer res2.Body.Close()
		io.Copy(io.Discard, res2.Body)
		if res2.StatusCode >= 200 && res2.StatusCode < 300 {
			cfg.Reachable = true
			cfg.StatusMessage = "已连接 Prometheus"
			return
		}
		cfg.Reachable = false
		cfg.StatusMessage = fmt.Sprintf("Prometheus 返回 HTTP %d", res2.StatusCode)
		return
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		cfg.Reachable = true
		cfg.StatusMessage = "已连接 Prometheus"
		return
	}
	cfg.Reachable = false
	cfg.StatusMessage = fmt.Sprintf("Prometheus 返回 HTTP %d", res.StatusCode)
}

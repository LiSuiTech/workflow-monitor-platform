package biz

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

type AutoPipeline struct {
	ID                string             `json:"id"`
	Name              string             `json:"name"`
	Enabled           bool               `json:"enabled"` // 定时自动运行开关（手动运行不受此开关影响）
	IntervalMinutes   int                `json:"interval_minutes"`
	WorkflowID        string             `json:"workflow_id"`
	TargetModelID     string             `json:"target_model_id"`
	CreateNewModel    bool               `json:"create_new_model"`
	AlgorithmID       string             `json:"algorithm_id"`
	SourceAlarms      bool               `json:"source_alarms"`
	AlarmMaxSamples   int                `json:"alarm_max_samples"`
	SourceStream      bool               `json:"source_stream"`
	StreamURL         string             `json:"stream_url"`
	StreamMaxSamples  int                `json:"stream_max_samples"`
	StreamIntervalSec float64            `json:"stream_interval_sec"`
	StreamMinConf     float64            `json:"stream_min_conf"`
	BaseModel         string             `json:"base_model"`
	ContinueFromLast  bool               `json:"continue_from_last"`
	ExportImgsz       int                `json:"export_imgsz"`
	Epochs            int                `json:"epochs"`
	Imgsz             int                `json:"imgsz"`
	Batch             int                `json:"batch"`
	Patience          int                `json:"patience"`
	Device            string             `json:"device"`
	Overrides         map[string]any     `json:"overrides"`
	LabelMapping      map[string]string  `json:"label_mapping"`
	DefaultThresholds map[string]float64 `json:"default_thresholds"`
	AutoAddLabels     bool               `json:"auto_add_labels"`
	AutoDeploy        bool               `json:"auto_deploy"`
	MinMap50Gain      float64            `json:"min_map50_gain"`
	CreatedAt         string             `json:"created_at"`
	UpdatedAt         string             `json:"updated_at"`
}

type AutoPipelineRun struct {
	ID                string  `json:"id"`
	PipelineID        string  `json:"pipeline_id"`
	Status            string  `json:"status"` // queued / running / done / skipped / failed / stopped
	Stage             string  `json:"stage"`
	Message           string  `json:"message"`
	DatasetYAML       string  `json:"dataset_yaml,omitempty"`
	DatasetTrainCount int     `json:"dataset_train_count,omitempty"`
	AlarmSampleCount  int     `json:"alarm_sample_count,omitempty"`
	StreamSampleCount int     `json:"stream_sample_count,omitempty"`
	TrainJobID        string  `json:"train_job_id,omitempty"`
	TrainBestPt       string  `json:"train_best_pt,omitempty"`
	ModelID           string  `json:"model_id,omitempty"`
	WorkflowVersion   int     `json:"workflow_version,omitempty"`
	BaseMap50         float64 `json:"base_map50"`
	NewMap50          float64 `json:"new_map50"`
	BaseMap5095       float64 `json:"base_map5095"`
	NewMap5095        float64 `json:"new_map5095"`
	NewPrecision      float64 `json:"new_precision"`
	NewRecall         float64 `json:"new_recall"`
	StartedAt         string  `json:"started_at"`
	FinishedAt        string  `json:"finished_at,omitempty"`
}

type autoPipelineStoreFile struct {
	Pipelines []AutoPipeline    `json:"pipelines"`
	Runs      []AutoPipelineRun `json:"runs"`
}

type autoPipelineRuntime struct {
	mu             sync.Mutex
	loaded         bool
	pipelines      map[string]AutoPipeline
	runs           map[string]AutoPipelineRun
	cancels        map[string]context.CancelFunc
	schedulerStart bool
}

var autoRT = &autoPipelineRuntime{
	pipelines: map[string]AutoPipeline{},
	runs:      map[string]AutoPipelineRun{},
	cancels:   map[string]context.CancelFunc{},
}

func autoStatePath() string {
	dir := strings.TrimSpace(os.Getenv("WMP_TRAINING_STATE_DIR"))
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "wmp-training-pipelines")
	}
	return filepath.Join(dir, "pipelines.json")
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

func (s *autoPipelineRuntime) ensureLoadedLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	raw, err := os.ReadFile(autoStatePath())
	if err != nil || len(raw) == 0 {
		return
	}
	var disk autoPipelineStoreFile
	if json.Unmarshal(raw, &disk) != nil {
		return
	}
	for _, p := range disk.Pipelines {
		s.pipelines[p.ID] = p
	}
	for _, r := range disk.Runs {
		if r.Status == "running" || r.Status == "queued" {
			// 进程重启后旧 goroutine 已不存在，标记中断，避免永久卡住状态。
			r.Status = "failed"
			r.Message = "admin 服务重启，流水线运行中断，可手动重新运行"
			r.FinishedAt = nowISO()
		}
		s.runs[r.ID] = r
	}
}

func (s *autoPipelineRuntime) saveLocked() {
	if err := os.MkdirAll(filepath.Dir(autoStatePath()), 0o755); err != nil {
		return
	}
	plist := make([]AutoPipeline, 0, len(s.pipelines))
	for _, p := range s.pipelines {
		plist = append(plist, p)
	}
	sort.SliceStable(plist, func(i, j int) bool { return plist[i].CreatedAt < plist[j].CreatedAt })
	rlist := make([]AutoPipelineRun, 0, len(s.runs))
	for _, r := range s.runs {
		rlist = append(rlist, r)
	}
	sort.SliceStable(rlist, func(i, j int) bool { return rlist[i].StartedAt > rlist[j].StartedAt })
	if len(rlist) > 300 {
		drop := rlist[300:]
		for _, r := range drop {
			delete(s.runs, r.ID)
		}
		rlist = rlist[:300]
	}
	raw, err := json.MarshalIndent(autoPipelineStoreFile{Pipelines: plist, Runs: rlist}, "", "  ")
	if err != nil {
		return
	}
	tmp := autoStatePath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, autoStatePath())
	}
}

func (s *autoPipelineRuntime) updateRun(id string, fn func(*AutoPipelineRun)) AutoPipelineRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	r, ok := s.runs[id]
	if !ok {
		return AutoPipelineRun{}
	}
	fn(&r)
	s.runs[id] = r
	s.saveLocked()
	return r
}

func normalizeAutoPipeline(in AutoPipeline) AutoPipeline {
	in.Name = strings.TrimSpace(in.Name)
	if in.IntervalMinutes < 0 {
		in.IntervalMinutes = 0
	}
	if in.AlarmMaxSamples <= 0 {
		in.AlarmMaxSamples = 200
	}
	if in.AlarmMaxSamples > 1000 {
		in.AlarmMaxSamples = 1000
	}
	if in.StreamMaxSamples <= 0 {
		in.StreamMaxSamples = 60
	}
	if in.StreamMaxSamples > 500 {
		in.StreamMaxSamples = 500
	}
	if in.StreamIntervalSec <= 0 {
		in.StreamIntervalSec = 2.0
	}
	if in.StreamMinConf <= 0 || in.StreamMinConf > 1 {
		in.StreamMinConf = 0.45
	}
	if strings.TrimSpace(in.BaseModel) == "" {
		in.BaseModel = "yolo11s.pt"
	}
	if in.Epochs <= 0 {
		in.Epochs = 15
	}
	if in.Imgsz <= 0 {
		in.Imgsz = 640
	}
	if in.ExportImgsz <= 0 {
		in.ExportImgsz = 960
	}
	if in.Batch <= 0 {
		in.Batch = 16
	}
	if in.Patience < 0 {
		in.Patience = 5
	}
	if len(in.LabelMapping) == 0 {
		in.LabelMapping = map[string]string{}
		for k, v := range defaultFinetuneLabelMapping {
			in.LabelMapping[k] = v
		}
	}
	if in.DefaultThresholds == nil {
		in.DefaultThresholds = defaultFinetuneThresholds()
	}
	return in
}

func validateAutoPipeline(p AutoPipeline) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("流水线名称不能为空")
	}
	if !p.SourceAlarms && !p.SourceStream {
		return fmt.Errorf("请至少开启一种数据来源（告警样本或实时流自动采样）")
	}
	if p.AlarmMaxSamples < 0 || p.AlarmMaxSamples > 1000 {
		return fmt.Errorf("告警样本数量需在 1~1000 之间")
	}
	return nil
}

func (uc *AdminUsecase) ensureAutoScheduler() {
	autoRT.mu.Lock()
	if autoRT.schedulerStart {
		autoRT.mu.Unlock()
		return
	}
	autoRT.schedulerStart = true
	autoRT.mu.Unlock()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() { _ = recover() }()
				uc.tickAutoPipelines()
			}()
		}
	}()
}

func (uc *AdminUsecase) tickAutoPipelines() {
	autoRT.mu.Lock()
	autoRT.ensureLoadedLocked()
	now := time.Now()
	var due []string
	activePipe := map[string]bool{}
	for _, r := range autoRT.runs {
		if r.Status == "running" || r.Status == "queued" {
			activePipe[r.PipelineID] = true
		}
	}
	lastFinish := map[string]time.Time{}
	for _, r := range autoRT.runs {
		if t, err := time.Parse(time.RFC3339, r.FinishedAt); err == nil && t.After(lastFinish[r.PipelineID]) {
			lastFinish[r.PipelineID] = t
		}
	}
	for _, p := range autoRT.pipelines {
		if p.Enabled && p.IntervalMinutes > 0 && !activePipe[p.ID] {
			last := lastFinish[p.ID]
			if last.IsZero() || now.Sub(last) >= time.Duration(p.IntervalMinutes)*time.Minute {
				due = append(due, p.ID)
			}
		}
	}
	autoRT.mu.Unlock()
	for _, id := range due {
		_, _ = uc.TriggerAutoPipeline(context.Background(), id)
	}
}

func (uc *AdminUsecase) ListAutoPipelines(ctx context.Context) map[string]any {
	uc.ensureAutoScheduler()
	autoRT.mu.Lock()
	defer autoRT.mu.Unlock()
	autoRT.ensureLoadedLocked()
	plist := make([]AutoPipeline, 0, len(autoRT.pipelines))
	for _, p := range autoRT.pipelines {
		plist = append(plist, p)
	}
	sort.SliceStable(plist, func(i, j int) bool { return plist[i].CreatedAt > plist[j].CreatedAt })
	rlist := make([]AutoPipelineRun, 0, len(autoRT.runs))
	for _, r := range autoRT.runs {
		rlist = append(rlist, r)
	}
	sort.SliceStable(rlist, func(i, j int) bool { return rlist[i].StartedAt > rlist[j].StartedAt })
	return map[string]any{"pipelines": plist, "runs": rlist}
}

func (uc *AdminUsecase) SaveAutoPipeline(ctx context.Context, in AutoPipeline, id string) (*AutoPipeline, error) {
	p := normalizeAutoPipeline(in)
	if err := validateAutoPipeline(p); err != nil {
		return nil, err
	}
	autoRT.mu.Lock()
	defer autoRT.mu.Unlock()
	autoRT.ensureLoadedLocked()
	now := nowISO()
	if id == "" {
		p.ID = uuid.NewString()
		p.CreatedAt = now
	} else {
		old, ok := autoRT.pipelines[id]
		if !ok {
			return nil, fmt.Errorf("自动化流水线不存在")
		}
		p.ID = id
		p.CreatedAt = old.CreatedAt
	}
	p.UpdatedAt = now
	autoRT.pipelines[p.ID] = p
	autoRT.saveLocked()
	out := p
	return &out, nil
}

func (uc *AdminUsecase) DeleteAutoPipeline(ctx context.Context, id string) error {
	autoRT.mu.Lock()
	autoRT.ensureLoadedLocked()
	if _, ok := autoRT.pipelines[id]; !ok {
		autoRT.mu.Unlock()
		return fmt.Errorf("自动化流水线不存在")
	}
	delete(autoRT.pipelines, id)
	var cancelList []context.CancelFunc
	for rid, r := range autoRT.runs {
		if r.PipelineID == id && (r.Status == "running" || r.Status == "queued") {
			if c := autoRT.cancels[rid]; c != nil {
				cancelList = append(cancelList, c)
			}
		}
	}
	autoRT.saveLocked()
	autoRT.mu.Unlock()
	for _, c := range cancelList {
		c()
	}
	return nil
}

func (uc *AdminUsecase) hasActiveRunLocked(pipelineID string) bool {
	for _, r := range autoRT.runs {
		if r.PipelineID == pipelineID && (r.Status == "queued" || r.Status == "running") {
			return true
		}
	}
	return false
}

func (uc *AdminUsecase) TriggerAutoPipeline(ctx context.Context, id string) (*AutoPipelineRun, error) {
	autoRT.mu.Lock()
	autoRT.ensureLoadedLocked()
	_, ok := autoRT.pipelines[id]
	if !ok {
		autoRT.mu.Unlock()
		return nil, fmt.Errorf("自动化流水线不存在")
	}
	if uc.hasActiveRunLocked(id) {
		autoRT.mu.Unlock()
		return nil, fmt.Errorf("该流水线已有正在执行的轮次，请等待完成后再触发")
	}
	r := AutoPipelineRun{
		ID: uuid.NewString(), PipelineID: id, Status: "queued", Stage: "等待执行",
		Message: "流水线已触发，准备采集数据", StartedAt: nowISO(),
	}
	autoRT.runs[r.ID] = r
	autoRT.saveLocked()
	autoRT.mu.Unlock()

	runCtx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	autoRT.mu.Lock()
	autoRT.cancels[r.ID] = cancel
	autoRT.mu.Unlock()
	go uc.runAutoPipeline(runCtx, r.ID, cancel)
	out := r
	return &out, nil
}

func (uc *AdminUsecase) StopAutoPipelineRun(ctx context.Context, runID string) (*AutoPipelineRun, error) {
	autoRT.mu.Lock()
	autoRT.ensureLoadedLocked()
	r, ok := autoRT.runs[runID]
	if !ok {
		autoRT.mu.Unlock()
		return nil, fmt.Errorf("流水线运行记录不存在")
	}
	if c := autoRT.cancels[runID]; c != nil {
		c()
	}
	jobID := r.TrainJobID
	autoRT.mu.Unlock()
	if jobID != "" && (r.Status == "running" || r.Status == "queued") {
		_, _ = callTrainingWorker(context.Background(), http.MethodPost, "/api/v1/jobs/"+urlPathEscape(jobID)+"/stop", map[string]any{}, 20*time.Second)
	}
	out := autoRT.updateRun(runID, func(rr *AutoPipelineRun) {
		rr.Status = "stopped"
		rr.Message = "已手动停止本轮自动流水线"
		rr.FinishedAt = nowISO()
	})
	return &out, nil
}

func (uc *AdminUsecase) runAutoPipeline(ctx context.Context, runID string, cancel context.CancelFunc) {
	defer func() {
		if r := recover(); r != nil {
			autoRT.updateRun(runID, func(rr *AutoPipelineRun) {
				rr.Status = "failed"
				rr.Stage = "异常中断"
				rr.Message = fmt.Sprintf("后台流水线内部异常已捕获（不影响主服务）：%v", r)
				rr.FinishedAt = nowISO()
			})
		}
		autoRT.mu.Lock()
		delete(autoRT.cancels, runID)
		autoRT.saveLocked()
		autoRT.mu.Unlock()
		cancel()
	}()

	fail := func(stage string, err error) {
		autoRT.updateRun(runID, func(r *AutoPipelineRun) {
			r.Status = "failed"
			r.Stage = stage
			r.Message = err.Error()
			r.FinishedAt = nowISO()
		})
	}
	if ctx.Err() != nil {
		fail("已停止", fmt.Errorf("本轮流水线已取消"))
		return
	}

	autoRT.mu.Lock()
	autoRT.ensureLoadedLocked()
	r0 := autoRT.runs[runID]
	p, ok := autoRT.pipelines[r0.PipelineID]
	autoRT.mu.Unlock()
	if !ok {
		fail("准备数据", fmt.Errorf("流水线配置已被删除"))
		return
	}

	// 1. 采集与构建数据集
	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.Status = "running"
		r.Stage = "准备数据"
		r.Message = "正在汇总训练样本"
	})
	labelMapping := map[string]string{}
	for k, v := range p.LabelMapping {
		labelMapping[k] = v
	}
	classNames := make([]string, 0, len(labelMapping))
	for en := range labelMapping {
		classNames = append(classNames, en)
	}
	sort.Strings(classNames)
	enToIdx := map[string]int{}
	zhToEn := map[string]string{}
	for i, en := range classNames {
		enToIdx[en] = i
		zhToEn[labelMapping[en]] = en
	}

	allSamples := []alarmSamplePayload{}
	alarmCount, streamCount := 0, 0

	if p.SourceAlarms {
		samples, err := uc.collectAlarmSamplesForAuto(ctx, p, zhToEn, enToIdx)
		if err != nil {
			fail("准备数据", fmt.Errorf("采集告警样本失败：%w", err))
			return
		}
		alarmCount = len(samples)
		allSamples = append(allSamples, samples...)
	}

	if p.SourceStream {
		if ctx.Err() != nil {
			autoRT.updateRun(runID, func(r *AutoPipelineRun) { r.Status = "stopped"; r.FinishedAt = nowISO() })
			return
		}
		streamURL := strings.TrimSpace(p.StreamURL)
		if streamURL == "" && p.WorkflowID != "" {
			streamURL = uc.resolveWorkflowStreamURL(ctx, p.WorkflowID)
		}
		if streamURL == "" {
			fail("准备数据", fmt.Errorf("实时流采样已开启，但未找到流地址（请填写 RTSP 地址或为流程绑定设备）"))
			return
		}
		preLabelModelID := strings.TrimSpace(p.TargetModelID)
		if preLabelModelID == "" {
			preLabelModelID = uc.findWorkflowDetectModelID(ctx, p.WorkflowID)
		}
		autoRT.updateRun(runID, func(r *AutoPipelineRun) {
			r.Message = "正在从实时流抽帧并用当前模型自动预标注（耗时取决于采样张数）"
		})
		samples, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/datasets/samples-from-stream", map[string]any{
			"source_url": streamURL, "count": p.StreamMaxSamples, "interval_sec": p.StreamIntervalSec,
			"model_id": preLabelModelID, "target_labels": classNames, "min_conf": p.StreamMinConf,
		}, 15*time.Minute)
		if err != nil {
			fail("准备数据", fmt.Errorf("实时流采样预标注失败：%w", err))
			return
		}
		rawList, _ := samples["samples"].([]any)
		for _, item := range rawList {
			raw, err := json.Marshal(item)
			if err != nil {
				continue
			}
			var s alarmSamplePayload
			if json.Unmarshal(raw, &s) == nil {
				allSamples = append(allSamples, s)
			}
		}
		streamCount = len(rawList)
	}

	if len(allSamples) < 5 {
		fail("准备数据", fmt.Errorf("可用训练样本不足（仅 %d 张），请增加告警样本或实时流采样", len(allSamples)))
		return
	}
	dsName := "auto-" + p.ID[:8] + "-" + time.Now().Format("20060102-150405")
	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.AlarmSampleCount = alarmCount
		r.StreamSampleCount = streamCount
		r.Message = fmt.Sprintf("样本就绪 %d 张，正在生成数据集", len(allSamples))
	})
	dsOut, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/datasets/create-from-samples", map[string]any{
		"name": dsName, "class_names": classNames, "label_mapping": labelMapping,
		"origin": "auto_pipeline", "origin_desc": "自动化微调流水线生成（告警标注样本 + 实时流预标注样本）",
		"samples": allSamples,
	}, 5*time.Minute)
	if err != nil {
		fail("准备数据", fmt.Errorf("生成数据集失败：%w", err))
		return
	}
	dataYAML, _ := dsOut["data_yaml"].(string)
	trainCount := 0
	if tc, ok := dsOut["train_count"].(float64); ok {
		trainCount = int(tc)
	}
	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.DatasetYAML = dataYAML
		r.DatasetTrainCount = trainCount
		r.Stage = "排队与微调训练"
		r.Message = fmt.Sprintf("数据集已生成（训练 %d 张），已进入训练队列", trainCount)
	})

	// 2. 提交训练并入队
	baseModel := p.BaseModel
	if p.ContinueFromLast {
		autoRT.mu.Lock()
		var latest *AutoPipelineRun
		for _, r := range autoRT.runs {
			if r.PipelineID == p.ID && r.TrainBestPt != "" && (r.Status == "done" || r.Status == "skipped") {
				if latest == nil || r.FinishedAt > latest.FinishedAt {
					copyR := r
					latest = &copyR
				}
			}
		}
		autoRT.mu.Unlock()
		if latest != nil {
			baseModel = latest.TrainBestPt
		}
	}
	jobBody := map[string]any{
		"name":          "自动微调-" + p.Name + "-" + time.Now().Format("150405"),
		"base_model":    baseModel,
		"data_yaml":     dataYAML,
		"epochs":        p.Epochs,
		"imgsz":         p.Imgsz,
		"batch":         p.Batch,
		"patience":      p.Patience,
		"label_mapping": labelMapping,
	}
	if strings.TrimSpace(p.Device) != "" {
		jobBody["device"] = p.Device
	}
	if len(p.Overrides) > 0 {
		jobBody["overrides"] = p.Overrides
	}
	jobOut, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/jobs", jobBody, 30*time.Second)
	if err != nil {
		fail("排队与微调训练", fmt.Errorf("提交训练任务失败：%w", err))
		return
	}
	jobID, _ := jobOut["job_id"].(string)
	autoRT.updateRun(runID, func(r *AutoPipelineRun) { r.TrainJobID = jobID })

	for {
		select {
		case <-ctx.Done():
			_, _ = callTrainingWorker(context.Background(), http.MethodPost, "/api/v1/jobs/"+urlPathEscape(jobID)+"/stop", map[string]any{}, 20*time.Second)
			autoRT.updateRun(runID, func(r *AutoPipelineRun) { r.Status = "stopped"; r.Stage = "已停止"; r.FinishedAt = nowISO() })
			return
		case <-time.After(5 * time.Second):
		}
		j, err := callTrainingWorker(ctx, http.MethodGet, "/api/v1/jobs/"+urlPathEscape(jobID), nil, 15*time.Second)
		if err != nil {
			continue
		}
		st, _ := j["status"].(string)
		msg := "训练进行中"
		if prog, ok := j["progress"].(map[string]any); ok {
			ep := toIntSafe(prog["epoch"])
			tot := toIntSafe(prog["total_epochs"])
			m50 := toFloatSafe(prog["map50"])
			msg = fmt.Sprintf("训练中：第 %d/%d 轮，当前 mAP50 %.4f", ep, tot, m50)
		} else if st == "queued" {
			qpos := toIntSafe(j["queue_position"])
			msg = fmt.Sprintf("排队等待训练资源（第 %d 位）", qpos)
		}
		autoRT.updateRun(runID, func(r *AutoPipelineRun) { r.Message = msg })
		if st == "succeeded" {
			bestPt, _ := j["best_pt"].(string)
			autoRT.updateRun(runID, func(r *AutoPipelineRun) { r.TrainBestPt = bestPt })
			break
		}
		if st == "failed" || st == "stopped" {
			msgErr, _ := j["error"].(string)
			fail("排队与微调训练", fmt.Errorf("训练任务结束状态 %s：%s", st, msgErr))
			return
		}
	}

	// 3. 导出 ONNX 并对比评测
	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.Stage = "效果对比评测"
		r.Message = "正在导出 ONNX 并在验证集上对比当前模型"
	})
	exp, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/jobs/"+urlPathEscape(jobID)+"/export", map[string]any{"imgsz": p.ExportImgsz}, 5*time.Minute)
	if err != nil {
		fail("导出 ONNX", err)
		return
	}
	newOnnx, _ := exp["onnx_path"].(string)
	expLabels, _ := exp["labels"].([]any)
	newLabelList := make([]string, 0, len(expLabels))
	for _, l := range expLabels {
		if s, ok := l.(string); ok {
			newLabelList = append(newLabelList, s)
		}
	}

	baseMap50, baseMap5095 := 0.0, 0.0
	targetModelID := strings.TrimSpace(p.TargetModelID)
	if targetModelID == "" && !p.CreateNewModel {
		targetModelID = uc.findWorkflowDetectModelID(ctx, p.WorkflowID)
	}
	benchBaseErr := ""
	if targetModelID != "" {
		bb, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/benchmark", map[string]any{
			"model_id": targetModelID, "data_yaml": dataYAML, "target_labels": classNames,
			"min_conf": 0.2, "eval_threshold": 0.3, "max_images": 100,
		}, 5*time.Minute)
		if err != nil {
			benchBaseErr = err.Error()
		} else {
			baseMap50 = toFloatSafe(bb["map50"])
			baseMap5095 = toFloatSafe(bb["map5095"])
		}
	}

	nb, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/benchmark", map[string]any{
		"model_onnx": newOnnx, "model_labels": newLabelList, "data_yaml": dataYAML, "target_labels": classNames,
		"min_conf": 0.2, "eval_threshold": 0.3, "max_images": 100,
	}, 5*time.Minute)
	if err != nil {
		fail("效果对比评测", err)
		return
	}
	newMap50 := toFloatSafe(nb["map50"])
	newMap5095 := toFloatSafe(nb["map5095"])
	newPrec := toFloatSafe(nb["precision"])
	newRec := toFloatSafe(nb["recall"])

	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.BaseMap50, r.BaseMap5095 = baseMap50, baseMap5095
		r.NewMap50, r.NewMap5095 = newMap50, newMap5095
		r.NewPrecision, r.NewRecall = newPrec, newRec
	})

	gatePass := newMap50+1e-4 >= baseMap50+p.MinMap50Gain
	if !p.AutoDeploy || !gatePass {
		reason := ""
		if !p.AutoDeploy {
			reason = "按配置未开启自动上线，权重已保留可手动发布"
		} else {
			reason = fmt.Sprintf("未达到自动上线门槛（新 mAP50 %.4f vs 基线 %.4f，要求不低于基线+%.3f），已保留权重不替换线上模型", newMap50, baseMap50, p.MinMap50Gain)
		}
		if benchBaseErr != "" {
			reason += "（基线评测未完成：" + benchBaseErr + "）"
		}
		autoRT.updateRun(runID, func(r *AutoPipelineRun) {
			r.Status = "skipped"
			r.Stage = "评测完成（未上线）"
			r.Message = reason
			r.FinishedAt = nowISO()
		})
		return
	}

	// 4. 自动发布与流程热更新
	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.Stage = "发布上线"
		r.Message = "评测达标，正在发布到模型库并热更新流程"
	})
	publishTarget := ""
	modelName := p.Name + "-自动微调"
	if targetModelID != "" && !p.CreateNewModel {
		publishTarget = targetModelID
		if existing, err := uc.GetModel(ctx, targetModelID); err == nil && existing != nil && existing.Name != "" {
			modelName = existing.Name
		}
	}
	thresholds := map[string]float64{}
	for k, v := range defaultFinetuneThresholds() {
		thresholds[k] = v
	}
	for k, v := range p.DefaultThresholds {
		thresholds[k] = v
	}
	pub, err := uc.PublishTrainingJob(ctx, jobID, TrainingPublishInput{
		TargetModelID: publishTarget, Name: modelName, AlgorithmID: p.AlgorithmID,
		LabelMapping: labelMapping, DefaultThresholds: thresholds, Imgsz: p.ExportImgsz,
	})
	if err != nil {
		fail("发布上线", fmt.Errorf("发布模型失败：%w", err))
		return
	}
	publishedModelID := ""
	if m, ok := pub["model"].(*domain.Model); ok && m != nil {
		publishedModelID = m.ID
	}
	if publishedModelID == "" {
		if mm, ok := pub["model"].(map[string]any); ok {
			publishedModelID, _ = mm["id"].(string)
		}
	}

	wfVer := 0
	if p.WorkflowID != "" {
		wfVer, err = uc.applyModelToWorkflow(ctx, p.WorkflowID, publishedModelID, labelMapping, thresholds, p.AutoAddLabels)
		if err != nil {
			fail("绑定流程", fmt.Errorf("模型已发布，但绑定目标流程失败：%w", err))
			return
		}
	}
	autoRT.updateRun(runID, func(r *AutoPipelineRun) {
		r.Status = "done"
		r.Stage = "已完成自动上线"
		r.ModelID = publishedModelID
		r.WorkflowVersion = wfVer
		r.Message = fmt.Sprintf("已自动上线模型 %s（新 mAP50 %.4f，基线 %.4f）", publishedModelID, newMap50, baseMap50)
		r.FinishedAt = nowISO()
	})
}

func toIntSafe(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func toFloatSafe(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}

func urlPathEscape(s string) string { return url.PathEscape(s) }

func (uc *AdminUsecase) findWorkflowDetectModelID(ctx context.Context, workflowID string) string {
	if strings.TrimSpace(workflowID) == "" {
		return ""
	}
	wf, err := uc.GetWorkflow(ctx, workflowID)
	if err != nil || wf == nil {
		return ""
	}
	for _, n := range wf.Graph.Nodes {
		if n.Type != domain.NodeLabelDetect {
			continue
		}
		if mid, ok := n.Params["model_id"].(string); ok && strings.TrimSpace(mid) != "" {
			return mid
		}
		if aid, ok := n.Params["algorithm_id"].(string); ok && strings.TrimSpace(aid) != "" {
			if alg, err := uc.Store().GetAlgorithm(ctx, aid); err == nil && alg != nil && alg.ModelID != "" {
				return alg.ModelID
			}
		}
	}
	return ""
}

func (uc *AdminUsecase) resolveWorkflowStreamURL(ctx context.Context, workflowID string) string {
	if strings.TrimSpace(workflowID) == "" {
		return ""
	}
	deviceAddr := func(deviceID string) string {
		dev, err := uc.Store().GetDevice(ctx, deviceID)
		if err != nil || dev == nil {
			return ""
		}
		for _, ch := range dev.Channels {
			if ch.Enabled && ch.SourceType == "video" && strings.TrimSpace(ch.Address) != "" {
				return ch.Address
			}
		}
		return dev.StreamURL
	}
	if wf, err := uc.GetWorkflow(ctx, workflowID); err == nil && wf != nil {
		for _, n := range wf.Graph.Nodes {
			if u, ok := n.Params["stream_url"].(string); ok && strings.TrimSpace(u) != "" {
				return u
			}
		}
		for _, n := range wf.Graph.Nodes {
			if id, ok := n.Params["device_id"].(string); ok && id != "" {
				if u := deviceAddr(id); u != "" {
					return u
				}
			}
		}
	}
	if bindings, err := uc.ListWorkflowBindings(ctx, workflowID); err == nil {
		for _, b := range bindings {
			if b.Enabled {
				if u := deviceAddr(b.DeviceID); u != "" {
					return u
				}
			}
		}
	}
	if insts, err := uc.Store().ListInstances(ctx); err == nil {
		for _, inst := range insts {
			if inst.WorkflowID != workflowID {
				continue
			}
			for _, did := range inst.DeviceIDs {
				if u := deviceAddr(did); u != "" {
					return u
				}
			}
		}
	}
	return ""
}

func (uc *AdminUsecase) applyModelToWorkflow(ctx context.Context, workflowID, modelID string, labelMapping map[string]string, thresholds map[string]float64, autoAdd bool) (int, error) {
	wf, err := uc.GetWorkflow(ctx, workflowID)
	if err != nil || wf == nil {
		return 0, fmt.Errorf("目标流程不存在")
	}
	for i := range wf.Graph.Nodes {
		n := &wf.Graph.Nodes[i]
		if n.Type != domain.NodeLabelDetect {
			continue
		}
		if n.Params == nil {
			n.Params = map[string]any{}
		}
		n.Params["model_id"] = modelID
		labelsStr := []string{}
		switch rawL := n.Params["labels"].(type) {
		case []string:
			labelsStr = append(labelsStr, rawL...)
		case []any:
			for _, l := range rawL {
				if s, ok := l.(string); ok {
					labelsStr = append(labelsStr, s)
				}
			}
		}
		hasLabel := map[string]bool{}
		for _, s := range labelsStr {
			hasLabel[s] = true
		}
		per, _ := n.Params["per_label"].(map[string]any)
		if per == nil {
			per = map[string]any{}
		}
		for _, zh := range labelMapping {
			_, hasPer := per[zh]
			if autoAdd && !hasLabel[zh] {
				labelsStr = append(labelsStr, zh)
				hasLabel[zh] = true
			}
			if autoAdd || hasLabel[zh] {
				if !hasPer {
					th := 0.35
					if v, ok := thresholds[zh]; ok {
						th = v
					}
					per[zh] = map[string]any{"threshold": th, "consecutive_frames": 2}
				}
			}
		}
		n.Params["labels"] = labelsStr
		n.Params["per_label"] = per
	}
	saved, err := uc.SaveWorkflow(ctx, wf)
	if err != nil {
		return 0, err
	}
	pub, err := uc.PublishWorkflow(ctx, saved.ID)
	if err != nil {
		return 0, err
	}
	return pub.Version, nil
}

func (uc *AdminUsecase) collectAlarmSamplesForAuto(ctx context.Context, p AutoPipeline, zhToEn map[string]string, enToIdx map[string]int) ([]alarmSamplePayload, error) {
	rs, ok := uc.store.(storage.AlarmRecordStore)
	if !ok {
		return nil, fmt.Errorf("当前存储不支持告警样本查询")
	}
	items, _, err := rs.QueryAlarmRecords(ctx, storage.AlarmRecordQuery{Page: 1, PageSize: p.AlarmMaxSamples})
	if err != nil {
		return nil, err
	}
	samples := make([]alarmSamplePayload, 0, len(items))
	for _, r := range items {
		if len(samples) >= p.AlarmMaxSamples {
			break
		}
		if _, ok := zhToEn[r.Label]; !ok {
			continue
		}
		key, _ := r.Evidence["original_object"].(string)
		if key == "" {
			key = r.EvidenceObject
		}
		if key == "" {
			continue
		}
		imgBytes, err := trainingFetchObject(ctx, key)
		if err != nil || len(imgBytes) == 0 {
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(imgBytes))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			continue
		}
		var dets []domain.Detection
		_ = json.Unmarshal(r.Detections, &dets)
		if len(dets) == 0 && r.BBox.Width > 0 && r.BBox.Height > 0 {
			dets = []domain.Detection{{Label: r.Label, BBox: r.BBox}}
		}
		boxes := make([]yoloLabelBox, 0, len(dets))
		for _, d := range dets {
			enD, ok := zhToEn[d.Label]
			if !ok {
				continue
			}
			w, h := d.BBox.Width, d.BBox.Height
			if w <= 0.0005 || h <= 0.0005 {
				continue
			}
			cx, cy := d.BBox.X+w/2, d.BBox.Y+h/2
			if w > 1 {
				w = 1
			}
			if h > 1 {
				h = 1
			}
			boxes = append(boxes, yoloLabelBox{Cls: enToIdx[enD], Cx: minMax01(cx), Cy: minMax01(cy), W: w, H: h})
		}
		samples = append(samples, alarmSamplePayload{
			FileExt: "jpg", ImageBase64: base64.StdEncoding.EncodeToString(imgBytes), Labels: boxes,
		})
	}
	return samples, nil
}

func minMax01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

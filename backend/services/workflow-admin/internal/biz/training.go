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
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/storage"
)

var defaultFinetuneLabelMapping = map[string]string{
	"person": "人", "bicycle": "自行车", "car": "小汽车",
	"truck": "货车", "bus": "公交车", "motorcycle": "电动车/摩托车",
}

func defaultFinetuneThresholds() map[string]float64 {
	return map[string]float64{
		"人": 0.35, "小汽车": 0.35, "货车": 0.35,
		"公交车": 0.35, "自行车": 0.3, "电动车/摩托车": 0.3,
	}
}

func trainingWorkerBase() string {
	base := strings.TrimSpace(os.Getenv("TRAINING_WORKER_URL"))
	if base == "" {
		base = "http://127.0.0.1:50052"
	}
	return strings.TrimRight(base, "/")
}

func trainingInferEndpoint() string {
	ep := strings.TrimSpace(os.Getenv("TRAINING_INFER_ENDPOINT"))
	if ep == "" {
		ep = "host.docker.internal:50051"
	}
	return ep
}

func callTrainingWorker(ctx context.Context, method, path string, body any, timeout time.Duration) (map[string]any, error) {
	var raw []byte
	var contentType string
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		raw = b
		contentType = "application/json"
	}
	return doTrainingWorkerRequest(ctx, method, path, raw, contentType, timeout)
}

func doTrainingWorkerRequest(ctx context.Context, method, path string, raw []byte, contentType string, timeout time.Duration) (map[string]any, error) {
	var reader io.Reader
	if raw != nil {
		reader = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, trainingWorkerBase()+path, reader)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err = io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil, fmt.Errorf("训练 Worker 返回非 JSON 响应")
			}
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		if out != nil {
			msg, _ = out["error"].(string)
		}
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, &trainingWorkerStatusError{code: resp.StatusCode, msg: msg}
	}
	return out, nil
}

type trainingWorkerStatusError struct {
	code int
	msg  string
}

func (e *trainingWorkerStatusError) Error() string { return e.msg }

func TrainingWorkerStatusCode(err error) int {
	if e, ok := err.(*trainingWorkerStatusError); ok && e.code >= 400 && e.code < 600 {
		return e.code
	}
	return 502
}

func (uc *AdminUsecase) TrainingOverview(ctx context.Context) map[string]any {
	out := map[string]any{
		"worker_ok":   false,
		"datasets":    []any{},
		"base_models": []any{},
		"jobs":        []any{},
	}
	health, err := callTrainingWorker(ctx, http.MethodGet, "/health", nil, 4*time.Second)
	if err != nil {
		out["worker_error"] = "训练 Worker 不可达（" + trainingWorkerBase() + "）：" + err.Error()
		return out
	}
	out["worker_ok"] = true
	if mps, ok := health["mps"].(bool); ok {
		out["mps"] = mps
	}
	if hmps, ok := health["host_mps_available"].(bool); ok {
		out["host_mps_available"] = hmps
	}
	if dev, ok := health["device"].(string); ok {
		out["device"] = dev
	}
	if bm, ok := health["base_models"].([]any); ok {
		out["base_models"] = bm
	}
	if ds, err := callTrainingWorker(ctx, http.MethodGet, "/api/v1/datasets", nil, 10*time.Second); err == nil {
		if items, ok := ds["items"].([]any); ok {
			out["datasets"] = items
		}
	}
	if jobs, err := callTrainingWorker(ctx, http.MethodGet, "/api/v1/jobs", nil, 10*time.Second); err == nil {
		if items, ok := jobs["items"].([]any); ok {
			out["jobs"] = items
		}
	}
	return out
}

func (uc *AdminUsecase) CreateTrainingJob(ctx context.Context, body map[string]any) (map[string]any, error) {
	if body == nil {
		body = map[string]any{}
	}
	if s, _ := body["data_yaml"].(string); strings.TrimSpace(s) == "" {
		return nil, fmt.Errorf("请选择训练数据集")
	}
	defaults := map[string]any{
		"name":       "无人机微调-" + time.Now().Format("20060102-150405"),
		"base_model": "yolo11n.pt",
		"epochs":     12,
		"imgsz":      640,
		"batch":      32,
		"patience":   5,
		"device":     "mps",
	}
	for k, v := range defaults {
		if cur, exists := body[k]; !exists || cur == nil || cur == "" {
			body[k] = v
		}
	}
	if _, ok := body["label_mapping"].(map[string]any); !ok {
		body["label_mapping"] = defaultFinetuneLabelMapping
	}
	return callTrainingWorker(ctx, http.MethodPost, "/api/v1/jobs", body, 30*time.Second)
}

func (uc *AdminUsecase) ListTrainingJobs(ctx context.Context) ([]any, error) {
	out, err := callTrainingWorker(ctx, http.MethodGet, "/api/v1/jobs", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	items, _ := out["items"].([]any)
	if items == nil {
		items = []any{}
	}
	return items, nil
}

func (uc *AdminUsecase) GetTrainingJob(ctx context.Context, id string) (map[string]any, error) {
	return callTrainingWorker(ctx, http.MethodGet, "/api/v1/jobs/"+url.PathEscape(id), nil, 10*time.Second)
}

func (uc *AdminUsecase) StopTrainingJob(ctx context.Context, id string) (map[string]any, error) {
	return callTrainingWorker(ctx, http.MethodPost, "/api/v1/jobs/"+url.PathEscape(id)+"/stop", map[string]any{}, 20*time.Second)
}

type TrainingPublishInput struct {
	Imgsz             int                `json:"imgsz"`
	Name              string             `json:"name"`
	TargetModelID     string             `json:"target_model_id"`
	AlgorithmID       string             `json:"algorithm_id"`
	LabelMapping      map[string]string  `json:"label_mapping"`
	DefaultThresholds map[string]float64 `json:"default_thresholds"`
}

func (uc *AdminUsecase) PublishTrainingJob(ctx context.Context, id string, in TrainingPublishInput) (map[string]any, error) {
	ctx = context.WithoutCancel(ctx)
	job, err := uc.GetTrainingJob(ctx, id)
	if err != nil {
		return nil, err
	}
	modelID := strings.TrimSpace(in.TargetModelID)
	if modelID == "" {
		modelID = uuid.NewString()
	}
	pubBody := map[string]any{"model_id": modelID}
	if in.Imgsz > 0 {
		pubBody["imgsz"] = in.Imgsz
	}
	pub, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/jobs/"+url.PathEscape(id)+"/publish", pubBody, 240*time.Second)
	if err != nil {
		return nil, err
	}
	onnxPath, _ := pub["onnx_path"].(string)
	if onnxPath == "" {
		return nil, fmt.Errorf("训练 Worker 未返回 ONNX 模型路径")
	}
	labelMapping := map[string]string{}
	for k, v := range defaultFinetuneLabelMapping {
		labelMapping[k] = v
	}
	if lm, ok := job["label_mapping"].(map[string]any); ok {
		for k, v := range lm {
			if s, ok := v.(string); ok {
				labelMapping[k] = s
			}
		}
	}
	if lm, ok := pub["label_mapping"].(map[string]any); ok {
		for k, v := range lm {
			if s, ok := v.(string); ok {
				labelMapping[k] = s
			}
		}
	}
	if ls, ok := pub["labels"].([]any); ok {
		for _, item := range ls {
			if en, ok := item.(string); ok && en != "" {
				if _, exists := labelMapping[en]; !exists {
					labelMapping[en] = en
				}
			}
		}
	}
	for k, v := range in.LabelMapping {
		labelMapping[k] = v
	}
	thresholds := defaultFinetuneThresholds()
	for k, v := range in.DefaultThresholds {
		thresholds[k] = v
	}
	name := strings.TrimSpace(in.Name)
	if name == "" && strings.TrimSpace(in.TargetModelID) == "" {
		name, _ = job["name"].(string)
		name = strings.TrimSpace(name + "-发布")
	}
	version := "ft-" + time.Now().Format("20060102-150405")
	endpoint := trainingInferEndpoint()

	var modelOut *domain.Model
	if strings.TrimSpace(in.TargetModelID) != "" {
		existing, err := uc.GetModel(ctx, modelID)
		if err != nil {
			return nil, err
		}
		if name != "" {
			existing.Name = name
		}
		existing.Version = version
		existing.Framework = "onnx"
		existing.URI = onnxPath
		existing.LabelMapping = labelMapping
		existing.DefaultThresholds = thresholds
		existing.AccessMode = "local"
		existing.LocalEndpoint = endpoint
		existing.LocalProtocol = "grpc"
		updated, err := uc.UpdateModel(ctx, existing)
		if err != nil {
			return nil, err
		}
		modelOut = updated
	} else {
		m := &domain.Model{
			ID: modelID, Name: name, Version: version, Framework: "onnx", URI: onnxPath,
			LabelMapping: labelMapping, DefaultThresholds: thresholds,
			AccessMode: "local", LocalEndpoint: endpoint, LocalProtocol: "grpc",
			Description: "微调训练任务 " + id + " 发布生成",
		}
		created, err := uc.CreateModel(ctx, m)
		if err != nil {
			return nil, err
		}
		modelOut = created
	}
	if strings.TrimSpace(in.AlgorithmID) != "" {
		if _, err := uc.RebindModel(ctx, in.AlgorithmID, modelOut.ID); err != nil {
			return nil, fmt.Errorf("模型已入库，但绑定算法失败：%w", err)
		}
	}
	_, _ = uc.DeployModel(ctx, modelOut.ID)
	freshModel, err := uc.GetModel(ctx, modelOut.ID)
	if err == nil {
		redacted := RedactModel(*freshModel)
		modelOut = &redacted
	}
	updatedJob, _ := uc.GetTrainingJob(ctx, id)
	return map[string]any{"model": modelOut, "job": updatedJob}, nil
}

var trainingFetchObject = func(ctx context.Context, key string) ([]byte, error) {
	store := evidence.NewStoreFromEnv()
	g, ok := store.(interface {
		Get(context.Context, string) ([]byte, string, error)
	})
	if !ok {
		return nil, fmt.Errorf("证据存储未配置")
	}
	data, _, err := g.Get(ctx, key)
	return data, err
}

func validDatasetName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return "", fmt.Errorf("数据集名称不合法（不能为空或包含路径符号）")
	}
	return name, nil
}

func (uc *AdminUsecase) ImportTrainingDataset(ctx context.Context, name string, zipData []byte) (map[string]any, error) {
	name, err := validDatasetName(name)
	if err != nil {
		return nil, err
	}
	if len(zipData) == 0 {
		return nil, fmt.Errorf("上传的 ZIP 文件为空")
	}
	return doTrainingWorkerRequest(ctx, http.MethodPost, "/api/v1/datasets/import?name="+url.QueryEscape(name), zipData, "application/zip", 180*time.Second)
}

func (uc *AdminUsecase) RegisterTrainingDataset(ctx context.Context, yamlPath string) (map[string]any, error) {
	yamlPath = strings.TrimSpace(yamlPath)
	if yamlPath == "" {
		return nil, fmt.Errorf("请填写数据集 YAML 路径")
	}
	return callTrainingWorker(ctx, http.MethodPost, "/api/v1/datasets/register", map[string]any{"path": yamlPath}, 30*time.Second)
}

func (uc *AdminUsecase) TrainingDatasetSamples(ctx context.Context, query url.Values) (map[string]any, error) {
	return callTrainingWorker(ctx, http.MethodGet, "/api/v1/datasets/samples?"+query.Encode(), nil, 90*time.Second)
}

type DatasetFromAlarmsInput struct {
	Name       string   `json:"name"`
	MaxSamples int      `json:"max_samples"`
	Labels     []string `json:"labels"`
}

type yoloLabelBox struct {
	Cls int     `json:"cls"`
	Cx  float64 `json:"cx"`
	Cy  float64 `json:"cy"`
	W   float64 `json:"w"`
	H   float64 `json:"h"`
}

type alarmSamplePayload struct {
	FileExt     string         `json:"file_ext"`
	ImageBase64 string         `json:"image_base64"`
	Labels      []yoloLabelBox `json:"labels"`
}

var knownZHToEnglishClass = map[string]string{
	"人": "person", "行人": "person", "小汽车": "car", "车": "car", "汽车": "car",
	"货车": "truck", "卡车": "truck", "公交车": "bus", "自行车": "bicycle",
	"电动车/摩托车": "motorcycle", "摩托车": "motorcycle", "电动车": "motorcycle",
	"安全帽": "hardhat", "未戴安全帽": "no-hardhat", "反光衣": "safety vest",
	"未穿反光衣": "no-safety vest", "手套": "gloves", "未戴手套": "no-gloves",
	"护目镜": "goggles", "未戴护目镜": "no-goggles", "口罩": "mask", "未戴口罩": "no-mask",
	"安全鞋": "safety shoes", "挖掘机": "excavator", "装载机": "wheel loader", "自卸车": "dump truck",
}

func isASCIIString(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return s != ""
}

func (uc *AdminUsecase) CreateDatasetFromAlarms(ctx context.Context, in DatasetFromAlarmsInput) (map[string]any, error) {
	name, err := validDatasetName(in.Name)
	if err != nil {
		return nil, err
	}
	maxSamples := in.MaxSamples
	if maxSamples <= 0 {
		maxSamples = 200
	}
	if maxSamples > 1000 {
		maxSamples = 1000
	}
	rs, ok := uc.store.(storage.AlarmRecordStore)
	if !ok {
		return nil, fmt.Errorf("当前存储不支持告警样本查询")
	}
	wanted := map[string]bool{}
	for _, l := range in.Labels {
		l = strings.TrimSpace(l)
		if l != "" {
			wanted[l] = true
		}
	}
	var records []storage.AlarmRecord
	seenIDs := map[string]bool{}
	if len(wanted) > 0 {
		for lbl := range wanted {
			items, _, err := rs.QueryAlarmRecords(ctx, storage.AlarmRecordQuery{Label: lbl, Page: 1, PageSize: maxSamples})
			if err != nil {
				return nil, err
			}
			for _, r := range items {
				if !seenIDs[r.ID] {
					seenIDs[r.ID] = true
					records = append(records, r)
				}
			}
		}
	} else {
		items, _, err := rs.QueryAlarmRecords(ctx, storage.AlarmRecordQuery{Page: 1, PageSize: maxSamples})
		if err != nil {
			return nil, err
		}
		records = items
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].CreatedAt.After(records[j].CreatedAt) })

	labelSet := map[string]bool{}
	var selected []storage.AlarmRecord
	for _, r := range records {
		if len(wanted) > 0 && !wanted[r.Label] {
			continue
		}
		if _, ok := r.Evidence["original_object"].(string); !ok && r.EvidenceObject == "" {
			continue
		}
		labelSet[r.Label] = true
		selected = append(selected, r)
		if len(selected) >= maxSamples {
			break
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("未找到带抓拍图的告警样本，请先运行任务产生告警后再导出")
	}
	labelsList := make([]string, 0, len(labelSet))
	for l := range labelSet {
		labelsList = append(labelsList, l)
	}
	sort.Strings(labelsList)
	usedEn := map[string]bool{}
	classNames := make([]string, len(labelsList))
	labelMapping := map[string]string{}
	zhToIdx := map[string]int{}
	for i, zh := range labelsList {
		en, ok := knownZHToEnglishClass[zh]
		if !ok || usedEn[en] {
			if isASCIIString(zh) && !usedEn[zh] {
				en = zh
			} else {
				en = fmt.Sprintf("cls_%d", i)
			}
		}
		usedEn[en] = true
		classNames[i] = en
		labelMapping[en] = zh
		zhToIdx[zh] = i
	}

	samples := make([]alarmSamplePayload, 0, len(selected))
	for _, r := range selected {
		key, _ := r.Evidence["original_object"].(string)
		if key == "" {
			key = r.EvidenceObject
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
			idx, ok := zhToIdx[d.Label]
			if !ok {
				continue
			}
			cx, cy := d.BBox.X+d.BBox.Width/2, d.BBox.Y+d.BBox.Height/2
			w, h := d.BBox.Width, d.BBox.Height
			if w <= 0.0005 || h <= 0.0005 {
				continue
			}
			if cx < 0 {
				cx = 0
			}
			if cx > 1 {
				cx = 1
			}
			if cy < 0 {
				cy = 0
			}
			if cy > 1 {
				cy = 1
			}
			if w > 1 {
				w = 1
			}
			if h > 1 {
				h = 1
			}
			boxes = append(boxes, yoloLabelBox{Cls: idx, Cx: cx, Cy: cy, W: w, H: h})
		}
		samples = append(samples, alarmSamplePayload{
			FileExt:     "jpg",
			ImageBase64: base64.StdEncoding.EncodeToString(imgBytes),
			Labels:      boxes,
		})
	}
	if len(samples) == 0 {
		return nil, fmt.Errorf("告警抓拍图读取失败，请确认证据存储（MinIO）中的原始图片仍可访问")
	}
	out, err := callTrainingWorker(ctx, http.MethodPost, "/api/v1/datasets/create-from-samples", map[string]any{
		"name": name, "class_names": classNames, "label_mapping": labelMapping, "samples": samples,
	}, 300*time.Second)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"dataset": out, "label_mapping": labelMapping, "sample_count": len(samples),
	}, nil
}

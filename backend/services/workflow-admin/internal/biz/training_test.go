package biz_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
	"workflow-monitor-platform/services/workflow-admin/internal/biz"
)
func TestTrainingOverviewOfflineAndCreateDefaults(t *testing.T) {
	store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	uc := biz.NewAdminUsecase(store)
	t.Setenv("TRAINING_WORKER_URL", "http://127.0.0.1:1")
	ov := uc.TrainingOverview(context.Background())
	if ov["worker_ok"] != false {
		t.Fatalf("expected worker_ok=false offline, got %v", ov["worker_ok"])
	}

	var created map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "mps": true, "device": "mps"})
		case "/api/v1/datasets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case "/api/v1/jobs":
			if r.Method == http.MethodPost {
				_ = json.NewDecoder(r.Body).Decode(&created)
				w.WriteHeader(201)
				_ = json.NewEncoder(w).Encode(map[string]any{"job_id": "ft-1", "status": "queued"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	t.Setenv("TRAINING_WORKER_URL", srv.URL)

	if _, err := uc.CreateTrainingJob(context.Background(), map[string]any{}); err == nil {
		t.Fatal("expected error when data_yaml missing")
	}
	out, err := uc.CreateTrainingJob(context.Background(), map[string]any{"data_yaml": "/data/visdrone6-mini.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if out["job_id"] != "ft-1" {
		t.Fatalf("unexpected job: %v", out)
	}
	if created["epochs"].(float64) != 12 || created["batch"].(float64) != 32 || created["base_model"] != "yolo11n.pt" {
		t.Fatalf("defaults not applied: %v", created)
	}
	if _, ok := created["label_mapping"].(map[string]any); !ok {
		t.Fatalf("default label_mapping missing: %v", created)
	}
}

func TestPublishTrainingJobCreatesModelAndRebindsAlgorithm(t *testing.T) {
	store, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	uc := biz.NewAdminUsecase(store)
	ctx := context.Background()
	baseModel, err := uc.CreateModel(ctx, &domain.Model{Name: "base-model", Framework: "onnx", URI: "/tmp/base.onnx"})
	if err != nil {
		t.Fatal(err)
	}
	alg, err := uc.CreateAlgorithm(ctx, &domain.Algorithm{Name: "无人机车辆", Code: "drone_vehicle_ft", ModelID: baseModel.ID, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = alg

	job := map[string]any{
		"job_id": "ft-1", "name": "无人机微调-v2", "status": "succeeded",
		"label_mapping": map[string]any{"person": "人"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/jobs/ft-1":
			_ = json.NewEncoder(w).Encode(job)
		case "/api/v1/jobs/ft-1/publish":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			id := body["model_id"].(string)
			job["published_model_id"] = id
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model_id": id, "onnx_path": "/Volumes/models/ft-best.onnx",
				"labels": []string{"person"}, "label_mapping": map[string]any{"person": "人"},
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	t.Setenv("TRAINING_WORKER_URL", srv.URL)
	t.Setenv("TRAINING_INFER_ENDPOINT", "127.0.0.1:50051")

	res, err := uc.PublishTrainingJob(ctx, "ft-1", biz.TrainingPublishInput{
		Name: "微调发布模型", AlgorithmID: alg.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := res["model"].(*domain.Model)
	if !ok || m.URI != "/Volumes/models/ft-best.onnx" || m.LocalEndpoint != "127.0.0.1:50051" || m.LocalProtocol != "grpc" {
		t.Fatalf("unexpected model: %#v", res["model"])
	}
	updatedAlg, err := uc.Store().GetAlgorithm(ctx, alg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedAlg.ModelID != m.ID {
		t.Fatalf("algorithm not rebound: got %s want %s", updatedAlg.ModelID, m.ID)
	}
}

type fakeAlarmStore struct {
	storage.Store
	records []storage.AlarmRecord
}

func (s *fakeAlarmStore) SaveAlarmRecord(context.Context, *domain.AlarmEvent, []domain.Detection) error {
	return nil
}
func (s *fakeAlarmStore) UpdateAlarmRecordPush(context.Context, string, string, string, string) error {
	return nil
}
func (s *fakeAlarmStore) QueryAlarmRecords(_ context.Context, q storage.AlarmRecordQuery) ([]storage.AlarmRecord, int, error) {
	out := []storage.AlarmRecord{}
	for _, r := range s.records {
		if q.Label != "" && r.Label != q.Label {
			continue
		}
		out = append(out, r)
	}
	return out, len(out), nil
}
func (s *fakeAlarmStore) GetAlarmRecord(context.Context, string) (*storage.AlarmRecord, error) {
	return nil, nil
}

func TestCreateDatasetFromAlarmsUsesOriginalObjectAndBBox(t *testing.T) {
	localStore, err := storage.NewLocalStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)

	fs := &fakeAlarmStore{
		Store: localStore,
		records: []storage.AlarmRecord{{
			ID: "a1", Label: "小汽车", EvidenceObject: "annotated-key", Evidence: map[string]any{"original_object": "raw-key"},
			Detections: json.RawMessage(`[{"label":"小汽车","bbox":{"x":0.1,"y":0.2,"width":0.3,"height":0.4}}]`),
			CreatedAt: time.Now(),
		}},
	}
	uc := biz.NewAdminUsecase(fs)
	oldFetch := biz.TrainingFetchObjectForTest()
	defer biz.SetTrainingFetchObjectForTest(oldFetch)
	var gotKey string
	biz.SetTrainingFetchObjectForTest(func(ctx context.Context, key string) ([]byte, error) {
		gotKey = key
		return buf.Bytes(), nil
	})

	var sentBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/datasets/create-from-samples" {
			_ = json.NewDecoder(r.Body).Decode(&sentBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "alarm-ds", "data_yaml": "/tmp/ds/alarm-ds.yaml", "train_count": 1})
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	t.Setenv("TRAINING_WORKER_URL", srv.URL)

	res, err := uc.CreateDatasetFromAlarms(context.Background(), biz.DatasetFromAlarmsInput{Name: "告警数据集", MaxSamples: 10})
	if err != nil {
		t.Fatal(err)
	}
	if gotKey != "raw-key" {
		t.Fatalf("expected clean original_object key, got %s", gotKey)
	}
	samples := sentBody["samples"].([]any)
	labels := samples[0].(map[string]any)["labels"].([]any)
	lb := labels[0].(map[string]any)
	cx := lb["cx"].(float64)
	if cx < 0.249 || cx > 0.251 || lb["w"].(float64) != 0.3 {
		t.Fatalf("unexpected yolo label box: %v", lb)
	}
	if res["sample_count"] != 1 {
		t.Fatalf("unexpected sample_count: %v", res["sample_count"])
	}
}

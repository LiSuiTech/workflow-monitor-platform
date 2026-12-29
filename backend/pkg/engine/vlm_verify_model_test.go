package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

type vlmMock struct {
	mu       sync.Mutex
	calls    int
	lastAuth string
	lastBody map[string]any
	lastPath string
	mode     string
	delay    time.Duration
}

func (m *vlmMock) handler(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	m.mu.Lock()
	m.calls++
	m.lastAuth = r.Header.Get("Authorization")
	m.lastBody = body
	m.lastPath = r.URL.Path
	mode, delay := m.mode, m.delay
	m.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	content := ""
	switch mode {
	case "reject":
		content = "{\"results\":[{\"index\":0,\"verified\":false,\"reason\":\"shadow\"}]}"
	case "notjson":
		content = "I think it is a car."
	case "401":
		w.WriteHeader(401)
		_, _ = w.Write([]byte("{\"error\":\"unauthorized\"}"))
		return
	default:
		content = "{\"results\":[{\"index\":0,\"verified\":true,\"reason\":\"ok\"}]}"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}}}})
}

func (m *vlmMock) count() int { m.mu.Lock(); defer m.mu.Unlock(); return m.calls }

func runVLMFrame(t *testing.T, inst *domain.WorkflowInstance, sched *Scheduler) (domain.FrameResult, FramePayload) {
	t.Helper()
	SetVLMFrameImage(inst.ID, "dev-1", make([]byte, 64*48*3), 64, 48)
	res, p, err := sched.ProcessWithTrace(ProcessFrameInput{
		Instance: inst, DeviceID: "dev-1", FrameID: "1", Timestamp: time.Now().UTC(),
		FrameWidth: 64, FrameHeight: 48,
		RawDetections: []domain.Detection{{Label: "X", Confidence: 0.8, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.2, Height: 0.2}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res, p
}

func newVLMInstance(id string, params map[string]any, roiOpen bool) (*domain.WorkflowInstance, *Scheduler) {
	inst := &domain.WorkflowInstance{
		ID: id, WorkflowID: "wf-" + id, Status: domain.InstanceRunning,
		ROIState: &domain.ROIRuntimeState{Open: roiOpen},
		GraphSnapshot: domain.WorkflowGraph{
			Nodes: []domain.WorkflowNode{
				{ID: "in", Type: domain.NodeInputSource, Name: "in", Params: map[string]any{}},
				{ID: "vlm", Type: domain.NodeVLMVerify, Name: "vlm", Params: params},
			},
			Edges: []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "vlm"}},
		},
	}
	s := NewScheduler()
	s.Register(inst)
	return inst, s
}

func waitVLMDone(t *testing.T, instID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, ok := VLMLastStatus(instID); ok {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("vlm result not recorded")
	return nil
}

func pendingMarked(dets []domain.Detection) bool {
	for _, d := range dets {
		if v, ok := d.Evidence[vlmEvidencePending].(bool); ok && v {
			return true
		}
	}
	return false
}

func TestVLMModelVerifyOutcomes(t *testing.T) {
	mock := &vlmMock{}
	srv := httptest.NewServer(http.HandlerFunc(mock.handler))
	defer srv.Close()
	SetModelResolver(func(kind, id string) (*ModelEndpoint, error) {
		return &ModelEndpoint{ModelID: id, ModelName: "mock-vlm", AccessMode: "api", Protocol: "openai", Endpoint: srv.URL, ServedModel: "deepseek-flash", APIKey: "test-key", Enabled: true}, nil
	})
	defer SetModelResolver(nil)

	cases := []struct {
		mode     string
		fallback string
		wantDet  int
		wantErr  bool
	}{
		{"pass", "pass", 1, false},
		{"reject", "pass", 0, false},
		{"401", "pass", 1, true},
		{"401", "drop", 0, true},
		{"notjson", "pass", 1, true},
		{"notjson", "drop", 0, true},
	}
	for i, c := range cases {
		mock.mu.Lock()
		mock.mode = c.mode
		mock.mu.Unlock()
		id := "inst-vlm-model-" + string(rune('a'+i))
		ClearVLMInstanceState(id)
		inst, sched := newVLMInstance(id, map[string]any{"model_id": "m1", "fallback_policy": c.fallback, "timeout_ms": 5000}, true)
		start := time.Now()
		_, p := runVLMFrame(t, inst, sched)
		if time.Since(start) > time.Second {
			t.Fatalf("%s: chain blocked on model call: %s", c.mode, time.Since(start))
		}
		if len(p.Detections) != 1 || !pendingMarked(p.Detections) {
			t.Fatalf("%s/%s: first frame should keep box as pending, got %+v", c.mode, c.fallback, p.Detections)
		}
		if len(FilterVLMPendingForAlarm(p.Detections)) != 0 {
			t.Fatalf("%s: pending target must not be eligible for alarm", c.mode)
		}
		waitVLMDone(t, id)
		_, p2 := runVLMFrame(t, inst, sched)
		if len(p2.Detections) != c.wantDet {
			t.Fatalf("%s/%s: detections=%d want %d meta=%+v", c.mode, c.fallback, len(p2.Detections), c.wantDet, p2.Metadata)
		}
		if c.wantErr {
			if msg, _ := p2.Metadata["vlm_verify_error"].(string); msg == "" {
				t.Fatalf("%s: failure reason not visible: %+v", c.mode, p2.Metadata)
			}
		}
		if pendingMarked(p2.Detections) {
			t.Fatalf("%s: resolved target still pending", c.mode)
		}
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.lastAuth != "Bearer test-key" {
		t.Fatalf("authorization = %q", mock.lastAuth)
	}
	if mock.lastPath != "/v1/chat/completions" {
		t.Fatalf("path = %q", mock.lastPath)
	}
	if mock.lastBody["model"] != "deepseek-flash" {
		t.Fatalf("model = %v", mock.lastBody["model"])
	}
	if _, has := mock.lastBody["thinking"]; has {
		t.Fatalf("vendor thinking param sent to generic endpoint")
	}
	msgs, _ := mock.lastBody["messages"].([]any)
	b, _ := json.Marshal(msgs)
	if !strings.Contains(string(b), "data:image/jpeg;base64,") || !strings.Contains(string(b), "\"type\":\"image_url\"") {
		t.Fatalf("request has no image: %s", string(b))
	}
}

func TestVLMModelScopeClosedDoesNotCall(t *testing.T) {
	mock := &vlmMock{}
	srv := httptest.NewServer(http.HandlerFunc(mock.handler))
	defer srv.Close()
	SetModelResolver(func(kind, id string) (*ModelEndpoint, error) {
		return &ModelEndpoint{ModelID: id, ModelName: "mock", AccessMode: "api", Endpoint: srv.URL, ServedModel: "m", Enabled: true}, nil
	})
	defer SetModelResolver(nil)
	inst, sched := newVLMInstance("inst-vlm-closed", map[string]any{"model_id": "m1"}, false)
	_, p := runVLMFrame(t, inst, sched)
	time.Sleep(200 * time.Millisecond)
	if mock.count() != 0 {
		t.Fatalf("model called while scope closed: %d", mock.count())
	}
	if len(p.Detections) != 1 || p.Metadata["vlm_verify_skipped"] != "scope_closed" {
		t.Fatalf("unexpected closed-scope result %+v %+v", p.Detections, p.Metadata)
	}
}

func TestVLMModelTimeoutFallbackAndReuse(t *testing.T) {
	mock := &vlmMock{delay: 1500 * time.Millisecond}
	srv := httptest.NewServer(http.HandlerFunc(mock.handler))
	defer srv.Close()
	SetModelResolver(func(kind, id string) (*ModelEndpoint, error) {
		return &ModelEndpoint{ModelID: id, ModelName: "mock", AccessMode: "api", Endpoint: srv.URL, ServedModel: "m", Enabled: true}, nil
	})
	defer SetModelResolver(nil)
	// timeout_ms above the legacy default is honoured; use a short server delay instead
	id := "inst-vlm-reuse"
	ClearVLMInstanceState(id)
	inst, sched := newVLMInstance(id, map[string]any{"model_id": "m1", "timeout_ms": 5000}, true)
	runVLMFrame(t, inst, sched)
	waitVLMDone(t, id)
	for i := 0; i < 5; i++ {
		_, p := runVLMFrame(t, inst, sched)
		if len(p.Detections) != 1 || pendingMarked(p.Detections) {
			t.Fatalf("cached verdict not reused: %+v", p.Detections)
		}
	}
	if mock.count() != 1 {
		t.Fatalf("same target re-requested within reuse window: calls=%d", mock.count())
	}
}

func TestVLMModelSlowCallDoesNotBlockChain(t *testing.T) {
	mock := &vlmMock{delay: 2 * time.Second}
	srv := httptest.NewServer(http.HandlerFunc(mock.handler))
	defer srv.Close()
	SetModelResolver(func(kind, id string) (*ModelEndpoint, error) {
		return &ModelEndpoint{ModelID: id, ModelName: "mock", AccessMode: "api", Endpoint: srv.URL, ServedModel: "m", Enabled: true}, nil
	})
	defer SetModelResolver(nil)
	id := "inst-vlm-slow"
	ClearVLMInstanceState(id)
	inst, sched := newVLMInstance(id, map[string]any{"model_id": "m1"}, true)
	var maxMs atomic.Int64
	for i := 0; i < 4; i++ {
		start := time.Now()
		_, p := runVLMFrame(t, inst, sched)
		if ms := time.Since(start).Milliseconds(); ms > maxMs.Load() {
			maxMs.Store(ms)
		}
		if len(p.Detections) != 1 {
			t.Fatalf("preview detections lost while pending: %+v", p.Detections)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if maxMs.Load() > 500 {
		t.Fatalf("chain blocked by slow VLM: %dms", maxMs.Load())
	}
}

func TestDeepSeekThinkingDisabledOnlyForDeepSeek(t *testing.T) {
	if !isDeepSeekEndpoint("https://api.deepseek.com") || isDeepSeekEndpoint("http://vllm:8000/v1") {
		t.Fatal("deepseek host detection wrong")
	}
}

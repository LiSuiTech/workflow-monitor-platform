package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func runServerChain(t *testing.T, nodes []domain.WorkflowNode, edges []domain.WorkflowEdge, instID string, dets []domain.Detection, meta map[string]any, tsMs int64) FramePayload {
	t.Helper()
	sched := NewScheduler()
	inst := &domain.WorkflowInstance{
		ID: instID, WorkflowID: "wf-server-test", Status: domain.InstanceRunning,
		GraphSnapshot: domain.WorkflowGraph{Nodes: nodes, Edges: edges},
	}
	sched.Register(inst)
	_, payload, err := sched.ProcessWithTrace(ProcessFrameInput{
		Instance: inst, DeviceID: "srv-1", FrameID: "f-1",
		Timestamp: time.UnixMilli(tsMs).UTC(), RawDetections: dets, Metadata: meta,
	})
	if err != nil {
		t.Fatalf("ProcessWithTrace: %v", err)
	}
	return payload
}

func chainOf(items ...domain.WorkflowNode) ([]domain.WorkflowNode, []domain.WorkflowEdge) {
	nodes := []domain.WorkflowNode{{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{"source_kind": "prometheus"}}}
	edges := []domain.WorkflowEdge{}
	prev := "in"
	for _, n := range items {
		nodes = append(nodes, n)
		edges = append(edges, domain.WorkflowEdge{ID: "e-" + n.ID, Source: prev, Target: n.ID})
		prev = n.ID
	}
	return nodes, edges
}

func mo(p FramePayload) map[string]any {
	m, _ := p.Metadata["model_output"].(map[string]any)
	return m
}

func num(v any) float64 {
	f, _ := toFloat(v)
	return f
}

func TestMetricAnomalyZScoreAndBaseline(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "ma", Type: domain.NodeMetricAnomaly, Name: "时序异常推理", Params: map[string]any{
		"method": "zscore", "threshold": 2.5, "window_size": 10,
	}})
	inst := "inst-ma-z"
	var p FramePayload
	for i, v := range []float64{10, 11, 9, 10, 10.5, 9.5} {
		p = runServerChain(t, nodes, edges, inst, nil, map[string]any{"metrics": map[string]any{"cpu": v}}, int64(1000+i*1000))
	}
	if b, _ := mo(p)["is_anomaly"].(bool); b {
		t.Fatalf("stable series should not be anomaly: %+v", mo(p))
	}
	p = runServerChain(t, nodes, edges, inst, nil, map[string]any{"metrics": map[string]any{"cpu": 95.0}}, 9000)
	out := mo(p)
	if b, _ := out["is_anomaly"].(bool); !b {
		t.Fatalf("spike should be anomaly: %+v", out)
	}
	if out["severity"] == "normal" || out["severity"] == nil {
		t.Fatalf("severity should be warning/critical: %+v", out)
	}
	if p.Metadata["is_anomaly"] != true {
		t.Fatalf("top-level is_anomaly missing: %+v", p.Metadata)
	}
	found := false
	for _, s := range p.ExecPath {
		if s == "wm/metric_anomaly" {
			found = true
		}
	}
	if !found {
		t.Fatalf("exec path missing wm/metric_anomaly: %v", p.ExecPath)
	}

	nodes, edges = chainOf(domain.WorkflowNode{ID: "ma", Type: domain.NodeMetricAnomaly, Params: map[string]any{
		"method": "baseline_range", "min_value": 0, "max_value": 80,
	}})
	p = runServerChain(t, nodes, edges, "inst-ma-base", nil, map[string]any{"metrics": []any{
		map[string]any{"metric": "disk", "value": 91.0, "host": "h1"},
		map[string]any{"metric": "cpu", "value": 20.0, "host": "h1"},
	}}, 1000)
	out = mo(p)
	if b, _ := out["is_anomaly"].(bool); !b || num(out["anomaly_count"]) != 1 {
		t.Fatalf("baseline_range expected 1 anomaly: %+v", out)
	}

	nodes, edges = chainOf(domain.WorkflowNode{ID: "ma", Type: domain.NodeMetricAnomaly, Params: map[string]any{
		"method": "pct_change", "threshold": 30,
	}})
	runServerChain(t, nodes, edges, "inst-ma-pct", nil, map[string]any{"metrics": map[string]any{"mem": 100.0}}, 1000)
	p = runServerChain(t, nodes, edges, "inst-ma-pct", nil, map[string]any{"metrics": map[string]any{"mem": 150.0}}, 2000)
	if b, _ := mo(p)["is_anomaly"].(bool); !b {
		t.Fatalf("pct_change 50%% should be anomaly: %+v", mo(p))
	}
}

func TestLLMJudgeHTTPAndFallback(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if req["model"] != "judge-model" {
			t.Errorf("model not forwarded: %v", req["model"])
		}
		content := "```json\n{\"need_alert\": true, \"severity\": \"critical\", \"confidence\": 0.92, \"root_cause\": \"磁盘写满\", \"suggestion\": \"清理日志\"}\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	defer srv.Close()

	nodes, edges := chainOf(domain.WorkflowNode{ID: "llm", Type: domain.NodeLLMJudge, Params: map[string]any{
		"endpoint": srv.URL + "/v1/chat/completions", "api_key": "k-test", "model": "judge-model", "timeout_sec": 5,
	}})
	p := runServerChain(t, nodes, edges, "inst-llm", nil, map[string]any{"metrics": map[string]any{"disk": 99.0}}, 1000)
	out := mo(p)
	if out["root_cause"] != "磁盘写满" || out["severity"] != "critical" || out["need_alert"] != true {
		t.Fatalf("llm output not merged: %+v", out)
	}
	if gotAuth != "Bearer k-test" {
		t.Fatalf("auth header = %q", gotAuth)
	}

	nodes, edges = chainOf(domain.WorkflowNode{ID: "llm", Type: domain.NodeLLMJudge, Params: map[string]any{"fallback_mode": "pass_through"}})
	dets := []domain.Detection{{Label: "cpu", Confidence: 0.9}}
	p = runServerChain(t, nodes, edges, "inst-llm-pass", dets, nil, 1000)
	if len(p.Detections) != 1 || p.Metadata["llm_judge_reason"] == nil {
		t.Fatalf("pass_through fallback failed: dets=%d meta=%+v", len(p.Detections), p.Metadata)
	}
	nodes, edges = chainOf(domain.WorkflowNode{ID: "llm", Type: domain.NodeLLMJudge, Params: map[string]any{"fallback_mode": "block"}})
	p = runServerChain(t, nodes, edges, "inst-llm-block", dets, nil, 1000)
	if len(p.Detections) != 0 || p.Metadata["llm_judge_blocked"] != true {
		t.Fatalf("block fallback failed: dets=%d meta=%+v", len(p.Detections), p.Metadata)
	}
}

func metricList() map[string]any {
	return map[string]any{"metrics": []any{
		map[string]any{"metric": "cpu", "value": 91.0, "host": "h1"},
		map[string]any{"metric": "cpu", "value": 88.0, "host": "h2"},
		map[string]any{"metric": "cpu", "value": 40.0, "host": "h3"},
	}}
}

func TestListFilterMatchModes(t *testing.T) {
	dets := []domain.Detection{{Label: "cpu", Confidence: 0.9}}
	nodes, edges := chainOf(domain.WorkflowNode{ID: "lf", Type: domain.NodeListFilter, Params: map[string]any{
		"field": "value", "operator": ">", "target_value": 85, "match_mode": "count_gte", "min_count": 2,
	}})
	p := runServerChain(t, nodes, edges, "inst-lf-1", dets, metricList(), 1000)
	if num(p.Metadata["matched_count"]) != 2 || p.Metadata["list_filter_passed"] != true || len(p.Detections) != 1 {
		t.Fatalf("count_gte 2 should pass: %+v dets=%d", p.Metadata, len(p.Detections))
	}
	nodes, edges = chainOf(domain.WorkflowNode{ID: "lf", Type: domain.NodeListFilter, Params: map[string]any{
		"field": "value", "operator": ">", "target_value": 85, "match_mode": "count_gte", "min_count": 3,
	}})
	p = runServerChain(t, nodes, edges, "inst-lf-2", dets, metricList(), 1000)
	if p.Metadata["list_filter_passed"] != false || len(p.Detections) != 0 {
		t.Fatalf("count_gte 3 should block: %+v dets=%d", p.Metadata, len(p.Detections))
	}
	nodes, edges = chainOf(domain.WorkflowNode{ID: "lf", Type: domain.NodeListFilter, Params: map[string]any{
		"field": "value", "operator": ">", "target_value": 30, "match_mode": "all",
	}})
	p = runServerChain(t, nodes, edges, "inst-lf-3", dets, metricList(), 1000)
	if p.Metadata["list_filter_passed"] != true {
		t.Fatalf("all should pass: %+v", p.Metadata)
	}
	nodes, edges = chainOf(domain.WorkflowNode{ID: "lf", Type: domain.NodeListFilter, Params: map[string]any{
		"source_field": "detections", "field": "label", "operator": "contains", "target_value": "person", "match_mode": "any",
	}})
	p = runServerChain(t, nodes, edges, "inst-lf-4", []domain.Detection{{Label: "person", Confidence: 0.9}, {Label: "car", Confidence: 0.9}}, nil, 1000)
	if len(p.Detections) != 1 || p.Detections[0].Label != "person" {
		t.Fatalf("detections contains filter: %+v", p.Detections)
	}
}

func TestParamJudgeAndOr(t *testing.T) {
	dets := []domain.Detection{{Label: "cpu", Confidence: 0.9}}
	meta := map[string]any{"model_output": map[string]any{"is_anomaly": true, "severity": "critical", "confidence": 0.9, "need_alert": true}}
	nodes, edges := chainOf(domain.WorkflowNode{ID: "pj", Type: domain.NodeParamJudge, Params: map[string]any{
		"logic": "AND", "rules": []any{
			map[string]any{"field": "severity", "operator": "==", "value": "critical"},
			map[string]any{"field": "confidence", "operator": ">=", "value": 0.8},
			map[string]any{"field": "need_alert", "operator": "==", "value": true},
		},
	}})
	p := runServerChain(t, nodes, edges, "inst-pj-1", dets, meta, 1000)
	if p.Metadata["param_judge_passed"] != true || len(p.Detections) != 1 {
		t.Fatalf("AND should pass: %+v", p.Metadata)
	}
	nodes, edges = chainOf(domain.WorkflowNode{ID: "pj", Type: domain.NodeParamJudge, Params: map[string]any{
		"logic": "AND", "rules": []any{
			map[string]any{"field": "severity", "operator": "in", "value": "warning,normal"},
		},
	}})
	p = runServerChain(t, nodes, edges, "inst-pj-2", dets, meta, 1000)
	if p.Metadata["param_judge_passed"] != false || len(p.Detections) != 0 {
		t.Fatalf("AND should block: %+v dets=%d", p.Metadata, len(p.Detections))
	}
	nodes, edges = chainOf(domain.WorkflowNode{ID: "pj", Type: domain.NodeParamJudge, Params: map[string]any{
		"logic": "OR", "rules": []any{
			map[string]any{"field": "severity", "operator": "==", "value": "warning"},
			map[string]any{"field": "is_anomaly", "operator": "==", "value": true},
		},
	}})
	p = runServerChain(t, nodes, edges, "inst-pj-3", dets, meta, 1000)
	if p.Metadata["param_judge_passed"] != true {
		t.Fatalf("OR should pass: %+v", p.Metadata)
	}
}

func TestDurationWindowDebounceAndReset(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "dw", Type: domain.NodeDurationWindow, Params: map[string]any{
		"min_consecutive": 3, "min_duration_sec": 0,
	}})
	hit := []domain.Detection{{Label: "cpu", Confidence: 0.9, Evidence: map[string]any{"host": "h1"}}}
	inst := "inst-dw"
	for i := 1; i <= 2; i++ {
		p := runServerChain(t, nodes, edges, inst, hit, nil, int64(i*1000))
		if p.Metadata["duration_window_passed"] != false || len(p.Detections) != 0 {
			t.Fatalf("hit %d should be held back: %+v", i, p.Metadata)
		}
	}
	p := runServerChain(t, nodes, edges, inst, hit, nil, 3000)
	if p.Metadata["duration_window_passed"] != true || len(p.Detections) != 1 {
		t.Fatalf("3rd consecutive hit should pass: %+v", p.Metadata)
	}
	p = runServerChain(t, nodes, edges, inst, nil, nil, 4000)
	if num(p.Metadata["duration_window_count"]) != 0 {
		t.Fatalf("recovery should reset count: %+v", p.Metadata)
	}
	p = runServerChain(t, nodes, edges, inst, hit, nil, 5000)
	if p.Metadata["duration_window_passed"] != false {
		t.Fatalf("after reset first hit should be held: %+v", p.Metadata)
	}
}

func TestFaultCorrelateAggregation(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "fc", Type: domain.NodeFaultCorrelate, Params: map[string]any{
		"window_sec": 60, "group_by": "host", "dedup": true,
	}})
	inst := "inst-fc"
	d1 := []domain.Detection{{Label: "cpu", Confidence: 0.9, Evidence: map[string]any{"host": "h1"}}}
	d2 := []domain.Detection{{Label: "mem", Confidence: 0.9, Evidence: map[string]any{"host": "h2"}}}
	runServerChain(t, nodes, edges, inst, d1, nil, 1000)
	runServerChain(t, nodes, edges, inst, d1, nil, 2000)
	p := runServerChain(t, nodes, edges, inst, d2, nil, 3000)
	if num(p.Metadata["correlated_count"]) != 2 {
		t.Fatalf("expected 2 correlated after dedup: %+v", p.Metadata)
	}
	targets, _ := p.Metadata["affected_targets"].([]any)
	if len(targets) != 2 {
		t.Fatalf("expected 2 affected targets: %+v", p.Metadata["affected_targets"])
	}
	if s, _ := p.Metadata["correlation_summary"].(string); s == "" {
		t.Fatalf("missing summary")
	}
	p = runServerChain(t, nodes, edges, inst, d2, nil, 120000)
	if num(p.Metadata["correlated_count"]) != 1 {
		t.Fatalf("events outside window should expire: %+v", p.Metadata)
	}
}

func TestOpsWebhookHTTP(t *testing.T) {
	var gotMethod string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	nodes, edges := chainOf(domain.WorkflowNode{ID: "wh", Type: domain.NodeOpsWebhook, Params: map[string]any{
		"webhook_url": srv.URL, "method": "PUT", "action": "restart_service",
		"template": "动作 {{action}} 根因 {{root_cause}}", "include_model_output": true, "timeout_sec": 3,
	}})
	dets := []domain.Detection{{Label: "disk", Confidence: 1}}
	p := runServerChain(t, nodes, edges, "inst-wh", dets, map[string]any{"model_output": map[string]any{"root_cause": "磁盘写满"}}, 1000)
	if gotMethod != http.MethodPut || p.Metadata["ops_webhook_ok"] != true {
		t.Fatalf("webhook not delivered: method=%s meta=%+v", gotMethod, p.Metadata)
	}
	if gotBody["action"] != "restart_service" || gotBody["message"] != "动作 restart_service 根因 磁盘写满" {
		t.Fatalf("unexpected body: %+v", gotBody)
	}
	if _, ok := gotBody["model_output"]; !ok {
		t.Fatalf("model_output missing: %+v", gotBody)
	}
	gotMethod = ""
	p = runServerChain(t, nodes, edges, "inst-wh", nil, nil, 2000)
	if gotMethod != "" || p.Metadata["ops_webhook_skipped"] == nil {
		t.Fatalf("no anomaly should skip webhook: %q %+v", gotMethod, p.Metadata)
	}
}

func TestServerNodeTypesMapped(t *testing.T) {
	for _, tc := range []struct {
		in   domain.NodeType
		want string
	}{
		{domain.NodeMetricAnomaly, "wm/metric_anomaly"},
		{domain.NodeLLMJudge, "wm/llm_judge"},
		{domain.NodeListFilter, "wm/list_filter"},
		{domain.NodeParamJudge, "wm/param_judge"},
		{domain.NodeDurationWindow, "wm/duration_window"},
		{domain.NodeFaultCorrelate, "wm/fault_correlate"},
		{domain.NodeOpsWebhook, "wm/ops_webhook"},
	} {
		if got := mapNodeType(tc.in); got != tc.want {
			t.Errorf("mapNodeType(%s)=%s want %s", tc.in, got, tc.want)
		}
	}
}

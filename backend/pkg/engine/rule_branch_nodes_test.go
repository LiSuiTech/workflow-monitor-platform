package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func metricsMeta(items ...map[string]any) map[string]any {
	arr := make([]any, 0, len(items))
	for _, it := range items {
		arr = append(arr, it)
	}
	return map[string]any{"metrics": arr}
}

func TestSlidingWindowAggregation(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "sw", Type: domain.NodeSlidingWindow, Params: map[string]any{
		"group_by": "host_metric", "window_type": "count", "window_size": 3,
		"exceed_operator": ">=", "exceed_value": 80,
	}})
	base := time.Now().UnixMilli()
	var p FramePayload
	for i, v := range []float64{70, 86, 90, 92} {
		p = runServerChain(t, nodes, edges, "inst-sw", nil, metricsMeta(
			map[string]any{"host": "h1", "metric": "memory_used_pct", "value": v},
			map[string]any{"host": "h1", "metric": "temperature", "value": 50 + float64(i)},
		), base+int64(i)*60000)
	}
	m := mo(p)
	// 最近 3 个样本 86,90,92
	if num(m["memory_avg"]) != 89.333 || num(m["memory_max"]) != 92 || num(m["memory_min"]) != 86 || num(m["memory_last"]) != 92 {
		b, _ := json.Marshal(m)
		t.Fatalf("unexpected memory aggregates: %s", b)
	}
	if num(m["memory_exceed_sec"]) != 120 {
		t.Fatalf("expected exceed 120s, got %v", m["memory_exceed_sec"])
	}
	if num(m["temperature_last"]) != 53 || num(m["temperature_avg"]) != 52 {
		t.Fatalf("unexpected temperature aggregates: %v %v", m["temperature_last"], m["temperature_avg"])
	}
	aggs, _ := p.Metadata["window_aggregates"].([]any)
	if len(aggs) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(aggs))
	}
}

func TestSlidingWindowTimeWindow(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "sw", Type: domain.NodeSlidingWindow, Params: map[string]any{
		"group_by": "metric", "window_type": "time", "window_sec": 90,
	}})
	base := time.Now().UnixMilli()
	var p FramePayload
	for i, v := range []float64{10, 20, 30} {
		p = runServerChain(t, nodes, edges, "inst-sw-time", nil, metricsMeta(map[string]any{"host": "h1", "metric": "cpu", "value": v}), base+int64(i)*60000)
	}
	m := mo(p)
	if num(m["cpu_avg"]) != 25 || num(m["cpu_min"]) != 20 {
		t.Fatalf("time window should keep last 90s (20,30): avg=%v min=%v", m["cpu_avg"], m["cpu_min"])
	}
}

func branchGraph(mode string, urls map[string]string) ([]domain.WorkflowNode, []domain.WorkflowEdge) {
	rules := []any{
		map[string]any{"id": "a", "name": "内存高通知", "priority": 1, "logic": "AND", "conditions": []any{
			map[string]any{"field": "memory_avg", "operator": ">=", "value": 85},
			map[string]any{"field": "memory_exceed_sec", "operator": ">=", "value": 120},
		}},
		map[string]any{"id": "b", "name": "温度严重开工单", "priority": 2, "logic": "AND", "conditions": []any{
			map[string]any{"field": "temperature_last", "operator": ">=", "value": 80},
		}},
		map[string]any{"id": "c", "name": "温度恢复", "priority": 3, "logic": "AND", "conditions": []any{
			map[string]any{"field": "temperature_last", "operator": "<", "value": 60},
		}},
		map[string]any{"id": "d", "name": "紧急处置", "priority": 10, "logic": "AND", "conditions": []any{
			map[string]any{"field": "memory_avg", "operator": ">=", "value": 90},
			map[string]any{"field": "temperature_last", "operator": ">=", "value": 75},
		}},
	}
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Params: map[string]any{}},
		{ID: "mr", Type: domain.NodeMultiRule, Params: map[string]any{"match_mode": mode, "rules": rules}},
	}
	edges := []domain.WorkflowEdge{{ID: "e0", Source: "in", Target: "mr"}}
	for _, k := range []string{"a", "b", "c", "d", "default"} {
		nodes = append(nodes, domain.WorkflowNode{ID: "out-" + k, Type: domain.NodeOpsWebhook, Params: map[string]any{"webhook_url": urls[k], "only_when_alarm": false}})
		h := "rule_" + k
		if k == "default" {
			h = "default"
		}
		edges = append(edges, domain.WorkflowEdge{ID: "e-" + k, Source: "mr", Target: "out-" + k, SourceHandle: h})
	}
	return nodes, edges
}

func TestMultiRuleBranching(t *testing.T) {
	hits := map[string]*int32{}
	urls := map[string]string{}
	servers := []*httptest.Server{}
	for _, k := range []string{"a", "b", "c", "d", "default"} {
		var c int32
		hits[k] = &c
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&c, 1)
			w.WriteHeader(200)
		}))
		servers = append(servers, srv)
		urls[k] = srv.URL
	}
	defer func() {
		for _, s := range servers {
			s.Close()
		}
	}()
	reset := func() {
		for _, c := range hits {
			atomic.StoreInt32(c, 0)
		}
	}
	got := func() string {
		parts := []string{}
		for _, k := range []string{"a", "b", "c", "d", "default"} {
			if atomic.LoadInt32(hits[k]) > 0 {
				parts = append(parts, k)
			}
		}
		return strings.Join(parts, ",")
	}
	cases := []struct {
		name string
		mode string
		mo   map[string]any
		want string
	}{
		{"memory notify", "highest", map[string]any{"memory_avg": 87.0, "memory_exceed_sec": 180.0, "temperature_last": 65.0}, "a"},
		{"temperature ticket", "highest", map[string]any{"memory_avg": 50.0, "temperature_last": 82.0}, "b"},
		{"urgent highest priority", "highest", map[string]any{"memory_avg": 91.0, "memory_exceed_sec": 200.0, "temperature_last": 85.0}, "d"},
		{"all matched fan out", "all", map[string]any{"memory_avg": 91.0, "memory_exceed_sec": 200.0, "temperature_last": 85.0}, "a,b,d"},
		{"recovery", "highest", map[string]any{"memory_avg": 40.0, "temperature_last": 55.0}, "c"},
		{"default", "highest", map[string]any{"memory_avg": 40.0, "temperature_last": 65.0}, "default"},
	}
	for i, c := range cases {
		reset()
		nodes, edges := branchGraph(c.mode, urls)
		p := runServerChain(t, nodes, edges, "inst-mr-"+string(rune('a'+i)), nil, map[string]any{"model_output": c.mo}, time.Now().UnixMilli())
		if g := got(); g != c.want {
			t.Fatalf("%s: branches hit %q want %q routed=%v", c.name, g, c.want, p.Metadata["routed_handles"])
		}
	}
}

func TestMultiRuleBetweenAndOr(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "mr", Type: domain.NodeMultiRule, Params: map[string]any{"rules": []any{
		map[string]any{"id": "x", "name": "区间或严重", "logic": "OR", "conditions": []any{
			map[string]any{"field": "temperature_last", "operator": "between", "value": 60, "value_to": 70},
			map[string]any{"field": "severity", "operator": "==", "value": "critical"},
		}},
	}}})
	p := runServerChain(t, nodes, edges, "inst-mr-bt", nil, map[string]any{"model_output": map[string]any{"temperature_last": 65.0}}, time.Now().UnixMilli())
	routes, _ := p.Metadata["routed_handles"].([]any)
	if len(routes) != 1 || routes[0] != "rule_x" {
		t.Fatalf("expected rule_x, got %v eval=%v", routes, p.Metadata["rule_evaluations"])
	}
}

func TestVLLMAndPromptFailWithoutService(t *testing.T) {
	SetModelResolver(func(kind, id string) (*ModelEndpoint, error) {
		return &ModelEndpoint{ModelID: id, ModelName: "vLLM 研判模型", AccessMode: "api", Protocol: "openai", Enabled: true}, nil
	})
	defer SetModelResolver(nil)
	nodes, edges := chainOf(
		domain.WorkflowNode{ID: "vl", Type: domain.NodeVLLMJudge, Params: map[string]any{"model_id": "m-vllm"}},
		domain.WorkflowNode{ID: "pc", Type: domain.NodePromptCall, Params: map[string]any{"model_id": "m-vllm", "prompt": "判断 {{memory_avg}}"}},
	)
	p := runServerChain(t, nodes, edges, "inst-vllm-none", nil, metricsMeta(map[string]any{"metric": "memory", "value": 90}), time.Now().UnixMilli())
	if p.Metadata["vllm_status"] != "not_connected" || p.Metadata["vllm_called"] != false {
		t.Fatalf("vllm should be not_connected: %v %v %v", p.Metadata["vllm_status"], p.Metadata["vllm_called"], p.Metadata["vllm_error"])
	}
	if p.Metadata["prompt_status"] != "not_connected" || p.Metadata["prompt_called"] != false {
		t.Fatalf("prompt should be not_connected: %v %v", p.Metadata["prompt_status"], p.Metadata["prompt_called"])
	}
	// 未选择模型
	nodes, edges = chainOf(domain.WorkflowNode{ID: "pc", Type: domain.NodePromptCall, Params: map[string]any{"prompt": "x"}})
	p = runServerChain(t, nodes, edges, "inst-prompt-none", nil, nil, time.Now().UnixMilli())
	if p.Metadata["prompt_called"] != false || p.Metadata["prompt_error"] == nil {
		t.Fatalf("prompt without model must fail explicitly: %v", p.Metadata)
	}
}

func TestVLLMCallsOpenAICompatibleAndParses(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		raw, _ := json.Marshal(b)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"severity\":\"critical\",\"need_alert\":true,\"confidence\":0.9,\"root_cause\":\"内存泄漏\"}"}}]}`))
	}))
	defer srv.Close()
	SetModelResolver(func(kind, id string) (*ModelEndpoint, error) {
		return &ModelEndpoint{ModelID: id, ModelName: "mock-vllm", AccessMode: "api", Protocol: "openai", Endpoint: srv.URL, ServedModel: "qwen", Enabled: true}, nil
	})
	defer SetModelResolver(nil)
	nodes, edges := chainOf(domain.WorkflowNode{ID: "vl", Type: domain.NodeVLLMJudge, Params: map[string]any{"model_id": "m1", "prompt": "内存均值 {{memory_avg}}"}})
	p := runServerChain(t, nodes, edges, "inst-vllm-ok", nil, map[string]any{"model_output": map[string]any{"memory_avg": 91.5}}, time.Now().UnixMilli())
	m := mo(p)
	if p.Metadata["vllm_status"] != "success" || m["severity"] != "critical" || m["root_cause"] != "内存泄漏" {
		t.Fatalf("vllm parse failed: %v %v", p.Metadata["vllm_status"], m)
	}
	if !strings.Contains(gotBody, "内存均值 91.5") {
		t.Fatalf("prompt placeholder not rendered: %s", gotBody)
	}
}

func TestPythonScriptMain(t *testing.T) {
	if pythonBinary() == "" {
		t.Skip("python3 not installed")
	}
	script := "def main(inputs):\n    inputs['metadata']['py_seen'] = len(inputs['metadata'].get('metrics', []))\n    inputs['metadata']['metrics'] = [m for m in inputs['metadata']['metrics'] if m['value'] > 50]\n    return inputs\n"
	nodes, edges := chainOf(
		domain.WorkflowNode{ID: "py", Type: domain.NodePythonPost, Params: map[string]any{"script": script, "exec_mode": "script"}},
		domain.WorkflowNode{ID: "lf", Type: domain.NodeListFilter, Params: map[string]any{"source_field": "metrics", "field": "value", "operator": ">", "target_value": 0, "match_mode": "any"}},
	)
	p := runServerChain(t, nodes, edges, "inst-py-ok", nil, metricsMeta(
		map[string]any{"metric": "a", "value": 10.0}, map[string]any{"metric": "b", "value": 80.0}), time.Now().UnixMilli())
	if p.Metadata["python_exec_status"] != "success" || num(p.Metadata["py_seen"]) != 2 {
		t.Fatalf("python not executed: %v %v", p.Metadata["python_exec_status"], p.Metadata["py_seen"])
	}
	if items := metricItems(&p); len(items) != 1 || items[0]["metric"] != "b" {
		t.Fatalf("downstream should read python output, got %v", items)
	}
	if !strings.Contains(strings.Join(p.ExecPath, ","), "wm/list_filter") {
		t.Fatalf("downstream not executed: %v", p.ExecPath)
	}
}

func TestPythonScriptFailures(t *testing.T) {
	if pythonBinary() == "" {
		t.Skip("python3 not installed")
	}
	for name, script := range map[string]string{
		"exception": "def main(inputs):\n    raise ValueError('boom')\n",
		"bad type":  "def main(inputs):\n    return 3\n",
		"dropped":   "def main(inputs):\n    return {'metadata': {}}\n",
	} {
		nodes, edges := chainOf(domain.WorkflowNode{ID: "py", Type: domain.NodePythonPost, Params: map[string]any{"script": script, "exec_mode": "script"}})
		sched := NewScheduler()
		inst := &domain.WorkflowInstance{ID: "inst-py-fail-" + name, WorkflowID: "wf", Status: domain.InstanceRunning, GraphSnapshot: domain.WorkflowGraph{Nodes: nodes, Edges: edges}}
		sched.Register(inst)
		_, p, err := sched.ProcessWithTrace(ProcessFrameInput{Instance: inst, DeviceID: "d", FrameID: "f", Timestamp: time.Now(), Metadata: metricsMeta(map[string]any{"metric": "a", "value": 1.0})})
		if err == nil && p.Metadata["python_exec_status"] != "failed" {
			t.Fatalf("%s: expected explicit failure, err=%v meta=%v", name, err, p.Metadata["python_exec_status"])
		}
	}
}

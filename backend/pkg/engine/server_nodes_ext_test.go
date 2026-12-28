package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func series(metric string, values ...float64) map[string]any {
	return map[string]any{"metrics": []map[string]any{{"metric": metric, "key": metric, "value": values[0], "host": "srv-1"}}}
}

func TestTrendForecastETA(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "tf", Type: domain.NodeTrendForecast, Params: map[string]any{
		"metric": "disk_used_pct", "window_size": 10, "threshold": 90, "direction": "above", "horizon_sec": 600, "alert_within_sec": 3600, "sample_interval_sec": 60,
	}})
	base := time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC).UnixMilli()
	var p FramePayload
	for i, v := range []float64{50, 55, 60, 65, 70} {
		p = runServerChain(t, nodes, edges, "inst-trend", nil, series("disk_used_pct", v), base+int64(i)*60000)
	}
	m := mo(p)
	if m["trend"] != "rising" {
		t.Fatalf("trend=%v want rising; mo=%v", m["trend"], m)
	}
	// 每 60 秒涨 5，斜率 5/60 每秒；当前 70，到 90 还需 240 秒
	if got := num(m["eta_sec"]); got < 235 || got > 245 {
		t.Fatalf("eta_sec=%v want ~240", got)
	}
	if got := num(m["forecast_value"]); got < 119 || got > 121 {
		t.Fatalf("forecast_value=%v want ~120", got)
	}
	if b, _ := toBool(m["trend_anomaly"]); !b {
		t.Fatalf("expected trend anomaly, mo=%v", m)
	}
	if !containsPath(p.ExecPath, "wm/trend_forecast") {
		t.Fatalf("exec path %v", p.ExecPath)
	}
}

func TestLogAnomalyByLevelKeywordAndSurge(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "la", Type: domain.NodeLogAnomaly, Params: map[string]any{
		"levels": []any{"error", "fatal"}, "keywords": []any{"panic"}, "min_count": 2, "surge_ratio": 3, "baseline_window": 5,
	}})
	logs := []map[string]any{
		{"level": "info", "message": "started", "host": "srv-1"},
		{"level": "error", "message": "db timeout", "host": "srv-1"},
		{"level": "info", "message": "panic recovered", "host": "srv-1"},
		{"level": "warn", "message": "slow", "host": "srv-1"},
	}
	p := runServerChain(t, nodes, edges, "inst-log", nil, map[string]any{"logs": logs, "host": "srv-1"}, time.Now().UnixMilli())
	m := mo(p)
	if num(m["log_anomaly_count"]) != 2 {
		t.Fatalf("log_anomaly_count=%v want 2; %v", m["log_anomaly_count"], m)
	}
	if b, _ := toBool(m["log_anomaly"]); !b {
		t.Fatalf("expected log anomaly")
	}
	quiet := []map[string]any{{"level": "info", "message": "ok", "host": "srv-1"}}
	p = runServerChain(t, nodes, edges, "inst-log-quiet", nil, map[string]any{"logs": quiet, "host": "srv-1"}, time.Now().UnixMilli())
	if b, _ := toBool(mo(p)["log_anomaly"]); b {
		t.Fatalf("quiet logs should not be anomalous: %v", mo(p))
	}
}

func TestMetricThresholdRules(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "mt", Type: domain.NodeMetricThreshold, Params: map[string]any{
		"rules": []any{map[string]any{"metric": "cpu_pct", "operator": ">", "threshold": 85, "severity": "critical"}},
	}})
	meta := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 91.2, "host": "srv-1"}, {"metric": "mem_pct", "value": 40, "host": "srv-1"}}}
	p := runServerChain(t, nodes, edges, "inst-th", nil, meta, time.Now().UnixMilli())
	if b, _ := toBool(p.Metadata["metric_threshold_passed"]); !b {
		t.Fatalf("expected threshold hit: %v", p.Metadata)
	}
	if mo(p)["severity"] != "critical" {
		t.Fatalf("severity=%v", mo(p)["severity"])
	}
	meta = map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 20, "host": "srv-1"}}}
	p = runServerChain(t, nodes, edges, "inst-th", nil, meta, time.Now().UnixMilli())
	if b, _ := toBool(p.Metadata["metric_threshold_passed"]); b {
		t.Fatalf("expected no hit")
	}
	if len(p.Detections) != 0 {
		t.Fatalf("unmatched threshold should block downstream, got %d detections", len(p.Detections))
	}
}

func TestNoDataAlertEmptyMissingAndStale(t *testing.T) {
	nodes, edges := chainOf(domain.WorkflowNode{ID: "nd", Type: domain.NodeNoDataAlert, Params: map[string]any{
		"source_field": "metrics", "expected_metrics": []any{"up", "cpu_pct"}, "stale_sec": 30,
	}})
	p := runServerChain(t, nodes, edges, "inst-nd", nil, map[string]any{"metrics": []map[string]any{}, "host": "srv-1", "collect_error": "连不上 Prometheus"}, time.Now().UnixMilli())
	if b, _ := toBool(p.Metadata["no_data"]); !b {
		t.Fatalf("empty metrics should be no_data: %v", p.Metadata)
	}
	if len(p.Detections) == 0 {
		t.Fatalf("no data should produce an abnormal detection")
	}
	p = runServerChain(t, nodes, edges, "inst-nd2", nil, map[string]any{"metrics": []map[string]any{{"metric": "up", "value": 1}}, "host": "srv-1"}, time.Now().UnixMilli())
	if b, _ := toBool(p.Metadata["no_data"]); !b {
		t.Fatalf("missing cpu_pct should be no_data: %v", p.Metadata["no_data_reasons"])
	}
	full := map[string]any{"metrics": []map[string]any{{"metric": "up", "value": 1}, {"metric": "cpu_pct", "value": 10}}, "host": "srv-1"}
	p = runServerChain(t, nodes, edges, "inst-nd3", nil, full, time.Now().UnixMilli())
	if b, _ := toBool(p.Metadata["no_data"]); b {
		t.Fatalf("complete metrics should not be no_data: %v", p.Metadata["no_data_reasons"])
	}
}

func TestSilenceWindowSuppresses(t *testing.T) {
	nodes, edges := chainOf(
		domain.WorkflowNode{ID: "mt", Type: domain.NodeMetricThreshold, Params: map[string]any{"metric": "cpu_pct", "operator": ">", "threshold": 80}},
		domain.WorkflowNode{ID: "sw", Type: domain.NodeSilenceWindow, Params: map[string]any{
			"timezone": "Asia/Shanghai", "windows": []any{map[string]any{"start": "01:00", "end": "03:00", "reason": "夜间维护"}},
		}},
	)
	meta := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 95, "host": "srv-1"}}}
	// 2026-12-28 02:00 上海时间 = 2026-12-27 18:00 UTC
	inWin := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC).UnixMilli()
	p := runServerChain(t, nodes, edges, "inst-sw", nil, meta, inWin)
	if b, _ := toBool(p.Metadata["silenced"]); !b {
		t.Fatalf("expected silenced in window: %v", p.Metadata["silence_reason"])
	}
	if len(p.Detections) != 0 {
		t.Fatalf("silenced payload should drop detections")
	}
	outWin := time.Date(2026, 12, 28, 4, 0, 0, 0, time.UTC).UnixMilli() // 12:00 上海
	p = runServerChain(t, nodes, edges, "inst-sw", nil, meta, outWin)
	if b, _ := toBool(p.Metadata["silenced"]); b {
		t.Fatalf("should not silence outside window")
	}
	if len(p.Detections) == 0 {
		t.Fatalf("outside window detection should pass")
	}
	nodes2, edges2 := chainOf(domain.WorkflowNode{ID: "sw", Type: domain.NodeSilenceWindow, Params: map[string]any{"maintenance": true}})
	p = runServerChain(t, nodes2, edges2, "inst-sw2", nil, meta, outWin)
	if b, _ := toBool(p.Metadata["silenced"]); !b {
		t.Fatalf("maintenance flag should silence")
	}
}

func TestSeverityMapping(t *testing.T) {
	nodes, edges := chainOf(
		domain.WorkflowNode{ID: "mt", Type: domain.NodeMetricThreshold, Params: map[string]any{"metric": "cpu_pct", "operator": ">", "threshold": 80, "severity": "warning"}},
		domain.WorkflowNode{ID: "sm", Type: domain.NodeSeverityMap, Params: map[string]any{"rules": []any{
			map[string]any{"field": "threshold_matched_count", "operator": ">=", "value": 2, "severity": "critical"},
			map[string]any{"field": "anomaly_type", "operator": "==", "value": "metric_threshold", "severity": "warning"},
		}}},
	)
	meta := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 95, "host": "a"}, {"metric": "cpu_pct", "value": 96, "host": "b"}}}
	p := runServerChain(t, nodes, edges, "inst-sm", nil, meta, time.Now().UnixMilli())
	if mo(p)["severity"] != "critical" {
		t.Fatalf("severity=%v want critical; %v", mo(p)["severity"], mo(p))
	}
}

type capture struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (c *capture) handler(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	c.mu.Lock()
	c.bodies = append(c.bodies, m)
	c.mu.Unlock()
	w.WriteHeader(200)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func TestAlertRecoveryOnlyOnTransition(t *testing.T) {
	cap := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(cap.handler))
	defer srv.Close()
	nodes, edges := chainOf(
		domain.WorkflowNode{ID: "mt", Type: domain.NodeMetricThreshold, Params: map[string]any{"metric": "cpu_pct", "operator": ">", "threshold": 80}},
		domain.WorkflowNode{ID: "rc", Type: domain.NodeAlertRecovery, Params: map[string]any{"endpoint": srv.URL}},
	)
	bad := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 95, "host": "srv-1"}}, "host": "srv-1"}
	good := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 10, "host": "srv-1"}}, "host": "srv-1"}
	now := time.Now().UnixMilli()
	runServerChain(t, nodes, edges, "inst-rc", nil, good, now)
	runServerChain(t, nodes, edges, "inst-rc", nil, bad, now+1000)
	if len(cap.bodies) != 0 {
		t.Fatalf("no recovery expected while firing, got %d", len(cap.bodies))
	}
	p := runServerChain(t, nodes, edges, "inst-rc", nil, good, now+5000)
	if len(cap.bodies) != 1 {
		t.Fatalf("expected one recovery, got %d; meta=%v", len(cap.bodies), p.Metadata)
	}
	if cap.bodies[0]["event"] != "recovery" || cap.bodies[0]["status"] != "resolved" {
		t.Fatalf("recovery body=%v", cap.bodies[0])
	}
	runServerChain(t, nodes, edges, "inst-rc", nil, good, now+6000)
	if len(cap.bodies) != 1 {
		t.Fatalf("recovery must not repeat, got %d", len(cap.bodies))
	}
}

func TestTicketOutputBody(t *testing.T) {
	cap := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(cap.handler))
	defer srv.Close()
	nodes, edges := chainOf(
		domain.WorkflowNode{ID: "mt", Type: domain.NodeMetricThreshold, Params: map[string]any{"metric": "cpu_pct", "operator": ">", "threshold": 80, "severity": "critical"}},
		domain.WorkflowNode{ID: "tk", Type: domain.NodeTicketOutput, Params: map[string]any{"ticket_url": srv.URL, "assignee": "ops"}},
	)
	bad := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 95, "host": "srv-1"}}, "host": "srv-1"}
	p := runServerChain(t, nodes, edges, "inst-tk", nil, bad, time.Now().UnixMilli())
	if len(cap.bodies) != 1 {
		t.Fatalf("expected ticket post, got %d meta=%v", len(cap.bodies), p.Metadata)
	}
	b := cap.bodies[0]
	for _, k := range []string{"host", "severity", "summary", "root_cause"} {
		if _, ok := b[k]; !ok {
			t.Fatalf("ticket body missing %s: %v", k, b)
		}
	}
	if b["severity"] != "critical" || b["priority"] != "P1" {
		t.Fatalf("ticket severity/priority=%v/%v", b["severity"], b["priority"])
	}
	if _, ok := b["snapshot"]; ok {
		t.Fatalf("ticket must not carry video fields")
	}
	good := map[string]any{"metrics": []map[string]any{{"metric": "cpu_pct", "value": 5, "host": "srv-1"}}, "host": "srv-1"}
	runServerChain(t, nodes, edges, "inst-tk", nil, good, time.Now().UnixMilli())
	if len(cap.bodies) != 1 {
		t.Fatalf("normal state should not create ticket")
	}
}

func TestExtNodeTypesMapped(t *testing.T) {
	for _, tc := range []struct {
		in   domain.NodeType
		want string
	}{
		{domain.NodeTrendForecast, "wm/trend_forecast"},
		{domain.NodeLogAnomaly, "wm/log_anomaly"},
		{domain.NodeMetricThreshold, "wm/metric_threshold"},
		{domain.NodeNoDataAlert, "wm/no_data_alert"},
		{domain.NodeSilenceWindow, "wm/silence_window"},
		{domain.NodeSeverityMap, "wm/severity_map"},
		{domain.NodeAlertRecovery, "wm/alert_recovery"},
		{domain.NodeTicketOutput, "wm/ticket_output"},
	} {
		if got := mapNodeType(tc.in); got != tc.want {
			t.Fatalf("%s mapped to %s", tc.in, got)
		}
	}
}

func containsPath(path []string, want string) bool {
	for _, p := range path {
		if p == want {
			return true
		}
	}
	return false
}


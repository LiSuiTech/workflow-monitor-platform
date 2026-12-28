package kimi

import (
	"workflow-monitor-platform/pkg/domain"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCollectCustomPromQLExecutesQuery(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		queries = append(queries, q)
		result := []any{map[string]any{"metric": map[string]string{"instance": "10.0.0.8:9100"}, "value": []any{1, "1"}}}
		if strings.Contains(q, "rate(") {
			result = []any{
				map[string]any{"metric": map[string]string{"instance": "10.0.0.8:9100", "cpu": "0"}, "value": []any{1, "42.5"}},
				map[string]any{"metric": map[string]string{"instance": "10.0.0.8:9100", "cpu": "1"}, "value": []any{1, "77.25"}},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": result}})
	}))
	defer srv.Close()
	cfg, _ := json.Marshal(domain.PrometheusConfig{BaseURL: srv.URL, Enabled: true})
	c := &ServerCollector{Devices: fakeDevices{serverDevice()}, Settings: fakeSettings{string(cfg)}}
	expr := "100 - avg by (instance) (rate(node_cpu_seconds_total{mode='idle'}[5m])) * 100"
	out, err := c.CollectWithRequest(context.Background(), "s1", ServerCollectRequest{SourceKind: "prometheus", Items: []string{"up"}, CustomPromQL: expr})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, q := range queries {
		if q == expr {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom promql was not executed, queries=%v", queries)
	}
	series, _ := out["metric_series"].([]map[string]any)
	custom := 0
	for _, s := range series {
		if s["source"] == "custom_promql" {
			custom++
		}
	}
	if custom != 2 {
		t.Fatalf("custom series=%d want 2; %#v", custom, series)
	}
}

func TestCollectLogsFromRealFileWithFilters(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Format(time.RFC3339)
	lines := []string{
		now + " INFO app started",
		now + " ERROR db timeout while connecting",
		now + " WARN disk slow",
		now + " ERROR payment failed",
		`{"log":"` + now + ` FATAL panic in worker
","stream":"stderr","time":"` + now + `"}`,
	}
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &ServerCollector{Devices: fakeDevices{serverDevice()}}
	out, err := c.CollectWithRequest(context.Background(), "s1", ServerCollectRequest{SourceKind: "log_collect", LogSource: "file", LogPath: path, LogLevels: []string{"error", "fatal"}})
	if err != nil {
		t.Fatal(err)
	}
	logs := out["logs"].([]map[string]any)
	if len(logs) != 3 {
		t.Fatalf("level filter logs=%d want 3: %#v", len(logs), logs)
	}
	out, _ = c.CollectWithRequest(context.Background(), "s1", ServerCollectRequest{SourceKind: "log_collect", LogSource: "file", LogPath: path, LogKeywords: []string{"timeout"}})
	if logs = out["logs"].([]map[string]any); len(logs) != 1 || !strings.Contains(logs[0]["message"].(string), "timeout") {
		t.Fatalf("keyword filter: %#v", logs)
	}
	out, _ = c.CollectWithRequest(context.Background(), "s1", ServerCollectRequest{SourceKind: "log_collect", LogSource: "file", LogPath: path, LogRegex: "failed|panic"})
	if logs = out["logs"].([]map[string]any); len(logs) != 2 {
		t.Fatalf("regex filter: %#v", logs)
	}
	out, _ = c.CollectWithRequest(context.Background(), "s1", ServerCollectRequest{SourceKind: "log_collect", LogSource: "file", LogPath: filepath.Join(dir, "missing.log")})
	if out["collect_error"] == nil {
		t.Fatalf("missing file must report collect_error, not fake logs")
	}
	if logs = out["logs"].([]map[string]any); len(logs) != 0 {
		t.Fatalf("missing file must not return logs")
	}
}


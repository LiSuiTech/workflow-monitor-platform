package kimi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/servermon"
)

type fakeDevices struct{ d *domain.Device }

func (f fakeDevices) GetDevice(context.Context, string) (*domain.Device, error) { return f.d, nil }

type fakeSettings struct{ raw string }

func (f fakeSettings) GetPlatformSetting(context.Context, string) (string, error) { return f.raw, nil }

func serverDevice() *domain.Device {
	return &domain.Device{ID: "s1", Name: "srv", Type: domain.DeviceServer, LogSource: "http://127.0.0.1:1/logs", MetricSource: "http://127.0.0.1:1/metrics", Meta: map[string]any{
		"prometheus_instance": "10.0.0.8:9100", "prometheus_job": "node", "prometheus_labels": "env=prod",
	}}
}

func TestCollectUsesPrometheusAndDeviceLabels(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query().Get("query")
		got = append(got, q)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{"resultType": "vector", "result": []any{
				map[string]any{"metric": map[string]string{"instance": "10.0.0.8:9100"}, "value": []any{1, "0.42"}},
			}},
		})
	}))
	defer srv.Close()
	cfg, _ := json.Marshal(domain.PrometheusConfig{BaseURL: srv.URL, Enabled: true})
	c := &ServerCollector{Devices: fakeDevices{serverDevice()}, Settings: fakeSettings{string(cfg)}}
	out, err := c.Collect(context.Background(), "s1", []string{"up", "node_load1"})
	if err != nil {
		t.Fatal(err)
	}
	if out["source"] != "prometheus" {
		t.Fatalf("source %v", out["source"])
	}
	sample := out["sample"].(servermon.Sample)
	if sample.Metrics["up"] != 0.42 || sample.Metrics["node_load1"] != 0.42 {
		t.Fatalf("metrics %#v", sample.Metrics)
	}
	if len(sample.Logs) != 0 {
		t.Fatal("prometheus must not invent logs")
	}
	if len(got) != 2 {
		t.Fatalf("queries %v", got)
	}
	for _, q := range got {
		if !strings.Contains(q, `instance="10.0.0.8:9100"`) || !strings.Contains(q, `job="node"`) || !strings.Contains(q, `env="prod"`) {
			t.Fatalf("query missing labels: %s", q)
		}
	}
}

func TestCollectFailsWhenPrometheusUnsetAndDoesNotUseOldAddress(t *testing.T) {
	c := &ServerCollector{Devices: fakeDevices{serverDevice()}, Settings: fakeSettings{""}}
	_, err := c.Collect(context.Background(), "s1", []string{"up"})
	if err == nil || !strings.Contains(err.Error(), "未配置 Prometheus") {
		t.Fatalf("err %v", err)
	}
	if err := c.Preflight(context.Background(), "s1"); err == nil || !strings.Contains(err.Error(), "未配置 Prometheus") {
		t.Fatalf("preflight %v", err)
	}
}

func TestCollectFailsWhenPrometheusUnreachable(t *testing.T) {
	cfg, _ := json.Marshal(domain.PrometheusConfig{BaseURL: "http://127.0.0.1:1", Enabled: true})
	c := &ServerCollector{Devices: fakeDevices{serverDevice()}, Settings: fakeSettings{string(cfg)}}
	_, err := c.Collect(context.Background(), "s1", []string{"up"})
	if err == nil || !strings.Contains(err.Error(), "连不上 Prometheus") {
		t.Fatalf("err %v", err)
	}
}

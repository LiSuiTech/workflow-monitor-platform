package kimi

import (
	"context"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/servermon"
)

func TestServerEvaluateHonorsDirection(t *testing.T) {
	c := &ServerCollector{}
	sample := map[string]any{"sample": servermon.Sample{
		Host: "127.0.0.1:9100", Service: "node", CollectedAt: time.Now().UTC(),
		Metrics: map[string]float64{
			"up":                             0,
			"node_memory_MemAvailable_bytes": 512,
			"node_cpu_seconds_total":         0.95,
			"node_load1":                     2,
		},
	}}
	rules := map[string]domain.MetricRule{
		"up":                             {Threshold: 1, Direction: "below"},
		"node_memory_MemAvailable_bytes": {Threshold: 1024, Direction: "below"},
		"node_cpu_seconds_total":         {Threshold: 0.9, Direction: "above"},
		"node_load1":                     {Threshold: 8, Direction: "above"},
	}
	dets, err := c.Evaluate(context.Background(), "dev", sample, rules)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, d := range dets {
		got[d.Label] = true
	}
	for _, want := range []string{"up", "node_memory_MemAvailable_bytes", "node_cpu_seconds_total"} {
		if !got[want] {
			t.Fatalf("expected anomaly for %s, got %v", want, got)
		}
	}
	if got["node_load1"] {
		t.Fatalf("load below threshold must not be anomalous: %v", got)
	}

	// 旧图没有方向：仍然按高于阈值判断，up=0 不会因为低于 1 而异常。
	legacy, err := c.Evaluate(context.Background(), "dev", sample, map[string]domain.MetricRule{"up": {Threshold: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy) != 0 {
		t.Fatalf("legacy threshold without direction must keep above-threshold behavior, got %+v", legacy)
	}

	healthy := map[string]any{"sample": servermon.Sample{Host: "h", Metrics: map[string]float64{"up": 1, "node_memory_MemAvailable_bytes": 4096}}}
	ok, err := c.Evaluate(context.Background(), "dev", healthy, map[string]domain.MetricRule{
		"up":                             {Threshold: 1, Direction: "below"},
		"node_memory_MemAvailable_bytes": {Threshold: 1024, Direction: "below"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ok) != 0 {
		t.Fatalf("healthy values must not be anomalous: %+v", ok)
	}
}

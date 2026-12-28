package servermon

import (
	"context"
	"errors"
	"testing"
	"time"
)

func float(value float64) *float64 { return &value }

func TestEvaluatorProducesEvidenceWithoutAlerting(t *testing.T) {
	at := time.Unix(1700000000, 0)
	sample := Sample{Host: "srv-01", Service: "api", CollectedAt: at, Metrics: map[string]float64{"cpu": 96}, Logs: []LogEntry{{Timestamp: at, Level: "ERROR", Message: "database unavailable", Excerpt: "connection refused"}}, Probes: []Probe{{Target: "db:5432", Reachable: false, Error: "timeout"}}}
	anomalies := (Evaluator{Rules: []Rule{{Metric: "cpu", Max: float(85), Severity: "critical"}}}).Evaluate(sample)
	if len(anomalies) != 3 {
		t.Fatalf("expected metric, log and network anomalies, got %+v", anomalies)
	}
	foundLog := false
	for _, item := range anomalies {
		if item.Kind == "log" && item.Evidence["excerpt"] == "connection refused" {
			foundLog = true
		}
	}
	if !foundLog {
		t.Fatalf("missing log evidence: %+v", anomalies)
	}
}

func TestCollectAllIsolatesTargetFailures(t *testing.T) {
	collector := CollectorFunc(func(_ context.Context, target string) (Sample, error) {
		if target == "bad" {
			return Sample{}, errors.New("connection refused")
		}
		return Sample{Host: target, CollectedAt: time.Now()}, nil
	})
	result := CollectAll(context.Background(), collector, []string{"good", "bad"}, 2)
	if len(result.Samples) != 1 || len(result.Errors) != 1 || result.Errors[0].Target != "bad" {
		t.Fatalf("unexpected collection result: %+v", result)
	}
}

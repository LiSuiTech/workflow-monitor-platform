// Package servermon collects server observations and evaluates configured rules.
// It never emits alerts directly; scope and alert gating belong to N6/N10.
package servermon

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"sync"
	"time"
)

type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"`
	Message   string    `json:"message"`
	Excerpt   string    `json:"excerpt,omitempty"`
}

type Probe struct {
	Target    string  `json:"target"`
	Reachable bool    `json:"reachable"`
	LatencyMS float64 `json:"latency_ms"`
	Error     string  `json:"error,omitempty"`
}

type Sample struct {
	Host        string             `json:"host"`
	Service     string             `json:"service"`
	CollectedAt time.Time          `json:"collected_at"`
	Metrics     map[string]float64 `json:"metrics"`
	Logs        []LogEntry         `json:"logs,omitempty"`
	Probes      []Probe            `json:"probes,omitempty"`
}

type Rule struct {
	Metric   string   `json:"metric"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Severity string   `json:"severity"`
}

type Anomaly struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Host       string            `json:"host"`
	Service    string            `json:"service"`
	Metric     string            `json:"metric,omitempty"`
	Value      float64           `json:"value,omitempty"`
	Severity   string            `json:"severity"`
	Message    string            `json:"message"`
	ObservedAt time.Time         `json:"observed_at"`
	Evidence   map[string]string `json:"evidence,omitempty"`
}

type Collector interface {
	Collect(context.Context, string) (Sample, error)
}

type CollectorFunc func(context.Context, string) (Sample, error)

func (f CollectorFunc) Collect(ctx context.Context, target string) (Sample, error) {
	return f(ctx, target)
}

type CollectionError struct {
	Target string `json:"target"`
	Error  string `json:"error"`
}

type CollectionResult struct {
	Samples []Sample          `json:"samples"`
	Errors  []CollectionError `json:"errors,omitempty"`
}

func CollectAll(ctx context.Context, collector Collector, targets []string, parallelism int) CollectionResult {
	if parallelism <= 0 {
		parallelism = 4
	}
	sem := make(chan struct{}, parallelism)
	var wg sync.WaitGroup
	var mu sync.Mutex
	result := CollectionResult{Samples: make([]Sample, 0, len(targets))}
	for _, target := range targets {
		target := target
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				result.Errors = append(result.Errors, CollectionError{Target: target, Error: ctx.Err().Error()})
				mu.Unlock()
				return
			}
			defer func() { <-sem }()
			sample, err := collector.Collect(ctx, target)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				result.Errors = append(result.Errors, CollectionError{Target: target, Error: err.Error()})
				return
			}
			result.Samples = append(result.Samples, sample)
		}()
	}
	wg.Wait()
	sort.Slice(result.Samples, func(i, j int) bool { return result.Samples[i].Host < result.Samples[j].Host })
	sort.Slice(result.Errors, func(i, j int) bool { return result.Errors[i].Target < result.Errors[j].Target })
	return result
}

type Evaluator struct {
	Rules []Rule
}

func (e Evaluator) Evaluate(sample Sample) []Anomaly {
	anomalies := make([]Anomaly, 0)
	for _, rule := range e.Rules {
		value, ok := sample.Metrics[rule.Metric]
		if !ok {
			continue
		}
		violated := (rule.Min != nil && value < *rule.Min) || (rule.Max != nil && value > *rule.Max)
		if !violated {
			continue
		}
		severity := rule.Severity
		if severity == "" {
			severity = "warning"
		}
		anomalies = append(anomalies, newAnomaly(sample.Host, sample.Service, "metric", sample.CollectedAt, severity, fmt.Sprintf("%s 超出 workflow 阈值", rule.Metric), rule.Metric, value))
	}
	for _, entry := range sample.Logs {
		if entry.Level != "ERROR" && entry.Level != "FATAL" {
			continue
		}
		at := entry.Timestamp
		if at.IsZero() {
			at = sample.CollectedAt
		}
		a := newAnomaly(sample.Host, sample.Service, "log", at, "critical", entry.Message, "", 0)
		a.Evidence = map[string]string{"level": entry.Level, "excerpt": entry.Excerpt}
		anomalies = append(anomalies, a)
	}
	for _, probe := range sample.Probes {
		if probe.Reachable {
			continue
		}
		a := newAnomaly(sample.Host, sample.Service, "network", sample.CollectedAt, "critical", "网络目标不可达", "", 0)
		a.Evidence = map[string]string{"target": probe.Target, "error": probe.Error}
		anomalies = append(anomalies, a)
	}
	sort.Slice(anomalies, func(i, j int) bool {
		if anomalies[i].ObservedAt.Equal(anomalies[j].ObservedAt) {
			return anomalies[i].ID < anomalies[j].ID
		}
		return anomalies[i].ObservedAt.Before(anomalies[j].ObservedAt)
	})
	return anomalies
}

func newAnomaly(host, service, kind string, at time.Time, severity, message, metric string, value float64) Anomaly {
	identity := fmt.Sprintf("%s/%s/%s/%s/%d", host, service, kind, metric, at.UnixMilli())
	return Anomaly{ID: fmt.Sprintf("anom-%x", sha256.Sum256([]byte(identity)))[:23], Kind: kind, Host: host, Service: service, Metric: metric, Value: value, Severity: severity, Message: message, ObservedAt: at}
}

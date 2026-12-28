package correlation

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/nodes/servermon"
)

func anomaly(id, host, service string, at time.Time) servermon.Anomaly {
	return servermon.Anomaly{ID: id, Host: host, Service: service, Kind: "network", ObservedAt: at}
}

func TestNoDependencyNeverClaimsCausality(t *testing.T) {
	at := time.Unix(1000, 0)
	incidents := (Correlator{Window: time.Minute}).Correlate([]servermon.Anomaly{anomaly("a", "api-1", "api", at), anomaly("b", "db-1", "postgres", at.Add(time.Second))})
	if len(incidents) != 1 || !incidents[0].ConcurrentOnly || incidents[0].SuspectedCause != nil {
		t.Fatalf("unexpected causal inference: %+v", incidents)
	}
}

func TestRegisteredDependencyAllowsSuspectedCause(t *testing.T) {
	at := time.Unix(1000, 0)
	c := Correlator{Window: time.Minute, Dependencies: []Dependency{{DependentHost: "api-1", DependentService: "api", DependsOnHost: "db-1", DependsOnService: "postgres"}}}
	incidents := c.Correlate([]servermon.Anomaly{anomaly("a", "api-1", "api", at.Add(time.Second)), anomaly("b", "db-1", "postgres", at)})
	if len(incidents) != 1 || incidents[0].SuspectedCause == nil || incidents[0].SuspectedCause.ID != "b" || incidents[0].CauseBasis != "registered_dependency" {
		t.Fatalf("missing dependency-backed cause: %+v", incidents)
	}
}

func TestOutsideWindowCreatesSeparateIncidents(t *testing.T) {
	at := time.Unix(1000, 0)
	incidents := (Correlator{Window: time.Second}).Correlate([]servermon.Anomaly{anomaly("a", "a", "a", at), anomaly("b", "b", "b", at.Add(3*time.Second))})
	if len(incidents) != 2 {
		t.Fatalf("expected two incidents, got %+v", incidents)
	}
}

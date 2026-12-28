// Package correlation groups concurrent anomalies and only infers suspected
// causes from explicitly registered dependencies.
package correlation

import (
	"sort"
	"time"

	"workflow-monitor-platform/pkg/nodes/servermon"
)

type Dependency struct {
	DependentHost    string `json:"dependent_host"`
	DependentService string `json:"dependent_service"`
	DependsOnHost    string `json:"depends_on_host"`
	DependsOnService string `json:"depends_on_service"`
}

type Incident struct {
	ID             string              `json:"id"`
	StartedAt      time.Time           `json:"started_at"`
	EndedAt        time.Time           `json:"ended_at"`
	Anomalies      []servermon.Anomaly `json:"anomalies"`
	SuspectedCause *servermon.Anomaly  `json:"suspected_cause,omitempty"`
	CauseBasis     string              `json:"cause_basis,omitempty"`
	ConcurrentOnly bool                `json:"concurrent_only"`
}

type Correlator struct {
	Window       time.Duration
	Dependencies []Dependency
}

func (c Correlator) Correlate(input []servermon.Anomaly) []Incident {
	if len(input) == 0 {
		return nil
	}
	window := c.Window
	if window <= 0 {
		window = 30 * time.Second
	}
	anomalies := append([]servermon.Anomaly(nil), input...)
	sort.Slice(anomalies, func(i, j int) bool {
		if anomalies[i].ObservedAt.Equal(anomalies[j].ObservedAt) {
			return anomalies[i].ID < anomalies[j].ID
		}
		return anomalies[i].ObservedAt.Before(anomalies[j].ObservedAt)
	})
	groups := make([][]servermon.Anomaly, 0, 1)
	start := 0
	for i := 1; i <= len(anomalies); i++ {
		if i == len(anomalies) || anomalies[i].ObservedAt.Sub(anomalies[start].ObservedAt) > window {
			groups = append(groups, anomalies[start:i])
			start = i
		}
	}
	incidents := make([]Incident, 0, len(groups))
	for i, group := range groups {
		incident := Incident{ID: incidentID(group), StartedAt: group[0].ObservedAt, EndedAt: group[len(group)-1].ObservedAt, Anomalies: group, ConcurrentOnly: true}
		if cause, ok := c.suspectedCause(group); ok {
			causeCopy := cause
			incident.SuspectedCause = &causeCopy
			incident.CauseBasis = "registered_dependency"
			incident.ConcurrentOnly = false
		}
		incidents = append(incidents, incident)
		_ = i
	}
	return incidents
}

func (c Correlator) suspectedCause(group []servermon.Anomaly) (servermon.Anomaly, bool) {
	for _, candidate := range group {
		for _, dependent := range group {
			if candidate.ID == dependent.ID || candidate.ObservedAt.After(dependent.ObservedAt) {
				continue
			}
			for _, dependency := range c.Dependencies {
				if sameNode(candidate, dependency.DependsOnHost, dependency.DependsOnService) && sameNode(dependent, dependency.DependentHost, dependency.DependentService) {
					return candidate, true
				}
			}
		}
	}
	return servermon.Anomaly{}, false
}

func sameNode(anomaly servermon.Anomaly, host, service string) bool {
	return anomaly.Host == host && (service == "*" || anomaly.Service == service)
}

func incidentID(group []servermon.Anomaly) string {
	return "incident-" + group[0].ID + "-" + group[len(group)-1].ID
}

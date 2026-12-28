package kimi

import (
	"context"
	"fmt"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/correlation"
	"workflow-monitor-platform/pkg/nodes/servermon"
	"workflow-monitor-platform/pkg/ports"
)

type FaultCorrelator struct {
	Dependencies []correlation.Dependency
}

func (c *FaultCorrelator) Correlate(_ context.Context, windowSec int, useDeps bool, events []domain.AlarmEvent) ([]ports.FaultGroup, error) {
	if windowSec <= 0 {
		return nil, fmt.Errorf("windowSec must be positive")
	}
	anomalies := make([]servermon.Anomaly, 0, len(events))
	byID := map[string]domain.AlarmEvent{}
	for _, event := range events {
		anomaly := servermon.Anomaly{ID: event.ID, Kind: event.Label, Host: event.DeviceID, Message: event.Label, ObservedAt: event.CreatedAt}
		if event.Evidence != nil {
			if host, ok := event.Evidence["host"].(string); ok && host != "" {
				anomaly.Host = host
			}
			anomaly.Service, _ = event.Evidence["service"].(string)
			anomaly.Metric, _ = event.Evidence["metric"].(string)
		}
		anomalies = append(anomalies, anomaly)
		byID[event.ID] = event
	}
	dependencies := c.Dependencies
	if !useDeps {
		dependencies = nil
	}
	incidents := (&correlation.Correlator{Window: time.Duration(windowSec) * time.Second, Dependencies: dependencies}).Correlate(anomalies)
	groups := make([]ports.FaultGroup, 0, len(incidents))
	for _, incident := range incidents {
		group := ports.FaultGroup{ID: incident.ID, Summary: fmt.Sprintf("%d 个同时发生的异常", len(incident.Anomalies))}
		for _, anomaly := range incident.Anomalies {
			group.Events = append(group.Events, byID[anomaly.ID])
		}
		if incident.SuspectedCause != nil {
			group.CauseHint = fmt.Sprintf("疑似原因：%s/%s/%s（依据已登记依赖）", incident.SuspectedCause.Host, incident.SuspectedCause.Service, incident.SuspectedCause.Message)
		}
		groups = append(groups, group)
	}
	return groups, nil
}

var _ ports.FaultCorrelator = (*FaultCorrelator)(nil)

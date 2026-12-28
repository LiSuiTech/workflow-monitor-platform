package biz

import (
	"reflect"
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestMergeMetricDetectItems(t *testing.T) {
	graph := domain.WorkflowGraph{Nodes: []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource},
		{ID: "m", Type: domain.NodeLabelDetect, Params: map[string]any{"per_label": map[string]any{
			"node_memory_MemAvailable_bytes": map[string]any{"threshold": 1, "direction": "below"},
			"up":                             map[string]any{"threshold": 1, "direction": "below"},
			"人":                              map[string]any{"threshold": 0.5},
		}}},
	}}
	got := mergeMetricDetectItems(graph, []string{"up"})
	want := []string{"up", "node_memory_MemAvailable_bytes"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

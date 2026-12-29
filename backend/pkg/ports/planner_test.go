package ports

import (
	"reflect"
	"sort"
	"testing"
)

func TestDefaultModelBatchPlannerLabelPriority(t *testing.T) {
	tests := []struct {
		name         string
		nodeLabels   []string
		activeLabels []string
		want         []string
	}{
		{
			name:         "runtime labels only narrow node labels",
			nodeLabels:   []string{"小汽车", "自行车"},
			activeLabels: []string{"人", "小汽车"},
			want:         []string{"小汽车"},
		},
		{
			name:         "runtime labels cannot add labels when node has none",
			activeLabels: []string{"人"},
			want:         []string{},
		},
		{
			name:       "nil runtime labels fall back to node defaults",
			nodeLabels: []string{"小汽车", "自行车"},
			want:       []string{"小汽车", "自行车"},
		},
		{
			name:         "empty runtime labels fall back to node defaults",
			nodeLabels:   []string{"小汽车", "自行车"},
			activeLabels: []string{},
			want:         []string{"小汽车", "自行车"},
		},
		{
			name: "both empty",
			want: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := []InferNodeRef{{NodeID: "detect", AlgorithmID: "alg", ModelID: "model", Labels: tt.nodeLabels}}
			got := DefaultModelBatchPlanner{}.Plan(nodes, tt.activeLabels, nil)
			if len(got) != 1 {
				t.Fatalf("got %d plans, want 1", len(got))
			}
			want := append([]string{}, tt.want...)
			sort.Strings(want)
			if !reflect.DeepEqual(got[0].Labels, want) {
				t.Errorf("labels = %#v, want %#v", got[0].Labels, want)
			}
		})
	}
}

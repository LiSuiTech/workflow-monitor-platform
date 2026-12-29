package ports

import (
	"context"
	"fmt"
	"sort"

	"workflow-monitor-platform/pkg/domain"
)

// StubVideoDecoder 对接占位。
type StubVideoDecoder struct{}

func (StubVideoDecoder) EnsureStream(_ context.Context, deviceID, _ string, _ float64) (string, error) {
	return "stub-stream-" + deviceID, nil
}
func (StubVideoDecoder) SubscribeFrames(_ context.Context, _ string) (<-chan FrameMeta, error) {
	ch := make(chan FrameMeta)
	close(ch)
	return ch, nil
}
func (StubVideoDecoder) CloseStream(_ context.Context, _ string) error { return nil }

// StubInferService 对接占位。
type StubInferService struct{}

func (StubInferService) Infer(_ context.Context, req InferRequest) ([]domain.Detection, error) {
	return nil, fmt.Errorf("infer-service not wired: model=%s frame=%s", req.ModelID, req.FrameID)
}
func (StubInferService) WarmModel(_ context.Context, _ string) error { return nil }

// StubMergeAnnotator 对接占位。
type StubMergeAnnotator struct{}

func (StubMergeAnnotator) Publish(_ context.Context, _ FrameMeta, _ []domain.Detection, _ bool) error {
	return nil
}

// StubDataPusher 对接占位：只校验参数完整性，不真正推送。
type StubDataPusher struct{}

func (StubDataPusher) Push(_ context.Context, _ domain.AlarmEvent, params domain.DataPushParams) error {
	if params.Endpoint == "" {
		return fmt.Errorf("data_push endpoint required")
	}
	return nil
}

// DefaultModelBatchPlanner 按模型聚合推理请求。
type DefaultModelBatchPlanner struct{}

func (DefaultModelBatchPlanner) Plan(nodes []InferNodeRef, activeLabels []string, overrides map[string]string) []InferRequest {
	type agg struct {
		modelID    string
		labels     map[string]struct{}
		algorithms map[string]struct{}
	}
	byModel := map[string]*agg{}
	for _, n := range nodes {
		modelID := n.ModelID
		if overrides != nil {
			if o, ok := overrides[n.NodeID]; ok && o != "" {
				modelID = o
			} else if o, ok := overrides[n.AlgorithmID]; ok && o != "" {
				modelID = o
			}
		}
		if modelID == "" {
			continue
		}
		a, ok := byModel[modelID]
		if !ok {
			a = &agg{modelID: modelID, labels: map[string]struct{}{}, algorithms: map[string]struct{}{}}
			byModel[modelID] = a
		}
		algorithmID := n.AlgorithmID
		if algorithmID == "" {
			algorithmID = modelID
		}
		a.algorithms[algorithmID] = struct{}{}
		// 以检测节点配置的标签为准；任务标签只能在节点已配置的标签内收窄，不能加入节点没配置的标签。
		labels := n.Labels
		if len(activeLabels) > 0 {
			want := map[string]struct{}{}
			for _, l := range activeLabels {
				want[l] = struct{}{}
			}
			narrowed := make([]string, 0, len(n.Labels))
			for _, l := range n.Labels {
				if _, ok := want[l]; ok {
					narrowed = append(narrowed, l)
				}
			}
			labels = narrowed
		}
		for _, l := range labels {
			a.labels[l] = struct{}{}
		}
	}
	out := make([]InferRequest, 0, len(byModel))
	for _, a := range byModel {
		labels := make([]string, 0, len(a.labels))
		for l := range a.labels {
			labels = append(labels, l)
		}
		algorithms := make([]string, 0, len(a.algorithms))
		for id := range a.algorithms {
			algorithms = append(algorithms, id)
		}
		sort.Strings(algorithms)
		sort.Strings(labels)
		out = append(out, InferRequest{ModelID: a.modelID, AlgorithmIDs: algorithms, Labels: labels})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelID < out[j].ModelID })
	return out
}

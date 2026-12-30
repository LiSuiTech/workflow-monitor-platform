package alarm

import (
	"strings"
	"sync"

	"workflow-monitor-platform/pkg/domain"
)

// FilterByThreshold 按节点内动态阈值过滤检测结果。
// consecutive 状态由调用方按实例+标签维护；这里做单帧阈值过滤，并返回是否计为命中帧。
func FilterByThreshold(dets []domain.Detection, params domain.ThresholdParams, defaults map[string]float64) []domain.Detection {
	if len(dets) == 0 {
		return nil
	}
	out := make([]domain.Detection, 0, len(dets))
	for _, d := range dets {
		if d.Algorithm == "servermon" {
			// 服务器异常已在采集侧按指标原值和方向判断过；这里的阈值是指标原值，不能再按置信度过滤。
			out = append(out, d)
			continue
		}
		th, ok := lookupThreshold(d.Label, params, nil)
		if !ok {
			// 本节点没有为该标签配置阈值：不使用算法或模型默认阈值。是否属于流程已配置且已设阈值的标签，由规则链入口的流程配置过滤决定。
			out = append(out, d)
			continue
		}
		if d.Confidence >= th.Threshold {
			out = append(out, d)
		}
	}
	return out
}

func lookupThreshold(label string, params domain.ThresholdParams, defaults map[string]float64) (domain.LabelThreshold, bool) {
	if params.PerLabel != nil {
		if t, ok := LookupPerLabel(params.PerLabel, label); ok {
			return t, true
		}
	}
	if defaults != nil {
		if v, ok := defaults[label]; ok {
			return domain.LabelThreshold{Threshold: v, ConsecutiveFrames: 1}, true
		}
		trimmed := strings.TrimSpace(label)
		if v, ok := defaults[trimmed]; ok {
			return domain.LabelThreshold{Threshold: v, ConsecutiveFrames: 1}, true
		}
	}
	return domain.LabelThreshold{}, false
}

// LookupPerLabel 先精确匹配 label，再按 trim 后的标签匹配 key（兼容配置 key 带首尾空格）。
func LookupPerLabel(m map[string]domain.LabelThreshold, label string) (domain.LabelThreshold, bool) {
	if t, ok := m[label]; ok {
		return t, true
	}
	trimmed := strings.TrimSpace(label)
	if t, ok := m[trimmed]; ok {
		return t, true
	}
	for k, t := range m {
		if strings.TrimSpace(k) == trimmed {
			return t, true
		}
	}
	return domain.LabelThreshold{}, false
}

// ConsecutiveTracker 连续命中帧跟踪（按标签统计连续命中的帧数，同帧多个框只计一帧）。
type ConsecutiveTracker struct {
	mu     sync.Mutex
	counts map[string]int
}

func NewConsecutiveTracker() *ConsecutiveTracker {
	return &ConsecutiveTracker{counts: map[string]int{}}
}

// Accept 返回通过连续帧要求的检测。按帧推进一次计数，避免一帧内 N 个框把计数直接加到 N，
// 同时加锁保证同一实例多个输入并发处理时 map 安全。
func (t *ConsecutiveTracker) Accept(dets []domain.Detection, params domain.ThresholdParams) []domain.Detection {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	hit := map[string]bool{}
	for _, d := range dets {
		hit[d.Label] = true
	}
	for label := range t.counts {
		if !hit[label] {
			t.counts[label] = 0
		}
	}
	for label := range hit {
		t.counts[label]++
	}
	out := make([]domain.Detection, 0, len(dets))
	for _, d := range dets {
		need := 1
		if params.PerLabel != nil {
			if th, ok := LookupPerLabel(params.PerLabel, d.Label); ok && th.ConsecutiveFrames > 0 {
				need = th.ConsecutiveFrames
			}
		}
		if t.counts[d.Label] >= need {
			out = append(out, d)
		}
	}
	return out
}

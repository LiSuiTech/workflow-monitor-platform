package alarm

import "workflow-monitor-platform/pkg/domain"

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
                th, ok := lookupThreshold(d.Label, params, defaults)
                if !ok {
                        // 未配置阈值时默认放行（仍受 ROI 门控）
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
                if t, ok := params.PerLabel[label]; ok {
                        return t, true
                }
        }
        if defaults != nil {
                if v, ok := defaults[label]; ok {
                        return domain.LabelThreshold{Threshold: v, ConsecutiveFrames: 1}, true
                }
        }
        return domain.LabelThreshold{}, false
}

// ConsecutiveTracker 连续命中帧跟踪。
type ConsecutiveTracker struct {
        counts map[string]int
}

func NewConsecutiveTracker() *ConsecutiveTracker {
        return &ConsecutiveTracker{counts: map[string]int{}}
}

// Accept 返回通过连续帧要求的检测。
func (t *ConsecutiveTracker) Accept(dets []domain.Detection, params domain.ThresholdParams) []domain.Detection {
        hit := map[string]bool{}
        for _, d := range dets {
                hit[d.Label] = true
        }
        // 衰减未命中标签
        for label := range t.counts {
                if !hit[label] {
                        t.counts[label] = 0
                }
        }
        out := make([]domain.Detection, 0, len(dets))
        for _, d := range dets {
                need := 1
                if params.PerLabel != nil {
                        if th, ok := params.PerLabel[d.Label]; ok && th.ConsecutiveFrames > 0 {
                                need = th.ConsecutiveFrames
                        }
                }
                t.counts[d.Label]++
                if t.counts[d.Label] >= need {
                        out = append(out, d)
                }
        }
        return out
}

package engine

import (
	"strings"

	"workflow-monitor-platform/pkg/domain"
)

// 识别范围以任务所用 workflow 版本（实例快照）的检测节点配置为准：
//   - 只有检测节点 labels（或检测节点 / 旧阈值节点 per_label）里配置过的标签才会被识别；
//   - 任务上的 active_labels 只能在流程已配置的标签内收窄，不能加入流程没配置的标签；
//   - 只有流程里为该标签明确配置了阈值（per_label）时才输出，不再回退到算法或模型默认阈值。
// 服务器指标异常（Algorithm == "servermon"）不走这套视频标签规则。

type recognitionPolicy struct {
	configured map[string]bool
	threshold  map[string]bool
	narrow     map[string]bool // nil 表示任务没有设置标签，不收窄
}

func labelDetectConfiguredLabels(n domain.WorkflowNode) ([]string, map[string]domain.LabelThreshold) {
	lp, err := NodeParamsOf[domain.LabelDetectParams](n)
	if err != nil {
		return nil, nil
	}
	return lp.Labels, normalizePerLabelKeys(lp.PerLabel)
}

// normalizePerLabelKeys 生成以 trim 后标签为 key 的副本，避免 per_label key 带空格导致查找失败。
func normalizePerLabelKeys(in map[string]domain.LabelThreshold) map[string]domain.LabelThreshold {
	if in == nil {
		return nil
	}
	out := make(map[string]domain.LabelThreshold, len(in))
	for k, v := range in {
		tk := strings.TrimSpace(k)
		if tk == "" {
			continue
		}
		if _, exists := out[tk]; !exists || k == tk {
			out[tk] = v
		}
	}
	return out
}

func buildRecognitionPolicy(graph domain.WorkflowGraph, activeLabels []string) recognitionPolicy {
	p := recognitionPolicy{configured: map[string]bool{}, threshold: map[string]bool{}}
	for _, n := range FindNodes(graph, domain.NodeLabelDetect) {
		labels, per := labelDetectConfiguredLabels(n)
		for _, l := range labels {
			if l = strings.TrimSpace(l); l != "" {
				p.configured[l] = true
			}
		}
		for l := range per {
			if l = strings.TrimSpace(l); l != "" {
				p.configured[l] = true
				p.threshold[l] = true
			}
		}
	}
	for _, n := range FindNodes(graph, domain.NodeThreshold) {
		tp, err := NodeParamsOf[domain.ThresholdParams](n)
		if err != nil {
			continue
		}
		for l := range tp.PerLabel {
			if l = strings.TrimSpace(l); l != "" {
				p.configured[l] = true
				p.threshold[l] = true
			}
		}
	}
	narrow := map[string]bool{}
	for _, l := range activeLabels {
		if l = strings.TrimSpace(l); l != "" {
			narrow[l] = true
		}
	}
	if len(narrow) > 0 {
		p.narrow = narrow
	}
	return p
}

func (p recognitionPolicy) allows(d domain.Detection) bool {
	if d.Algorithm == "servermon" {
		return true
	}
	label := strings.TrimSpace(d.Label)
	if !p.configured[label] || !p.threshold[label] {
		return false
	}
	if p.narrow != nil && !p.narrow[label] {
		return false
	}
	return true
}

// FilterByWorkflowConfig 去掉流程没有配置、或流程没有为其配置阈值的检测。
func FilterByWorkflowConfig(graph domain.WorkflowGraph, activeLabels []string, dets []domain.Detection) []domain.Detection {
	if len(dets) == 0 {
		return dets
	}
	// 图里既没有检测节点也没有阈值节点时，没有视频识别配置可依据（例如只做后处理的测试图），保持原样。
	if len(FindNodes(graph, domain.NodeLabelDetect)) == 0 && len(FindNodes(graph, domain.NodeThreshold)) == 0 {
		return dets
	}
	p := buildRecognitionPolicy(graph, activeLabels)
	out := make([]domain.Detection, 0, len(dets))
	for _, d := range dets {
		if p.allows(d) {
			out = append(out, d)
		}
	}
	return out
}

// effectiveInferLabels 返回某个检测节点请求推理的标签：节点配置的标签，任务标签只能在其中收窄。
func effectiveInferLabels(n domain.WorkflowNode, activeLabels []string) []string {
	labels, per := labelDetectConfiguredLabels(n)
	seen := map[string]bool{}
	configured := make([]string, 0, len(labels)+len(per))
	for _, l := range labels {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			configured = append(configured, l)
		}
	}
	for l := range per {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			configured = append(configured, l)
		}
	}
	narrow := map[string]bool{}
	for _, l := range activeLabels {
		if l = strings.TrimSpace(l); l != "" {
			narrow[l] = true
		}
	}
	out := make([]string, 0, len(configured))
	for _, l := range configured {
		if len(narrow) > 0 && !narrow[l] {
			continue
		}
		out = append(out, l)
	}
	return out
}

// noLabelRequested 推理服务在请求标签为空时返回全部类别，所以节点没有可识别标签时用一个不可能命中的标签占位。
const noLabelRequested = "__wmp_no_configured_label__"

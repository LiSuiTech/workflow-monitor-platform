package engine

import (
	"testing"

	"workflow-monitor-platform/pkg/domain"
)

func TestPPEWear_NotWornWhenHelmetAway(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "ppe", Type: domain.NodeConditionFilter, Name: "佩戴关系", Params: map[string]any{
			"filter_kind": "ppe_wear", "person_label": "人", "item_label": "安全帽",
			"match_region": "head", "region_top_ratio": 0.35, "min_item_overlap": 0.3,
			"emit_mode": "not_worn", "result_label": "未戴安全帽", "severity_hint": "high",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "ppe"}}
	// 帽子在人员框下方外侧（手里拎着），不算佩戴
	dets := []domain.Detection{
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.5}},
		{Label: "安全帽", Confidence: 0.9, BBox: domain.BBox{X: 0.22, Y: 0.72, Width: 0.08, Height: 0.06}},
	}
	p := runChain(t, nodes, edges, "inst-ppe-away", dets, 1000)
	if len(p.Detections) != 1 || p.Detections[0].Label != "未戴安全帽" {
		t.Fatalf("expected 未戴安全帽, got %+v", p.Detections)
	}
	if p.Detections[0].Evidence["ppe_worn"] != false {
		t.Fatalf("expected ppe_worn=false, evidence=%+v", p.Detections[0].Evidence)
	}
}

func TestPPEWear_WornWhenHelmetOnHead(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "ppe", Type: domain.NodeConditionFilter, Name: "佩戴关系", Params: map[string]any{
			"filter_kind": "ppe_wear", "person_label": "人", "item_label": "安全帽",
			"match_region": "head", "region_top_ratio": 0.35, "min_item_overlap": 0.3,
			"emit_mode": "not_worn", "result_label": "未戴安全帽",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "ppe"}}
	dets := []domain.Detection{
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.5}},
		// 帽子中心在人员框顶部 35% 内
		{Label: "安全帽", Confidence: 0.9, BBox: domain.BBox{X: 0.24, Y: 0.21, Width: 0.1, Height: 0.08}},
	}
	p := runChain(t, nodes, edges, "inst-ppe-onhead", dets, 1000)
	if len(p.Detections) != 0 {
		t.Fatalf("helmet on head should not emit not_worn, got %+v", p.Detections)
	}

	nodes[1].Params["emit_mode"] = "worn"
	nodes[1].Params["result_label"] = "已戴安全帽"
	p2 := runChain(t, nodes, edges, "inst-ppe-onhead-worn", dets, 1000)
	if len(p2.Detections) != 1 || p2.Detections[0].Label != "已戴安全帽" {
		t.Fatalf("expected worn hit, got %+v", p2.Detections)
	}
}

func TestPPEWear_NoHelmetMeansNotWorn(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "ppe", Type: domain.NodeConditionFilter, Name: "佩戴关系", Params: map[string]any{
			"filter_kind": "ppe_wear", "person_label": "人", "item_label": "安全帽",
			"emit_mode": "not_worn", "result_label": "未戴安全帽",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "ppe"}}
	dets := []domain.Detection{
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.2, Height: 0.5}},
	}
	p := runChain(t, nodes, edges, "inst-ppe-none", dets, 1000)
	if len(p.Detections) != 1 || p.Detections[0].Label != "未戴安全帽" {
		t.Fatalf("expected not worn when no helmet, got %+v", p.Detections)
	}
}

func TestProximity_BBoxGap(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "prox", Type: domain.NodeConditionFilter, Name: "人机距离", Params: map[string]any{
			"filter_kind": "proximity", "label_a": "人", "label_b": "挖掘机",
			"distance_mode": "bbox_gap", "max_distance": 0.05, "severity_hint": "high",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "prox"}}
	// gap ~0.02 on x
	closeDets := []domain.Detection{
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.10, Y: 0.40, Width: 0.10, Height: 0.30}},
		{Label: "挖掘机", Confidence: 0.9, BBox: domain.BBox{X: 0.22, Y: 0.35, Width: 0.20, Height: 0.40}},
	}
	p := runChain(t, nodes, edges, "inst-prox-close", closeDets, 1000)
	if len(p.Detections) != 2 {
		t.Fatalf("expected proximity hit for close pair, got %+v", p.Detections)
	}

	farDets := []domain.Detection{
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.05, Y: 0.40, Width: 0.08, Height: 0.30}},
		{Label: "挖掘机", Confidence: 0.9, BBox: domain.BBox{X: 0.70, Y: 0.30, Width: 0.20, Height: 0.40}},
	}
	p2 := runChain(t, nodes, edges, "inst-prox-far", farDets, 1000)
	if len(p2.Detections) != 0 {
		t.Fatalf("expected no hit for far pair, got %+v", p2.Detections)
	}
}

func TestProximity_CenterNormalized(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "prox", Type: domain.NodeConditionFilter, Name: "人机距离", Params: map[string]any{
			"filter_kind": "proximity", "label_a": "人", "label_b": "挖掘机",
			"distance_mode": "center_normalized", "max_distance": 0.15,
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "prox"}}
	dets := []domain.Detection{
		{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.40, Y: 0.40, Width: 0.10, Height: 0.20}},
		{Label: "挖掘机", Confidence: 0.9, BBox: domain.BBox{X: 0.48, Y: 0.42, Width: 0.12, Height: 0.20}},
	}
	p := runChain(t, nodes, edges, "inst-prox-center", dets, 1000)
	if len(p.Detections) != 2 {
		t.Fatalf("expected center distance hit, got %+v", p.Detections)
	}
}

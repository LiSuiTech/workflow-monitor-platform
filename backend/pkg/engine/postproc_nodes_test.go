package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func runChain(t *testing.T, nodes []domain.WorkflowNode, edges []domain.WorkflowEdge, instID string, dets []domain.Detection, tsMs int64) FramePayload {
	t.Helper()
	sched := NewScheduler()
	inst := &domain.WorkflowInstance{
		ID:            instID,
		WorkflowID:    "wf-postproc-test",
		Status:        domain.InstanceRunning,
		GraphSnapshot: domain.WorkflowGraph{Nodes: nodes, Edges: edges},
	}
	sched.Register(inst)
	_, payload, err := sched.ProcessWithTrace(ProcessFrameInput{
		Instance:      inst,
		DeviceID:      "dev-1",
		FrameID:       "f-1",
		Timestamp:     time.UnixMilli(tsMs).UTC(),
		FrameWidth:    1920,
		FrameHeight:   1080,
		RawDetections: dets,
	})
	if err != nil {
		t.Fatalf("ProcessWithTrace failed: %v", err)
	}
	return payload
}

func TestROICropNode(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "crop", Type: domain.NodeROICrop, Name: "区域裁剪", Params: map[string]any{
			"box": map[string]any{"x": 0.0, "y": 0.0, "width": 0.5, "height": 0.5},
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "crop"}}
	dets := []domain.Detection{
		{Label: "person", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.1, Height: 0.1}},
		{Label: "car", Confidence: 0.9, BBox: domain.BBox{X: 0.7, Y: 0.7, Width: 0.1, Height: 0.1}},
	}
	p := runChain(t, nodes, edges, "inst-crop-1", dets, 1000)
	if len(p.Detections) != 1 || p.Detections[0].Label != "person" {
		t.Fatalf("expected 1 detection (person), got %+v", p.Detections)
	}
	if p.CropROI == nil || p.Metadata["roi_crop_applied"] != true {
		t.Fatalf("expected crop_roi metadata applied, got %+v", p.Metadata)
	}
}

func TestVLMVerifyNode_FallbackAndHTTP(t *testing.T) {
	dets := []domain.Detection{
		{Label: "person", Confidence: 0.65, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.2, Height: 0.2}},
	}
	// 1. No endpoint -> pass fallback with skipped marker
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "vlm", Type: domain.NodeVLMVerify, Name: "VLM复判", Params: map[string]any{
			"prompt": "确认是否存在行人", "fallback_policy": "pass",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "vlm"}}
	p := runChain(t, nodes, edges, "inst-vlm-1", dets, 1000)
	if len(p.Detections) != 1 || p.Metadata["vlm_verify_skipped"] != "no_endpoint" {
		t.Fatalf("expected pass fallback with skipped marker, got dets=%d meta=%+v", len(p.Detections), p.Metadata)
	}

	// 2. Real mock HTTP endpoint rejecting detection
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"verified": false, "reason": "false_positive_shadow"})
	}))
	defer srv.Close()
	nodes[1].Params["endpoint"] = srv.URL
	p2 := runChain(t, nodes, edges, "inst-vlm-2", dets, 1000)
	if len(p2.Detections) != 0 || p2.Metadata["vlm_verified"] != false || p2.Metadata["vlm_reason"] != "false_positive_shadow" {
		t.Fatalf("expected rejected detection, got dets=%d meta=%+v", len(p2.Detections), p2.Metadata)
	}
}

func TestPythonPostNode(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "py", Type: domain.NodePythonPost, Name: "Python后处理", Params: map[string]any{
			"exclude_labels": []string{"noise"},
			"min_area":       0.02,
			"script":         "def filter(dets): return dets",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "py"}}
	dets := []domain.Detection{
		{Label: "noise", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.3, Height: 0.3}},
		{Label: "person", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.05, Height: 0.05}},
		{Label: "car", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.3, Height: 0.3}},
	}
	p := runChain(t, nodes, edges, "inst-py-1", dets, 1000)
	if len(p.Detections) != 1 || p.Detections[0].Label != "car" {
		t.Fatalf("expected only car kept, got %+v", p.Detections)
	}
	if p.Metadata["python_post_has_script"] != true {
		t.Fatalf("expected has_script=true, got %+v", p.Metadata)
	}
}

func TestConditionFilterNode_AllKinds(t *testing.T) {
	// category
	catNodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "f", Type: domain.NodeConditionFilter, Name: "类别过滤", Params: map[string]any{
			"filter_kind": "category", "allow_labels": []string{"person"}, "min_conf": 0.7,
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "f"}}
	p := runChain(t, catNodes, edges, "inst-cf-cat", []domain.Detection{
		{Label: "person", Confidence: 0.8},
		{Label: "person", Confidence: 0.5},
		{Label: "car", Confidence: 0.9},
	}, 1000)
	if len(p.Detections) != 1 || p.Detections[0].Confidence != 0.8 {
		t.Fatalf("category filter failed: %+v", p.Detections)
	}

	// duration
	durNodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "f", Type: domain.NodeConditionFilter, Name: "持续时间过滤", Params: map[string]any{
			"filter_kind": "duration", "min_duration_sec": 3.0, "min_frames": 2,
		}},
	}
	ClearTracker("inst-cf-dur")
	p1 := runChain(t, durNodes, edges, "inst-cf-dur", []domain.Detection{{Label: "person", Confidence: 0.9}}, 1000)
	if len(p1.Detections) != 0 {
		t.Fatalf("expected 0 on first frame, got %d", len(p1.Detections))
	}
	p2 := runChain(t, durNodes, edges, "inst-cf-dur", []domain.Detection{{Label: "person", Confidence: 0.9}}, 4500)
	if len(p2.Detections) != 1 {
		t.Fatalf("expected 1 after 3.5s & 2 frames, got %d", len(p2.Detections))
	}
	ClearTracker("inst-cf-dur")

	// overlap
	ovNodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "f", Type: domain.NodeConditionFilter, Name: "目标重叠过滤", Params: map[string]any{
			"filter_kind": "overlap", "label_a": "person", "label_b": "car", "min_iou": 0.2,
		}},
	}
	pOv := runChain(t, ovNodes, edges, "inst-cf-ov", []domain.Detection{
		{Label: "person", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.3, Height: 0.3}},
		{Label: "car", Confidence: 0.9, BBox: domain.BBox{X: 0.2, Y: 0.1, Width: 0.3, Height: 0.3}},
		{Label: "dog", Confidence: 0.9, BBox: domain.BBox{X: 0.8, Y: 0.8, Width: 0.1, Height: 0.1}},
	}, 1000)
	if len(pOv.Detections) != 2 {
		t.Fatalf("expected 2 overlapping detections, got %+v", pOv.Detections)
	}

	// text
	txtNodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "f", Type: domain.NodeConditionFilter, Name: "文本过滤", Params: map[string]any{
			"filter_kind": "text", "pattern": "^陕A",
		}},
	}
	pTxt := runChain(t, txtNodes, edges, "inst-cf-txt", []domain.Detection{
		{Label: "陕A12345", Confidence: 0.9},
		{Label: "京B99999", Confidence: 0.9},
	}, 1000)
	if len(pTxt.Detections) != 1 || pTxt.Detections[0].Label != "陕A12345" {
		t.Fatalf("text filter failed: %+v", pTxt.Detections)
	}
}

func TestCountStatNode(t *testing.T) {
	nodes := []domain.WorkflowNode{
		{ID: "in", Type: domain.NodeInputSource, Name: "输入", Params: map[string]any{}},
		{ID: "cnt", Type: domain.NodeCountStat, Name: "区域计数统计", Params: map[string]any{
			"labels": []string{"person"}, "min_count": 2, "mode": "ge",
		}},
	}
	edges := []domain.WorkflowEdge{{ID: "e1", Source: "in", Target: "cnt"}}
	pLow := runChain(t, nodes, edges, "inst-cnt-1", []domain.Detection{{Label: "person", Confidence: 0.9}}, 1000)
	if len(pLow.Detections) != 0 || pLow.Metadata["count_stat_triggered"] != false {
		t.Fatalf("expected not triggered for 1 person, got dets=%d meta=%+v", len(pLow.Detections), pLow.Metadata)
	}
	pHigh := runChain(t, nodes, edges, "inst-cnt-2", []domain.Detection{
		{Label: "person", Confidence: 0.9},
		{Label: "person", Confidence: 0.85},
	}, 1000)
	if len(pHigh.Detections) != 2 || pHigh.Metadata["count_stat_triggered"] != true {
		t.Fatalf("expected triggered for 2 persons, got dets=%d meta=%+v", len(pHigh.Detections), pHigh.Metadata)
	}
}

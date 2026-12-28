package alarm

import (
        "testing"
        "time"

        "workflow-monitor-platform/pkg/domain"
)

func TestROIClosedNoAlarmButDisplay(t *testing.T) {
        dets := []domain.Detection{{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.1, Height: 0.1}}}
        out := Evaluate(GateInput{
                InstanceID: "i1", WorkflowID: "w1", DeviceID: "d1",
                Detections: dets, ROIOpen: false, ScopeOpen: false, MappingOK: true, Now: time.Now(),
        })
        if len(out.DisplayDetections) != 1 {
                t.Fatalf("expected display detections")
        }
        if len(out.Alarms) != 0 {
                t.Fatalf("expected no alarms when scope closed")
        }
        if out.SuppressedReason != "scope_closed" {
                t.Fatalf("reason=%s", out.SuppressedReason)
        }
}

func TestROIOpenHitAlarms(t *testing.T) {
        dets := []domain.Detection{{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}}}
        box := &domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.2}
        out := Evaluate(GateInput{
                Detections: dets, ROIOpen: true, ROIBox: box, MappingOK: true, Now: time.Now(),
        })
        if len(out.Alarms) != 1 {
                t.Fatalf("expected 1 alarm, got %d", len(out.Alarms))
        }
}

func TestROIOpenMissNoAlarm(t *testing.T) {
        dets := []domain.Detection{{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.8, Y: 0.8, Width: 0.05, Height: 0.05}}}
        box := &domain.BBox{X: 0.2, Y: 0.2, Width: 0.2, Height: 0.2}
        out := Evaluate(GateInput{Detections: dets, ROIOpen: true, ROIBox: box, MappingOK: true})
        if len(out.Alarms) != 0 {
                t.Fatalf("expected 0 alarms")
        }
}

func TestMappingFailedNoAlarm(t *testing.T) {
        dets := []domain.Detection{{Label: "人", Confidence: 0.9, BBox: domain.BBox{X: 0.25, Y: 0.25, Width: 0.05, Height: 0.05}}}
        out := Evaluate(GateInput{Detections: dets, ROIOpen: true, MappingOK: false})
        if len(out.Alarms) != 0 {
                t.Fatal("expected no alarms on mapping failure")
        }
        if out.SuppressedReason != "roi_mapping_failed" {
                t.Fatalf("reason=%s", out.SuppressedReason)
        }
}

func TestThresholdFilter(t *testing.T) {
        dets := []domain.Detection{
                {Label: "人", Confidence: 0.4},
                {Label: "人", Confidence: 0.8},
                {Label: "车", Confidence: 0.9},
        }
        params := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{
                "人": {Threshold: 0.5, ConsecutiveFrames: 1},
        }}
        out := FilterByThreshold(dets, params, nil)
        if len(out) != 2 {
                t.Fatalf("expected 2, got %d", len(out))
        }
}

func TestConsecutiveFrames(t *testing.T) {
        tr := NewConsecutiveTracker()
        params := domain.ThresholdParams{PerLabel: map[string]domain.LabelThreshold{
                "人": {Threshold: 0.5, ConsecutiveFrames: 3},
        }}
        d := []domain.Detection{{Label: "人", Confidence: 0.9}}
        if got := tr.Accept(d, params); len(got) != 0 {
                t.Fatal("frame1 should not pass")
        }
        if got := tr.Accept(d, params); len(got) != 0 {
                t.Fatal("frame2 should not pass")
        }
        if got := tr.Accept(d, params); len(got) != 1 {
                t.Fatal("frame3 should pass")
        }
}

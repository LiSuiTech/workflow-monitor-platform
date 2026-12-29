package biz

import (
	"bytes"
	"context"
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

func TestLiveHubPreviewAndInferDecouplingAndCaching(t *testing.T) {
	uc := &RuntimeUsecase{live: newLiveHub()}
	inst := &domain.WorkflowInstance{ID: "inst-live-1", Name: "live-test"}
	rgb := make([]byte, 16*16*3)
	for i := range rgb {
		rgb[i] = byte(i % 251)
	}
	meta := ports.FrameMeta{FrameID: "f-1", Width: 16, Height: 16, RGB: rgb}

	uc.rememberPreviewFrame(inst, "dev-1", meta)

	jpg1, seq1, err := uc.LiveJPEGWait(context.Background(), inst.ID, true, 0)
	if err != nil || len(jpg1) == 0 || seq1 == 0 {
		t.Fatalf("expected first annotated jpeg, got len=%d seq=%d err=%v", len(jpg1), seq1, err)
	}
	// Second call with same seq via LiveJPEG must reuse cached bytes.
	jpgCached, err := uc.LiveJPEG(inst.ID, true)
	if err != nil || !bytes.Equal(jpg1, jpgCached) {
		t.Fatalf("expected cached jpeg match, err=%v", err)
	}

	// Inference update bumps annSeq without touching rawSeq.
	uc.rememberLiveFrame(inst, "dev-1", meta, domain.FrameResult{
		ROIOpen: true,
		Detections: []domain.Detection{
			{Label: "小汽车", Confidence: 0.91, BBox: domain.BBox{X: 0.1, Y: 0.1, Width: 0.4, Height: 0.4}},
		},
	})
	jpg2, seq2, err := uc.LiveJPEGWait(context.Background(), inst.ID, true, seq1)
	if err != nil || seq2 <= seq1 || bytes.Equal(jpg1, jpg2) {
		t.Fatalf("expected updated annotated jpeg after inference, seq1=%d seq2=%d err=%v", seq1, seq2, err)
	}

	// ROI state update bumps annSeq immediately.
	inst.ROIState = &domain.ROIRuntimeState{Open: false}
	uc.rememberROIState(inst)
	_, seq3, err := uc.LiveJPEGWait(context.Background(), inst.ID, true, seq2)
	if err != nil || seq3 <= seq2 {
		t.Fatalf("expected annSeq bump on ROI close, seq2=%d seq3=%d err=%v", seq2, seq3, err)
	}

	// Waiting when no new frame arrives respects context cancellation.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, _, err := uc.LiveJPEGWait(ctx, inst.ID, true, seq3); err == nil {
		t.Fatal("expected context deadline exceeded when no new frame arrives")
	}
}

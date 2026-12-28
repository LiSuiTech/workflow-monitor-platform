package alarm

import (
	"testing"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func sampleAlarm(label, track string, at time.Time) domain.AlarmEvent {
	return domain.AlarmEvent{
		ID: "a-" + label + track, InstanceID: "i1", WorkflowID: "w1", DeviceID: "d1",
		Label: label, TrackID: track, Confidence: 0.9, CreatedAt: at,
	}
}

func TestCooldownSuppressesWithinWindow(t *testing.T) {
	f := NewCooldownFilter()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	first := f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now)}, 10, now)
	if len(first) != 1 {
		t.Fatalf("first alarm should pass, got %d", len(first))
	}
	second := f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now.Add(3*time.Second))}, 10, now.Add(3*time.Second))
	if len(second) != 0 {
		t.Fatalf("within cooldown should suppress, got %d", len(second))
	}
}

func TestCooldownAllowsAfterWindow(t *testing.T) {
	f := NewCooldownFilter()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	_ = f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now)}, 5, now)
	again := f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now.Add(6*time.Second))}, 5, now.Add(6*time.Second))
	if len(again) != 1 {
		t.Fatalf("after cooldown should alarm again, got %d", len(again))
	}
}

func TestCooldownAllowsAfterTargetLeft(t *testing.T) {
	f := NewCooldownFilter()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	_ = f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now)}, 30, now)
	_ = f.Filter("i1", "d1", nil, 30, now.Add(time.Second))
	again := f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now.Add(2*time.Second))}, 30, now.Add(2*time.Second))
	if len(again) != 1 {
		t.Fatalf("reappearance after leave should alarm, got %d", len(again))
	}
}

func TestCooldownClearInstance(t *testing.T) {
	f := NewCooldownFilter()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	_ = f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now)}, 30, now)
	f.ClearInstance("i1")
	again := f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "", now.Add(time.Second))}, 30, now.Add(time.Second))
	if len(again) != 1 {
		t.Fatalf("after clear should alarm, got %d", len(again))
	}
}

func TestCooldownUsesTrackIDWhenPresent(t *testing.T) {
	f := NewCooldownFilter()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	_ = f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "t1", now)}, 30, now)
	both := f.Filter("i1", "d1", []domain.AlarmEvent{
		sampleAlarm("人", "t1", now.Add(time.Second)),
		sampleAlarm("人", "t2", now.Add(time.Second)),
	}, 30, now.Add(time.Second))
	if len(both) != 1 || both[0].TrackID != "t2" {
		t.Fatalf("t1 should suppress and t2 should pass, got %#v", both)
	}
	same := f.Filter("i1", "d1", []domain.AlarmEvent{sampleAlarm("人", "t1", now.Add(2*time.Second))}, 30, now.Add(2*time.Second))
	if len(same) != 0 {
		t.Fatalf("same track id should be suppressed while still present, got %d", len(same))
	}
}

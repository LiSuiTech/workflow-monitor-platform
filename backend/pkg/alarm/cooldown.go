package alarm

import (
	"sync"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

type cooldownKey struct {
	InstanceID string
	DeviceID   string
	Label      string
	TrackID    string
}

// CooldownFilter suppresses repeated alarms for the same target within CooldownSec.
// Applied after Evaluate and before SaveAlarm / push.
type CooldownFilter struct {
	mu   sync.Mutex
	last map[cooldownKey]time.Time
}

func NewCooldownFilter() *CooldownFilter {
	return &CooldownFilter{last: make(map[cooldownKey]time.Time)}
}

func keyOf(a domain.AlarmEvent) cooldownKey {
	return cooldownKey{InstanceID: a.InstanceID, DeviceID: a.DeviceID, Label: a.Label, TrackID: a.TrackID}
}

// Filter keeps alarms allowed to fire now.
// instanceID/deviceID identify the stream even when candidates is empty (target left).
// Targets absent from this frame have cooldown cleared so a later reappearance can alarm.
// cooldownSec <= 0 disables time-window suppression but still records presence.
func (f *CooldownFilter) Filter(instanceID, deviceID string, candidates []domain.AlarmEvent, cooldownSec int, now time.Time) []domain.AlarmEvent {
	if f == nil {
		return candidates
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	present := make(map[cooldownKey]struct{}, len(candidates))
	for _, a := range candidates {
		if instanceID == "" {
			instanceID = a.InstanceID
		}
		if deviceID == "" {
			deviceID = a.DeviceID
		}
		present[keyOf(a)] = struct{}{}
	}
	if instanceID != "" && deviceID != "" {
		for k := range f.last {
			if k.InstanceID == instanceID && k.DeviceID == deviceID {
				if _, ok := present[k]; !ok {
					delete(f.last, k)
				}
			}
		}
	}

	if cooldownSec <= 0 {
		out := append([]domain.AlarmEvent(nil), candidates...)
		for _, a := range out {
			f.last[keyOf(a)] = now
		}
		return out
	}

	window := time.Duration(cooldownSec) * time.Second
	out := make([]domain.AlarmEvent, 0, len(candidates))
	for _, a := range candidates {
		k := keyOf(a)
		if last, ok := f.last[k]; ok && now.Sub(last) < window {
			continue
		}
		f.last[k] = now
		out = append(out, a)
	}
	return out
}

func (f *CooldownFilter) ClearInstance(instanceID string) {
	if f == nil || instanceID == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.last {
		if k.InstanceID == instanceID {
			delete(f.last, k)
		}
	}
}

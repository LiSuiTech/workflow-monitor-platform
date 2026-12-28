package evidence

import (
	"context"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

// afterGrace is extra wall-clock time, on top of video_after_sec, that a pending
// clip waits for later frames before it is finalized with whatever arrived.
const afterGrace = 5 * time.Second

// pendingClip is an alarm clip waiting for video_after_sec of later frames.
type pendingClip struct {
	alarm      domain.AlarmEvent
	instanceID string
	streamID   string
	alarmFrame string
	alarmMs    int64
	endMs      int64
	before     []FrameSample
	after      []FrameSample
	seen       map[string]bool
	beforeSec  int
	afterSec   int
	fps        float64
	needAfter  int
	lastTs     int64
	timer      *time.Timer
}

type clipState struct {
	mu      sync.Mutex
	pending map[string]*pendingClip
	wg      sync.WaitGroup
	closed  bool
}

func (a *Attacher) clips() *clipState {
	a.initOnce.Do(func() {
		a.state = &clipState{pending: map[string]*pendingClip{}}
	})
	return a.state
}

// scheduleAfter registers a clip that is finished once video_after_sec of later
// frames on the same stream have been observed (or the instance stops / the
// grace timeout fires). The clip is encoded and uploaded asynchronously.
func (a *Attacher) scheduleAfter(alarm domain.AlarmEvent, meta ports.FrameMeta, before []FrameSample, beforeSec, afterSec int, fps float64) {
	st := a.clips()
	p := &pendingClip{
		alarm: alarm, instanceID: alarm.InstanceID, streamID: meta.StreamID,
		alarmFrame: meta.FrameID, alarmMs: meta.TimestampMs,
		endMs:  meta.TimestampMs + int64(afterSec)*1000,
		before: before, seen: map[string]bool{meta.FrameID: true},
		beforeSec: beforeSec, afterSec: afterSec, fps: fps,
		needAfter: int(float64(afterSec)*fps + 0.5),
		lastTs:    meta.TimestampMs,
	}
	if p.needAfter < 1 {
		p.needAfter = 1
	}
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		a.finishClip(p)
		return
	}
	if old := st.pending[alarm.ID]; old != nil && old.timer != nil {
		old.timer.Stop()
	}
	st.pending[alarm.ID] = p
	p.timer = time.AfterFunc(time.Duration(afterSec)*time.Second+afterGrace, func() {
		a.expire(alarm.ID, p)
	})
	st.mu.Unlock()
}

func (a *Attacher) expire(alarmID string, p *pendingClip) {
	st := a.clips()
	st.mu.Lock()
	if st.pending[alarmID] != p {
		st.mu.Unlock()
		return
	}
	delete(st.pending, alarmID)
	st.mu.Unlock()
	a.finishClipAsync(p)
}

// observeAfter feeds one newly observed frame to pending clips of the same stream.
func (a *Attacher) observeAfter(meta ports.FrameMeta) {
	if a == nil || a.state == nil || len(meta.RGB) == 0 {
		return
	}
	st := a.state
	var ready []*pendingClip
	st.mu.Lock()
	for id, p := range st.pending {
		if p.streamID != meta.StreamID || p.seen[meta.FrameID] {
			continue
		}
		p.seen[meta.FrameID] = true
		advanced := meta.TimestampMs > p.lastTs
		if meta.TimestampMs > p.lastTs {
			p.lastTs = meta.TimestampMs
		}
		done := false
		switch {
		case advanced && meta.TimestampMs > p.alarmMs:
			// Media clock is moving: the window is (alarm, alarm+after].
			if meta.TimestampMs <= p.endMs {
				p.after = append(p.after, copySample(meta))
			}
			done = meta.TimestampMs >= p.endMs
		default:
			// Timestamps missing or not advancing: fall back to frame count.
			if len(p.after) < p.needAfter {
				p.after = append(p.after, copySample(meta))
			}
			done = len(p.after) >= p.needAfter
		}
		if done {
			if p.timer != nil {
				p.timer.Stop()
			}
			delete(st.pending, id)
			ready = append(ready, p)
		}
	}
	st.mu.Unlock()
	for _, p := range ready {
		a.finishClipAsync(p)
	}
}

func copySample(meta ports.FrameMeta) FrameSample {
	return FrameSample{
		FrameID: meta.FrameID, TimestampMs: meta.TimestampMs,
		Width: meta.Width, Height: meta.Height, RGB: append([]byte(nil), meta.RGB...),
	}
}

// FlushInstance finalizes pending clips of an instance (for example when it stops)
// with the frames collected so far.
func (a *Attacher) FlushInstance(instanceID string) {
	a.flush(func(p *pendingClip) bool { return p.instanceID == instanceID })
}

// FlushAll finalizes every pending clip.
func (a *Attacher) FlushAll() {
	a.flush(func(*pendingClip) bool { return true })
}

func (a *Attacher) flush(match func(*pendingClip) bool) {
	if a == nil || a.state == nil {
		return
	}
	st := a.state
	var out []*pendingClip
	st.mu.Lock()
	for id, p := range st.pending {
		if match(p) {
			if p.timer != nil {
				p.timer.Stop()
			}
			delete(st.pending, id)
			out = append(out, p)
		}
	}
	st.mu.Unlock()
	for _, p := range out {
		a.finishClipAsync(p)
	}
}

// Close flushes pending clips and waits for running clip uploads.
func (a *Attacher) Close() {
	if a == nil {
		return
	}
	st := a.clips()
	st.mu.Lock()
	st.closed = true
	st.mu.Unlock()
	a.FlushAll()
	st.wg.Wait()
}

// WaitUploads waits until clip encodes/uploads already started have finished.
func (a *Attacher) WaitUploads() {
	if a == nil || a.state == nil {
		return
	}
	a.state.wg.Wait()
}

// PendingClips reports how many alarm clips are still waiting for later frames.
func (a *Attacher) PendingClips() int {
	if a == nil || a.state == nil {
		return 0
	}
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	return len(a.state.pending)
}

func (a *Attacher) finishClipAsync(p *pendingClip) {
	st := a.clips()
	st.wg.Add(1)
	go func() {
		defer st.wg.Done()
		a.finishClip(p)
	}()
}

// finishClip encodes before + alarm frame + collected after frames and uploads
// clip.mp4 under alarms/{workflow_id}/{instance_id}/{alarm_id}/.
func (a *Attacher) finishClip(p *pendingClip) {
	if a.Store == nil || !a.Store.Enabled() {
		return
	}
	frames := make([]FrameSample, 0, len(p.before)+len(p.after))
	frames = append(frames, p.before...)
	frames = append(frames, p.after...)
	clip, err := encodeClipMP4(frames, p.fps)
	if err != nil || len(clip) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := ObjectKey(p.alarm.WorkflowID, p.alarm.InstanceID, p.alarm.ID, "clip.mp4")
	_ = a.Store.Put(ctx, key, "video/mp4", clip)
}

package evidence

import (
	"sync"
)

// FrameSample is one decoded RGB frame retained for alarm clips.
type FrameSample struct {
	FrameID     string
	TimestampMs int64
	Width       int
	Height      int
	RGB         []byte
}

// RingBuffer keeps recent frames per stream for video_before_sec / video_after_sec.
type RingBuffer struct {
	mu      sync.Mutex
	streams map[string]*streamRing
}

type streamRing struct {
	frames   []FrameSample
	maxCount int
}

func NewRingBuffer() *RingBuffer {
	return &RingBuffer{streams: map[string]*streamRing{}}
}

// EnsureCapacity sets how many frames to retain for a stream.
func (b *RingBuffer) EnsureCapacity(streamID string, maxCount int) {
	if b == nil || streamID == "" || maxCount <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.streams[streamID]
	if r == nil {
		b.streams[streamID] = &streamRing{maxCount: maxCount}
		return
	}
	if maxCount > r.maxCount {
		r.maxCount = maxCount
	}
}

// Push stores a copy of the RGB frame.
func (b *RingBuffer) Push(streamID string, sample FrameSample) {
	if b == nil || streamID == "" || len(sample.RGB) == 0 || sample.Width <= 0 || sample.Height <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.streams[streamID]
	if r == nil {
		r = &streamRing{maxCount: 75} // default ~5s at 15fps
		b.streams[streamID] = r
	}
	cp := FrameSample{
		FrameID: sample.FrameID, TimestampMs: sample.TimestampMs,
		Width: sample.Width, Height: sample.Height,
		RGB: append([]byte(nil), sample.RGB...),
	}
	r.frames = append(r.frames, cp)
	if len(r.frames) > r.maxCount {
		r.frames = r.frames[len(r.frames)-r.maxCount:]
	}
}

// SnapshotBefore returns frames with TimestampMs in (alarmMs-before, alarmMs].
func (b *RingBuffer) SnapshotBefore(streamID string, alarmMs int64, beforeSec int) []FrameSample {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.streams[streamID]
	if r == nil {
		return nil
	}
	if beforeSec < 0 {
		beforeSec = 0
	}
	startMs := alarmMs - int64(beforeSec)*1000
	out := make([]FrameSample, 0)
	for _, f := range r.frames {
		if f.TimestampMs > startMs && f.TimestampMs <= alarmMs {
			out = append(out, FrameSample{
				FrameID: f.FrameID, TimestampMs: f.TimestampMs,
				Width: f.Width, Height: f.Height,
				RGB: append([]byte(nil), f.RGB...),
			})
		}
	}
	return out
}

// SnapshotWindow returns frames in (startMs, endMs].
func (b *RingBuffer) SnapshotWindow(streamID string, startMs, endMs int64) []FrameSample {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.streams[streamID]
	if r == nil {
		return nil
	}
	out := make([]FrameSample, 0)
	for _, f := range r.frames {
		if f.TimestampMs > startMs && f.TimestampMs <= endMs {
			out = append(out, FrameSample{
				FrameID: f.FrameID, TimestampMs: f.TimestampMs,
				Width: f.Width, Height: f.Height,
				RGB: append([]byte(nil), f.RGB...),
			})
		}
	}
	return out
}

// ClearStream drops cached frames for a stream.
func (b *RingBuffer) ClearStream(streamID string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.streams, streamID)
}

// ExpectedFrameCount is a helper for tests and clip planning.
func ExpectedFrameCount(beforeSec, afterSec int, fps float64) int {
	if fps <= 0 {
		fps = 15
	}
	if beforeSec < 0 {
		beforeSec = 0
	}
	if afterSec < 0 {
		afterSec = 0
	}
	n := int(float64(beforeSec+afterSec)*fps + 0.5)
	if n < 1 {
		n = 1
	}
	return n
}

// Age of oldest retained frame relative to nowMs.
func (b *RingBuffer) OldestAgeMs(streamID string, nowMs int64) (int64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.streams[streamID]
	if r == nil || len(r.frames) == 0 {
		return 0, false
	}
	return nowMs - r.frames[0].TimestampMs, true
}


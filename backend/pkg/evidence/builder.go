package evidence

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/ports"
)

type AttachInput struct {
	Alarm      domain.AlarmEvent
	Meta       *ports.FrameMeta
	Detections []domain.Detection
	Push       domain.DataPushParams
	FPS        float64
}

type Attacher struct {
	Store ObjectStore
	Ring  *RingBuffer

	initOnce sync.Once
	state    *clipState
}

func NewAttacher(store ObjectStore, ring *RingBuffer) *Attacher {
	if store == nil {
		store = NoopStore{}
	}
	if ring == nil {
		ring = NewRingBuffer()
	}
	return &Attacher{Store: store, Ring: ring}
}

func (a *Attacher) ObserveFrame(meta ports.FrameMeta, beforeSec, afterSec int, fps float64) {
	if a == nil || a.Ring == nil {
		return
	}
	if fps <= 0 {
		fps = 15
	}
	secs := beforeSec + afterSec
	if secs < 1 {
		secs = 5
	}
	maxCount := int(float64(secs)*fps+0.5) + 2
	a.Ring.EnsureCapacity(meta.StreamID, maxCount)
	a.Ring.Push(meta.StreamID, FrameSample{
		FrameID: meta.FrameID, TimestampMs: meta.TimestampMs,
		Width: meta.Width, Height: meta.Height, RGB: meta.RGB,
	})
	a.observeAfter(meta)
}

func (a *Attacher) Attach(ctx context.Context, in AttachInput) (map[string]any, error) {
	if a == nil || a.Store == nil || !a.Store.Enabled() {
		return nil, nil
	}
	if in.Meta == nil || len(in.Meta.RGB) == 0 {
		return map[string]any{"evidence_skipped": "frame_rgb_unavailable"}, nil
	}
	content := in.Push.Content
	if content == "" {
		content = "image"
	}
	wantImage := content == "image" || content == "both"
	wantVideo := content == "video" || content == "both"
	out := map[string]any{}
	fps := in.FPS
	if fps <= 0 {
		fps = 15
	}

	if wantImage {
		imageSource := in.Push.ImageSource
		if imageSource == "" {
			imageSource = "annotated"
		}
		var rgb []byte
		var name string
		switch imageSource {
		case "original":
			rgb = append([]byte(nil), in.Meta.RGB...)
			name = "original.jpg"
		default:
			annotated, err := AnnotateRGB(*in.Meta, in.Detections)
			if err != nil {
				rgb = append([]byte(nil), in.Meta.RGB...)
				name = "original.jpg"
				out["annotate_error"] = err.Error()
			} else {
				rgb = annotated
				name = "annotated.jpg"
			}
			if orig, encErr := EncodeJPEG(in.Meta.RGB, in.Meta.Width, in.Meta.Height, 85); encErr == nil {
				origKey := ObjectKey(in.Alarm.WorkflowID, in.Alarm.InstanceID, in.Alarm.ID, "original.jpg")
				if putErr := a.Store.Put(ctx, origKey, "image/jpeg", orig); putErr == nil {
					out["original_object"] = origKey
					if url, pErr := a.Store.PresignGET(ctx, origKey, time.Hour); pErr == nil {
						out["original_url"] = url
					}
				}
			}
		}
		jpegBytes, err := EncodeJPEG(rgb, in.Meta.Width, in.Meta.Height, 85)
		if err != nil {
			return out, err
		}
		key := ObjectKey(in.Alarm.WorkflowID, in.Alarm.InstanceID, in.Alarm.ID, name)
		if err := a.Store.Put(ctx, key, "image/jpeg", jpegBytes); err != nil {
			return out, err
		}
		out["image_object"] = key
		out["image_source"] = imageSource
		if url, err := a.Store.PresignGET(ctx, key, time.Hour); err == nil {
			out["image_url"] = url
		}
	}

	if wantVideo {
		before := in.Push.VideoBeforeSec
		after := in.Push.VideoAfterSec
		if before < 0 {
			before = 0
		}
		if after < 0 {
			after = 0
		}
		frames := a.Ring.SnapshotBefore(in.Meta.StreamID, in.Meta.TimestampMs, before)
		if len(frames) == 0 || frames[len(frames)-1].FrameID != in.Meta.FrameID {
			frames = append(frames, FrameSample{
				FrameID: in.Meta.FrameID, TimestampMs: in.Meta.TimestampMs,
				Width: in.Meta.Width, Height: in.Meta.Height, RGB: append([]byte(nil), in.Meta.RGB...),
			})
		}
		out["video_before_sec"] = before
		out["video_after_sec"] = after
		out["video_fps"] = fps
		out["video_frame_count"] = len(frames)
		out["video_expected_frame_count"] = ExpectedFrameCount(before, after, fps)
		if after > 0 {
			// Defer the clip until video_after_sec of later frames arrive.
			// Reserve the object key now so the alarm record and push payload
			// already point at the clip that will be uploaded.
			key := ObjectKey(in.Alarm.WorkflowID, in.Alarm.InstanceID, in.Alarm.ID, "clip.mp4")
			out["video_object"] = key
			out["video_after_pending"] = true
			out["video_note"] = "clip is uploaded after video_after_sec of later frames and includes before, current and after frames"
			a.scheduleAfter(in.Alarm, *in.Meta, frames, before, after, fps)
			return out, nil
		}
		clip, err := encodeClipMP4(frames, fps)
		if err != nil {
			out["video_encode_error"] = err.Error()
		} else if len(clip) > 0 {
			key := ObjectKey(in.Alarm.WorkflowID, in.Alarm.InstanceID, in.Alarm.ID, "clip.mp4")
			if err := a.Store.Put(ctx, key, "video/mp4", clip); err != nil {
				return out, err
			}
			out["video_object"] = key
			if url, err := a.Store.PresignGET(ctx, key, time.Hour); err == nil {
				out["video_url"] = url
			}
		}
	}
	return out, nil
}

func encodeClipMP4(frames []FrameSample, fps float64) ([]byte, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("no frames for clip")
	}
	w, h := frames[0].Width, frames[0].Height
	for _, f := range frames {
		if f.Width != w || f.Height != h || len(f.RGB) != w*h*3 {
			return nil, fmt.Errorf("inconsistent frame dimensions in clip")
		}
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, fmt.Errorf("ffmpeg not available: %w", err)
	}
	dir, err := os.MkdirTemp("", "wm-evidence-clip-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	outPath := filepath.Join(dir, "clip.mp4")
	cmd := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "rawvideo", "-pix_fmt", "rgb24",
		"-s", fmt.Sprintf("%dx%d", w, h),
		"-r", fmt.Sprintf("%g", fps),
		"-i", "pipe:0",
		"-an", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-movflags", "+faststart",
		outPath,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	for _, f := range frames {
		if _, err := stdin.Write(f.RGB); err != nil {
			_ = stdin.Close()
			_ = cmd.Wait()
			return nil, err
		}
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("ffmpeg clip: %w: %s", err, stderr.String())
	}
	return os.ReadFile(outPath)
}

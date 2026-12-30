package kimi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"workflow-monitor-platform/pkg/media"
	"workflow-monitor-platform/pkg/ports"
)

type frameDecoder interface {
	ReadFrame() (media.Frame, error)
	Close() error
}

type DecoderFactory func(context.Context, media.DecoderConfig) (frameDecoder, error)

type sharedStream struct {
	key         string
	id          string
	cancel      context.CancelFunc
	ctx         context.Context
	config      media.DecoderConfig
	decoder     frameDecoder
	subscribers map[string]chan ports.FrameMeta
}

// FFmpegVideoDecoder owns physical streams independently of workflow request
// contexts. Each EnsureStream call gets a unique subscription handle, while the
// same URL/FPS pair has exactly one decoder and one frame sequence.
type FFmpegVideoDecoder struct {
	mu               sync.Mutex
	ctx              context.Context
	cancel           context.CancelFunc
	streams          map[string]*sharedStream
	handles          map[string]*sharedStream
	factory          DecoderFactory
	probe            func(context.Context, string) (int, int, error)
	buffer           int
	sequence         uint64
	SubscriberErrors chan error

	stallTimeout   time.Duration // 持续无新帧多久后重连
	startupTimeout time.Duration // 连接后等待首帧的上限
	retryDelay     time.Duration
}

func NewFFmpegVideoDecoder() *FFmpegVideoDecoder {
	ctx, cancel := context.WithCancel(context.Background())
	return &FFmpegVideoDecoder{
		ctx: ctx, cancel: cancel,
		streams: map[string]*sharedStream{}, handles: map[string]*sharedStream{},
		factory: func(ctx context.Context, cfg media.DecoderConfig) (frameDecoder, error) {
			return media.StartDecoder(ctx, cfg)
		},
		probe: probeVideoDimensions, buffer: 1,
		stallTimeout: decoderStallTimeout(), startupTimeout: 20 * time.Second, retryDelay: time.Second,
	}
}

func (m *FFmpegVideoDecoder) EnsureStream(_ context.Context, deviceID, streamURL string, decodeFPS float64) (string, error) {
	if strings.TrimSpace(deviceID) == "" || strings.TrimSpace(streamURL) == "" || decodeFPS <= 0 {
		return "", fmt.Errorf("device_id, stream_url and positive decode_fps are required")
	}
	key := streamURL + "\x00" + strconv.FormatFloat(decodeFPS, 'f', -1, 64)
	m.mu.Lock()
	defer m.mu.Unlock()
	if stream, ok := m.streams[key]; ok {
		return m.addSubscriberLocked(stream)
	}

	probeCtx, cancelProbe := context.WithTimeout(m.ctx, 15*time.Second)
	width, height, err := m.probe(probeCtx, streamURL)
	cancelProbe()
	if err != nil {
		return "", fmt.Errorf("probe stream %s: %w", streamURL, err)
	}
	digest := sha256.Sum256([]byte(key))
	streamID := fmt.Sprintf("stream-%x", digest[:8])
	ctx, cancel := context.WithCancel(m.ctx)
	config := media.DecoderConfig{
		Source: streamURL, WorkflowID: "shared", WorkflowVersion: 1,
		StreamID: streamID, FPS: decodeFPS, Width: width, Height: height,
		SourceWidth: width, SourceHeight: height, DisplayMode: media.DisplayLetterbox,
	}
	decoder, err := m.factory(ctx, config)
	if err != nil {
		cancel()
		return "", err
	}
	stream := &sharedStream{key: key, id: streamID, ctx: ctx, config: config, cancel: cancel, decoder: decoder, subscribers: map[string]chan ports.FrameMeta{}}
	m.streams[key] = stream
	handle, err := m.addSubscriberLocked(stream)
	if err != nil {
		delete(m.streams, key)
		cancel()
		_ = decoder.Close()
		return "", err
	}
	go m.readLoop(key, stream)
	return handle, nil
}

func (m *FFmpegVideoDecoder) addSubscriberLocked(stream *sharedStream) (string, error) {
	m.sequence++
	handle := fmt.Sprintf("%s-sub-%d", stream.id, m.sequence)
	if _, exists := m.handles[handle]; exists {
		return "", fmt.Errorf("subscription handle collision")
	}
	m.handles[handle] = stream
	stream.subscribers[handle] = make(chan ports.FrameMeta, m.buffer)
	return handle, nil
}

func (m *FFmpegVideoDecoder) SubscribeFrames(ctx context.Context, handle string) (<-chan ports.FrameMeta, error) {
	m.mu.Lock()
	stream, ok := m.handles[handle]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("unknown stream subscription %s", handle)
	}
	ch, exists := stream.subscribers[handle]
	if !exists {
		m.mu.Unlock()
		return nil, fmt.Errorf("stream subscription %s is closed", handle)
	}
	m.mu.Unlock()
	go func() {
		<-ctx.Done()
		_ = m.CloseStream(context.Background(), handle)
	}()
	return ch, nil
}

func (m *FFmpegVideoDecoder) CloseStream(_ context.Context, handle string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	stream, ok := m.handles[handle]
	if !ok {
		return nil
	}
	delete(m.handles, handle)
	if ch, exists := stream.subscribers[handle]; exists {
		delete(stream.subscribers, handle)
		close(ch)
	}
	if len(m.handlesForStreamLocked(stream)) == 0 {
		// Make the retired physical stream immediately ineligible for reuse. Its
		// read loop may still be unwinding and must never remove a replacement.
		if current, exists := m.streams[stream.key]; exists && current == stream {
			delete(m.streams, stream.key)
		}
		stream.cancel()
	}
	return nil
}

func (m *FFmpegVideoDecoder) handlesForStreamLocked(target *sharedStream) []string {
	out := make([]string, 0)
	for handle, stream := range m.handles {
		if stream == target {
			out = append(out, handle)
		}
	}
	return out
}

func (m *FFmpegVideoDecoder) readLoop(key string, stream *sharedStream) {
	closeDecoder := onceCloser(stream.decoder)
	defer func() {
		closeDecoder()
		stream.cancel()
		m.mu.Lock()
		if current, exists := m.streams[key]; exists && current == stream {
			delete(m.streams, key)
		}
		for handle, ch := range stream.subscribers {
			close(ch)
			delete(m.handles, handle)
		}
		stream.subscribers = map[string]chan ports.FrameMeta{}
		m.mu.Unlock()
	}()
	reconnect := m.stallTimeout > 0 && isLiveSource(stream.config.Source)
	stall := m.stallTimeout
	if stream.config.FPS > 0 {
		if minStall := time.Duration(5 / stream.config.FPS * float64(time.Second)); minStall > stall {
			stall = minStall
		}
	}
	var stalled *atomic.Bool
	var watchdog *time.Timer
	arm := func() {
		if !reconnect {
			return
		}
		flag, stop := new(atomic.Bool), closeDecoder
		stalled = flag
		watchdog = time.AfterFunc(max(stall, m.startupTimeout), func() {
			flag.Store(true)
			stop()
		})
	}
	arm()
	defer func() {
		if watchdog != nil {
			watchdog.Stop()
		}
	}()
	var generation, offset, lastID uint64
	failures := 0
	for {
		frame, err := stream.decoder.ReadFrame()
		if err != nil && reconnect && stream.ctx.Err() == nil {
			watchdog.Stop()
			reason := "decoder exited: " + err.Error()
			if stalled.Load() {
				reason = "no frames received"
			}
			closeDecoder()
			log.Printf("decoder %s reconnecting (%s)", stream.id, truncateReason(reason))
			for {
				delay := m.retryDelay << min(failures, 4)
				if delay > 15*time.Second {
					delay = 15 * time.Second
				}
				failures++
				select {
				case <-stream.ctx.Done():
					return
				case <-time.After(delay):
				}
				next, startErr := m.factory(stream.ctx, stream.config)
				if startErr != nil {
					log.Printf("decoder %s restart failed: %v", stream.id, startErr)
					continue
				}
				stream.decoder = next
				closeDecoder = onceCloser(next)
				break
			}
			generation++
			offset = lastID
			arm()
			continue
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) && m.ctx.Err() == nil && m.SubscriberErrors != nil {
				select {
				case m.SubscriberErrors <- err:
				default:
				}
			}
			return
		}
		if watchdog != nil {
			watchdog.Reset(stall)
		}
		failures = 0
		frame.Ref.FrameID += offset
		lastID = frame.Ref.FrameID
		meta, err := ports.FrameMetaFromFrame(frame.Ref, frame.RGB)
		if err != nil {
			continue
		}
		meta.Generation = generation
		m.mu.Lock()
		for _, ch := range stream.subscribers {
			select {
			case ch <- meta:
			default:
				// Live preview must stay on the newest frame. Drop every queued
				// frame for a slow subscriber, then publish the frame just decoded.
				for dropped := false; !dropped; {
					select {
					case <-ch:
					default:
						dropped = true
					}
				}
				select {
				case ch <- meta:
				default:
				}
			}
		}
		m.mu.Unlock()
	}
}

func (m *FFmpegVideoDecoder) Close() error {
	m.mu.Lock()
	streams := make([]*sharedStream, 0, len(m.streams))
	for _, stream := range m.streams {
		streams = append(streams, stream)
	}
	m.mu.Unlock()
	for _, stream := range streams {
		stream.cancel()
	}
	m.cancel()
	return nil
}

func onceCloser(d frameDecoder) func() {
	return sync.OnceFunc(func() { _ = d.Close() })
}

// decoderStallTimeout 默认 15 秒；DECODER_STALL_TIMEOUT_SEC=0 关闭自动重连。
func decoderStallTimeout() time.Duration {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("DECODER_STALL_TIMEOUT_SEC")), 64); err == nil && v >= 0 {
		return time.Duration(v * float64(time.Second))
	}
	return 15 * time.Second
}

// isLiveSource 只对网络直播流重连，本地文件读到结尾仍正常结束。
func isLiveSource(source string) bool {
	s := strings.ToLower(source)
	for _, p := range []string{"rtsp://", "rtsps://", "rtmp://", "rtmps://", "srt://", "udp://", "http://", "https://"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func truncateReason(s string) string {
	if len(s) > 300 {
		return s[len(s)-300:]
	}
	return s
}

func probeVideoDimensions(ctx context.Context, source string) (int, int, error) {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height", "-of", "json", source)
	output, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}
	var parsed struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return 0, 0, err
	}
	if len(parsed.Streams) == 0 || parsed.Streams[0].Width <= 0 || parsed.Streams[0].Height <= 0 {
		return 0, 0, fmt.Errorf("no video dimensions found")
	}
	return parsed.Streams[0].Width, parsed.Streams[0].Height, nil
}

var _ ports.VideoDecoder = (*FFmpegVideoDecoder)(nil)

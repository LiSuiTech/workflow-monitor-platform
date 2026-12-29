// Package media owns decoded frames and FFmpeg process lifecycle.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/contracts"
)

type DecoderConfig struct {
	Binary          string
	Source          string
	InputFormat     string
	RTSPTransport   string
	WorkflowID      string
	WorkflowVersion uint64
	StreamID        string
	FPS             float64
	Width           int
	Height          int
	SourceWidth     int
	SourceHeight    int
	DisplayMode     string
}

const (
	DisplayStretch   = "stretch"
	DisplayCrop      = "crop"
	DisplayLetterbox = "letterbox"
)

func (c DecoderConfig) Validate() error {
	if c.Source == "" || c.WorkflowID == "" || c.StreamID == "" || c.WorkflowVersion == 0 {
		return errors.New("source, workflow identity and stream identity are required")
	}
	if c.Width <= 0 || c.Height <= 0 || c.FPS <= 0 {
		return errors.New("decoded width, height and FPS must be positive")
	}
	if c.SourceWidth < 0 || c.SourceHeight < 0 {
		return errors.New("source dimensions cannot be negative")
	}
	switch c.displayMode() {
	case DisplayStretch, DisplayCrop, DisplayLetterbox:
	default:
		return fmt.Errorf("unknown display mode %q", c.DisplayMode)
	}
	return nil
}

func (c DecoderConfig) displayMode() string {
	if c.DisplayMode == "" {
		return DisplayLetterbox
	}
	return c.DisplayMode
}

// Geometry returns the exact transform requested from FFmpeg. Supplying source
// dimensions is required for non-trivial crop/letterbox conversion; when absent
// the source is assumed to already have the target dimensions.
func (c DecoderConfig) Geometry() contracts.FrameGeometry {
	sourceW, sourceH := c.SourceWidth, c.SourceHeight
	if sourceW <= 0 || sourceH <= 0 {
		sourceW, sourceH = c.Width, c.Height
	}
	mode := c.displayMode()
	g := contracts.FrameGeometry{SourceWidth: sourceW, SourceHeight: sourceH, DisplayMode: mode}
	switch mode {
	case DisplayStretch:
		g.ContentWidth, g.ContentHeight = c.Width, c.Height
	case DisplayCrop:
		scale := math.Max(float64(c.Width)/float64(sourceW), float64(c.Height)/float64(sourceH))
		g.ContentWidth = maxInt(c.Width, int(math.Round(float64(sourceW)*scale)))
		g.ContentHeight = maxInt(c.Height, int(math.Round(float64(sourceH)*scale)))
		g.OffsetX = (c.Width - g.ContentWidth) / 2
		g.OffsetY = (c.Height - g.ContentHeight) / 2
	default:
		scale := math.Min(float64(c.Width)/float64(sourceW), float64(c.Height)/float64(sourceH))
		g.ContentWidth = minInt(c.Width, maxInt(1, int(math.Round(float64(sourceW)*scale))))
		g.ContentHeight = minInt(c.Height, maxInt(1, int(math.Round(float64(sourceH)*scale))))
		g.OffsetX = (c.Width - g.ContentWidth) / 2
		g.OffsetY = (c.Height - g.ContentHeight) / 2
	}
	g.ScaleX = float64(g.ContentWidth) / float64(sourceW)
	g.ScaleY = float64(g.ContentHeight) / float64(sourceH)
	return g
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (c DecoderConfig) Args() []string {
	transport := c.RTSPTransport
	if transport == "" {
		transport = "tcp"
	}
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostdin"}
	// Keep the decoder on the live edge. Default analysis and RTSP reorder
	// buffers can hold several seconds before the first frames are emitted,
	// and that delay stays in the pipe for the life of the stream.
	args = append(args, "-fflags", "nobuffer", "-flags", "low_delay", "-probesize", "1000000", "-analyzeduration", "0")
	if strings.HasPrefix(c.Source, "rtsp://") {
		args = append(args, "-rtsp_transport", transport, "-reorder_queue_size", "0", "-max_delay", "0")
	}
	if c.InputFormat != "" {
		args = append(args, "-f", c.InputFormat)
	}
	g := c.Geometry()
	transform := fmt.Sprintf("scale=%d:%d:flags=bicubic", g.ContentWidth, g.ContentHeight)
	switch g.DisplayMode {
	case DisplayLetterbox:
		transform += fmt.Sprintf(",pad=%d:%d:%d:%d:color=black,setsar=1", c.Width, c.Height, g.OffsetX, g.OffsetY)
	case DisplayCrop:
		transform += fmt.Sprintf(",crop=%d:%d:%d:%d,setsar=1", c.Width, c.Height, -g.OffsetX, -g.OffsetY)
	default:
		transform += ",setsar=1"
	}
	vf := fmt.Sprintf("fps=%s,%s", strconv.FormatFloat(c.FPS, 'f', -1, 64), transform)
	return append(args, "-i", c.Source, "-an", "-sn", "-dn", "-vf", vf, "-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1")
}

type Frame struct {
	Ref contracts.FrameRef
	RGB []byte
}

type FrameReader struct {
	reader io.Reader
	config DecoderConfig
	nextID uint64
}

func NewFrameReader(reader io.Reader, config DecoderConfig) *FrameReader {
	return &FrameReader{reader: reader, config: config, nextID: 1}
}

func (r *FrameReader) ReadFrame() (Frame, error) {
	size := r.config.Width * r.config.Height * 3
	buffer := make([]byte, size)
	if _, err := io.ReadFull(r.reader, buffer); err != nil {
		return Frame{}, err
	}
	geometry := r.config.Geometry()
	ref := contracts.FrameRef{WorkflowID: r.config.WorkflowID, WorkflowVersion: r.config.WorkflowVersion, StreamID: r.config.StreamID, FrameID: r.nextID, TimestampMS: time.Now().UnixMilli(), Width: r.config.Width, Height: r.config.Height, Geometry: &geometry}
	r.nextID++
	return Frame{Ref: ref, RGB: buffer}, nil
}

type limitedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.b.Len() > 64*1024 {
		w.b.Reset()
	}
	return w.b.Write(p)
}

func (w *limitedBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

type Decoder struct {
	config DecoderConfig
	cmd    *exec.Cmd
	stdout io.ReadCloser
	reader *FrameReader
	stderr *limitedBuffer
}

func StartDecoder(ctx context.Context, config DecoderConfig) (*Decoder, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	binary := config.Binary
	if binary == "" {
		binary = "ffmpeg"
	}
	cmd := exec.CommandContext(ctx, binary, config.Args()...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &limitedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}
	return &Decoder{config: config, cmd: cmd, stdout: stdout, reader: NewFrameReader(stdout, config), stderr: stderr}, nil
}

func (d *Decoder) ReadFrame() (Frame, error) {
	frame, err := d.reader.ReadFrame()
	if err != nil && d.stderr.String() != "" {
		return frame, fmt.Errorf("read decoded frame: %w: %s", err, strings.TrimSpace(d.stderr.String()))
	}
	return frame, err
}

func (d *Decoder) Close() error {
	if d.stdout != nil {
		_ = d.stdout.Close()
	}
	if d.cmd != nil && d.cmd.Process != nil {
		_ = d.cmd.Process.Kill()
	}
	if d.cmd != nil {
		return d.cmd.Wait()
	}
	return nil
}

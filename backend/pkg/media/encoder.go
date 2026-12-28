package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

type EncoderConfig struct {
	Binary string
	Width  int
	Height int
	FPS    float64
	Output string
	Format string
	Preset string
}

func (c EncoderConfig) Validate() error {
	if c.Width <= 0 || c.Height <= 0 || c.FPS <= 0 || c.Output == "" {
		return errors.New("encoder dimensions, FPS and output are required")
	}
	return nil
}

func (c EncoderConfig) Args() []string {
	format := c.Format
	if format == "" {
		format = "flv"
	}
	preset := c.Preset
	if preset == "" {
		preset = "veryfast"
	}
	size := fmt.Sprintf("%dx%d", c.Width, c.Height)
	return []string{"-hide_banner", "-loglevel", "warning", "-nostdin", "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", size, "-r", strconv.FormatFloat(c.FPS, 'f', -1, 64), "-i", "pipe:0", "-an", "-c:v", "libx264", "-preset", preset, "-tune", "zerolatency", "-pix_fmt", "yuv420p", "-f", format, c.Output}
}

type Encoder struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *limitedBuffer
	width  int
	height int
}

func StartEncoder(ctx context.Context, config EncoderConfig) (*Encoder, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	binary := config.Binary
	if binary == "" {
		binary = "ffmpeg"
	}
	cmd := exec.CommandContext(ctx, binary, config.Args()...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stderr := &limitedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg encoder: %w", err)
	}
	return &Encoder{cmd: cmd, stdin: stdin, stderr: stderr, width: config.Width, height: config.Height}, nil
}

func (e *Encoder) WriteFrame(rgb []byte) error {
	if len(rgb) != e.width*e.height*3 {
		return errors.New("RGB buffer does not match encoder dimensions")
	}
	if _, err := e.stdin.Write(rgb); err != nil {
		return fmt.Errorf("write encoder frame: %w: %s", err, strings.TrimSpace(e.stderr.String()))
	}
	return nil
}

func (e *Encoder) Close() error {
	if e.stdin != nil {
		_ = e.stdin.Close()
	}
	if e.cmd == nil {
		return nil
	}
	if err := e.cmd.Wait(); err != nil {
		return fmt.Errorf("wait for ffmpeg encoder: %w: %s", err, strings.TrimSpace(e.stderr.String()))
	}
	return nil
}

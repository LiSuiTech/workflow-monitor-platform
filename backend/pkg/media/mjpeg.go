package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mjpegCodec 用常驻 ffmpeg 子进程做 MJPEG 编码，避免纯 Go jpeg.Encode 在
// 1080p 上耗时上百毫秒导致实时 MJPEG 掉到个位数帧率。
// 采用独立写 goroutine + 独立读 goroutine：ffmpeg 编码器可能预读/缓冲若干帧才输出，
// 若同步「写一帧读一帧」容易形成管道互等死锁；异步管道始终持续消费，永不死锁。
type mjpegCodec struct {
	mu       sync.Mutex
	opMu     sync.Mutex
	closed   bool
	cancel   context.CancelFunc
	cmd      *exec.Cmd
	jobs     chan []byte
	results  chan []byte
	errs     chan error
}

type mjpegPoolType struct {
	mu    sync.Mutex
	items map[string]*mjpegCodec
}

var mjpegPool = &mjpegPoolType{items: map[string]*mjpegCodec{}}

func qualityToMJPEGQScale(quality int) int {
	if quality <= 0 {
		quality = 80
	}
	q := 2 + (95-quality)/4
	if q < 2 {
		q = 2
	}
	if q > 20 {
		q = 20
	}
	return q
}

func (p *mjpegPoolType) get(width, height, quality int) (*mjpegCodec, error) {
	qscale := qualityToMJPEGQScale(quality)
	key := fmt.Sprintf("%dx%d_q%d", width, height, qscale)
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.items[key]; ok {
		return c, nil
	}
	c, err := startMJPEGCodec(width, height, qscale)
	if err != nil {
		return nil, err
	}
	p.items[key] = c
	return c, nil
}

func (p *mjpegPoolType) drop(target *mjpegCodec) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, c := range p.items {
		if c == target {
			delete(p.items, k)
		}
	}
}

func startMJPEGCodec(width, height, qscale int) (*mjpegCodec, error) {
	ctx, cancel := context.WithCancel(context.Background())
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pix_fmt", "rgba", "-s", fmt.Sprintf("%dx%d", width, height), "-i", "pipe:0",
		"-an", "-c:v", "mjpeg", "-q:v", strconv.Itoa(qscale), "-threads", "1",
		"-f", "mpjpeg", "pipe:1",
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	c := &mjpegCodec{
		cancel:  cancel,
		cmd:     cmd,
		jobs:    make(chan []byte, 1),
		results: make(chan []byte, 2),
		errs:    make(chan error, 1),
	}
	go func() {
		_ = cmd.Wait()
		c.reportErr(errors.New("ffmpeg mjpeg process exited"))
	}()
	go c.writeLoop(stdin, width, height)
	go c.readLoop(bufio.NewReaderSize(stdout, 256*1024))
	return c, nil
}

func (c *mjpegCodec) reportErr(err error) {
	select {
	case c.errs <- err:
	default:
	}
}

func (c *mjpegCodec) writeLoop(stdin io.WriteCloser, width, height int) {
	expected := width * height * 4
	for rgba := range c.jobs {
		// 如果队列里已经积了更新的一帧，优先写最新帧，降低延迟。
		select {
		case newer := <-c.jobs:
			rgba = newer
		default:
		}
		if len(rgba) != expected {
			continue
		}
		if err := writeAll(stdin, rgba); err != nil {
			c.reportErr(err)
			_ = stdin.Close()
			return
		}
	}
}

func (c *mjpegCodec) readLoop(reader *bufio.Reader) {
	for {
		contentLen := -1
		for i := 0; i < 20; i++ {
			line, err := reader.ReadString('\n')
			if err != nil {
				c.reportErr(err)
				return
			}
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(strings.ToLower(trimmed), "content-length:") {
				n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.ToLower(trimmed), "content-length:")))
				if err == nil {
					contentLen = n
				}
				continue
			}
			if trimmed == "" && contentLen > 0 {
				break
			}
		}
		if contentLen <= 0 || contentLen > 64*1024*1024 {
			c.reportErr(fmt.Errorf("invalid MJPEG content length %d", contentLen))
			return
		}
		jpg := make([]byte, contentLen)
		if _, err := io.ReadFull(reader, jpg); err != nil {
			c.reportErr(err)
			return
		}
		// 非阻塞投递最新结果；队列满时丢弃最旧的一张，读循环绝不被消费者阻塞。
		select {
		case c.results <- jpg:
		default:
			select {
			case <-c.results:
			default:
			}
			select {
			case c.results <- jpg:
			default:
			}
		}
	}
}

func (c *mjpegCodec) submit(rgba []byte) {
	select {
	case c.jobs <- rgba:
		return
	default:
	}
	select {
	case <-c.jobs:
	default:
	}
	select {
	case c.jobs <- rgba:
	default:
	}
}

func (c *mjpegCodec) close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	if c.jobs != nil {
		close(c.jobs)
	}
	c.mu.Unlock()
	c.cancel()
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func (c *mjpegCodec) encodeTimeout(rgba []byte, timeout time.Duration) ([]byte, error) {
	// Codec instances are shared by resolution/quality across instances and raw/annotated
	// streams. Serialize one submit+receive round per caller and drop stale results left
	// over from earlier timeouts, otherwise callers receive other streams' JPEGs or lag by
	// several frames behind the live edge.
	c.opMu.Lock()
	defer c.opMu.Unlock()
	for {
		select {
		case <-c.results:
		default:
			goto drained
		}
	}

drained:
	c.submit(rgba)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case jpg := <-c.results:
			return jpg, nil
		case err := <-c.errs:
			return nil, err
		case <-timer.C:
			return nil, fmt.Errorf("ffmpeg mjpeg encode timed out after %s", timeout)
		}
	}
}

func encodeJPEGViaFFmpeg(imgPix []byte, width, height, quality int) ([]byte, error) {
	if os.Getenv("LIVE_JPEG_BACKEND") == "go" {
		return nil, fmt.Errorf("pure go jpeg forced")
	}
	c, err := mjpegPool.get(width, height, quality)
	if err != nil {
		return nil, err
	}
	jpg, err := c.encodeTimeout(imgPix, 1500*time.Millisecond)
	if err == nil {
		return jpg, nil
	}
	mjpegPool.drop(c)
	c.close()
	c2, err := mjpegPool.get(width, height, quality)
	if err != nil {
		return nil, err
	}
	return c2.encodeTimeout(imgPix, 1500*time.Millisecond)
}

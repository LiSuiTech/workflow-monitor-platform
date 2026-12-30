package media

import (
	"bytes"
	"image/jpeg"
	"sync"
	"testing"
	"time"
)

func solidRGBA(r, g, b byte, w, h int) []byte {
	pix := make([]byte, w*h*4)
	for i := 0; i < w*h; i++ {
		o := i * 4
		pix[o], pix[o+1], pix[o+2], pix[o+3] = r, g, b, 255
	}
	return pix
}

func TestMJPEGCodecConcurrentRoundTripNoCrossTalk(t *testing.T) {
	codec, err := startMJPEGCodec(64, 64, 5)
	if err != nil {
		t.Skipf("ffmpeg unavailable: %v", err)
	}
	defer codec.close()

	colors := [][3]byte{{240, 20, 20}, {20, 240, 20}, {20, 20, 240}, {240, 240, 20}}
	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for round := 0; round < 4; round++ {
		for i, col := range colors {
			wg.Add(1)
			go func(col [3]byte) {
				defer wg.Done()
				jpg, err := codec.encodeTimeout(solidRGBA(col[0], col[1], col[2], 64, 64), 2*time.Second)
				if err != nil {
					errs <- err.Error()
					return
				}
				img, err := jpeg.Decode(bytes.NewReader(jpg))
				if err != nil {
					errs <- "decode: " + err.Error()
					return
				}
				r, g, b, _ := img.At(32, 32).RGBA()
				got := [3]uint32{r >> 8, g >> 8, b >> 8}
				diff := func(a, b uint32) uint32 { if a > b { return a - b }; return b - a }
				if diff(got[0], uint32(col[0])) > 20 || diff(got[1], uint32(col[1])) > 20 || diff(got[2], uint32(col[2])) > 20 {
					errs <- "color mismatch (cross-talk frame)"
				}
			}(col)
			_ = i
		}
		wg.Wait()
	}
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}

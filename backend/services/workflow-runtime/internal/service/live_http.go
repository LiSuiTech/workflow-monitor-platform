package service

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	khttp "github.com/go-kratos/kratos/v2/transport/http"
)

func (h *RuntimeHTTP) liveStatus(ctx khttp.Context) error {
	out, err := h.uc.LiveStatus(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) liveSnapshot(ctx khttp.Context) error {
	annotated := ctx.Query().Get("mode") != "raw"
	jpeg, err := h.uc.LiveJPEGProfile(pathID(ctx), annotated, ctx.Query().Get("profile"))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	w := ctx.Response()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jpeg)
	return nil
}

func (h *RuntimeHTTP) liveMJPEG(annotated bool) func(khttp.Context) error {
	return func(ctx khttp.Context) error {
		w := ctx.Response()
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusOK)
		if flusher != nil {
			flusher.Flush()
		}
		reqCtx := ctx.Request().Context()
		id := pathID(ctx)
		maxFPS := 15.0
		if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("LIVE_MJPEG_MAX_FPS")), 64); err == nil && v > 0 {
			maxFPS = v
		}
		frameGap := time.Duration(float64(time.Second) / maxFPS)
		var lastSeq uint64
		var nextPush time.Time
		for {
			jpeg, seq, err := h.uc.LiveJPEGWaitProfile(reqCtx, id, annotated, ctx.Query().Get("profile"), lastSeq)
			if err != nil {
				return nil
			}
			lastSeq = seq
			now := time.Now()
			if nextPush.IsZero() || now.Sub(nextPush) > 2*frameGap {
				nextPush = now
			}
			if wait := nextPush.Sub(now); wait > 0 {
				select {
				case <-reqCtx.Done():
					return nil
				case <-time.After(wait):
				}
			}
			if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpeg)); err != nil {
				return nil
			}
			if _, err := w.Write(jpeg); err != nil {
				return nil
			}
			if _, err := w.Write([]byte("\r\n")); err != nil {
				return nil
			}
			if flusher != nil {
				flusher.Flush()
			}
			nextPush = time.Now().Add(frameGap)
		}
	}
}

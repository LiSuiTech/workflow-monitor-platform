package service

import (
	"fmt"
	"net/http"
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
	jpeg, err := h.uc.LiveJPEG(pathID(ctx), annotated)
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
		id := pathID(ctx)
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Request().Context().Done():
				return nil
			case <-ticker.C:
				jpeg, err := h.uc.LiveJPEG(id, annotated)
				if err != nil {
					continue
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
			}
		}
	}
}


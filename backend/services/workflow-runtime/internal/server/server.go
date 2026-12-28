package server

import (
	"net/http"
	"time"

	"github.com/go-kratos/kratos/v2/middleware/recovery"
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/pkg/httpserver"
	"workflow-monitor-platform/services/workflow-runtime/internal/service"
)

func NewHTTPServer(addr string, h *service.RuntimeHTTP) *khttp.Server {
	srv := khttp.NewServer(
		khttp.Address(addr),
		khttp.Middleware(recovery.Recovery()),
		// Kratos defaults to a 1s request timeout, which cut off the MJPEG live
		// streams after about one second and froze the live monitor picture.
		khttp.Timeout(0 * time.Second),
		khttp.Filter(func(next http.Handler) http.Handler {
			return httpserver.CORS(next)
		}),
	)
	h.Register(srv)
	return srv
}

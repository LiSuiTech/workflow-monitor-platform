package server

import (
	"net/http"

	"github.com/go-kratos/kratos/v2/middleware/recovery"
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/pkg/httpserver"
	"workflow-monitor-platform/services/workflow-runtime/internal/service"
)

func NewHTTPServer(addr string, h *service.RuntimeHTTP) *khttp.Server {
	srv := khttp.NewServer(
		khttp.Address(addr),
		khttp.Middleware(recovery.Recovery()),
		khttp.Filter(func(next http.Handler) http.Handler {
			return httpserver.CORS(next)
		}),
	)
	h.Register(srv)
	return srv
}

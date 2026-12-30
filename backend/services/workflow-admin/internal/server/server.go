package server

import (
	"net/http"
	"time"

	"github.com/go-kratos/kratos/v2/middleware/recovery"
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/pkg/httpserver"
	"workflow-monitor-platform/services/workflow-admin/internal/service"
)

// NewHTTPServer 使用 Kratos HTTP Server 启动，路由语义与原有 API 一致。
func NewHTTPServer(addr string, h *service.AdminHTTP) *khttp.Server {
	srv := khttp.NewServer(
		khttp.Address(addr),
		khttp.Timeout(120*time.Second),
		khttp.Middleware(recovery.Recovery()),
		khttp.Filter(func(next http.Handler) http.Handler {
			return httpserver.CORS(service.PreserveRequestContext(next))
		}),
	)
	h.Register(srv)
	return srv
}

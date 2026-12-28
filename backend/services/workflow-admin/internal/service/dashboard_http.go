package service

import (
	"context"
	"os"
	"strings"

	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/services/workflow-admin/internal/dashboard"
)

// 数据看板接口：GET /api/v1/dashboard/overview
// 所有数值来自真实系统读取（/proc、statfs）、workflow-runtime 实时状态与 PostgreSQL 统计。

func runtimeBaseURL() string {
	for _, k := range []string{"RUNTIME_HTTP_ADDRESS", "WORKFLOW_RUNTIME_URL"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			if !strings.Contains(v, "://") {
				v = "http://" + v
			}
			return v
		}
	}
	return "http://workflow-runtime:8082"
}

// StartDashboardSampler 启动看板后台采样（每 2 秒一次，保留近 60 秒）。
func (h *AdminHTTP) StartDashboardSampler() {
	h.dash = dashboard.NewSampler(h.uc.Store(), runtimeBaseURL())
	h.dash.Start(context.Background())
}

func (h *AdminHTTP) dashboardOverview(ctx khttp.Context) error {
	if h.dash == nil {
		h.StartDashboardSampler()
	}
	out, err := h.dash.Overview(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	ctx.Response().Header().Set("Cache-Control", "no-store")
	return ctx.JSON(200, out)
}

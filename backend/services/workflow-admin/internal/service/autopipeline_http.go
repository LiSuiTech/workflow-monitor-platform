package service

import (
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/services/workflow-admin/internal/biz"
)

func (h *AdminHTTP) listAutoPipelines(ctx khttp.Context) error {
	return ctx.JSON(200, h.uc.ListAutoPipelines(ctx))
}

func (h *AdminHTTP) createAutoPipeline(ctx khttp.Context) error {
	var body biz.AutoPipeline
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.SaveAutoPipeline(ctx, body, "")
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}

func (h *AdminHTTP) updateAutoPipeline(ctx khttp.Context) error {
	var body biz.AutoPipeline
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.SaveAutoPipeline(ctx, body, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) deleteAutoPipeline(ctx khttp.Context) error {
	if err := h.uc.DeleteAutoPipeline(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, map[string]bool{"ok": true})
}

func (h *AdminHTTP) runAutoPipeline(ctx khttp.Context) error {
	out, err := h.uc.TriggerAutoPipeline(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) stopAutoPipelineRun(ctx khttp.Context) error {
	out, err := h.uc.StopAutoPipelineRun(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

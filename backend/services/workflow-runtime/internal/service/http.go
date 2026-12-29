package service

import (
	"net/http"

	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/httpserver"
	"workflow-monitor-platform/pkg/roi"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
)

type RuntimeHTTP struct {
	uc *biz.RuntimeUsecase
}

func NewRuntimeHTTP(uc *biz.RuntimeUsecase) *RuntimeHTTP {
	return &RuntimeHTTP{uc: uc}
}

func (h *RuntimeHTTP) Register(srv *khttp.Server) {
	r := srv.Route("/")
	r.GET("/healthz", func(ctx khttp.Context) error {
		return ctx.JSON(200, map[string]string{"status": "ok", "service": "workflow-runtime"})
	})

	r.GET("/api/v1/instances", h.listInstances)
	r.POST("/api/v1/instances", h.startInstance)
	r.GET("/api/v1/instances/{id}", h.getInstance)
	r.PUT("/api/v1/instances/{id}", h.updateInstance)
	r.DELETE("/api/v1/instances/{id}", h.deleteInstance)
	r.POST("/api/v1/instances/{id}/start", h.restartInstance)
	r.POST("/api/v1/instances/{id}/stop", h.stopInstance)

	r.POST("/api/v1/instances/{id}/labels", h.setLabels)
	r.POST("/api/v1/instances/{id}/roi/open", h.openROI)
	r.POST("/api/v1/instances/{id}/roi/close", h.closeROI)
	r.POST("/api/v1/instances/{id}/scope", h.setScope)
	r.POST("/api/v1/instances/{id}/switch-workflow", h.switchWorkflow)
	r.POST("/api/v1/workflows/{id}/apply-published", h.applyPublishedWorkflow)
	r.POST("/api/v1/instances/{id}/switch-model", h.switchModel)
	r.POST("/api/v1/instances/{id}/switch-algorithm", h.switchAlgorithm)

	r.POST("/api/v1/instances/{id}/ingest", h.ingest)
	r.GET("/api/v1/instances/{id}/alarms", h.listAlarms)
	r.GET("/api/v1/instances/{id}/live", h.liveStatus)
	r.GET("/api/v1/instances/{id}/stream/snapshot.jpg", h.liveSnapshot)
	r.GET("/api/v1/instances/{id}/stream/annotated.mjpeg", h.liveMJPEG(true))
	r.GET("/api/v1/instances/{id}/stream/raw.mjpeg", h.liveMJPEG(false))
}

func pathID(ctx khttp.Context) string { return ctx.Vars().Get("id") }

func bindJSON(ctx khttp.Context, dst any) error {
	return httpserver.DecodeJSON(ctx.Request(), dst)
}

func writeErr(ctx khttp.Context, code int, err error) error {
	httpserver.WriteError(ctx.Response(), code, err.Error())
	return nil
}

func (h *RuntimeHTTP) listInstances(ctx khttp.Context) error {
	items, err := h.uc.ListInstances(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}

func (h *RuntimeHTTP) startInstance(ctx khttp.Context) error {
	var body struct {
		WorkflowID string   `json:"workflow_id"`
		DeviceIDs  []string `json:"device_ids"`
		Name       string   `json:"name"`
		// AutoStart 缺省或 true 时创建后立即启动；false 时仅保存为 stopped。
		AutoStart *bool `json:"auto_start"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	autoStart := body.AutoStart == nil || *body.AutoStart
	out, err := h.uc.CreateInstance(ctx, body.WorkflowID, body.DeviceIDs, body.Name, autoStart)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}

func (h *RuntimeHTTP) getInstance(ctx khttp.Context) error {
	out, err := h.uc.GetInstance(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) updateInstance(ctx khttp.Context) error {
	var body struct {
		Name       *string   `json:"name"`
		WorkflowID *string   `json:"workflow_id"`
		DeviceIDs  *[]string `json:"device_ids"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.UpdateInstance(ctx, pathID(ctx), biz.InstanceUpdate{Name: body.Name, WorkflowID: body.WorkflowID, DeviceIDs: body.DeviceIDs})
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) restartInstance(ctx khttp.Context) error {
	out, err := h.uc.RestartInstance(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) deleteInstance(ctx khttp.Context) error {
	if err := h.uc.DeleteInstance(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}

func (h *RuntimeHTTP) stopInstance(ctx khttp.Context) error {
	out, err := h.uc.StopInstance(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) setLabels(ctx khttp.Context) error {
	var body struct {
		Labels []string `json:"labels"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	if err := h.uc.SetLabels(ctx, pathID(ctx), body.Labels); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]any{"labels": body.Labels})
}

func (h *RuntimeHTTP) openROI(ctx khttp.Context) error {
	var body struct {
		Source      string             `json:"source"`
		Box         domain.BBox        `json:"box"`
		Polygon     []domain.Point     `json:"polygon"`
		AspectRatio string             `json:"aspect_ratio"`
		DisplayMode domain.DisplayMode `json:"display_mode"`
		RefWidth    int                `json:"ref_width"`
		RefHeight   int                `json:"ref_height"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	st, err := h.uc.OpenROI(ctx, pathID(ctx), roi.OpenRequest{
		Box: body.Box, Polygon: body.Polygon, AspectRatio: body.AspectRatio,
		DisplayMode: body.DisplayMode, RefWidth: body.RefWidth, RefHeight: body.RefHeight,
	}, body.Source)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, st)
}

func (h *RuntimeHTTP) closeROI(ctx khttp.Context) error {
	if err := h.uc.CloseROI(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "closed"})
}

func (h *RuntimeHTTP) setScope(ctx khttp.Context) error {
	var body struct {
		Open bool `json:"open"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	if err := h.uc.SetScope(ctx, pathID(ctx), body.Open); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]bool{"open": body.Open})
}

func (h *RuntimeHTTP) switchWorkflow(ctx khttp.Context) error {
	var body struct {
		WorkflowID string `json:"workflow_id"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.SwitchWorkflow(ctx, pathID(ctx), body.WorkflowID)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) switchModel(ctx khttp.Context) error {
	var body struct {
		TargetID string `json:"target_id"`
		ModelID  string `json:"model_id"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	if err := h.uc.SwitchModel(ctx, pathID(ctx), body.TargetID, body.ModelID); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "ok"})
}

func (h *RuntimeHTTP) switchAlgorithm(ctx khttp.Context) error {
	var body struct {
		NodeID      string `json:"node_id"`
		AlgorithmID string `json:"algorithm_id"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	if err := h.uc.SwitchAlgorithm(ctx, pathID(ctx), body.NodeID, body.AlgorithmID); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "ok"})
}

func (h *RuntimeHTTP) ingest(ctx khttp.Context) error {
	var body struct {
		DeviceID    string             `json:"device_id"`
		FrameWidth  int                `json:"frame_width"`
		FrameHeight int                `json:"frame_height"`
		Detections  []domain.Detection `json:"detections"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.IngestDetections(ctx, pathID(ctx), body.DeviceID, body.FrameWidth, body.FrameHeight, body.Detections)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *RuntimeHTTP) listAlarms(ctx khttp.Context) error {
	items, err := h.uc.ListAlarms(ctx, pathID(ctx), 100)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}

var _ = http.StatusOK

func (h *RuntimeHTTP) applyPublishedWorkflow(ctx khttp.Context) error {
	updated, err := h.uc.ApplyPublishedWorkflow(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]any{"updated": updated})
}

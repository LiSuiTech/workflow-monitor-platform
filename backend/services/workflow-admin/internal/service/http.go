package service

import (
	"fmt"
	"io"
	"net/http"

	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/httpserver"
	"workflow-monitor-platform/services/workflow-admin/internal/biz"
	"workflow-monitor-platform/services/workflow-admin/internal/dashboard"
)

type AdminHTTP struct {
	uc   *biz.AdminUsecase
	dash *dashboard.Sampler
}

func NewAdminHTTP(uc *biz.AdminUsecase) *AdminHTTP {
	return &AdminHTTP{uc: uc}
}

func (h *AdminHTTP) Register(srv *khttp.Server) {
	r := srv.Route("/")
	r.GET("/healthz", func(ctx khttp.Context) error {
		return ctx.JSON(200, map[string]string{"status": "ok", "service": "workflow-admin"})
	})

	r.GET("/api/v1/models", h.listModels)
	r.POST("/api/v1/models", h.createModel)
	r.GET("/api/v1/models/{id}", h.getModel)
	r.PUT("/api/v1/models/{id}", h.updateModel)
	r.DELETE("/api/v1/models/{id}", h.deleteModel)
	r.POST("/api/v1/models/{id}/enable", h.enableModel)
	r.POST("/api/v1/models/{id}/disable", h.disableModel)
	r.POST("/api/v1/models/{id}/deploy", h.deployModel)
	r.POST("/api/v1/models/{id}/start", h.startModel)
	r.POST("/api/v1/models/{id}/stop", h.stopModel)
	r.POST("/api/v1/models/{id}/test", h.testModel)

	r.GET("/api/v1/training/overview", h.trainingOverview)
	r.GET("/api/v1/training/jobs", h.listTrainingJobs)
	r.POST("/api/v1/training/jobs", h.createTrainingJob)
	r.GET("/api/v1/training/jobs/{id}", h.getTrainingJob)
	r.POST("/api/v1/training/jobs/{id}/stop", h.stopTrainingJob)
	r.POST("/api/v1/training/jobs/{id}/publish", h.publishTrainingJob)
	r.POST("/api/v1/training/datasets/import", h.importTrainingDataset)
	r.POST("/api/v1/training/datasets/register", h.registerTrainingDataset)
	r.POST("/api/v1/training/datasets/from-alarms", h.createDatasetFromAlarms)
	r.GET("/api/v1/training/datasets/samples", h.trainingDatasetSamples)
	r.GET("/api/v1/training/pipelines", h.listAutoPipelines)
	r.POST("/api/v1/training/pipelines", h.createAutoPipeline)
	r.PUT("/api/v1/training/pipelines/{id}", h.updateAutoPipeline)
	r.DELETE("/api/v1/training/pipelines/{id}", h.deleteAutoPipeline)
	r.POST("/api/v1/training/pipelines/{id}/run", h.runAutoPipeline)
	r.POST("/api/v1/training/pipeline-runs/{id}/stop", h.stopAutoPipelineRun)

	r.GET("/api/v1/algorithms", h.listAlgorithms)
	r.POST("/api/v1/algorithms", h.createAlgorithm)
	r.PUT("/api/v1/algorithms/{id}", h.updateAlgorithm)
	r.DELETE("/api/v1/algorithms/{id}", h.deleteAlgorithm)
	r.POST("/api/v1/algorithms/{id}/rebind-model", h.rebindModel)
	r.POST("/api/v1/algorithms/{id}/enable", h.enableAlgorithm)
	r.POST("/api/v1/algorithms/{id}/disable", h.disableAlgorithm)

	r.GET("/api/v1/devices", h.listDevices)
	r.POST("/api/v1/devices", h.createDevice)
	r.GET("/api/v1/devices/{id}", h.getDevice)
	r.PUT("/api/v1/devices/{id}", h.updateDevice)
	r.DELETE("/api/v1/devices/{id}", h.deleteDevice)
	r.POST("/api/v1/devices/{id}/enable", h.enableDevice)
	r.POST("/api/v1/devices/{id}/disable", h.disableDevice)

	r.GET("/api/v1/workflows", h.listWorkflows)
	r.POST("/api/v1/workflows", h.saveWorkflow)
	r.GET("/api/v1/workflows/{id}", h.getWorkflow)
	r.DELETE("/api/v1/workflows/{id}", h.deleteWorkflow)
	r.POST("/api/v1/workflows/{id}/publish", h.publishWorkflow)
	r.GET("/api/v1/workflows/{id}/versions", h.listVersions)
	r.POST("/api/v1/workflows/{id}/versions", h.createVersion)
	r.POST("/api/v1/workflows/{id}/versions/{versionId}/switch", h.switchVersion)
	r.PATCH("/api/v1/workflows/{id}/versions/{versionId}", h.updateVersion)
	r.DELETE("/api/v1/workflows/{id}/versions/{versionId}", h.deleteVersion)
	r.GET("/api/v1/workflows/{id}/bindings", h.listWorkflowBindings)
	r.POST("/api/v1/workflows/{id}/bindings", h.createWorkflowBinding)
	r.PUT("/api/v1/bindings/{id}", h.updateWorkflowBinding)
	r.DELETE("/api/v1/bindings/{id}", h.deleteWorkflowBinding)

	r.GET("/api/v1/skills", h.listSkills)

	r.GET("/api/v1/push-targets", h.listPushTargets)
	r.POST("/api/v1/push-targets", h.createPushTarget)
	r.GET("/api/v1/push-targets/{id}", h.getPushTarget)
	r.PUT("/api/v1/push-targets/{id}", h.updatePushTarget)
	r.DELETE("/api/v1/push-targets/{id}", h.deletePushTarget)
	r.POST("/api/v1/push-targets/{id}/enable", h.enablePushTarget)
	r.POST("/api/v1/push-targets/{id}/disable", h.disablePushTarget)
	r.POST("/api/v1/push-targets/{id}/test", h.testPushTarget)

	r.POST("/api/v1/roi-images", h.uploadROIImage)
	r.GET("/api/v1/roi-images/{id}", h.getROIImage)

	r.GET("/api/v1/alarms", h.listAlarmRecords)
	r.GET("/api/v1/alarms/{id}", h.getAlarmRecord)
	r.GET("/api/v1/alarms/{id}/snapshot.jpg", h.alarmMedia(false))
	r.GET("/api/v1/alarms/{id}/clip.mp4", h.alarmMedia(true))

	r.GET("/api/v1/dashboard/overview", h.dashboardOverview)

	r.GET("/api/v1/platform/prometheus", h.getPrometheus)
	r.PUT("/api/v1/platform/prometheus", h.putPrometheus)
	r.POST("/api/v1/platform/prometheus/test", h.testPrometheus)
}

func pathID(ctx khttp.Context) string { return ctx.Vars().Get("id") }

func bindJSON(ctx khttp.Context, dst any) error {
	return httpserver.DecodeJSON(ctx.Request(), dst)
}

func writeErr(ctx khttp.Context, code int, err error) error {
	httpserver.WriteError(ctx.Response(), code, err.Error())
	return nil
}

func (h *AdminHTTP) listModels(ctx khttp.Context) error {
	items, err := h.uc.ListModelsWithStatus(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}
func (h *AdminHTTP) createModel(ctx khttp.Context) error {
	var m domain.Model
	if err := bindJSON(ctx, &m); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.CreateModel(ctx, &m)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, biz.RedactModel(*out))
}
func (h *AdminHTTP) getModel(ctx khttp.Context) error {
	out, err := h.uc.GetModel(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, biz.RedactModel(*out))
}
func (h *AdminHTTP) updateModel(ctx khttp.Context) error {
	var m domain.Model
	if err := bindJSON(ctx, &m); err != nil {
		return writeErr(ctx, 400, err)
	}
	m.ID = pathID(ctx)
	out, err := h.uc.UpdateModel(ctx, &m)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, biz.RedactModel(*out))
}
func (h *AdminHTTP) deleteModel(ctx khttp.Context) error {
	if err := h.uc.DeleteModel(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}
func (h *AdminHTTP) enableModel(ctx khttp.Context) error {
	out, err := h.uc.SetModelEnabled(ctx, pathID(ctx), true)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, biz.RedactModel(*out))
}
func (h *AdminHTTP) disableModel(ctx khttp.Context) error {
	out, err := h.uc.SetModelEnabled(ctx, pathID(ctx), false)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, biz.RedactModel(*out))
}

func (h *AdminHTTP) listAlgorithms(ctx khttp.Context) error {
	items, err := h.uc.ListAlgorithms(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}
func (h *AdminHTTP) createAlgorithm(ctx khttp.Context) error {
	var a domain.Algorithm
	if err := bindJSON(ctx, &a); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.CreateAlgorithm(ctx, &a)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}
func (h *AdminHTTP) updateAlgorithm(ctx khttp.Context) error {
	var a domain.Algorithm
	if err := bindJSON(ctx, &a); err != nil {
		return writeErr(ctx, 400, err)
	}
	a.ID = pathID(ctx)
	out, err := h.uc.UpdateAlgorithm(ctx, &a)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) deleteAlgorithm(ctx khttp.Context) error {
	if err := h.uc.DeleteAlgorithm(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}
func (h *AdminHTTP) rebindModel(ctx khttp.Context) error {
	var body struct {
		ModelID string `json:"model_id"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.RebindModel(ctx, pathID(ctx), body.ModelID)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) enableAlgorithm(ctx khttp.Context) error {
	out, err := h.uc.SetAlgorithmEnabled(ctx, pathID(ctx), true)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) disableAlgorithm(ctx khttp.Context) error {
	out, err := h.uc.SetAlgorithmEnabled(ctx, pathID(ctx), false)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) listDevices(ctx khttp.Context) error {
	items, err := h.uc.ListDevices(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}
func (h *AdminHTTP) createDevice(ctx khttp.Context) error {
	var d domain.Device
	if err := bindJSON(ctx, &d); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.CreateDevice(ctx, &d)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}
func (h *AdminHTTP) getDevice(ctx khttp.Context) error {
	out, err := h.uc.GetDevice(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) updateDevice(ctx khttp.Context) error {
	var d domain.Device
	if err := bindJSON(ctx, &d); err != nil {
		return writeErr(ctx, 400, err)
	}
	d.ID = pathID(ctx)
	out, err := h.uc.UpdateDevice(ctx, &d)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) deleteDevice(ctx khttp.Context) error {
	if err := h.uc.DeleteDevice(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}
func (h *AdminHTTP) enableDevice(ctx khttp.Context) error {
	out, err := h.uc.SetDeviceEnabled(ctx, pathID(ctx), true)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) disableDevice(ctx khttp.Context) error {
	out, err := h.uc.SetDeviceEnabled(ctx, pathID(ctx), false)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) listWorkflows(ctx khttp.Context) error {
	items, err := h.uc.ListWorkflows(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}
func (h *AdminHTTP) saveWorkflow(ctx khttp.Context) error {
	var wf domain.Workflow
	if err := bindJSON(ctx, &wf); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.SaveWorkflow(ctx, &wf)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) getWorkflow(ctx khttp.Context) error {
	out, err := h.uc.GetWorkflow(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) deleteWorkflow(ctx khttp.Context) error {
	if err := h.uc.DeleteWorkflow(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}
func (h *AdminHTTP) publishWorkflow(ctx khttp.Context) error {
	// 允许空 body
	_, _ = io.Copy(io.Discard, ctx.Request().Body)
	out, err := h.uc.PublishWorkflow(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) listVersions(ctx khttp.Context) error {
	items, err := h.uc.ListWorkflowVersions(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}
func (h *AdminHTTP) createVersion(ctx khttp.Context) error {
	var body struct {
		Name        string                `json:"name"`
		Description string                `json:"description"`
		Note        string                `json:"note"`
		Graph       *domain.WorkflowGraph `json:"graph"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	desc := body.Description
	if desc == "" {
		desc = body.Note
	}
	out, err := h.uc.CreateWorkflowVersion(ctx, pathID(ctx), body.Name, desc, body.Graph)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}
func (h *AdminHTTP) switchVersion(ctx khttp.Context) error {
	wf, ver, err := h.uc.SwitchWorkflowVersion(ctx, pathID(ctx), ctx.Vars().Get("versionId"))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]any{"workflow": wf, "version": ver})
}
func (h *AdminHTTP) updateVersion(ctx khttp.Context) error {
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Note        string `json:"note"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	desc := body.Description
	if desc == "" {
		desc = body.Note
	}
	out, err := h.uc.UpdateWorkflowVersion(ctx, pathID(ctx), ctx.Vars().Get("versionId"), body.Name, desc)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}
func (h *AdminHTTP) deleteVersion(ctx khttp.Context) error {
	if err := h.uc.DeleteWorkflowVersion(ctx, pathID(ctx), ctx.Vars().Get("versionId")); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}
func (h *AdminHTTP) listSkills(ctx khttp.Context) error {
	items, err := h.uc.ListSkills(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}

// 保证 http 包被引用（部分工具链）
var _ = http.StatusOK

func (h *AdminHTTP) listWorkflowBindings(ctx khttp.Context) error {
	items, err := h.uc.ListWorkflowBindings(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, items)
}

func (h *AdminHTTP) createWorkflowBinding(ctx khttp.Context) error {
	var req struct {
		NodeID   string `json:"node_id"`
		DeviceID string `json:"device_id"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := bindJSON(ctx, &req); err != nil {
		return writeErr(ctx, 400, err)
	}
	if req.DeviceID == "" {
		return writeErr(ctx, 400, fmt.Errorf("device_id required"))
	}
	out, err := h.uc.CreateWorkflowBinding(ctx, pathID(ctx), req.NodeID, req.DeviceID, req.Enabled)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}

func (h *AdminHTTP) updateWorkflowBinding(ctx khttp.Context) error {
	var req struct {
		NodeID  *string `json:"node_id"`
		Enabled *bool   `json:"enabled"`
	}
	if err := bindJSON(ctx, &req); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.UpdateWorkflowBinding(ctx, pathID(ctx), req.NodeID, req.Enabled)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) deleteWorkflowBinding(ctx khttp.Context) error {
	if err := h.uc.DeleteWorkflowBinding(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	ctx.Response().WriteHeader(204)
	return nil
}

func (h *AdminHTTP) uploadROIImage(ctx khttp.Context) error {
	req := ctx.Request()
	if err := req.ParseMultipartForm(8 << 20); err != nil {
		return writeErr(ctx, 400, fmt.Errorf("请使用 multipart 上传图片"))
	}
	file, header, err := req.FormFile("file")
	if err != nil {
		return writeErr(ctx, 400, fmt.Errorf("缺少图片文件"))
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (8<<20)+1))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	ct := header.Header.Get("Content-Type")
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(data)
	}
	id, err := h.uc.SaveROIImage(ctx, ct, data)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, map[string]string{"id": id, "url": "/api/v1/roi-images/" + id})
}

func (h *AdminHTTP) getROIImage(ctx khttp.Context) error {
	ct, data, err := h.uc.GetROIImage(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, fmt.Errorf("图片不存在"))
	}
	w := ctx.Response()
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(200)
	_, _ = w.Write(data)
	return nil
}

func (h *AdminHTTP) listPushTargets(ctx khttp.Context) error {
	items, err := h.uc.ListPushTargets(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, items)
}

func (h *AdminHTTP) createPushTarget(ctx khttp.Context) error {
	var t domain.PushTarget
	if err := bindJSON(ctx, &t); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.CreatePushTarget(ctx, &t)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(201, out)
}

func (h *AdminHTTP) getPushTarget(ctx khttp.Context) error {
	out, err := h.uc.GetPushTarget(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 404, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) updatePushTarget(ctx khttp.Context) error {
	var t domain.PushTarget
	if err := bindJSON(ctx, &t); err != nil {
		return writeErr(ctx, 400, err)
	}
	t.ID = pathID(ctx)
	out, err := h.uc.UpdatePushTarget(ctx, &t)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) deletePushTarget(ctx khttp.Context) error {
	if err := h.uc.DeletePushTarget(ctx, pathID(ctx)); err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]string{"status": "deleted"})
}

func (h *AdminHTTP) enablePushTarget(ctx khttp.Context) error {
	out, err := h.uc.SetPushTargetEnabled(ctx, pathID(ctx), true)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) disablePushTarget(ctx khttp.Context) error {
	out, err := h.uc.SetPushTargetEnabled(ctx, pathID(ctx), false)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) getPrometheus(ctx khttp.Context) error {
	out, err := h.uc.GetPrometheusConfig(ctx)
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	httpserver.WriteJSON(ctx.Response(), 200, out)
	return nil
}

func (h *AdminHTTP) putPrometheus(ctx khttp.Context) error {
	var in domain.PrometheusConfig
	if err := bindJSON(ctx, &in); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.SavePrometheusConfig(ctx, &in)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	httpserver.WriteJSON(ctx.Response(), 200, out)
	return nil
}

func (h *AdminHTTP) testPrometheus(ctx khttp.Context) error {
	var in domain.PrometheusConfig
	_ = bindJSON(ctx, &in)
	out, err := h.uc.TestPrometheusConfig(ctx, &in)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	httpserver.WriteJSON(ctx.Response(), 200, out)
	return nil
}

func (h *AdminHTTP) deployModel(ctx khttp.Context) error {
	out, err := h.uc.DeployModel(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) startModel(ctx khttp.Context) error {
	out, err := h.uc.StartModel(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) stopModel(ctx khttp.Context) error {
	out, err := h.uc.StopModel(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) testModel(ctx khttp.Context) error {
	out, err := h.uc.TestModel(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, out)
}

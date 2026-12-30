package service

import (
	"io"
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/services/workflow-admin/internal/biz"
)

func (h *AdminHTTP) trainingOverview(ctx khttp.Context) error {
	return ctx.JSON(200, h.uc.TrainingOverview(ctx))
}

func (h *AdminHTTP) createTrainingJob(ctx khttp.Context) error {
	var body map[string]any
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.CreateTrainingJob(ctx, body)
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(201, out)
}

func (h *AdminHTTP) listTrainingJobs(ctx khttp.Context) error {
	items, err := h.uc.ListTrainingJobs(ctx)
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, items)
}

func (h *AdminHTTP) getTrainingJob(ctx khttp.Context) error {
	out, err := h.uc.GetTrainingJob(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) stopTrainingJob(ctx khttp.Context) error {
	out, err := h.uc.StopTrainingJob(ctx, pathID(ctx))
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) publishTrainingJob(ctx khttp.Context) error {
	var in biz.TrainingPublishInput
	if err := bindJSON(ctx, &in); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.PublishTrainingJob(ctx, pathID(ctx), in)
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) importTrainingDataset(ctx khttp.Context) error {
	raw, err := io.ReadAll(io.LimitReader(ctx.Request().Body, 1<<30))
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.ImportTrainingDataset(ctx, ctx.Query().Get("name"), raw)
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) registerTrainingDataset(ctx khttp.Context) error {
	var body struct {
		Path string `json:"path"`
	}
	if err := bindJSON(ctx, &body); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.RegisterTrainingDataset(ctx, body.Path)
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) createDatasetFromAlarms(ctx khttp.Context) error {
	var in biz.DatasetFromAlarmsInput
	if err := bindJSON(ctx, &in); err != nil {
		return writeErr(ctx, 400, err)
	}
	out, err := h.uc.CreateDatasetFromAlarms(ctx, in)
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

func (h *AdminHTTP) trainingDatasetSamples(ctx khttp.Context) error {
	out, err := h.uc.TrainingDatasetSamples(ctx, ctx.Query())
	if err != nil {
		return writeErr(ctx, biz.TrainingWorkerStatusCode(err), err)
	}
	return ctx.JSON(200, out)
}

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	khttp "github.com/go-kratos/kratos/v2/transport/http"

	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/storage"
)

// 告警记录查询接口（workflow-admin）：
//   GET /api/v1/alarms                      分页 + 筛选
//   GET /api/v1/alarms/{id}                 详情
//   GET /api/v1/alarms/{id}/snapshot.jpg    告警抓拍图（后端代理 MinIO）
//   GET /api/v1/alarms/{id}/clip.mp4        告警片段视频（后端代理 MinIO）

func (h *AdminHTTP) alarmStore() (storage.AlarmRecordStore, error) {
	if rs, ok := h.uc.Store().(storage.AlarmRecordStore); ok {
		return rs, nil
	}
	return nil, errors.New("当前数据存储不支持告警记录查询")
}

func parseAlarmTime(v string, endOfDay bool) (*time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return &t, nil
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return &t, nil
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", v, loc); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Nanosecond)
		}
		return &t, nil
	}
	return nil, fmt.Errorf("时间格式不正确: %s", v)
}

func (h *AdminHTTP) listAlarmRecords(ctx khttp.Context) error {
	rs, err := h.alarmStore()
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	q := ctx.Request().URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = 10
	}
	start, err := parseAlarmTime(q.Get("start_time"), false)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	end, err := parseAlarmTime(q.Get("end_time"), true)
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	items, total, err := rs.QueryAlarmRecords(ctx, storage.AlarmRecordQuery{
		Q: q.Get("q"), WorkflowID: q.Get("workflow_id"), DeviceID: q.Get("device_id"), InstanceID: q.Get("instance_id"),
		Label: q.Get("label"), PushStatus: q.Get("push_status"), StartTime: start, EndTime: end, Page: page, PageSize: size,
	})
	if err != nil {
		return writeErr(ctx, 400, err)
	}
	return ctx.JSON(200, map[string]any{"items": items, "total": total, "page": page, "page_size": size})
}

func (h *AdminHTTP) getAlarmRecord(ctx khttp.Context) error {
	rs, err := h.alarmStore()
	if err != nil {
		return writeErr(ctx, 500, err)
	}
	rec, err := rs.GetAlarmRecord(ctx, pathID(ctx))
	if err != nil {
		if errors.Is(err, storage.ErrAlarmRecordNotFound) {
			return writeErr(ctx, 404, err)
		}
		return writeErr(ctx, 500, err)
	}
	return ctx.JSON(200, rec)
}

func (h *AdminHTTP) alarmMedia(video bool) func(ctx khttp.Context) error {
	return func(ctx khttp.Context) error {
		rs, err := h.alarmStore()
		if err != nil {
			return writeErr(ctx, 500, err)
		}
		rec, err := rs.GetAlarmRecord(ctx, pathID(ctx))
		if err != nil {
			return writeErr(ctx, 404, errors.New("告警记录不存在"))
		}
		key := rec.EvidenceObject
		if video {
			key = rec.VideoObject
		}
		if key == "" && !video {
			key = evidenceStringFromMap(rec.Evidence, "original_object")
		}
		if key == "" {
			return writeErr(ctx, 404, errors.New("该告警没有抓拍图"))
		}
		data, ct, err := fetchEvidenceObject(ctx, key)
		if err != nil {
			return writeErr(ctx, 404, errors.New("抓拍证据读取失败或不存在"))
		}
		if video {
			ct = "video/mp4"
		} else if !strings.HasPrefix(ct, "image/") {
			ct = "image/jpeg"
		}
		w := ctx.Response()
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return nil
	}
}

func evidenceStringFromMap(ev map[string]any, key string) string {
	if ev == nil {
		return ""
	}
	if v, ok := ev[key].(string); ok {
		return v
	}
	return ""
}

type objectGetter interface {
	Get(ctx context.Context, key string) ([]byte, string, error)
}

func fetchEvidenceObject(ctx context.Context, key string) ([]byte, string, error) {
	store := evidence.NewStoreFromEnv()
	g, ok := store.(objectGetter)
	if !ok {
		return nil, "", errors.New("证据存储未配置")
	}
	return g.Get(ctx, key)
}

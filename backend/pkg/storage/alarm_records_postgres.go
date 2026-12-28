package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
)

// AlarmRecord 持久化告警记录（alarm_records）。
type AlarmRecord struct {
	ID             string          `json:"id"`
	InstanceID     string          `json:"instance_id"`
	InstanceName   string          `json:"instance_name"`
	WorkflowID     string          `json:"workflow_id"`
	WorkflowName   string          `json:"workflow_name"`
	DeviceID       string          `json:"device_id"`
	DeviceName     string          `json:"device_name"`
	Label          string          `json:"label"`
	Confidence     float64         `json:"confidence"`
	ROIHit         bool            `json:"roi_hit"`
	ScopeOpen      bool            `json:"scope_open"`
	BBox           domain.BBox     `json:"bbox"`
	Detections     json.RawMessage `json:"detections"`
	Evidence       map[string]any  `json:"evidence,omitempty"`
	EvidenceObject string          `json:"evidence_object,omitempty"`
	VideoObject    string          `json:"video_object,omitempty"`
	EvidenceURL    string          `json:"evidence_url,omitempty"`
	VideoURL       string          `json:"video_url,omitempty"`
	HasSnapshot    bool            `json:"has_snapshot"`
	PushTarget     string          `json:"push_target"`
	PushStatus     string          `json:"push_status"`
	PushError      string          `json:"push_error"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// AlarmRecordQuery 告警记录分页筛选条件。
type AlarmRecordQuery struct {
	Q          string
	WorkflowID string
	DeviceID   string
	InstanceID string
	Label      string
	PushStatus string
	StartTime  *time.Time
	EndTime    *time.Time
	Page       int
	PageSize   int
}

// ErrAlarmRecordNotFound 告警记录不存在。
var ErrAlarmRecordNotFound = errors.New("告警记录不存在")

// AlarmRecordStore 告警记录读写。PostgreSQL 与本地文件存储均实现。
type AlarmRecordStore interface {
	SaveAlarmRecord(ctx context.Context, a *domain.AlarmEvent, detections []domain.Detection) error
	UpdateAlarmRecordPush(ctx context.Context, id, target, status, pushErr string) error
	QueryAlarmRecords(ctx context.Context, q AlarmRecordQuery) ([]AlarmRecord, int, error)
	GetAlarmRecord(ctx context.Context, id string) (*AlarmRecord, error)
}

func evidenceString(ev map[string]any, key string) string {
	if ev == nil {
		return ""
	}
	if v, ok := ev[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// alarmDetectionsJSON 生成检测目标列表：优先整帧检测结果，否则退化为告警自身的框。
func alarmDetectionsJSON(a *domain.AlarmEvent, detections []domain.Detection) []byte {
	type item struct {
		Label      string      `json:"label"`
		Confidence float64     `json:"confidence"`
		BBox       domain.BBox `json:"bbox"`
		TrackID    string      `json:"track_id,omitempty"`
		Algorithm  string      `json:"algorithm,omitempty"`
		ModelID    string      `json:"model_id,omitempty"`
		Triggered  bool        `json:"triggered"`
	}
	items := make([]item, 0, len(detections)+1)
	for _, d := range detections {
		items = append(items, item{
			Label: d.Label, Confidence: d.Confidence, BBox: d.BBox, TrackID: d.TrackID,
			Algorithm: d.Algorithm, ModelID: d.ModelID,
			Triggered: d.Label == a.Label && d.BBox == a.BBox,
		})
	}
	if len(items) == 0 {
		items = append(items, item{Label: a.Label, Confidence: a.Confidence, BBox: a.BBox, TrackID: a.TrackID, Triggered: true})
	}
	b, _ := json.Marshal(items)
	return b
}

func fillRecordURLs(r *AlarmRecord) {
	r.HasSnapshot = r.EvidenceObject != ""
	if r.HasSnapshot {
		r.EvidenceURL = "/api/v1/alarms/" + r.ID + "/snapshot.jpg"
	}
	if r.VideoObject != "" {
		r.VideoURL = "/api/v1/alarms/" + r.ID + "/clip.mp4"
	}
	if len(r.Detections) == 0 {
		r.Detections = json.RawMessage("[]")
	}
}

func (s *PostgresStore) SaveAlarmRecord(ctx context.Context, a *domain.AlarmEvent, detections []domain.Detection) error {
	imgObj := evidenceString(a.Evidence, "image_object")
	videoObj := evidenceString(a.Evidence, "video_object")
	evidenceURL := ""
	if imgObj != "" {
		evidenceURL = "/api/v1/alarms/" + a.ID + "/snapshot.jpg"
	}
	created := a.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO alarm_records(
  id, instance_id, instance_name, workflow_id, workflow_name, device_id, device_name,
  label, confidence, roi_hit, scope_open, bbox, detections, evidence, evidence_object, video_object,
  evidence_url, push_status, created_at, updated_at)
VALUES(
  $1::uuid, $2::uuid,
  COALESCE((SELECT name FROM workflow_instances WHERE id=$2::uuid), ''),
  $3::uuid,
  COALESCE((SELECT name FROM workflows WHERE id=$3::uuid), ''),
  $4,
  COALESCE((SELECT name FROM devices WHERE id::text=$4), ''),
  $5, $6, $7, $8, $9, $10, $11, NULLIF($12,''), NULLIF($13,''), NULLIF($14,''), 'recorded', $15, now())
ON CONFLICT (id) DO UPDATE SET
  label = EXCLUDED.label,
  confidence = EXCLUDED.confidence,
  roi_hit = EXCLUDED.roi_hit,
  scope_open = EXCLUDED.scope_open,
  bbox = EXCLUDED.bbox,
  detections = CASE WHEN jsonb_array_length(EXCLUDED.detections) >= jsonb_array_length(alarm_records.detections) THEN EXCLUDED.detections ELSE alarm_records.detections END,
  evidence = COALESCE(EXCLUDED.evidence, alarm_records.evidence),
  evidence_object = COALESCE(EXCLUDED.evidence_object, alarm_records.evidence_object),
  video_object = COALESCE(EXCLUDED.video_object, alarm_records.video_object),
  evidence_url = COALESCE(EXCLUDED.evidence_url, alarm_records.evidence_url),
  instance_name = CASE WHEN alarm_records.instance_name = '' THEN EXCLUDED.instance_name ELSE alarm_records.instance_name END,
  workflow_name = CASE WHEN alarm_records.workflow_name = '' THEN EXCLUDED.workflow_name ELSE alarm_records.workflow_name END,
  device_name = CASE WHEN alarm_records.device_name = '' THEN EXCLUDED.device_name ELSE alarm_records.device_name END,
  updated_at = now()`,
		a.ID, a.InstanceID, a.WorkflowID, a.DeviceID,
		a.Label, a.Confidence, a.ROIOpen, a.ScopeOpen, mustJSON(a.BBox), alarmDetectionsJSON(a, detections), mustJSON(a.Evidence),
		imgObj, videoObj, evidenceURL, created)
	return err
}

func (s *PostgresStore) UpdateAlarmRecordPush(ctx context.Context, id, target, status, pushErr string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE alarm_records SET push_target=NULLIF($2,''), push_status=$3, push_error=NULLIF($4,''), updated_at=now() WHERE id=$1::uuid`,
		id, target, status, pushErr)
	return err
}

const alarmRecordCols = `SELECT id::text, instance_id::text, instance_name, workflow_id::text, workflow_name, COALESCE(device_id,''), device_name,
 label, COALESCE(confidence,0), roi_hit, scope_open, bbox, detections, evidence, COALESCE(evidence_object,''), COALESCE(video_object,''),
 COALESCE(push_target,''), push_status, COALESCE(push_error,''), created_at, updated_at FROM alarm_records`

type rowScanner interface{ Scan(dest ...any) error }

func scanAlarmRecord(row rowScanner) (*AlarmRecord, error) {
	var r AlarmRecord
	var bbox, dets, ev []byte
	if err := row.Scan(&r.ID, &r.InstanceID, &r.InstanceName, &r.WorkflowID, &r.WorkflowName, &r.DeviceID, &r.DeviceName,
		&r.Label, &r.Confidence, &r.ROIHit, &r.ScopeOpen, &bbox, &dets, &ev, &r.EvidenceObject, &r.VideoObject,
		&r.PushTarget, &r.PushStatus, &r.PushError, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	_ = scanJSON(bbox, &r.BBox)
	if len(dets) > 0 && string(dets) != "null" {
		r.Detections = json.RawMessage(dets)
	}
	_ = scanJSON(ev, &r.Evidence)
	fillRecordURLs(&r)
	return &r, nil
}

func (s *PostgresStore) QueryAlarmRecords(ctx context.Context, q AlarmRecordQuery) ([]AlarmRecord, int, error) {
	where := []string{"TRUE"}
	args := []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if v := strings.TrimSpace(q.Q); v != "" {
		add("(label ILIKE $%[1]d OR instance_name ILIKE $%[1]d OR workflow_name ILIKE $%[1]d OR device_name ILIKE $%[1]d OR COALESCE(push_target,'') ILIKE $%[1]d OR id::text ILIKE $%[1]d)", "%"+v+"%")
	}
	for _, f := range []struct{ col, val string }{{"workflow_id", q.WorkflowID}, {"instance_id", q.InstanceID}} {
		if v := strings.TrimSpace(f.val); v != "" {
			if _, err := uuid.Parse(v); err != nil {
				return nil, 0, fmt.Errorf("%s 格式不正确", f.col)
			}
			add(f.col+"=$%d::uuid", v)
		}
	}
	if v := strings.TrimSpace(q.DeviceID); v != "" {
		add("device_id=$%d", v)
	}
	if v := strings.TrimSpace(q.Label); v != "" {
		add("label=$%d", v)
	}
	if v := strings.TrimSpace(q.PushStatus); v != "" {
		add("push_status=$%d", v)
	}
	if q.StartTime != nil {
		add("created_at >= $%d", *q.StartTime)
	}
	if q.EndTime != nil {
		add("created_at <= $%d", *q.EndTime)
	}
	cond := " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM alarm_records"+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := q.Page, q.PageSize
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = 10
	}
	if size > 200 {
		size = 200
	}
	args = append(args, size, (page-1)*size)
	rows, err := s.db.QueryContext(ctx, alarmRecordCols+cond+fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AlarmRecord{}
	for rows.Next() {
		r, err := scanAlarmRecord(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *r)
	}
	return out, total, rows.Err()
}

func (s *PostgresStore) GetAlarmRecord(ctx context.Context, id string) (*AlarmRecord, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrAlarmRecordNotFound
	}
	r, err := scanAlarmRecord(s.db.QueryRowContext(ctx, alarmRecordCols+" WHERE id=$1::uuid", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAlarmRecordNotFound
	}
	return r, err
}

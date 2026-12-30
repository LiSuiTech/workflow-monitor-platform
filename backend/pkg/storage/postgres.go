package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"

	"workflow-monitor-platform/pkg/domain"
)

// PostgresStore 业务数据 PostgreSQL 实现。
type PostgresStore struct {
	db *sql.DB
}

func NewPostgresStore(dsn string) (*PostgresStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("postgres ping: %w", err)
	}
	s := &PostgresStore{db: db}
	if err := s.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *PostgresStore) Close() error { return s.db.Close() }

func (s *PostgresStore) Migrate(ctx context.Context) error {
	paths := []string{
		"api/openapi/schema.sql",
		"../api/openapi/schema.sql",
		"../../api/openapi/schema.sql",
		"/workspace/workflow-monitor-platform/backend/api/openapi/schema.sql",
	}
	var sqlBytes []byte
	var err error
	for _, p := range paths {
		sqlBytes, err = os.ReadFile(p)
		if err == nil {
			break
		}
	}
	if sqlBytes == nil {
		// 内嵌最小迁移，避免工作目录差异
		sqlBytes = []byte(embeddedSchema)
	}
	if _, err = s.db.ExecContext(ctx, string(sqlBytes)); err != nil {
		return err
	}
	// workflow_versions.published_at 允许 NULL 表示未发布的草稿快照；
	// 兼容历史库中 NOT NULL DEFAULT now() 的列定义。
	_, err = s.db.ExecContext(ctx, `ALTER TABLE workflow_versions ALTER COLUMN published_at DROP NOT NULL, ALTER COLUMN published_at DROP DEFAULT`)
	return err
}

const embeddedSchema = `
CREATE TABLE IF NOT EXISTS models (
  id UUID PRIMARY KEY, name TEXT NOT NULL, version TEXT, framework TEXT, uri TEXT,
  label_mapping JSONB NOT NULL DEFAULT '{}', default_thresholds JSONB NOT NULL DEFAULT '{}',
  description TEXT, enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS algorithms (
  id UUID PRIMARY KEY, name TEXT NOT NULL, code TEXT NOT NULL, labels JSONB NOT NULL DEFAULT '[]',
  model_id UUID, default_thresholds JSONB NOT NULL DEFAULT '{}', enabled BOOLEAN NOT NULL DEFAULT TRUE,
  description TEXT, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS devices (
  id UUID PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, stream_url TEXT, aspect_ratio TEXT,
  display_mode TEXT, frame_width INT, frame_height INT, log_source TEXT, metric_source TEXT,
  meta JSONB NOT NULL DEFAULT '{}', enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS workflows (
  id UUID PRIMARY KEY, name TEXT NOT NULL, description TEXT, version INT NOT NULL DEFAULT 1,
  status TEXT NOT NULL, graph JSONB NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), published_at TIMESTAMPTZ
);
CREATE TABLE IF NOT EXISTS workflow_versions (
  id UUID PRIMARY KEY, workflow_id UUID NOT NULL, version INT NOT NULL, name TEXT NOT NULL,
  description TEXT, graph JSONB NOT NULL, published_at TIMESTAMPTZ,
  UNIQUE(workflow_id, version)
);
CREATE TABLE IF NOT EXISTS skills (
  id UUID PRIMARY KEY, name TEXT NOT NULL, description TEXT,
  nodes JSONB NOT NULL DEFAULT '[]', edges JSONB NOT NULL DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS workflow_instances (
  id UUID PRIMARY KEY, workflow_id UUID NOT NULL, workflow_version INT NOT NULL, name TEXT,
  status TEXT NOT NULL, device_ids JSONB NOT NULL DEFAULT '[]', active_labels JSONB NOT NULL DEFAULT '[]',
  model_overrides JSONB NOT NULL DEFAULT '{}', algorithm_overrides JSONB NOT NULL DEFAULT '{}',
  roi_state JSONB, scope_open BOOLEAN NOT NULL DEFAULT FALSE, graph_snapshot JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ, stopped_at TIMESTAMPTZ
);
CREATE TABLE IF NOT EXISTS alarm_events (
  id UUID PRIMARY KEY, instance_id UUID NOT NULL, workflow_id UUID NOT NULL, device_id TEXT,
  label TEXT NOT NULL, confidence DOUBLE PRECISION, bbox JSONB, roi_open BOOLEAN, scope_open BOOLEAN,
  evidence JSONB, created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE workflows ADD COLUMN IF NOT EXISTS device_type TEXT;
CREATE TABLE IF NOT EXISTS workflow_bindings (
  id UUID PRIMARY KEY,
  workflow_id UUID NOT NULL,
  node_id TEXT NOT NULL DEFAULT '',
  device_id UUID NOT NULL,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (workflow_id, device_id)
);
CREATE INDEX IF NOT EXISTS idx_workflow_bindings_wf ON workflow_bindings(workflow_id);


CREATE TABLE IF NOT EXISTS device_cameras (
  device_id UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  stream_url TEXT,
  aspect_ratio TEXT,
  display_mode TEXT,
  frame_width INT,
  frame_height INT
);
CREATE TABLE IF NOT EXISTS device_drones (
  device_id UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  stream_url TEXT,
  aspect_ratio TEXT,
  display_mode TEXT,
  frame_width INT,
  frame_height INT
);
CREATE TABLE IF NOT EXISTS device_servers (
  device_id UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  log_source TEXT,
  metric_source TEXT
);
INSERT INTO device_cameras(device_id, stream_url, aspect_ratio, display_mode, frame_width, frame_height)
SELECT id, stream_url, aspect_ratio, display_mode, frame_width, frame_height FROM devices WHERE type='camera'
ON CONFLICT (device_id) DO NOTHING;
INSERT INTO device_drones(device_id, stream_url, aspect_ratio, display_mode, frame_width, frame_height)
SELECT id, stream_url, aspect_ratio, display_mode, frame_width, frame_height FROM devices WHERE type='drone'
ON CONFLICT (device_id) DO NOTHING;
INSERT INTO device_servers(device_id, log_source, metric_source)
SELECT id, log_source, metric_source FROM devices WHERE type='server'
ON CONFLICT (device_id) DO NOTHING;


CREATE TABLE IF NOT EXISTS device_channels (
  id UUID PRIMARY KEY,
  device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  name TEXT NOT NULL DEFAULT '',
  source_type TEXT NOT NULL,
  address TEXT NOT NULL DEFAULT '',
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  params JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_device_channels_device ON device_channels(device_id);
INSERT INTO device_channels(id, device_id, name, source_type, address, enabled, params)
SELECT md5(d.id::text || ':video')::uuid, d.id, '视频', 'video', COALESCE(d.stream_url, ''), TRUE,
  jsonb_build_object(
    'aspect_ratio', COALESCE(d.aspect_ratio, ''),
    'display_mode', COALESCE(d.display_mode, ''),
    'frame_width', COALESCE(d.frame_width, 0),
    'frame_height', COALESCE(d.frame_height, 0)
  )
FROM devices d
WHERE d.type IN ('camera', 'drone')
  AND NOT EXISTS (
    SELECT 1 FROM device_channels c WHERE c.device_id = d.id AND c.source_type = 'video'
  );
INSERT INTO device_channels(id, device_id, name, source_type, address, enabled, params)
SELECT md5(d.id::text || ':log')::uuid, d.id, '日志', 'log', COALESCE(d.log_source, ''), TRUE, '{}'::jsonb
FROM devices d
WHERE d.type = 'server' AND COALESCE(d.log_source, '') <> ''
  AND NOT EXISTS (
    SELECT 1 FROM device_channels c WHERE c.device_id = d.id AND c.source_type = 'log'
  );
INSERT INTO device_channels(id, device_id, name, source_type, address, enabled, params)
SELECT md5(d.id::text || ':metric')::uuid, d.id, '指标', 'metric', COALESCE(d.metric_source, ''), TRUE, '{}'::jsonb
FROM devices d
WHERE d.type = 'server' AND COALESCE(d.metric_source, '') <> ''
  AND NOT EXISTS (
    SELECT 1 FROM device_channels c WHERE c.device_id = d.id AND c.source_type = 'metric'
  );

CREATE TABLE IF NOT EXISTS push_targets (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  address TEXT NOT NULL,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  remark TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS platform_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS roi_test_images (
  id UUID PRIMARY KEY,
  content_type TEXT NOT NULL,
  data BYTEA NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 003_alarm_records.sql
-- 持久化告警记录表：在既有 alarm_events 之上补充实例/流程/设备名称、检测目标、证据对象与推送结果。
-- 向后兼容：不修改、不删除 alarm_events 及任何已有数据；历史告警通过 INSERT ... ON CONFLICT DO NOTHING 回填。

CREATE TABLE IF NOT EXISTS alarm_records (
  id UUID PRIMARY KEY,
  instance_id UUID NOT NULL,
  instance_name TEXT NOT NULL DEFAULT '',
  workflow_id UUID NOT NULL,
  workflow_name TEXT NOT NULL DEFAULT '',
  device_id TEXT,
  device_name TEXT NOT NULL DEFAULT '',
  label TEXT NOT NULL,
  confidence DOUBLE PRECISION,
  roi_hit BOOLEAN NOT NULL DEFAULT FALSE,
  scope_open BOOLEAN NOT NULL DEFAULT FALSE,
  bbox JSONB,
  detections JSONB NOT NULL DEFAULT '[]',
  evidence JSONB,
  evidence_object TEXT,
  video_object TEXT,
  evidence_url TEXT,
  push_target TEXT,
  push_status TEXT NOT NULL DEFAULT 'recorded',
  push_error TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_alarm_records_created ON alarm_records(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alarm_records_instance ON alarm_records(instance_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alarm_records_workflow ON alarm_records(workflow_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alarm_records_device ON alarm_records(device_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alarm_records_label ON alarm_records(label);
CREATE INDEX IF NOT EXISTS idx_alarm_records_push_status ON alarm_records(push_status, created_at DESC);

-- 回填历史告警（只新增缺失的记录）
INSERT INTO alarm_records (
  id, instance_id, instance_name, workflow_id, workflow_name, device_id, device_name,
  label, confidence, roi_hit, scope_open, bbox, detections, evidence, evidence_object, video_object,
  evidence_url, push_target, push_status, push_error, created_at, updated_at
)
SELECT
  a.id,
  a.instance_id,
  COALESCE(i.name, ''),
  a.workflow_id,
  COALESCE(w.name, ''),
  a.device_id,
  COALESCE(d.name, ''),
  a.label,
  a.confidence,
  COALESCE(a.roi_open, FALSE),
  COALESCE(a.scope_open, FALSE),
  a.bbox,
  jsonb_build_array(jsonb_strip_nulls(jsonb_build_object('label', a.label, 'confidence', a.confidence, 'bbox', a.bbox))),
  a.evidence,
  NULLIF(a.evidence->>'image_object', ''),
  NULLIF(a.evidence->>'video_object', ''),
  CASE WHEN COALESCE(a.evidence->>'image_object', '') <> '' THEN '/api/v1/alarms/' || a.id::text || '/snapshot.jpg' END,
  NULL,
  CASE
    WHEN COALESCE(a.evidence->>'push_error', '') = '' THEN 'recorded'
    WHEN a.evidence->>'push_error' LIKE '%未选择%' OR a.evidence->>'push_error' LIKE '%未配置%' OR a.evidence->>'push_error' LIKE '%为空%' THEN 'skipped'
    ELSE 'failed'
  END,
  NULLIF(a.evidence->>'push_error', ''),
  a.created_at,
  a.created_at
FROM alarm_events a
LEFT JOIN workflow_instances i ON i.id = a.instance_id
LEFT JOIN workflows w ON w.id = a.workflow_id
LEFT JOIN devices d ON d.id::text = a.device_id
ON CONFLICT (id) DO NOTHING;

-- 历史记录的推送结果当时只写进了运行日志（SaveAlarm 二次写入因主键冲突被忽略）。
-- 对仍为 recorded 且实例的数据推送节点没有选择推送地址的记录，标记为 skipped 并写明原因。
UPDATE alarm_records r
SET push_status = 'skipped',
    push_error = '未选择推送地址',
    updated_at = now()
WHERE r.push_status = 'recorded'
  AND r.push_error IS NULL
  AND EXISTS (
    SELECT 1
    FROM workflow_instances i,
         jsonb_array_elements(COALESCE(i.graph_snapshot->'nodes', '[]'::jsonb)) n
    WHERE i.id = r.instance_id
      AND n->>'type' = 'data_push'
      AND COALESCE(n->'params'->>'push_target_id', '') = ''
      AND COALESCE(n->'params'->>'endpoint', '') = ''
  );

ALTER TABLE models ADD COLUMN IF NOT EXISTS access_mode TEXT NOT NULL DEFAULT 'local';
ALTER TABLE models ADD COLUMN IF NOT EXISTS deploy_target TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS local_endpoint TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS local_protocol TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS api_base_url TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS api_protocol TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS api_model_name TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS api_key TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS deploy_status TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS deploy_error TEXT NOT NULL DEFAULT '';
`

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	if b == nil {
		return []byte("null")
	}
	return b
}

func scanJSON[T any](b []byte, dst *T) error {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, dst)
}

// --- Models ---

func (s *PostgresStore) ListModels(ctx context.Context) ([]domain.Model, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,version,framework,uri,label_mapping,default_thresholds,description,COALESCE(enabled,true),created_at,updated_at,
COALESCE(access_mode,'local'),COALESCE(deploy_target,''),COALESCE(local_endpoint,''),COALESCE(local_protocol,''),
COALESCE(api_base_url,''),COALESCE(api_protocol,''),COALESCE(api_model_name,''),COALESCE(api_key,''),COALESCE(deploy_status,''),COALESCE(deploy_error,'')
FROM models ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Model{}
	for rows.Next() {
		var m domain.Model
		var lm, th []byte
		if err := rows.Scan(&m.ID, &m.Name, &m.Version, &m.Framework, &m.URI, &lm, &th, &m.Description, &m.Enabled, &m.CreatedAt, &m.UpdatedAt,
			&m.AccessMode, &m.DeployTarget, &m.LocalEndpoint, &m.LocalProtocol, &m.APIBaseURL, &m.APIProtocol, &m.APIModelName, &m.APIKey, &m.DeployStatus, &m.DeployError); err != nil {
			return nil, err
		}
		m.APIKeySet = m.APIKey != ""
		_ = scanJSON(lm, &m.LabelMapping)
		_ = scanJSON(th, &m.DefaultThresholds)
		if m.LabelMapping == nil {
			m.LabelMapping = map[string]string{}
		}
		if m.DefaultThresholds == nil {
			m.DefaultThresholds = map[string]float64{}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetModel(ctx context.Context, id string) (*domain.Model, error) {
	items, err := s.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, fmt.Errorf("model %s not found", id)
}

func (s *PostgresStore) SaveModel(ctx context.Context, m *domain.Model) error {
	now := time.Now().UTC()
	if m.CreatedAt.IsZero() {
		m.CreatedAt = now
	}
	m.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
INSERT INTO models(id,name,version,framework,uri,label_mapping,default_thresholds,description,enabled,created_at,updated_at,
access_mode,deploy_target,local_endpoint,local_protocol,api_base_url,api_protocol,api_model_name,api_key)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,version=EXCLUDED.version,framework=EXCLUDED.framework,uri=EXCLUDED.uri,
label_mapping=EXCLUDED.label_mapping,default_thresholds=EXCLUDED.default_thresholds,description=EXCLUDED.description,
enabled=EXCLUDED.enabled,updated_at=EXCLUDED.updated_at,
access_mode=EXCLUDED.access_mode,deploy_target=EXCLUDED.deploy_target,local_endpoint=EXCLUDED.local_endpoint,local_protocol=EXCLUDED.local_protocol,
api_base_url=EXCLUDED.api_base_url,api_protocol=EXCLUDED.api_protocol,api_model_name=EXCLUDED.api_model_name,api_key=EXCLUDED.api_key`,
		m.ID, m.Name, m.Version, m.Framework, m.URI, mustJSON(m.LabelMapping), mustJSON(m.DefaultThresholds),
		m.Description, m.Enabled, m.CreatedAt, m.UpdatedAt,
		m.AccessMode, m.DeployTarget, m.LocalEndpoint, m.LocalProtocol, m.APIBaseURL, m.APIProtocol, m.APIModelName, m.APIKey)
	return err
}

func (s *PostgresStore) DeleteModel(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM models WHERE id=$1`, id)
	return err
}

// SetModelDeployStatus 记录模型本地部署 / API 连接状态。
func (s *PostgresStore) SetModelDeployStatus(ctx context.Context, id, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE models SET deploy_status=$2, deploy_error=$3 WHERE id=$1`, id, status, errMsg)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO model_deployments(id, model_id, replica_id, status, error, updated_at)
VALUES(gen_random_uuid(), $1, 'default', $2, $3, now())
ON CONFLICT (model_id, replica_id) DO UPDATE SET status=EXCLUDED.status, error=EXCLUDED.error, updated_at=now()`, id, status, errMsg)
	return err
}

// --- Algorithms ---

func (s *PostgresStore) ListAlgorithms(ctx context.Context) ([]domain.Algorithm, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,code,labels,model_id,default_thresholds,enabled,description,created_at,updated_at FROM algorithms ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Algorithm{}
	for rows.Next() {
		var a domain.Algorithm
		var labels, th []byte
		if err := rows.Scan(&a.ID, &a.Name, &a.Code, &labels, &a.ModelID, &th, &a.Enabled, &a.Description, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		_ = scanJSON(labels, &a.Labels)
		_ = scanJSON(th, &a.DefaultThresholds)
		if a.DefaultThresholds == nil {
			a.DefaultThresholds = map[string]float64{}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetAlgorithm(ctx context.Context, id string) (*domain.Algorithm, error) {
	items, err := s.ListAlgorithms(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, fmt.Errorf("algorithm %s not found", id)
}

func (s *PostgresStore) SaveAlgorithm(ctx context.Context, a *domain.Algorithm) error {
	now := time.Now().UTC()
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
INSERT INTO algorithms(id,name,code,labels,model_id,default_thresholds,enabled,description,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,code=EXCLUDED.code,labels=EXCLUDED.labels,model_id=EXCLUDED.model_id,
default_thresholds=EXCLUDED.default_thresholds,enabled=EXCLUDED.enabled,description=EXCLUDED.description,updated_at=EXCLUDED.updated_at`,
		a.ID, a.Name, a.Code, mustJSON(a.Labels), nullStr(a.ModelID), mustJSON(a.DefaultThresholds),
		a.Enabled, a.Description, a.CreatedAt, a.UpdatedAt)
	return err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *PostgresStore) DeleteAlgorithm(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM algorithms WHERE id=$1`, id)
	return err
}


func (s *PostgresStore) loadDeviceChannels(ctx context.Context, devices []domain.Device) error {
	if len(devices) == 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, device_id, name, source_type, address, enabled, params FROM device_channels ORDER BY name, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[string]int{}
	for i := range devices {
		byID[devices[i].ID] = i
		devices[i].Channels = nil
	}
	for rows.Next() {
		var ch domain.DeviceChannel
		var params []byte
		if err := rows.Scan(&ch.ID, &ch.DeviceID, &ch.Name, &ch.SourceType, &ch.Address, &ch.Enabled, &params); err != nil {
			return err
		}
		_ = scanJSON(params, &ch.Params)
		if idx, ok := byID[ch.DeviceID]; ok {
			devices[idx].Channels = append(devices[idx].Channels, ch)
		}
	}
	return rows.Err()
}

func syncLegacyFromChannels(d *domain.Device) {
	if len(d.Channels) == 0 {
		return
	}
	for _, ch := range d.Channels {
		if !ch.Enabled {
			continue
		}
		switch ch.SourceType {
		case "video":
			if d.StreamURL == "" {
				d.StreamURL = ch.Address
			}
			if ch.Params != nil {
				if v, ok := ch.Params["aspect_ratio"].(string); ok && d.AspectRatio == "" {
					d.AspectRatio = v
				}
				if v, ok := ch.Params["display_mode"].(string); ok && d.DisplayMode == "" {
					d.DisplayMode = domain.DisplayMode(v)
				}
			}
		case "log":
			if d.LogSource == "" {
				d.LogSource = ch.Address
			}
		case "metric":
			if d.MetricSource == "" {
				d.MetricSource = ch.Address
			}
		}
	}
}

func synthesizeChannels(d *domain.Device) []domain.DeviceChannel {
	out := []domain.DeviceChannel{}
	if d.Type == domain.DeviceServer {
		if d.LogSource != "" {
			out = append(out, domain.DeviceChannel{Name: "日志", SourceType: "log", Address: d.LogSource, Enabled: true, Params: map[string]any{}})
		}
		if d.MetricSource != "" {
			out = append(out, domain.DeviceChannel{Name: "指标", SourceType: "metric", Address: d.MetricSource, Enabled: true, Params: map[string]any{}})
		}
		return out
	}
	if d.StreamURL != "" || d.Type == domain.DeviceCamera || d.Type == domain.DeviceDrone {
		out = append(out, domain.DeviceChannel{
			Name: "视频", SourceType: "video", Address: d.StreamURL, Enabled: true,
			Params: map[string]any{"aspect_ratio": d.AspectRatio, "display_mode": string(d.DisplayMode), "frame_width": d.FrameWidth, "frame_height": d.FrameHeight},
		})
	}
	return out
}

// --- Devices ---

func (s *PostgresStore) ListDevices(ctx context.Context) ([]domain.Device, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT d.id, d.name, d.type,
  COALESCE(c.stream_url, dr.stream_url, d.stream_url, ''),
  COALESCE(c.aspect_ratio, dr.aspect_ratio, d.aspect_ratio, ''),
  COALESCE(c.display_mode, dr.display_mode, d.display_mode, ''),
  COALESCE(c.frame_width, dr.frame_width, d.frame_width),
  COALESCE(c.frame_height, dr.frame_height, d.frame_height),
  COALESCE(sv.log_source, d.log_source, ''),
  COALESCE(sv.metric_source, d.metric_source, ''),
  d.meta, d.enabled, d.created_at, d.updated_at
FROM devices d
LEFT JOIN device_cameras c ON c.device_id = d.id AND d.type = 'camera'
LEFT JOIN device_drones dr ON dr.device_id = d.id AND d.type = 'drone'
LEFT JOIN device_servers sv ON sv.device_id = d.id AND d.type = 'server'
ORDER BY d.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Device{}
	for rows.Next() {
		var d domain.Device
		var meta []byte
		var fw, fh sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Name, &d.Type, &d.StreamURL, &d.AspectRatio, &d.DisplayMode, &fw, &fh, &d.LogSource, &d.MetricSource, &meta, &d.Enabled, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		if fw.Valid {
			d.FrameWidth = int(fw.Int64)
		}
		if fh.Valid {
			d.FrameHeight = int(fh.Int64)
		}
		_ = scanJSON(meta, &d.Meta)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.loadDeviceChannels(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PostgresStore) GetDevice(ctx context.Context, id string) (*domain.Device, error) {
	items, err := s.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, fmt.Errorf("device %s not found", id)
}

func (s *PostgresStore) SaveDevice(ctx context.Context, d *domain.Device) error {
	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	if d.Meta == nil {
		d.Meta = map[string]any{}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
INSERT INTO devices(id,name,type,stream_url,aspect_ratio,display_mode,frame_width,frame_height,log_source,metric_source,meta,enabled,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,type=EXCLUDED.type,stream_url=EXCLUDED.stream_url,aspect_ratio=EXCLUDED.aspect_ratio,
display_mode=EXCLUDED.display_mode,frame_width=EXCLUDED.frame_width,frame_height=EXCLUDED.frame_height,log_source=EXCLUDED.log_source,
metric_source=EXCLUDED.metric_source,meta=EXCLUDED.meta,enabled=EXCLUDED.enabled,updated_at=EXCLUDED.updated_at`,
		d.ID, d.Name, d.Type, d.StreamURL, d.AspectRatio, d.DisplayMode, d.FrameWidth, d.FrameHeight,
		d.LogSource, d.MetricSource, mustJSON(d.Meta), d.Enabled, d.CreatedAt, d.UpdatedAt)
	if err != nil {
		return err
	}
	// device subtype save
	if _, err = tx.ExecContext(ctx, `DELETE FROM device_cameras WHERE device_id=$1`, d.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM device_drones WHERE device_id=$1`, d.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM device_servers WHERE device_id=$1`, d.ID); err != nil {
		return err
	}
	switch d.Type {
	case domain.DeviceCamera:
		_, err = tx.ExecContext(ctx, `INSERT INTO device_cameras(device_id, stream_url, aspect_ratio, display_mode, frame_width, frame_height) VALUES($1,$2,$3,$4,$5,$6)`,
			d.ID, d.StreamURL, d.AspectRatio, d.DisplayMode, d.FrameWidth, d.FrameHeight)
	case domain.DeviceDrone:
		_, err = tx.ExecContext(ctx, `INSERT INTO device_drones(device_id, stream_url, aspect_ratio, display_mode, frame_width, frame_height) VALUES($1,$2,$3,$4,$5,$6)`,
			d.ID, d.StreamURL, d.AspectRatio, d.DisplayMode, d.FrameWidth, d.FrameHeight)
	case domain.DeviceServer:
		_, err = tx.ExecContext(ctx, `INSERT INTO device_servers(device_id, log_source, metric_source) VALUES($1,$2,$3)`,
			d.ID, d.LogSource, d.MetricSource)
	default:
		// Future types such as unmanned vehicles keep channels and do not require a subtype row.
	}
	if err != nil {
		return err
	}
	if d.Channels == nil {
		var existing int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM device_channels WHERE device_id=$1`, d.ID).Scan(&existing); err != nil {
			return err
		}
		if existing == 0 {
			d.Channels = synthesizeChannels(d)
		}
	}
	if d.Channels != nil {
		syncLegacyFromChannels(d)
		if _, err = tx.ExecContext(ctx, `UPDATE devices SET stream_url=$2, aspect_ratio=$3, display_mode=$4, log_source=$5, metric_source=$6 WHERE id=$1`,
			d.ID, d.StreamURL, d.AspectRatio, d.DisplayMode, d.LogSource, d.MetricSource); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM device_channels WHERE device_id=$1`, d.ID); err != nil {
			return err
		}
		for i := range d.Channels {
			ch := d.Channels[i]
			if ch.ID == "" {
				ch.ID = uuid.NewString()
			}
			ch.DeviceID = d.ID
			if ch.Params == nil {
				ch.Params = map[string]any{}
			}
			if ch.SourceType == "" {
				return fmt.Errorf("channel source_type required")
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO device_channels(id, device_id, name, source_type, address, enabled, params) VALUES($1,$2,$3,$4,$5,$6,$7)`,
				ch.ID, ch.DeviceID, ch.Name, ch.SourceType, ch.Address, ch.Enabled, mustJSON(ch.Params)); err != nil {
				return err
			}
			d.Channels[i] = ch
		}
	}
	return tx.Commit()
}

func (s *PostgresStore) DeleteDevice(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id=$1`, id)
	return err
}

// --- Workflows ---

func (s *PostgresStore) ListWorkflows(ctx context.Context) ([]domain.Workflow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,description,COALESCE(device_type,''),version,status,graph,created_at,updated_at,published_at FROM workflows ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Workflow{}
	for rows.Next() {
		var w domain.Workflow
		var graph []byte
		var pub sql.NullTime
		var deviceType string
		if err := rows.Scan(&w.ID, &w.Name, &w.Description, &deviceType, &w.Version, &w.Status, &graph, &w.CreatedAt, &w.UpdatedAt, &pub); err != nil {
			return nil, err
		}
		w.DeviceType = domain.DeviceType(deviceType)
		_ = scanJSON(graph, &w.Graph)
		if pub.Valid {
			t := pub.Time
			w.PublishedAt = &t
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetWorkflow(ctx context.Context, id string) (*domain.Workflow, error) {
	items, err := s.ListWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, fmt.Errorf("workflow %s not found", id)
}

func (s *PostgresStore) SaveWorkflow(ctx context.Context, w *domain.Workflow) error {
	now := time.Now().UTC()
	if w.CreatedAt.IsZero() {
		w.CreatedAt = now
	}
	w.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflows(id,name,description,device_type,version,status,graph,created_at,updated_at,published_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,description=EXCLUDED.description,device_type=EXCLUDED.device_type,version=EXCLUDED.version,status=EXCLUDED.status,
graph=EXCLUDED.graph,updated_at=EXCLUDED.updated_at,published_at=EXCLUDED.published_at`,
		w.ID, w.Name, w.Description, string(w.DeviceType), w.Version, w.Status, mustJSON(w.Graph), w.CreatedAt, w.UpdatedAt, w.PublishedAt)
	return err
}

func (s *PostgresStore) DeleteWorkflow(ctx context.Context, id string) error {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM workflow_bindings WHERE workflow_id=$1`, id)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM workflow_versions WHERE workflow_id=$1`, id)
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflows WHERE id=$1`, id)
	return err
}

func (s *PostgresStore) SaveWorkflowVersion(ctx context.Context, v *domain.WorkflowVersion) error {
	var publishedAt any
	if !v.PublishedAt.IsZero() {
		publishedAt = v.PublishedAt
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_versions(id,workflow_id,version,name,description,graph,published_at)
VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT(workflow_id,version) DO UPDATE SET name=EXCLUDED.name,description=EXCLUDED.description,graph=EXCLUDED.graph,published_at=EXCLUDED.published_at`,
		v.ID, v.WorkflowID, v.Version, v.Name, v.Description, mustJSON(v.Graph), publishedAt)
	return err
}

func scanWorkflowVersion(row rowScanner) (*domain.WorkflowVersion, error) {
	var v domain.WorkflowVersion
	var graph []byte
	var pub sql.NullTime
	if err := row.Scan(&v.ID, &v.WorkflowID, &v.Version, &v.Name, &v.Description, &graph, &pub); err != nil {
		return nil, err
	}
	if pub.Valid {
		v.PublishedAt = pub.Time
	}
	_ = scanJSON(graph, &v.Graph)
	return &v, nil
}

func (s *PostgresStore) GetWorkflowVersion(ctx context.Context, workflowID string, version int) (*domain.WorkflowVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,workflow_id,version,name,description,graph,published_at FROM workflow_versions WHERE workflow_id=$1 AND version=$2`, workflowID, version)
	v, err := scanWorkflowVersion(row)
	if err != nil {
		return nil, fmt.Errorf("workflow version %s@%d not found: %w", workflowID, version, err)
	}
	return v, nil
}

func (s *PostgresStore) GetLatestPublishedVersion(ctx context.Context, workflowID string) (*domain.WorkflowVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,workflow_id,version,name,description,graph,published_at FROM workflow_versions WHERE workflow_id=$1 AND published_at IS NOT NULL ORDER BY version DESC LIMIT 1`, workflowID)
	v, err := scanWorkflowVersion(row)
	if err != nil {
		return nil, fmt.Errorf("no published version for workflow %s: %w", workflowID, err)
	}
	return v, nil
}

func (s *PostgresStore) ListWorkflowVersions(ctx context.Context, workflowID string) ([]domain.WorkflowVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,workflow_id,version,name,description,graph,published_at FROM workflow_versions WHERE workflow_id=$1 ORDER BY version DESC`, workflowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.WorkflowVersion{}
	for rows.Next() {
		v, err := scanWorkflowVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetWorkflowVersionByID(ctx context.Context, workflowID, versionID string) (*domain.WorkflowVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,workflow_id,version,name,description,graph,published_at FROM workflow_versions WHERE workflow_id=$1 AND id=$2`, workflowID, versionID)
	v, err := scanWorkflowVersion(row)
	if err != nil {
		return nil, fmt.Errorf("workflow version %s not found: %w", versionID, err)
	}
	return v, nil
}

func (s *PostgresStore) UpdateWorkflowVersionMeta(ctx context.Context, workflowID, versionID, name, description string) (*domain.WorkflowVersion, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE workflow_versions SET name=$1, description=$2 WHERE workflow_id=$3 AND id=$4`, name, description, workflowID, versionID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("workflow version %s not found", versionID)
	}
	return s.GetWorkflowVersionByID(ctx, workflowID, versionID)
}

func (s *PostgresStore) DeleteWorkflowVersion(ctx context.Context, workflowID, versionID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM workflow_versions WHERE workflow_id=$1 AND id=$2`, workflowID, versionID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("workflow version %s not found", versionID)
	}
	return nil
}

// --- Skills ---

func (s *PostgresStore) ListSkills(ctx context.Context) ([]domain.Skill, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,description,nodes,edges FROM skills`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Skill{}
	for rows.Next() {
		var sk domain.Skill
		var nodes, edges []byte
		if err := rows.Scan(&sk.ID, &sk.Name, &sk.Description, &nodes, &edges); err != nil {
			return nil, err
		}
		_ = scanJSON(nodes, &sk.Nodes)
		_ = scanJSON(edges, &sk.Edges)
		out = append(out, sk)
	}
	return out, rows.Err()
}

func (s *PostgresStore) SaveSkill(ctx context.Context, sk *domain.Skill) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO skills(id,name,description,nodes,edges) VALUES($1,$2,$3,$4,$5)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,description=EXCLUDED.description,nodes=EXCLUDED.nodes,edges=EXCLUDED.edges`,
		sk.ID, sk.Name, sk.Description, mustJSON(sk.Nodes), mustJSON(sk.Edges))
	return err
}

// --- Instances ---

func (s *PostgresStore) ListInstances(ctx context.Context) ([]domain.WorkflowInstance, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,workflow_id,workflow_version,name,status,device_ids,active_labels,model_overrides,algorithm_overrides,roi_state,scope_open,graph_snapshot,created_at,updated_at,started_at,stopped_at FROM workflow_instances ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.WorkflowInstance{}
	for rows.Next() {
		inst, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *inst)
	}
	return out, rows.Err()
}

type scannable interface {
	Scan(dest ...any) error
}

func scanInstance(row scannable) (*domain.WorkflowInstance, error) {
	var inst domain.WorkflowInstance
	var devices, labels, models, algs, roiState, graph []byte
	var started, stopped sql.NullTime
	if err := row.Scan(&inst.ID, &inst.WorkflowID, &inst.WorkflowVer, &inst.Name, &inst.Status, &devices, &labels, &models, &algs, &roiState, &inst.ScopeOpen, &graph, &inst.CreatedAt, &inst.UpdatedAt, &started, &stopped); err != nil {
		return nil, err
	}
	_ = scanJSON(devices, &inst.DeviceIDs)
	_ = scanJSON(labels, &inst.ActiveLabels)
	_ = scanJSON(models, &inst.ModelOverrides)
	_ = scanJSON(algs, &inst.AlgorithmOverrides)
	if len(roiState) > 0 && string(roiState) != "null" {
		var st domain.ROIRuntimeState
		if json.Unmarshal(roiState, &st) == nil {
			inst.ROIState = &st
		}
	}
	_ = scanJSON(graph, &inst.GraphSnapshot)
	if started.Valid {
		t := started.Time
		inst.StartedAt = &t
	}
	if stopped.Valid {
		t := stopped.Time
		inst.StoppedAt = &t
	}
	return &inst, nil
}

func (s *PostgresStore) GetInstance(ctx context.Context, id string) (*domain.WorkflowInstance, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,workflow_id,workflow_version,name,status,device_ids,active_labels,model_overrides,algorithm_overrides,roi_state,scope_open,graph_snapshot,created_at,updated_at,started_at,stopped_at FROM workflow_instances WHERE id=$1`, id)
	inst, err := scanInstance(row)
	if err != nil {
		return nil, fmt.Errorf("instance %s not found: %w", id, err)
	}
	return inst, nil
}

func (s *PostgresStore) SaveInstance(ctx context.Context, inst *domain.WorkflowInstance) error {
	now := time.Now().UTC()
	if inst.CreatedAt.IsZero() {
		inst.CreatedAt = now
	}
	inst.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_instances(id,workflow_id,workflow_version,name,status,device_ids,active_labels,model_overrides,algorithm_overrides,roi_state,scope_open,graph_snapshot,created_at,updated_at,started_at,stopped_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
ON CONFLICT(id) DO UPDATE SET workflow_id=EXCLUDED.workflow_id,workflow_version=EXCLUDED.workflow_version,name=EXCLUDED.name,status=EXCLUDED.status,
device_ids=EXCLUDED.device_ids,active_labels=EXCLUDED.active_labels,model_overrides=EXCLUDED.model_overrides,algorithm_overrides=EXCLUDED.algorithm_overrides,
roi_state=EXCLUDED.roi_state,scope_open=EXCLUDED.scope_open,graph_snapshot=EXCLUDED.graph_snapshot,updated_at=EXCLUDED.updated_at,started_at=EXCLUDED.started_at,stopped_at=EXCLUDED.stopped_at`,
		inst.ID, inst.WorkflowID, inst.WorkflowVer, inst.Name, inst.Status, mustJSON(inst.DeviceIDs), mustJSON(inst.ActiveLabels),
		mustJSON(inst.ModelOverrides), mustJSON(inst.AlgorithmOverrides), mustJSON(inst.ROIState), inst.ScopeOpen, mustJSON(inst.GraphSnapshot),
		inst.CreatedAt, inst.UpdatedAt, inst.StartedAt, inst.StoppedAt)
	return err
}

func (s *PostgresStore) DeleteInstance(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflow_instances WHERE id=$1`, id)
	return err
}

func (s *PostgresStore) SaveAlarm(ctx context.Context, a *domain.AlarmEvent) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO alarm_events(id,instance_id,workflow_id,device_id,label,confidence,bbox,roi_open,scope_open,evidence,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT (id) DO UPDATE SET evidence=EXCLUDED.evidence`,
		a.ID, a.InstanceID, a.WorkflowID, a.DeviceID, a.Label, a.Confidence, mustJSON(a.BBox), a.ROIOpen, a.ScopeOpen, mustJSON(a.Evidence), a.CreatedAt)
	if err != nil {
		return err
	}
	// 同步写入持久化告警记录表；失败不影响原有 alarm_events 写入。
	_ = s.SaveAlarmRecord(ctx, a, nil)
	return nil
}

func (s *PostgresStore) ListAlarms(ctx context.Context, instanceID string, limit int) ([]domain.AlarmEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	const cols = `SELECT id,instance_id,workflow_id,device_id,label,confidence,bbox,roi_open,scope_open,evidence,created_at FROM alarm_events`
	var rows *sql.Rows
	var err error
	if instanceID == "" {
		rows, err = s.db.QueryContext(ctx, cols+` ORDER BY created_at DESC LIMIT $1`, limit)
	} else {
		if _, parseErr := uuid.Parse(instanceID); parseErr != nil {
			return nil, fmt.Errorf("invalid instance id")
		}
		rows, err = s.db.QueryContext(ctx, cols+` WHERE instance_id=$1::uuid ORDER BY created_at DESC LIMIT $2`, instanceID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AlarmEvent{}
	for rows.Next() {
		var a domain.AlarmEvent
		var bbox, evidence []byte
		if err := rows.Scan(&a.ID, &a.InstanceID, &a.WorkflowID, &a.DeviceID, &a.Label, &a.Confidence, &bbox, &a.ROIOpen, &a.ScopeOpen, &evidence, &a.CreatedAt); err != nil {
			return nil, err
		}
		_ = scanJSON(bbox, &a.BBox)
		_ = scanJSON(evidence, &a.Evidence)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListWorkflowBindings(ctx context.Context, workflowID string) ([]domain.WorkflowBinding, error) {
	q := `SELECT b.id, b.workflow_id, b.node_id, b.device_id, b.enabled, b.created_at, b.updated_at, COALESCE(d.name,''), COALESCE(d.type,'') FROM workflow_bindings b LEFT JOIN devices d ON d.id = b.device_id`
	args := []any{}
	if workflowID != "" {
		q += ` WHERE b.workflow_id=$1`
		args = append(args, workflowID)
	}
	q += ` ORDER BY b.created_at ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil { return nil, err }
	defer rows.Close()
	out := []domain.WorkflowBinding{}
	for rows.Next() {
		var b domain.WorkflowBinding
		var dtype string
		if err := rows.Scan(&b.ID, &b.WorkflowID, &b.NodeID, &b.DeviceID, &b.Enabled, &b.CreatedAt, &b.UpdatedAt, &b.DeviceName, &dtype); err != nil {
			return nil, err
		}
		b.DeviceType = domain.DeviceType(dtype)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetWorkflowBinding(ctx context.Context, id string) (*domain.WorkflowBinding, error) {
	items, err := s.ListWorkflowBindings(ctx, "")
	if err != nil { return nil, err }
	for i := range items {
		if items[i].ID == id { return &items[i], nil }
	}
	return nil, fmt.Errorf("workflow binding %s not found", id)
}

func (s *PostgresStore) SaveWorkflowBinding(ctx context.Context, b *domain.WorkflowBinding) error {
	now := time.Now().UTC()
	if b.CreatedAt.IsZero() { b.CreatedAt = now }
	b.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `INSERT INTO workflow_bindings(id, workflow_id, node_id, device_id, enabled, created_at, updated_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(id) DO UPDATE SET workflow_id=EXCLUDED.workflow_id, node_id=EXCLUDED.node_id, device_id=EXCLUDED.device_id, enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at`, b.ID, b.WorkflowID, b.NodeID, b.DeviceID, b.Enabled, b.CreatedAt, b.UpdatedAt)
	return err
}

func (s *PostgresStore) DeleteWorkflowBinding(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflow_bindings WHERE id=$1`, id)
	return err
}

func (s *PostgresStore) SaveROIImage(ctx context.Context, id, contentType string, data []byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO roi_test_images(id, content_type, data) VALUES($1,$2,$3)
ON CONFLICT(id) DO UPDATE SET content_type=EXCLUDED.content_type, data=EXCLUDED.data`, id, contentType, data)
	return err
}

func (s *PostgresStore) GetROIImage(ctx context.Context, id string) (string, []byte, error) {
	var ct string
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT content_type, data FROM roi_test_images WHERE id=$1`, id).Scan(&ct, &data)
	if err != nil {
		return "", nil, err
	}
	return ct, data, nil
}

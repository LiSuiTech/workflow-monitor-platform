-- Workflow Monitor Platform schema (PostgreSQL)

CREATE TABLE IF NOT EXISTS models (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  version TEXT,
  framework TEXT,
  uri TEXT,
  label_mapping JSONB NOT NULL DEFAULT '{}',
  default_thresholds JSONB NOT NULL DEFAULT '{}',
  description TEXT,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS algorithms (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  code TEXT NOT NULL,
  labels JSONB NOT NULL DEFAULT '[]',
  model_id UUID REFERENCES models(id),
  default_thresholds JSONB NOT NULL DEFAULT '{}',
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  description TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS devices (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  type TEXT NOT NULL CHECK (type IN ('camera','drone','server')),
  stream_url TEXT,
  aspect_ratio TEXT,
  display_mode TEXT,
  frame_width INT,
  frame_height INT,
  log_source TEXT,
  metric_source TEXT,
  meta JSONB NOT NULL DEFAULT '{}',
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS workflows (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT,
  version INT NOT NULL DEFAULT 1,
  status TEXT NOT NULL CHECK (status IN ('draft','published')),
  graph JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  published_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS workflow_versions (
  id UUID PRIMARY KEY,
  workflow_id UUID NOT NULL,
  version INT NOT NULL,
  name TEXT NOT NULL,
  description TEXT,
  graph JSONB NOT NULL,
  published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (workflow_id, version)
);

CREATE TABLE IF NOT EXISTS skills (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT,
  nodes JSONB NOT NULL DEFAULT '[]',
  edges JSONB NOT NULL DEFAULT '[]'
);

CREATE TABLE IF NOT EXISTS workflow_instances (
  id UUID PRIMARY KEY,
  workflow_id UUID NOT NULL,
  workflow_version INT NOT NULL,
  name TEXT,
  status TEXT NOT NULL,
  device_ids JSONB NOT NULL DEFAULT '[]',
  active_labels JSONB NOT NULL DEFAULT '[]',
  model_overrides JSONB NOT NULL DEFAULT '{}',
  algorithm_overrides JSONB NOT NULL DEFAULT '{}',
  roi_state JSONB,
  scope_open BOOLEAN NOT NULL DEFAULT FALSE,
  graph_snapshot JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ,
  stopped_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS alarm_events (
  id UUID PRIMARY KEY,
  instance_id UUID NOT NULL,
  workflow_id UUID NOT NULL,
  device_id TEXT,
  label TEXT NOT NULL,
  confidence DOUBLE PRECISION,
  bbox JSONB,
  roi_open BOOLEAN,
  scope_open BOOLEAN,
  evidence JSONB,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_alarm_instance_time ON alarm_events(instance_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_versions_wf ON workflow_versions(workflow_id, version DESC);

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

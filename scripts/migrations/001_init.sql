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

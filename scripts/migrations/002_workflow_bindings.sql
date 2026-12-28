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
CREATE INDEX IF NOT EXISTS idx_workflow_bindings_device ON workflow_bindings(device_id);

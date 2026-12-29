#!/bin/bash
set -euo pipefail
ROOT="/Volumes/扩展盘/docker/ml/yolo-inference"
cd "$ROOT"
mkdir -p "$ROOT/logs"
if lsof -nP -iTCP:50051 -sTCP:LISTEN >/dev/null 2>&1; then
  echo "50051 already listening"
  exit 0
fi
export MODEL_MANIFEST="$ROOT/models.json"
export GRPC_ADDRESS="0.0.0.0:50051"
nohup "$ROOT/.venv/bin/python" "$ROOT/server.py" >> "$ROOT/logs/inference.log" 2>&1 &
echo $! > "$ROOT/logs/inference.pid"
echo "started pid $(cat "$ROOT/logs/inference.pid")"

#!/usr/bin/env bash
set -euo pipefail
VENV_DIR="${TRAINING_VENV_DIR:-/Volumes/扩展盘/docker/ml/yolo-inference/.venv}"
ROOT="$(cd "$(dirname "$0")" && pwd)"
PORT="${TRAINING_PORT:-50052}"
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  echo "training worker already listening on $PORT"
  exit 0
fi
LOG_DIR="${TRAINING_JOBS_DIR:-/Volumes/扩展盘/docker/ml/training-jobs}/logs"
mkdir -p "$LOG_DIR"
export TRAINING_HTTP_ADDR="${TRAINING_HTTP_ADDR:-0.0.0.0:$PORT}"
export YOLO_CONFIG_DIR="${YOLO_CONFIG_DIR:-/Volumes/扩展盘/docker/ml/ultralytics-config}"
nohup "$VENV_DIR/bin/python" "$ROOT/training_worker.py" >> "$LOG_DIR/worker.log" 2>&1 &
echo $! > "$LOG_DIR/worker.pid"
sleep 2
curl -sf "http://127.0.0.1:$PORT/health" >/dev/null && echo "training worker started on $PORT" || (echo "failed to start; see $LOG_DIR/worker.log" && exit 1)

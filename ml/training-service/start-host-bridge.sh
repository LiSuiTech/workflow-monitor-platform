#!/usr/bin/env bash
set -euo pipefail
VENV_DIR="${TRAINING_VENV_DIR:-/Volumes/扩展盘/docker/ml/yolo-inference/.venv}"
ROOT="$(cd "$(dirname "$0")" && pwd)"
PORT="${TRAINING_MPS_BRIDGE_PORT:-50053}"
LOG_DIR="${TRAINING_JOBS_DIR:-/Volumes/扩展盘/docker/ml/training-jobs}/logs"
mkdir -p "$LOG_DIR"
if curl -sf -m 2 "http://127.0.0.1:$PORT/health" >/dev/null 2>&1; then
  echo "host MPS bridge already listening on $PORT"
  exit 0
fi
export TRAINING_MPS_BRIDGE_ADDR="${TRAINING_MPS_BRIDGE_ADDR:-0.0.0.0:$PORT}"
export TRAINING_JOBS_DIR="${TRAINING_JOBS_DIR:-/Volumes/扩展盘/docker/ml/training-jobs}"
export YOLO_CONFIG_DIR="${YOLO_CONFIG_DIR:-/Volumes/扩展盘/docker/ml/ultralytics-config}"
nohup "$VENV_DIR/bin/python" "$ROOT/host_mps_bridge.py" >> "$LOG_DIR/mps-bridge.log" 2>&1 &
echo $! > "$LOG_DIR/mps-bridge.pid"
sleep 2
curl -sf "http://127.0.0.1:$PORT/health" >/dev/null && echo "host MPS bridge started on $PORT" || (echo "failed to start MPS bridge; see $LOG_DIR/mps-bridge.log" && exit 1)

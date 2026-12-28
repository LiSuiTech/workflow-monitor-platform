#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DRIVER="${ADMIN_DATA_DRIVER:-local}"
STATE="${RUNTIME_STATE:-memory}"
DSN="${POSTGRES_DSN:-postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable}"
REDIS="${REDIS_ADDR:-127.0.0.1:6379}"
DATA_DIR="${ADMIN_DATA_DIR:-$ROOT/data/admin-store}"

mkdir -p "$DATA_DIR"
cd "$ROOT/backend"
go run ./services/workflow-admin/cmd -addr :8081 -driver "$DRIVER" -data-dir "$DATA_DIR" -postgres-dsn "$DSN" &
ADMIN_PID=$!
go run ./services/workflow-runtime/cmd -addr :8082 -driver "$DRIVER" -runtime-state "$STATE" -data-dir "$DATA_DIR" -postgres-dsn "$DSN" -redis-addr "$REDIS" &
RT_PID=$!
trap 'kill $ADMIN_PID $RT_PID 2>/dev/null || true' EXIT
echo "admin=:8081 runtime=:8082 driver=$DRIVER state=$STATE"
wait

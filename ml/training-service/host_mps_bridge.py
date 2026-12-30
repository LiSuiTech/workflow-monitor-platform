"""Host-side MPS training bridge for Mac Docker deployments.

Docker Desktop on macOS cannot pass Apple Metal (MPS) into Linux containers.
The Dockerized training worker delegates device=mps jobs to this tiny stdlib
HTTP bridge running on the Mac host, sharing the same job_dir on a bind mount.
"""
from __future__ import annotations

import json
import os
import signal
import subprocess
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent
RUNNER_PATH = Path(os.getenv("TRAINING_RUNNER_PATH", str(ROOT / "train_runner.py")))
_LOCK = threading.Lock()
_PROC: subprocess.Popen | None = None
_JOB_ID: str | None = None


def read_meta(job_dir: Path) -> dict:
    try:
        return json.loads((job_dir / "job.json").read_text(encoding="utf-8"))
    except Exception:
        return {}


def write_meta_status(job_dir: Path, status: str) -> None:
    p = job_dir / "job.json"
    for _ in range(3):
        meta = read_meta(job_dir)
        if not meta:
            return
        if meta.get("status") in ("succeeded", "failed", "stopped"):
            return
        meta["status"] = status
        meta["finished_at"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        tmp = job_dir / f"job.bridge.{os.getpid()}.tmp"
        try:
            tmp.write_text(json.dumps(meta, ensure_ascii=False, indent=2), encoding="utf-8")
            os.replace(tmp, p)
            return
        except OSError:
            time.sleep(0.05)


def running_job_id() -> str | None:
    global _PROC, _JOB_ID
    with _LOCK:
        if _PROC is not None and _PROC.poll() is not None:
            _PROC = None
            _JOB_ID = None
        return _JOB_ID if _PROC is not None and _PROC.poll() is None else None


def start_job(body: dict) -> tuple[int, dict]:
    global _PROC, _JOB_ID
    job_id = str(body.get("job_id") or "").strip()
    job_dir = Path(str(body.get("job_dir") or "")).resolve()
    if not job_id or not (job_dir / "job.json").is_file():
        return 400, {"error": "job_id 或 job_dir 无效"}
    with _LOCK:
        if _PROC is not None and _PROC.poll() is None:
            if _JOB_ID == job_id:
                return 200, {"ok": True, "pid": _PROC.pid, "job_id": job_id}
            return 409, {"error": "宿主机 MPS 加速桥当前已有训练任务在运行"}
        cfg_dir = job_dir / ".ultralytics"
        cfg_dir.mkdir(parents=True, exist_ok=True)
        env = dict(os.environ)
        env["PYTHONUNBUFFERED"] = "1"
        env["YOLO_CONFIG_DIR"] = str(cfg_dir)
        log_fh = open(job_dir / "train.log", "ab", buffering=0)
        try:
            proc = subprocess.Popen(
                [sys.executable, "-u", str(RUNNER_PATH), str(job_dir)],
                cwd=str(job_dir), stdout=log_fh, stderr=subprocess.STDOUT,
                start_new_session=True, env=env,
            )
        except Exception as exc:
            log_fh.close()
            return 500, {"error": f"启动宿主机 MPS 训练失败: {exc}"}
        _PROC = proc
        _JOB_ID = job_id
    return 200, {"ok": True, "pid": proc.pid, "job_id": job_id}


def stop_job(body: dict) -> tuple[int, dict]:
    global _PROC, _JOB_ID
    job_id = str(body.get("job_id") or "").strip()
    with _LOCK:
        proc = _PROC
        cur_job = _JOB_ID
        job_dir: Path | None = None
    # find job dir via jobs root or scan not needed: bridge tracks current only
    if proc is None or proc.poll() is not None or cur_job != job_id:
        return 200, {"ok": True, "stopped": False}
    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
    except (ProcessLookupError, PermissionError):
        pass
    deadline = time.time() + 5.0
    while time.time() < deadline and proc.poll() is None:
        time.sleep(0.1)
    if proc.poll() is None:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except (ProcessLookupError, PermissionError):
            pass
    with _LOCK:
        if _JOB_ID == job_id:
            _PROC = None
            _JOB_ID = None
    # locate job dir from runner cwd via jobs dir env
    jobs_root = Path(os.getenv("TRAINING_JOBS_DIR", "/Volumes/扩展盘/docker/ml/training-jobs"))
    write_meta_status(jobs_root / job_id, "stopped")
    return 200, {"ok": True, "stopped": True}


class BridgeHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "HostMPSBridge/1.0"

    def handle_one_request(self) -> None:
        super().handle_one_request()

    def _send(self, code: int, payload: dict) -> None:
        raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self) -> None:
        if self.path.startswith("/health"):
            jid = running_job_id()
            mps = True
            try:
                import torch
                mps = bool(torch.backends.mps.is_available())
            except Exception:
                pass
            self._send(200, {"status": "ok", "mps": mps, "running": jid is not None, "job_id": jid})
            return
        self._send(404, {"error": "not found"})

    def do_POST(self) -> None:
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length > 0 else b"{}"
        try:
            body = json.loads(raw.decode("utf-8"))
        except Exception:
            self._send(400, {"error": "invalid json"})
            return
        if self.path == "/start":
            code, out = start_job(body)
        elif self.path == "/stop":
            code, out = stop_job(body)
        else:
            code, out = 404, {"error": "not found"}
        self._send(code, out)


def main() -> None:
    addr = os.getenv("TRAINING_MPS_BRIDGE_ADDR", "0.0.0.0:50053")
    host, port_s = addr.rsplit(":", 1)
    server = ThreadingHTTPServer((host, int(port_s)), BridgeHandler)
    server.daemon_threads = True
    print(f"host MPS bridge listening on {addr} runner={RUNNER_PATH} python={sys.executable}", flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()

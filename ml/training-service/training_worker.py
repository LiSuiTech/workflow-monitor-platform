"""HTTP training worker for YOLO fine-tuning on macOS (MPS / CPU).

Usage:
    python training_worker.py

Listens on TRAINING_HTTP_ADDR (default 0.0.0.0:50052) using stdlib
http.server.ThreadingHTTPServer. Runs queued jobs strictly one at a time via
FIFO dispatch of train_runner.py subprocesses, adopts orphan running jobs after
restart, and manages datasets and exported ONNX model manifests.

Dataset create-from-samples body:
    {"name": str, "class_names": [str], "label_mapping": {en: zh}?,
     "samples": [{"file_ext": "jpg"|"png", "image_base64": str,
                  "labels": [{"cls": int, "cx": float, "cy": float, "w": float, "h": float}]  # or "boxes": [[cls,cx,cy,w,h]]
                 }]}
"""
from __future__ import annotations

import base64
import binascii
import csv
from collections import Counter
import io
import json
import math
import os
import random
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
import uuid
import zipfile
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path, PurePosixPath
from urllib.parse import parse_qs, unquote, urlsplit

os.environ.setdefault("OPENCV_FFMPEG_CAPTURE_OPTIONS", "rtsp_transport;tcp")

BASE_DIR = Path(__file__).resolve().parent
if str(BASE_DIR) not in sys.path:
    sys.path.insert(0, str(BASE_DIR))

import benchmark_util  # noqa: E402
from benchmark_util import effective_imgsz as benchmark_effective_imgsz, compute_map_at_ious  # noqa: E402,F401

DEFAULT_ADDR = "0.0.0.0:50052"
DATASETS_DIR = Path(os.environ.get("TRAINING_DATASETS_DIR", "/Volumes/扩展盘/docker/datasets"))
JOBS_DIR = Path(os.environ.get("TRAINING_JOBS_DIR", "/Volumes/扩展盘/docker/ml/training-jobs"))
WEIGHTS_DIR = Path(os.environ.get("TRAINING_WEIGHTS_DIR", "/Volumes/扩展盘/docker/ml/yolo-inference/models"))
TRAINING_PYTHON = os.environ.get("TRAINING_PYTHON", sys.executable)
TRAINING_RUNNER_PATH = os.environ.get("TRAINING_RUNNER_PATH", str(BASE_DIR / "train_runner.py"))
MANIFEST_PATH = Path(os.environ.get("INFERENCE_MODEL_MANIFEST", "/Volumes/扩展盘/docker/ml/yolo-inference/models.json"))

IMAGE_EXTS = {".jpg", ".jpeg", ".png", ".bmp", ".webp", ".tif", ".tiff"}
ANSI_RE = re.compile(r"\x1b\[[0-9;]*[A-Za-z]")
SAFE_NAME_RE = re.compile(r"^[A-Za-z0-9._-]+$")
BASE_MODEL_NAME_RE = re.compile(r"^[A-Za-z0-9_.-]+\.pt$")
OVERRIDE_KEY_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
STANDARD_BASE_MODELS = [
    ("yolo11n.pt", "YOLO11n 通用轻量模型"),
    ("yolo11s.pt", "YOLO11s 均衡小模型"),
    ("yolo11m.pt", "YOLO11m 高精度模型"),
]
TERMINAL_STATUSES = ("succeeded", "failed", "stopped")
REGISTERED_FILE_NAME = ".registered_yamls.json"

_LOCK = threading.RLock()
_EXPORT_LOCK = threading.Lock()
_MANIFEST_LOCK = threading.Lock()
_DISPATCHER_GUARD = threading.Lock()

_PROCS: dict[str, subprocess.Popen] = {}
_procs = _PROCS
_adopted_pids: dict[str, int] = {}
_BRIDGE_JOBS: set[str] = set()
_BRIDGE_HEALTH_CACHE: tuple[float, dict] = (0.0, {})
_ONNX_SESSIONS: dict[str, object] = {}
_ONNX_SESSIONS_LOCK = threading.Lock()
_active_job_id: str | None = None
_dispatcher_thread: threading.Thread | None = None
_MPS_CACHE: tuple[bool, str] | None = None


class ApiError(Exception):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = status
        self.message = message


def utc_now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def atomic_write_json(path: Path, data) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=path.name + ".", suffix=".tmp", dir=str(path.parent))
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            json.dump(data, fh, ensure_ascii=False, indent=2)
            fh.flush()
        os.chmod(tmp_name, 0o644)
        os.replace(tmp_name, path)
    finally:
        if os.path.exists(tmp_name):
            try:
                os.unlink(tmp_name)
            except OSError:
                pass


def read_json_retry(path: Path, retries: int = 2, delay: float = 0.05, default=None):
    for attempt in range(retries + 1):
        try:
            return json.loads(path.read_text(encoding="utf-8"))
        except FileNotFoundError:
            return default
        except (json.JSONDecodeError, UnicodeDecodeError):
            if attempt < retries:
                time.sleep(delay)
        except OSError:
            return default
    return default


def _pid_alive(pid) -> bool:
    if not isinstance(pid, int) or isinstance(pid, bool) or pid <= 0:
        return False
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    except OSError:
        return False


def _job_dir(job_id: str) -> Path:
    job_id = unquote(str(job_id))
    if not job_id or job_id in (".", "..") or "/" in job_id or "\\" in job_id or "\x00" in job_id:
        raise ApiError(404, "任务不存在")
    return Path(JOBS_DIR) / job_id


def _read_meta(job_dir: Path):
    meta = read_json_retry(job_dir / "job.json", retries=2)
    return meta if isinstance(meta, dict) else None


def _iter_job_entries() -> list[tuple[Path, dict]]:
    root = Path(JOBS_DIR)
    entries = []
    if not root.is_dir():
        return entries
    try:
        children = sorted(root.iterdir())
    except OSError:
        return entries
    for child in children:
        if not child.is_dir() or not (child / "job.json").is_file():
            continue
        meta = _read_meta(child)
        if meta is not None:
            entries.append((child, meta))
    return entries


def _update_meta(job_dir: Path, updates: dict) -> dict:
    with _LOCK:
        meta = _read_meta(job_dir)
        if meta is None:
            raise ApiError(500, "job.json 读取失败")
        meta.update(updates)
        atomic_write_json(job_dir / "job.json", meta)
        return meta


def _last_csv_epoch(job_dir: Path):
    history, _ = _parse_results_csv(job_dir)
    if not history:
        return None
    # _parse_results_csv keeps last 100 rows, which always contains the last epoch
    return int(history[-1]["epoch"])


def _finalize_exited_job(job_dir: Path, fallback_meta: dict) -> dict:
    with _LOCK:
        meta = _read_meta(job_dir)
        if meta is None:
            return fallback_meta
        if meta.get("status") in TERMINAL_STATUSES:
            return meta

        params = meta.get("params") or {}
        try:
            total_epochs = int(params.get("epochs") or 0)
        except (TypeError, ValueError):
            total_epochs = 0
        last_epoch = _last_csv_epoch(job_dir)
        completed = bool(meta.get("finished_at")) or (
            last_epoch is not None and total_epochs > 0 and last_epoch >= total_epochs
        )
        finished_at = meta.get("finished_at") or utc_now_iso()
        if completed:
            updates = {"status": "succeeded", "finished_at": finished_at}
            if not meta.get("error"):
                updates["error"] = ""
        else:
            updates = {"status": "failed", "finished_at": finished_at, "error": "训练进程意外退出"}

        _, csv_best = _parse_results_csv(job_dir)
        best_pt_path = job_dir / "run" / "weights" / "best.pt"
        if not meta.get("best_pt") and best_pt_path.exists():
            updates["best_pt"] = str(best_pt_path)
        if not meta.get("best_metrics") and csv_best:
            updates["best_metrics"] = csv_best
        return _update_meta(job_dir, updates)



def _bridge_url() -> str:
    return str(os.getenv("HOST_MPS_BRIDGE_URL", "") or "").strip().rstrip("/")


def _bridge_health(force: bool = False) -> dict:
    global _BRIDGE_HEALTH_CACHE
    url = _bridge_url()
    if not url:
        return {}
    now = time.monotonic()
    ttl = 1.0 if _BRIDGE_HEALTH_CACHE[1].get("_reachable") else 0.3
    if not force and now - _BRIDGE_HEALTH_CACHE[0] < ttl:
        return _BRIDGE_HEALTH_CACHE[1]
    try:
        req = urllib.request.Request(url + "/health", method="GET")
        with urllib.request.urlopen(req, timeout=2.0) as resp:
            data = json.loads(resp.read().decode("utf-8"))
            if isinstance(data, dict):
                data["_reachable"] = True
                _BRIDGE_HEALTH_CACHE = (now, data)
                return data
    except Exception:
        pass
    _BRIDGE_HEALTH_CACHE = (now, {"_reachable": False})
    return {"_reachable": False}


def _bridge_post(path: str, payload: dict, timeout: float = 10.0) -> tuple[int, dict]:
    global _BRIDGE_HEALTH_CACHE
    _BRIDGE_HEALTH_CACHE = (0.0, {})
    url = _bridge_url()
    raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(url + path, data=raw, method="POST", headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            data = json.loads(resp.read().decode("utf-8"))
            _BRIDGE_HEALTH_CACHE = (0.0, {})
            return resp.status, data
    except urllib.error.HTTPError as exc:
        _BRIDGE_HEALTH_CACHE = (0.0, {})
        try:
            return exc.code, json.loads(exc.read().decode("utf-8"))
        except Exception:
            return exc.code, {}
    except Exception as exc:
        _BRIDGE_HEALTH_CACHE = (0.0, {})
        return 503, {"error": str(exc)}


def _bridge_running(job_id: str | None = None) -> bool:
    h = _bridge_health()
    if not h.get("_reachable"):
        return True  # health probe hiccup: never fail a live training job on network blip
    if not h.get("running"):
        # confirm once with a forced fresh probe before declaring process ended
        h2 = _bridge_health(force=True)
        if not h2.get("_reachable") or h2.get("running"):
            return True
        return False
    if job_id is None:
        return True
    bjid = h.get("job_id")
    return bjid == job_id or (bjid in (None, "") and job_id in _BRIDGE_JOBS)


def _reconcile_meta(job_dir: Path, meta: dict) -> dict:
    """Read-time reconciliation (never mutates queued jobs or live running jobs)."""
    if meta.get("status") != "running":
        return meta
    job_id = str(meta.get("job_id") or job_dir.name)
    if meta.get("bridge"):
        if _bridge_running(job_id):
            return meta
        fresh_b = _read_meta(job_dir) or meta
        if fresh_b.get("status") == "running":
            return _finalize_exited_job(job_dir, fresh_b)
        return fresh_b
    with _LOCK:
        proc = _PROCS.get(job_id)
        adopted_pid = _adopted_pids.get(job_id)
    if proc is not None:
        if proc.poll() is None:
            return meta
        return _finalize_exited_job(job_dir, meta)
    pid = adopted_pid if adopted_pid is not None else meta.get("pid")
    if isinstance(pid, int) and pid > 0 and _pid_alive(pid):
        return meta
    if isinstance(pid, int) and pid > 0:
        return _finalize_exited_job(job_dir, meta)
    return meta


# ---------------------------------------------------------------------------
# YAML (minimal stdlib parser; PyYAML or ultralytics fallback when available)
# ---------------------------------------------------------------------------

def _strip_comment(line: str) -> str:
    quote = None
    i = 0
    while i < len(line):
        ch = line[i]
        if quote:
            if ch == quote:
                if quote == "'" and i + 1 < len(line) and line[i + 1] == "'":
                    i += 2
                    continue
                quote = None
        else:
            if ch in ("'", '"'):
                quote = ch
            elif ch == "#" and (i == 0 or line[i - 1] in " \t"):
                return line[:i].rstrip()
        i += 1
    return line.rstrip()


def _split_top_level(text: str, sep: str = ",") -> list[str]:
    parts, buf = [], []
    quote = None
    depth = 0
    for ch in text:
        if quote:
            buf.append(ch)
            if ch == quote:
                quote = None
            continue
        if ch in ("'", '"'):
            quote = ch
            buf.append(ch)
        elif ch in "[{":
            depth += 1
            buf.append(ch)
        elif ch in "]}":
            depth -= 1
            buf.append(ch)
        elif ch == sep and depth == 0:
            parts.append("".join(buf).strip())
            buf = []
        else:
            buf.append(ch)
    tail = "".join(buf).strip()
    if tail:
        parts.append(tail)
    return parts


def _split_key_value(text: str):
    quote = None
    depth = 0
    for i, ch in enumerate(text):
        if quote:
            if ch == quote:
                quote = None
            continue
        if ch in ("'", '"'):
            quote = ch
        elif ch in "[{":
            depth += 1
        elif ch in "]}":
            depth -= 1
        elif ch == ":" and depth == 0:
            if i + 1 == len(text) or text[i + 1] in " \t":
                return text[:i].strip(), text[i + 1:].strip()
    return None, None


def _parse_scalar(text: str):
    text = text.strip()
    if not text:
        return ""
    if text.startswith("[") and text.endswith("]"):
        inner = text[1:-1].strip()
        return [_parse_scalar(p) for p in _split_top_level(inner)] if inner else []
    if text.startswith("{") and text.endswith("}"):
        inner = text[1:-1].strip()
        out = {}
        if inner:
            for item in _split_top_level(inner):
                k, v = _split_key_value(item)
                if k is None:
                    continue
                key = _parse_scalar(k)
                out[key] = _parse_scalar(v)
        return out
    if len(text) >= 2 and text[0] == "'" and text[-1] == "'":
        return text[1:-1].replace("''", "'")
    if len(text) >= 2 and text[0] == '"' and text[-1] == '"':
        return text[1:-1].replace('\\"', '"')
    return text


def _parse_simple_yaml(text: str) -> dict:
    entries = []
    for raw in text.splitlines():
        if "\t" in raw[: len(raw) - len(raw.lstrip())]:
            raw = raw.expandtabs(4)
        cleaned = _strip_comment(raw)
        if cleaned.strip():
            entries.append((len(cleaned) - len(cleaned.lstrip(" ")), cleaned.strip()))

    def parse_block(idx: int, indent: int):
        if idx < len(entries) and entries[idx][1].startswith("- "):
            items = []
            while idx < len(entries) and entries[idx][0] == indent and entries[idx][1].startswith("- "):
                items.append(_parse_scalar(entries[idx][1][2:]))
                idx += 1
            return items, idx
        result = {}
        while idx < len(entries):
            ind, content = entries[idx]
            if ind < indent:
                break
            if ind > indent or content.startswith("- "):
                break
            key, val = _split_key_value(content)
            if key is None:
                break
            key_val = _parse_scalar(key)
            if isinstance(key_val, (dict, list)):
                key_val = str(key_val)
            idx += 1
            if val:
                result[key_val] = _parse_scalar(val)
            else:
                if idx < len(entries) and (entries[idx][0] > indent or (entries[idx][0] == indent and entries[idx][1].startswith("- "))):
                    child_indent = entries[idx][0]
                    child, idx = parse_block(idx, child_indent)
                    result[key_val] = child
                else:
                    result[key_val] = {}
        return result, idx

    parsed, _ = parse_block(0, entries[0][0]) if entries else ({}, 0)
    return parsed if isinstance(parsed, dict) else {}


def load_yaml_file(path: Path) -> dict:
    text = path.read_text(encoding="utf-8-sig")
    try:
        import yaml  # type: ignore

        data = yaml.safe_load(text)
        if isinstance(data, dict):
            return data
    except ImportError:
        pass
    except Exception:
        pass
    data = _parse_simple_yaml(text)
    if data.get("names") not in (None, {}, []):
        return data
    try:
        from ultralytics.utils import YAML  # type: ignore

        loaded = YAML.load(str(path))
        if isinstance(loaded, dict):
            return loaded
    except Exception:
        pass
    return data


# ---------------------------------------------------------------------------
# Datasets
# ---------------------------------------------------------------------------

def _count_images(target: Path) -> int:
    if target.is_file() and target.suffix.lower() == ".txt":
        try:
            return sum(1 for line in target.read_text(encoding="utf-8", errors="ignore").splitlines() if line.strip())
        except OSError:
            return 0
    if not target.is_dir():
        return 0
    try:
        return sum(1 for entry in target.iterdir() if entry.is_file() and entry.suffix.lower() in IMAGE_EXTS)
    except OSError:
        return 0


def _split_count(cfg: dict, split: str, yaml_dir: Path) -> int:
    value = cfg.get(split)
    if not value:
        return 0
    values = value if isinstance(value, list) else [value]
    root = cfg.get("path")
    root_path = Path(str(root)) if root else yaml_dir
    if not root_path.is_absolute():
        root_path = yaml_dir / root_path
    total = 0
    for item in values:
        if not item:
            continue
        p = Path(str(item))
        candidates = [p] if p.is_absolute() else [root_path / p, yaml_dir / p]
        chosen = next((c for c in candidates if c.exists()), candidates[0])
        total += _count_images(chosen)
    return total


def _extract_classes(names) -> list[str]:
    if isinstance(names, dict):
        def sort_key(k):
            s = str(k)
            return (0, int(s)) if s.lstrip("-").isdigit() else (1, s)

        return [str(names[k]) for k in sorted(names.keys(), key=sort_key)]
    if isinstance(names, list):
        return [str(n) for n in names]
    return []


def _dataset_label_mapping(yaml_path: Path, cfg: dict):
    lm_file = yaml_path.parent / "label_mapping.json"
    if lm_file.is_file():
        data = read_json_retry(lm_file, retries=1)
        if isinstance(data, dict) and data:
            return data
        if isinstance(data, dict):
            return data
    lm = cfg.get("label_mapping")
    if isinstance(lm, dict):
        return lm
    return None


VISDRONE_ORIGIN_NOTE = (
    "原始 10 类标签合并映射为 6 类：pedestrian+people→人、car+van→小汽车、truck→货车、"
    "bus→公交车、bicycle→自行车、motor→电动车/摩托车；visdrone6-mini 是从全量 6471 张训练集中"
    "固定随机种子抽样 2400 张得到的快速训练子集，验证集 548 张与全量一致。"
)
SAMPLES_ORIGIN_INFO = {
    "origin": "platform_alarms",
    "origin_desc": "由平台历史事件告警的抓拍图与检测框自动整理生成",
    "extra_note": "已按 85% 训练 / 15% 验证自动划分（样本数不足 10 张时全部作为训练样本），框坐标为告警检测框归一化值，发布到模型前请确认告警标签准确。",
}
ZIP_ORIGIN_INFO = {
    "origin": "zip_upload",
    "origin_desc": "用户上传的 YOLO 数据集压缩包",
}


def _dataset_origin(yaml_path: Path, dataset_id: str, source: str) -> dict:
    origin_file = yaml_path.parent / "origin.json"
    if origin_file.is_file():
        data = read_json_retry(origin_file, retries=1)
        if isinstance(data, dict) and (data.get("origin") or data.get("origin_desc")):
            info = {
                "origin": str(data.get("origin") or "unknown"),
                "origin_desc": str(data.get("origin_desc") or ""),
            }
            if data.get("extra_note") is not None:
                info["extra_note"] = str(data["extra_note"])
            return info

    if dataset_id in ("visdrone6", "visdrone6-mini"):
        return {
            "origin": "public_visdrone",
            "origin_desc": "公开无人机数据集 VisDrone2019-DET（非本平台实拍采集）",
            "extra_note": VISDRONE_ORIGIN_NOTE,
        }
    if source == "registered":
        return {"origin": "custom_path", "origin_desc": "用户指定的宿主机已有数据集 YAML"}
    return dict(ZIP_ORIGIN_INFO)


def _resolve_split_dir(cfg: dict, yaml_dir: Path, split: str):
    value = cfg.get(split)
    items = value if isinstance(value, list) else ([value] if value else [])
    root = cfg.get("path")
    root_path = Path(str(root)) if root else yaml_dir
    if not root_path.is_absolute():
        root_path = yaml_dir / root_path
    for item in items:
        if not item:
            continue
        p = Path(str(item))
        candidates = [p] if p.is_absolute() else [root_path / p, yaml_dir / p]
        chosen = next((c for c in candidates if c.exists()), candidates[0])
        if chosen.is_dir():
            return chosen
    fallback = yaml_dir / "images" / split
    return fallback


def _labels_dir_for_images(img_dir: Path, split: str) -> Path:
    parts = list(img_dir.parts)
    for i in range(len(parts) - 1, -1, -1):
        if parts[i] == "images":
            parts[i] = "labels"
            return Path(*parts)
    return img_dir.parent / "labels" / split


def _count_label_files(dataset_dir: Path, cfg: dict) -> int:
    train_img_dir = _resolve_split_dir(cfg, dataset_dir, "train")
    labels_dir = _labels_dir_for_images(train_img_dir, "train")
    if not labels_dir.is_dir():
        labels_dir = dataset_dir / "labels"
        train_labels = labels_dir / "train"
        if train_labels.is_dir():
            labels_dir = train_labels
    try:
        if labels_dir.is_dir():
            return sum(1 for fn in os.listdir(labels_dir) if fn.endswith(".txt"))
    except OSError:
        pass
    return 0


def dataset_info_from_yaml(yaml_path: Path, source: str = "dir") -> dict | None:
    try:
        yaml_path = yaml_path.resolve()
        cfg = load_yaml_file(yaml_path)
    except Exception:
        return None
    if not isinstance(cfg, dict):
        return None
    stem = yaml_path.stem
    parent_name = yaml_path.parent.name
    name = str(cfg.get("name") or stem)
    if "visdrone6-mini" in stem or "visdrone6-mini" in parent_name:
        name = "无人机 6 类快速数据集 (2400 张)"
    elif "visdrone6" in stem or "visdrone6" in parent_name:
        name = "无人机 6 类全量数据集 (6471 张)"
    info = {
        "id": stem,
        "name": name,
        "data_yaml": str(yaml_path),
        "train_count": _split_count(cfg, "train", yaml_path.parent),
        "val_count": _split_count(cfg, "val", yaml_path.parent),
        "classes": _extract_classes(cfg.get("names")),
        "source": source,
        "label_file_count": _count_label_files(yaml_path.parent, cfg),
    }
    info.update(_dataset_origin(yaml_path, stem, source))
    lm = _dataset_label_mapping(yaml_path, cfg)
    if lm is not None:
        info["label_mapping"] = lm
    return info


def _registered_list_path() -> Path:
    return Path(DATASETS_DIR) / REGISTERED_FILE_NAME


def _read_registered_paths() -> list[str]:
    data = read_json_retry(_registered_list_path(), retries=1, default=[])
    if not isinstance(data, list):
        return []
    out = []
    for item in data:
        p = item.get("path") if isinstance(item, dict) else item
        if isinstance(p, str) and p and p not in out:
            out.append(p)
    return out


def list_datasets() -> list[dict]:
    root = Path(DATASETS_DIR)
    items = []
    seen = set()
    if root.is_dir():
        for dirpath, dirnames, filenames in os.walk(root):
            dir_p = Path(dirpath)
            try:
                rel_depth = len(dir_p.relative_to(root).parts)
            except ValueError:
                continue
            dirnames[:] = sorted(d for d in dirnames if not d.startswith(".") and d != "__pycache__")
            if rel_depth >= 3:
                dirnames[:] = []
                continue
            for fn in sorted(filenames):
                if not fn.lower().endswith((".yaml", ".yml")) or fn.startswith("."):
                    continue
                p = (dir_p / fn).resolve()
                if p in seen:
                    continue
                seen.add(p)
                info = dataset_info_from_yaml(p, source="dir")
                if info:
                    items.append(info)

    for raw in _read_registered_paths():
        try:
            p = Path(raw).resolve()
        except OSError:
            continue
        if p in seen or not p.is_file():
            continue
        seen.add(p)
        info = dataset_info_from_yaml(p, source="registered")
        if info:
            items.append(info)

    items.sort(key=lambda x: (x["name"], x["id"]))
    return items


def register_dataset(body: dict) -> dict:
    if not isinstance(body, dict):
        raise ApiError(400, "请求体必须是 JSON 对象")
    raw = str(body.get("path") or "").strip()
    if not raw:
        raise ApiError(400, "path 不能为空")
    p = Path(raw)
    if p.suffix.lower() not in (".yaml", ".yml"):
        raise ApiError(400, "只支持 .yaml 或 .yml 文件")
    if not p.is_file():
        raise ApiError(400, f"yaml 文件不存在: {raw}")
    p = p.resolve()

    info = dataset_info_from_yaml(p, source="registered")
    if info is None:
        raise ApiError(400, "无法解析数据集 yaml 文件")
    try:
        cfg = load_yaml_file(p)
    except Exception as exc:
        raise ApiError(400, f"无法解析 yaml: {exc}")
    has_names = bool(cfg.get("names"))
    has_train = bool(cfg.get("train")) or (p.parent / "images").is_dir()
    if not (has_names or has_train):
        raise ApiError(400, "yaml 缺少 names 或 train/images 数据集配置")

    reg_path = _registered_list_path()
    with _LOCK:
        paths = _read_registered_paths()
        key = str(p)
        if key not in paths:
            paths.append(key)
        atomic_write_json(reg_path, paths)
    return info


def _is_safe_dataset_name(name: str) -> bool:
    name = (name or "").strip()
    return bool(
        name
        and name not in (".", "..")
        and ".." not in name
        and "/" not in name
        and "\\" not in name
        and "\x00" not in name
    )


def import_dataset_zip(name: str, body: bytes) -> dict:
    name = (name or "").strip()
    if not _is_safe_dataset_name(name):
        raise ApiError(400, "非法的数据集名称 name")
    datasets_root = Path(DATASETS_DIR).resolve()
    dest_dir = (datasets_root / name).resolve()
    try:
        dest_dir.relative_to(datasets_root)
    except ValueError:
        raise ApiError(400, "非法的数据集名称 name")

    try:
        zf = zipfile.ZipFile(io.BytesIO(body))
    except zipfile.BadZipFile:
        raise ApiError(400, "无效的 zip 文件")

    with _LOCK:
        dest_existed_non_empty = dest_dir.exists() and any(dest_dir.iterdir())
        with zf:
            members = zf.infolist()
            safe_members = []
            for info in members:
                fname = info.filename.replace("\\", "/")
                if not fname or fname.startswith("__MACOSX/") or fname == "__MACOSX":
                    continue
                pure = PurePosixPath(fname)
                if fname.startswith("/") or pure.is_absolute() or ".." in pure.parts or re.match(r"^[A-Za-z]:", fname):
                    raise ApiError(400, f"zip 包含非法路径: {info.filename}")
                mode = (info.external_attr >> 16) & 0xFFFF
                if stat.S_ISLNK(mode):
                    continue
                target = (dest_dir / pure.as_posix()).resolve()
                try:
                    target.relative_to(dest_dir)
                except ValueError:
                    raise ApiError(400, f"zip 包含非法路径: {info.filename}")
                safe_members.append(info)

            dest_dir.mkdir(parents=True, exist_ok=True)
            try:
                for info in safe_members:
                    zf.extract(info, str(dest_dir))
            except (OSError, zipfile.BadZipFile) as exc:
                raise ApiError(400, f"解压失败: {exc}")

        if not dest_existed_non_empty:
            children = [c for c in dest_dir.iterdir() if c.name != "__MACOSX"]
            if len(children) == 1 and children[0].is_dir():
                top = children[0]
                for child in top.iterdir():
                    target = dest_dir / child.name
                    if target.exists():
                        if target.is_dir() and child.is_dir():
                            for sub in child.iterdir():
                                shutil.move(str(sub), str(target / sub.name))
                        else:
                            continue
                    else:
                        os.replace(str(child), str(target))
                try:
                    top.rmdir()
                except OSError:
                    pass

    yamls = sorted(
        [p for p in dest_dir.rglob("*") if p.is_file() and p.suffix.lower() in (".yaml", ".yml")],
        key=lambda p: (0 if p.suffix.lower() == ".yaml" else 1, len(p.relative_to(dest_dir).parts), str(p)),
    )
    if not yamls:
        raise ApiError(400, "压缩包中未找到 .yaml 数据集配置文件")
    origin_path = yamls[0].parent / "origin.json"
    if not origin_path.exists():
        atomic_write_json(origin_path, dict(ZIP_ORIGIN_INFO))
    info = dataset_info_from_yaml(yamls[0], source="dir")
    if not info:
        raise ApiError(400, "无法解析数据集 yaml 文件")
    return info


def _yaml_scalar(value: str) -> str:
    s = str(value)
    if s and re.fullmatch(r"[A-Za-z0-9_./-]+", s) and s not in ("true", "false", "null"):
        return s
    return json.dumps(s, ensure_ascii=False)


def _format_yolo_label_lines(sample: dict, num_classes: int) -> str:
    raw_items = []
    if sample.get("labels") is not None:
        raw = sample["labels"]
        if not isinstance(raw, list):
            raise ApiError(400, "sample.labels 必须是数组")
        for item in raw:
            if isinstance(item, dict):
                raw_items.append((item.get("cls"), item.get("cx"), item.get("cy"), item.get("w"), item.get("h")))
    elif sample.get("boxes") is not None:
        raw = sample["boxes"]
        if not isinstance(raw, list):
            raise ApiError(400, "sample.boxes 必须是数组")
        for item in raw:
            if isinstance(item, (list, tuple)) and len(item) >= 5:
                raw_items.append((item[0], item[1], item[2], item[3], item[4]))
            elif isinstance(item, dict):
                raw_items.append((item.get("cls"), item.get("cx"), item.get("cy"), item.get("w"), item.get("h")))

    lines = []
    eps = 1e-6
    for vals in raw_items:
        try:
            cls_f, cx, cy, w, h = (float(v) for v in vals)
        except (TypeError, ValueError):
            continue
        if not all(math.isfinite(x) for x in (cls_f, cx, cy, w, h)):
            continue
        if not cls_f.is_integer():
            continue
        cls = int(cls_f)
        if cls < 0 or cls >= num_classes or w <= 0 or h <= 0:
            continue
        if cx - w / 2 < -eps or cx + w / 2 > 1 + eps or cy - h / 2 < -eps or cy + h / 2 > 1 + eps:
            continue
        cx = min(1.0, max(0.0, cx))
        cy = min(1.0, max(0.0, cy))
        lines.append(f"{cls} {cx:.6f} {cy:.6f} {w:.6f} {h:.6f}")
    return "\n".join(lines) + ("\n" if lines else "")


def create_dataset_from_samples(body: dict) -> dict:
    if not isinstance(body, dict):
        raise ApiError(400, "请求体必须是 JSON 对象")
    name = str(body.get("name") or "").strip()
    if not _is_safe_dataset_name(name):
        raise ApiError(400, "非法的数据集名称 name")

    class_names = body.get("class_names")
    if not isinstance(class_names, list) or not class_names or not all(isinstance(c, str) and c.strip() for c in class_names):
        raise ApiError(400, "class_names 必须是非空字符串数组")
    class_names = [c.strip() for c in class_names]

    label_mapping = body.get("label_mapping")
    if label_mapping is not None and not isinstance(label_mapping, dict):
        raise ApiError(400, "label_mapping 必须是对象")

    samples = body.get("samples")
    if not isinstance(samples, list) or not (1 <= len(samples) <= 1000):
        raise ApiError(400, "samples 数量必须在 1~1000 之间")

    prepared = []
    for sample in samples:
        if not isinstance(sample, dict):
            raise ApiError(400, "samples 元素必须是对象")
        b64 = sample.get("image_base64")
        if not isinstance(b64, str) or not b64:
            raise ApiError(400, "sample.image_base64 不能为空")
        try:
            img_bytes = base64.b64decode(b64, validate=True)
        except (binascii.Error, ValueError):
            raise ApiError(400, "sample.image_base64 不是合法的 base64")
        if not img_bytes:
            raise ApiError(400, "sample 图片字节为空")
        ext = str(sample.get("file_ext") or "jpg").lower().lstrip(".")
        if ext not in ("jpg", "png"):
            raise ApiError(400, "file_ext 只支持 jpg 或 png")
        label_text = _format_yolo_label_lines(sample, len(class_names))
        prepared.append((ext, img_bytes, label_text))

    datasets_root = Path(DATASETS_DIR).resolve()
    dest = (datasets_root / name).resolve()
    try:
        dest.relative_to(datasets_root)
    except ValueError:
        raise ApiError(400, "非法的数据集名称 name")

    with _LOCK:
        datasets_root.mkdir(parents=True, exist_ok=True)
        if dest.exists():
            raise ApiError(409, "同名数据集已存在")
        try:
            dest.mkdir(parents=True, exist_ok=False)
        except FileExistsError:
            raise ApiError(409, "同名数据集已存在")

    for sub in ("images/train", "images/val", "labels/train", "labels/val"):
        (dest / sub).mkdir(parents=True, exist_ok=True)

    n = len(prepared)
    indices = list(range(n))
    random.Random(42).shuffle(indices)
    n_val = min(n - 1, max(1, int(round(n * 0.15)))) if n >= 10 else 0
    val_set = set(indices[:n_val])

    for idx, (ext, img_bytes, label_text) in enumerate(prepared):
        split = "val" if idx in val_set else "train"
        stem = f"sample_{idx:06d}"
        (dest / "images" / split / f"{stem}.{ext}").write_bytes(img_bytes)
        (dest / "labels" / split / f"{stem}.txt").write_text(label_text, encoding="utf-8")

    yaml_path = dest / f"{name}.yaml"
    lines = [
        f"path: {_yaml_scalar(str(dest))}",
        "train: images/train",
        "val: images/val",
        "names:",
    ]
    for i, cls in enumerate(class_names):
        lines.append(f"  {i}: {_yaml_scalar(cls)}")
    yaml_path.write_text("\n".join(lines) + "\n", encoding="utf-8")

    if label_mapping:
        atomic_write_json(dest / "label_mapping.json", label_mapping)
    origin_info = dict(SAMPLES_ORIGIN_INFO)
    if isinstance(body.get("origin"), str) and body["origin"].strip():
        origin_info["origin"] = body["origin"].strip()
    if isinstance(body.get("origin_desc"), str) and body["origin_desc"].strip():
        origin_info["origin_desc"] = body["origin_desc"].strip()
    if isinstance(body.get("extra_note"), str) and body["extra_note"].strip():
        origin_info["extra_note"] = body["extra_note"].strip()
    atomic_write_json(dest / "origin.json", origin_info)

    info = dataset_info_from_yaml(yaml_path, source="dir")
    if info is None:
        raise ApiError(500, "数据集 yaml 生成后解析失败")
    info["sample_count"] = n
    return info


def _list_image_files(img_dir: Path) -> list[Path]:
    if not img_dir or not img_dir.is_dir():
        return []
    try:
        files = [p for p in img_dir.iterdir() if p.is_file() and p.suffix.lower() in IMAGE_EXTS]
    except OSError:
        return []
    return sorted(files, key=lambda p: p.name)


def _parse_label_txt(txt_path: Path) -> list[dict]:
    if not txt_path.is_file():
        return []
    out = []
    try:
        lines = txt_path.read_text(encoding="utf-8", errors="ignore").splitlines()
    except OSError:
        return []
    for line in lines:
        parts = line.strip().split()
        if len(parts) < 5:
            continue
        try:
            cls = int(float(parts[0]))
            cx, cy, w, h = (float(x) for x in parts[1:5])
        except ValueError:
            continue
        out.append({"cls": cls, "cx": cx, "cy": cy, "w": w, "h": h})
    return out


def dataset_samples(dataset_id: str, yaml_param: str = "", limit: int = 12) -> dict:
    try:
        limit = int(limit)
    except (TypeError, ValueError):
        limit = 12
    limit = max(1, min(limit, 100))

    info = None
    items = list_datasets()
    if dataset_id:
        info = next((it for it in items if it.get("id") == dataset_id), None)
    if info is None and yaml_param:
        yp = Path(yaml_param)
        if yp.is_file():
            info = next((it for it in items if Path(it["data_yaml"]).resolve() == yp.resolve()), None)
            if info is None:
                info = dataset_info_from_yaml(yp, source="dir")
    if info is None:
        raise ApiError(404, "数据集不存在")

    data_yaml = Path(info["data_yaml"])
    try:
        cfg = load_yaml_file(data_yaml)
    except Exception as exc:
        raise ApiError(400, f"无法解析数据集 yaml: {exc}")
    yaml_dir = data_yaml.parent

    train_img_dir = _resolve_split_dir(cfg, yaml_dir, "train")
    train_images = _list_image_files(train_img_dir)
    if train_images:
        images, img_dir, split_name = train_images, train_img_dir, "train"
    else:
        val_img_dir = _resolve_split_dir(cfg, yaml_dir, "val")
        val_images = _list_image_files(val_img_dir)
        if not val_images:
            raise ApiError(404, "数据集目录下未找到图片")
        images, img_dir, split_name = val_images, val_img_dir, "val"

    n = len(images)
    if n > limit:
        indices = sorted({(i * n) // limit for i in range(limit)})
    else:
        indices = list(range(n))

    try:
        from PIL import Image
    except ImportError as exc:
        raise ApiError(500, f"Pillow 不可用: {exc}")

    train_labels_dir = _labels_dir_for_images(train_img_dir, "train")
    labels_dir = _labels_dir_for_images(img_dir, split_name)
    if not labels_dir.is_dir():
        fallback_labels = yaml_dir / "labels" / split_name
        if fallback_labels.is_dir():
            labels_dir = fallback_labels

    classes = info.get("classes") or _extract_classes(cfg.get("names"))
    counter: Counter = Counter()
    if train_labels_dir.is_dir():
        try:
            label_files = sorted(train_labels_dir.glob("*.txt"))
        except OSError:
            label_files = []
        for lf in label_files:
            try:
                text = lf.read_text(encoding="utf-8", errors="ignore")
            except OSError:
                continue
            for line in text.splitlines():
                parts = line.strip().split()
                if not parts:
                    continue
                try:
                    cls_idx = int(float(parts[0]))
                except ValueError:
                    continue
                if 0 <= cls_idx < len(classes):
                    counter[classes[cls_idx]] += 1

    samples = []
    for idx in indices:
        img_path = images[idx]
        try:
            with Image.open(img_path) as im:
                if im.mode != "RGB":
                    im = im.convert("RGB")
                im.thumbnail((480, 480))
                width, height = im.size
                buf = io.BytesIO()
                im.save(buf, format="JPEG", quality=80)
                b64 = base64.b64encode(buf.getvalue()).decode("ascii")
        except Exception:
            continue

        try:
            rel = img_path.relative_to(img_dir)
        except ValueError:
            rel = Path(img_path.name)
        label_file = labels_dir / rel.with_suffix(".txt")
        if not label_file.is_file():
            alt = yaml_dir / "labels" / split_name / f"{img_path.stem}.txt"
            if alt.is_file():
                label_file = alt
        samples.append({
            "filename": img_path.name,
            "width": width,
            "height": height,
            "image_base64": b64,
            "labels": _parse_label_txt(label_file),
        })

    result = {
        "dataset_id": info["id"],
        "name": info["name"],
        "origin": info.get("origin", ""),
        "origin_desc": info.get("origin_desc", ""),
        "classes": classes,
        "class_counts": dict(counter),
        "sample_count_total": n,
        "samples": samples,
    }
    if info.get("extra_note") is not None:
        result["extra_note"] = info["extra_note"]
    return result


# ---------------------------------------------------------------------------
# Jobs & FIFO queue / orphan adoption
# ---------------------------------------------------------------------------

def _resolve_base_model(raw: str) -> str:
    raw = (raw or "").strip() or "yolo11n.pt"
    p = Path(raw)
    if p.is_absolute():
        if p.is_file():
            return str(p.resolve())
        raise ApiError(400, f"base_model 文件不存在: {raw}")
    if not BASE_MODEL_NAME_RE.fullmatch(raw):
        raise ApiError(400, f"非法的 base_model: {raw}")
    candidate = Path(WEIGHTS_DIR) / raw
    if candidate.is_file():
        return str(candidate.resolve())
    # Not local: pass model name as-is, Ultralytics downloads it in job_dir cwd
    return raw


def _validate_int_field(body: dict, key: str, default, lo: int, hi: int) -> int:
    val = body.get(key, default)
    if isinstance(val, bool):
        raise ApiError(400, f"{key} 必须是整数")
    try:
        if isinstance(val, float) and not val.is_integer():
            raise ValueError
        ival = int(val)
    except (TypeError, ValueError):
        raise ApiError(400, f"{key} 必须是整数")
    if ival < lo or ival > hi:
        raise ApiError(400, f"{key} 必须在 {lo}~{hi} 之间")
    return ival


def _validate_overrides(val) -> dict | None:
    if val is None:
        return None
    if not isinstance(val, dict):
        raise ApiError(400, "overrides 必须是对象")
    cleaned = {}
    for k, v in val.items():
        if not isinstance(k, str) or not OVERRIDE_KEY_RE.fullmatch(k):
            raise ApiError(400, f"非法的 override 参数名: {k!r}")
        if isinstance(v, bool):
            cleaned[k] = v
        elif isinstance(v, (int, float)):
            if isinstance(v, float) and not math.isfinite(v):
                raise ApiError(400, f"overrides.{k} 必须是有限数值")
            cleaned[k] = v
        elif isinstance(v, str):
            if len(v) > 200:
                raise ApiError(400, f"overrides.{k} 字符串长度不能超过 200")
            cleaned[k] = v
        elif isinstance(v, list):
            items = []
            for item in v:
                if isinstance(item, bool):
                    raise ApiError(400, f"overrides.{k} 列表元素只能是数字或字符串")
                if isinstance(item, (int, float)):
                    if isinstance(item, float) and not math.isfinite(item):
                        raise ApiError(400, f"overrides.{k} 列表元素必须是有限数值")
                    items.append(item)
                elif isinstance(item, str) and len(item) <= 200:
                    items.append(item)
                else:
                    raise ApiError(400, f"overrides.{k} 列表元素只能是数字或长度<=200的字符串")
            cleaned[k] = items
        else:
            raise ApiError(400, f"overrides.{k} 类型不合法（只允许 int/float/str/bool/list）")
    return cleaned


def _parse_results_csv(job_dir: Path):
    csv_path = job_dir / "run" / "results.csv"
    if not csv_path.is_file():
        return [], None
    try:
        with open(csv_path, "r", encoding="utf-8", errors="replace", newline="") as fh:
            reader = csv.reader(fh)
            rows = list(reader)
    except OSError:
        return [], None
    if not rows:
        return [], None
    header = [h.strip() for h in rows[0]]

    def num(rec: dict, key: str) -> float:
        try:
            return float(rec.get(key, "") or 0.0)
        except ValueError:
            return 0.0

    all_history = []
    map50s, map95s = [], []
    for vals in rows[1:]:
        if not vals or len(vals) < 2:
            continue
        rec = {header[i]: vals[i].strip() for i in range(min(len(header), len(vals)))}
        try:
            epoch = int(float(rec.get("epoch", "")))
            box_loss = num(rec, "train/box_loss")
            cls_loss = num(rec, "train/cls_loss")
            map50 = num(rec, "metrics/mAP50(B)")
            map5095 = num(rec, "metrics/mAP50-95(B)")
        except ValueError:
            continue
        all_history.append({
            "epoch": epoch,
            "box_loss": box_loss,
            "cls_loss": cls_loss,
            "map50": map50,
            "map5095": map5095,
        })
        map50s.append(map50)
        map95s.append(map5095)

    best_metrics = None
    if all_history:
        best_metrics = {"map50": round(max(map50s), 5), "map5095": round(max(map95s), 5)}
    return all_history[-100:], best_metrics


def _read_log_tail(job_dir: Path, max_bytes: int = 40960, max_lines: int = 60) -> str:
    log_path = job_dir / "train.log"
    if not log_path.is_file():
        return ""
    try:
        size = log_path.stat().st_size
        with open(log_path, "rb") as fh:
            if size > max_bytes:
                fh.seek(size - max_bytes)
            raw = fh.read(max_bytes)
    except OSError:
        return ""
    text = raw.decode("utf-8", errors="replace")
    text = ANSI_RE.sub("", text)
    lines = [ln.strip() for ln in re.split(r"[\r\n]+", text) if ln.strip()]
    return "\n".join(lines[-max_lines:])


def _queue_positions(entries: list[tuple[Path, dict]]) -> dict[str, int]:
    queued = []
    for job_dir, meta in entries:
        if meta.get("status") == "queued":
            jid = str(meta.get("job_id") or job_dir.name)
            queued.append((str(meta.get("created_at") or ""), jid))
    queued.sort()
    return {jid: idx + 1 for idx, (_, jid) in enumerate(queued)}


def _queue_position_for(job_id: str, status: str) -> int:
    if status != "queued":
        return 0
    entries = _iter_job_entries()
    return _queue_positions(entries).get(job_id, 1)


def job_summary(job_dir: Path, meta: dict, parsed_csv=None, queue_position: int | None = None) -> dict:
    _, csv_best = parsed_csv if parsed_csv is not None else _parse_results_csv(job_dir)
    progress = read_json_retry(job_dir / "progress.json", retries=1, default=None)
    if not isinstance(progress, dict):
        progress = None

    status = meta.get("status") or "unknown"
    if queue_position is None:
        queue_position = _queue_position_for(str(meta.get("job_id") or job_dir.name), status)
    elif status != "queued":
        queue_position = 0

    best_metrics = meta.get("best_metrics") or csv_best
    best_pt_path = job_dir / "run" / "weights" / "best.pt"
    best_pt = meta.get("best_pt") or (str(best_pt_path) if best_pt_path.exists() else "")
    params = meta.get("params") or {}
    labels = meta.get("labels") or []
    if not labels and params.get("data_yaml"):
        try:
            dy = Path(str(params["data_yaml"]))
            if dy.is_file():
                labels = _extract_classes(load_yaml_file(dy).get("names"))
        except Exception:
            labels = []
    return {
        "job_id": meta.get("job_id") or job_dir.name,
        "name": meta.get("name") or meta.get("job_id") or job_dir.name,
        "status": status,
        "created_at": meta.get("created_at") or "",
        "started_at": meta.get("started_at") or "",
        "finished_at": meta.get("finished_at") or "",
        "error": meta.get("error") or "",
        "params": params,
        "label_mapping": meta.get("label_mapping") or {},
        "labels": labels,
        "queue_position": queue_position,
        "progress": progress,
        "best_metrics": best_metrics,
        "best_pt": best_pt,
        "onnx_path": meta.get("onnx_path") or "",
        "published_model_id": meta.get("published_model_id") or "",
    }


def job_detail(job_dir: Path, meta: dict, queue_position: int | None = None) -> dict:
    parsed_csv = _parse_results_csv(job_dir)
    detail = job_summary(job_dir, meta, parsed_csv=parsed_csv, queue_position=queue_position)
    detail["history"] = parsed_csv[0]
    detail["log_tail"] = _read_log_tail(job_dir)
    detail["overrides"] = (meta.get("params") or {}).get("overrides") or {}
    return detail


def list_jobs() -> list[dict]:
    entries = _iter_job_entries()
    positions = _queue_positions(entries)
    summaries = []
    for job_dir, meta in entries:
        meta = _reconcile_meta(job_dir, meta)
        jid = str(meta.get("job_id") or job_dir.name)
        summaries.append(job_summary(job_dir, meta, queue_position=positions.get(jid, 0)))
    summaries.sort(key=lambda s: s.get("created_at") or "", reverse=True)
    return summaries


def _start_job(job_dir: Path, meta: dict) -> bool:
    """Launch train_runner.py for a queued job. Caller holds _LOCK."""
    global _active_job_id
    fresh = _read_meta(job_dir)
    if fresh is None or fresh.get("status") != "queued":
        return False
    job_id = str(fresh.get("job_id") or job_dir.name)
    if str(fresh.get("params", {}).get("device") or "").lower() == "mps" and _bridge_url():
        code, out = _bridge_post("/start", {"job_id": job_id, "job_dir": str(job_dir.resolve())}, timeout=15.0)
        if code != 200:
            if code == 503 or code >= 500 or "已有训练任务" not in str(out.get("error", "")):
                _update_meta(job_dir, {"status": "failed", "error": f"启动宿主机 MPS 训练失败: {out.get('error', code)}", "finished_at": utc_now_iso()})
            return False
        _BRIDGE_JOBS.add(job_id)
        _active_job_id = job_id
        _update_meta(job_dir, {"bridge": True})
        return True
    try:
        with open(job_dir / "train.log", "ab", buffering=0) as log_fh:
            proc = subprocess.Popen(
                [str(TRAINING_PYTHON), "-u", str(TRAINING_RUNNER_PATH), str(job_dir.resolve())],
                cwd=str(job_dir.resolve()),
                stdout=log_fh,
                stderr=subprocess.STDOUT,
                start_new_session=True,
            )
    except Exception as exc:
        _update_meta(job_dir, {"status": "failed", "error": f"启动训练进程失败: {exc}", "finished_at": utc_now_iso()})
        return False

    _PROCS[job_id] = proc
    _active_job_id = job_id
    latest = _read_meta(job_dir) or fresh
    latest["pid"] = proc.pid
    atomic_write_json(job_dir / "job.json", latest)
    return True


def _reconcile_running_and_adoptions() -> None:
    """Inside _dispatch_once (caller holds _LOCK): update _PROCS/_adopted_pids/_active_job_id."""
    global _active_job_id

    for jid in list(_PROCS.keys()):
        proc = _PROCS[jid]
        job_dir = Path(JOBS_DIR) / jid
        meta = _read_meta(job_dir)
        if meta is None or meta.get("status") in TERMINAL_STATUSES:
            proc.poll()
            _PROCS.pop(jid, None)
            continue
        if proc.poll() is not None:
            _PROCS.pop(jid, None)
            _finalize_exited_job(job_dir, meta)

    for jid, pid in list(_adopted_pids.items()):
        job_dir = Path(JOBS_DIR) / jid
        meta = _read_meta(job_dir)
        if meta is None or meta.get("status") in TERMINAL_STATUSES:
            _adopted_pids.pop(jid, None)
            continue
        if not _pid_alive(pid):
            _adopted_pids.pop(jid, None)
            _finalize_exited_job(job_dir, meta)

    for job_dir, meta in _iter_job_entries():
        status = meta.get("status")
        if status != "running":
            continue
        jid = str(meta.get("job_id") or job_dir.name)
        if meta.get("bridge") or jid in _BRIDGE_JOBS:
            if _bridge_running(jid):
                _BRIDGE_JOBS.add(jid)
                if _active_job_id is None:
                    _active_job_id = jid
            else:
                _BRIDGE_JOBS.discard(jid)
                _finalize_exited_job(job_dir, meta)
            continue
        if jid in _PROCS or jid in _adopted_pids:
            continue
        pid = meta.get("pid")
        if isinstance(pid, int) and pid > 0 and _pid_alive(pid):
            _adopted_pids[jid] = pid
            if _active_job_id is None:
                _active_job_id = jid
        else:
            _finalize_exited_job(job_dir, meta)

    for jid in list(_BRIDGE_JOBS):
        job_dir = Path(JOBS_DIR) / jid
        meta = _read_meta(job_dir)
        if meta is None or meta.get("status") in TERMINAL_STATUSES or not _bridge_running(jid):
            _BRIDGE_JOBS.discard(jid)
    live_owned = {jid for jid, p in _PROCS.items() if p.poll() is None}
    if _active_job_id not in live_owned and _active_job_id not in _adopted_pids:
        _active_job_id = next(iter(sorted(live_owned)), None) or (sorted(_adopted_pids)[0] if _adopted_pids else None)


def _dispatch_once() -> None:
    """Reconcile active/adopted processes and start the earliest queued job if idle."""
    with _LOCK:
        _reconcile_running_and_adoptions()
        if _adopted_pids:
            return
        if any(p.poll() is None for p in _PROCS.values()):
            return
        if _BRIDGE_JOBS or (_bridge_url() and _bridge_health().get("running")):
            return

        queued = []
        for job_dir, meta in _iter_job_entries():
            if meta.get("status") == "queued":
                jid = str(meta.get("job_id") or job_dir.name)
                queued.append((str(meta.get("created_at") or ""), jid, job_dir, meta))
        if not queued:
            _active_job_id = None
            return
        queued.sort(key=lambda item: (item[0], item[1]))
        _, _, job_dir, meta = queued[0]
        _start_job(job_dir, meta)


def _dispatcher_loop() -> None:
    while True:
        try:
            _dispatch_once()
        except Exception:
            pass
        time.sleep(1.2)


def start_dispatcher() -> threading.Thread:
    global _dispatcher_thread
    with _DISPATCHER_GUARD:
        if _dispatcher_thread is not None and _dispatcher_thread.is_alive():
            return _dispatcher_thread
        _dispatcher_thread = threading.Thread(target=_dispatcher_loop, name="training-dispatcher", daemon=True)
        _dispatcher_thread.start()
        return _dispatcher_thread


def create_job(body: dict) -> dict:
    if not isinstance(body, dict):
        raise ApiError(400, "请求体必须是 JSON 对象")

    data_yaml_raw = str(body.get("data_yaml") or "").strip()
    if not data_yaml_raw or not Path(data_yaml_raw).is_file():
        raise ApiError(400, f"data_yaml 文件不存在: {data_yaml_raw}")
    data_yaml = str(Path(data_yaml_raw).resolve())

    base_model = _resolve_base_model(str(body.get("base_model") or ""))
    epochs = _validate_int_field(body, "epochs", 12, 1, 300)
    imgsz = _validate_int_field(body, "imgsz", 640, 32, 2048)
    batch = _validate_int_field(body, "batch", 32, 1, 256)
    patience = _validate_int_field(body, "patience", 5, 0, 300)
    device = str(body.get("device") or "").strip().lower()
    mps_ok, default_dev = _mps_info()
    if not device:
        device = default_dev
    mps_bridge_ok = bool(_bridge_url() and _bridge_health().get("mps"))
    if device == "mps" and not mps_ok and not mps_bridge_ok:
        device = "cpu"
    elif device.startswith("cuda"):
        try:
            import torch
            if not torch.cuda.is_available():
                device = "cpu"
        except Exception:
            device = "cpu"
    name = str(body.get("name") or "YOLO 微调任务")
    label_mapping = body.get("label_mapping") or {}
    if not isinstance(label_mapping, dict):
        raise ApiError(400, "label_mapping 必须是对象")
    overrides = _validate_overrides(body.get("overrides"))

    params = {
        "base_model": base_model,
        "data_yaml": data_yaml,
        "epochs": epochs,
        "imgsz": imgsz,
        "batch": batch,
        "patience": patience,
        "device": device,
    }
    if body.get("lr0") is not None and body.get("lr0") != "":
        try:
            params["lr0"] = float(body["lr0"])
        except (TypeError, ValueError):
            raise ApiError(400, "lr0 必须是数字")

    for extra_key in ("warmup_epochs", "scale", "mosaic", "close_mosaic", "erasing"):
        val = body.get(extra_key)
        if val is not None and val != "":
            try:
                params[extra_key] = float(val) if extra_key != "close_mosaic" else int(val)
            except (TypeError, ValueError):
                raise ApiError(400, f"{extra_key} 必须是数字")

    if overrides is not None:
        params["overrides"] = overrides

    initial_labels: list[str] = []
    try:
        cfg = load_yaml_file(Path(data_yaml))
        initial_labels = _extract_classes(cfg.get("names"))
    except Exception:
        initial_labels = []

    job_id = str(body.get("job_id") or "").strip()
    if not job_id:
        job_id = f"ft-{time.strftime('%Y%m%d-%H%M%S')}-{uuid.uuid4().hex[:6]}"
    if not SAFE_NAME_RE.fullmatch(job_id) or ".." in job_id:
        raise ApiError(400, "job_id 只能包含字母、数字、点、下划线或短横线")

    with _LOCK:
        job_dir = Path(JOBS_DIR) / job_id
        meta_path = job_dir / "job.json"
        if meta_path.exists():
            raise ApiError(409, f"job_id 已存在: {job_id}")
        job_dir.mkdir(parents=True, exist_ok=True)

        meta = {
            "job_id": job_id,
            "name": name,
            "status": "queued",
            "created_at": utc_now_iso(),
            "params": params,
            "label_mapping": label_mapping,
            "labels": initial_labels,
        }
        atomic_write_json(meta_path, meta)

    return job_detail(job_dir, meta, queue_position=_queue_position_for(job_id, "queued"))


def stop_job(job_id: str) -> dict:
    global _active_job_id
    job_dir = _job_dir(job_id)
    meta = _read_meta(job_dir)
    if meta is None:
        raise ApiError(404, "任务不存在")

    with _LOCK:
        meta = _read_meta(job_dir) or meta
        proc = _PROCS.get(job_id)
        adopted_pid = _adopted_pids.get(job_id)
        if meta.get("bridge") or job_id in _BRIDGE_JOBS:
            updated = _update_meta(job_dir, {"status": "stopped", "finished_at": utc_now_iso()})
            _BRIDGE_JOBS.discard(job_id)
            if _active_job_id == job_id:
                _active_job_id = None
            _bridge_post("/stop", {"job_id": job_id}, timeout=15.0)
            return job_detail(job_dir, updated, queue_position=0)

        if meta.get("status") == "queued":
            updated = _update_meta(job_dir, {"status": "stopped", "finished_at": utc_now_iso()})
            _PROCS.pop(job_id, None)
            _adopted_pids.pop(job_id, None)
            if _active_job_id == job_id:
                _active_job_id = None
            return job_detail(job_dir, updated, queue_position=0)

        pid = proc.pid if proc is not None else (adopted_pid if adopted_pid is not None else meta.get("pid"))
        updated = _update_meta(job_dir, {"status": "stopped", "finished_at": utc_now_iso()})

    if isinstance(pid, int) and pid > 0 and _pid_alive(pid):
        try:
            os.killpg(os.getpgid(pid), signal.SIGTERM)
        except (ProcessLookupError, PermissionError):
            pass
        deadline = time.time() + 5.0
        while time.time() < deadline:
            alive = (proc.poll() is None) if proc is not None else _pid_alive(pid)
            if not alive:
                break
            time.sleep(0.1)
        else:
            try:
                os.killpg(os.getpgid(pid), signal.SIGKILL)
            except (ProcessLookupError, PermissionError):
                pass
        if proc is not None:
            try:
                proc.wait(timeout=2)
            except Exception:
                pass

    with _LOCK:
        _PROCS.pop(job_id, None)
        _adopted_pids.pop(job_id, None)
        if _active_job_id == job_id:
            _active_job_id = None
    updated = _update_meta(job_dir, {
        "status": "stopped",
        "finished_at": updated.get("finished_at") or utc_now_iso(),
    })
    return job_detail(job_dir, updated, queue_position=0)


def _mps_info() -> tuple[bool, str]:
    global _MPS_CACHE
    if _MPS_CACHE is None:
        mps = False
        try:
            import torch

            mps = bool(torch.backends.mps.is_available())
        except Exception:
            mps = False
        _MPS_CACHE = (mps, "mps" if mps else "cpu")
    return _MPS_CACHE


def _base_models() -> list[dict]:
    weights = Path(WEIGHTS_DIR)
    models: list[dict] = []
    seen_names = set()
    for fname, label in STANDARD_BASE_MODELS:
        p = weights / fname
        models.append({
            "id": fname,
            "name": fname,
            "label": label,
            "path": str(p.resolve()) if p.is_file() else fname,
        })
        seen_names.add(fname)

    if weights.is_dir():
        for p in sorted(weights.glob("*.pt")):
            if p.is_file() and p.name not in seen_names:
                seen_names.add(p.name)
                models.append({"id": p.name, "name": p.name, "label": p.name, "path": str(p.resolve())})

    job_weights = []
    for job_dir, meta in _iter_job_entries():
        best_pt = job_dir / "run" / "weights" / "best.pt"
        if best_pt.is_file():
            job_weights.append((str(meta.get("created_at") or ""), job_dir, meta, best_pt))
    job_weights.sort(key=lambda x: (x[0], x[1].name), reverse=True)
    for _, job_dir, meta, best_pt in job_weights:
        job_id = str(meta.get("job_id") or job_dir.name)
        title = str(meta.get("name") or job_id)
        models.append({
            "id": f"{job_id}:best.pt",
            "name": f"{title} · best.pt",
            "label": f"微调权重：{title}",
            "path": str(best_pt.resolve()),
        })
    return models


def health_info() -> dict:
    mps, device = _mps_info()
    running = sum(1 for s in list_jobs() if s.get("status") == "running")
    bh = _bridge_health()
    host_mps = bool(bh.get("mps"))
    return {
        "status": "ok",
        "mps": mps,
        "device": device,
        "running": running,
        "host_mps_available": host_mps,
        "bridge_url": _bridge_url(),
        "base_models": _base_models(),
    }


# ---------------------------------------------------------------------------
# Publish
# ---------------------------------------------------------------------------

def _names_to_labels(names) -> list[str]:
    if isinstance(names, dict):
        def sort_key(k):
            s = str(k)
            return (0, int(s)) if s.lstrip("-").isdigit() else (1, s)

        return [str(names[k]) for k in sorted(names.keys(), key=sort_key)]
    if isinstance(names, (list, tuple)):
        return [str(n) for n in names]
    return []


def _export_onnx_and_labels(job_dir: Path, best_pt: Path, onnx_target: Path, imgsz: int) -> list[str]:
    with _EXPORT_LOCK:
        prev_cwd = os.getcwd()
        try:
            os.chdir(str(job_dir.resolve()))
            from ultralytics import YOLO

            model = YOLO(str(best_pt))
            labels = _names_to_labels(getattr(model, "names", []))
            reuse = onnx_target.exists() and onnx_target.stat().st_mtime >= best_pt.stat().st_mtime
            if not reuse:
                try:
                    exported = model.export(format="onnx", imgsz=imgsz, simplify=True, opset=17)
                except Exception:
                    LOGGER_WARNING = "onnxsim simplify unavailable; retrying ONNX export with simplify=False"
                    exported = model.export(format="onnx", imgsz=imgsz, simplify=False, opset=17)
                candidates = []
                if exported and str(exported).endswith(".onnx"):
                    candidates.append(Path(str(exported)))
                candidates.extend([best_pt.with_suffix(".onnx"), job_dir / "best.onnx", Path("best.onnx")])
                src = next((p for p in candidates if p.exists()), None)
                if src is None:
                    raise RuntimeError("ONNX 导出完成但未找到生成的 .onnx 文件")
                onnx_target.parent.mkdir(parents=True, exist_ok=True)
                os.replace(str(src), str(onnx_target.resolve()))
            return labels
        finally:
            os.chdir(prev_cwd)


def update_manifest(manifest_path: Path, entry: dict) -> None:
    with _MANIFEST_LOCK:
        manifest_path.parent.mkdir(parents=True, exist_ok=True)
        if manifest_path.exists():
            data = read_json_retry(manifest_path, retries=3, delay=0.05, default=None)
            if not isinstance(data, dict):
                raise RuntimeError("无法解析 models.json manifest")
        else:
            data = {"models": []}
        models = data.get("models")
        if not isinstance(models, list):
            models = []
        model_id = entry["model_id"]
        models = [m for m in models if not (isinstance(m, dict) and m.get("model_id") == model_id)]
        models.append(entry)
        data["models"] = models
        atomic_write_json(manifest_path, data)


def publish_job(job_id: str, body: dict) -> dict:
    if not isinstance(body, dict):
        raise ApiError(400, "请求体必须是 JSON 对象")
    model_id = str(body.get("model_id") or "").strip()
    if not model_id:
        raise ApiError(400, "model_id 不能为空")
    imgsz = _validate_int_field(body, "imgsz", 640, 32, 2048)

    job_dir = _job_dir(job_id)
    meta = _read_meta(job_dir)
    if meta is None:
        raise ApiError(404, "任务不存在")
    best_pt = job_dir / "run" / "weights" / "best.pt"
    if not best_pt.is_file():
        raise ApiError(400, "该任务尚未生成 best.pt 权重")

    onnx_target = (job_dir / "weights" / f"model_{model_id}_{imgsz}.onnx").resolve()
    labels = _export_onnx_and_labels(job_dir, best_pt.resolve(), onnx_target, imgsz)
    if not labels and meta.get("labels"):
        labels = list(meta["labels"])

    manifest_entry = {
        "model_id": model_id,
        "version": "ft-" + time.strftime("%Y%m%d-%H%M%S"),
        "path": str(onnx_target),
        "labels": labels,
        "input_width": imgsz,
        "input_height": imgsz,
        "providers": ["CoreMLExecutionProvider", "CPUExecutionProvider"],
        "strict_providers": False,
        "max_concurrency": 2,
    }
    update_manifest(Path(MANIFEST_PATH), manifest_entry)

    with _LOCK:
        fresh = _read_meta(job_dir) or meta
        fresh["onnx_path"] = str(onnx_target)
        fresh["published_model_id"] = model_id
        fresh["published"] = True
        if body.get("name") is not None and body.get("name") != "":
            fresh["name"] = body["name"]
        atomic_write_json(job_dir / "job.json", fresh)

    return {
        "model_id": model_id,
        "onnx_path": str(onnx_target),
        "labels": labels,
        "label_mapping": meta.get("label_mapping") or {},
    }


# ---------------------------------------------------------------------------
# Stream pre-labeling, ONNX export for eval, and benchmark
# ---------------------------------------------------------------------------

def _get_onnx_session(onnx_path: str):
    key = str(Path(onnx_path).resolve())
    with _ONNX_SESSIONS_LOCK:
        sess = _ONNX_SESSIONS.get(key)
        if sess is None:
            import onnxruntime as ort

            sess = ort.InferenceSession(key, providers=["CPUExecutionProvider"])
            _ONNX_SESSIONS[key] = sess
        return sess


def _read_manifest_models() -> list[dict]:
    data = read_json_retry(Path(MANIFEST_PATH), retries=2, default={"models": []})
    if isinstance(data, dict) and isinstance(data.get("models"), list):
        return [m for m in data["models"] if isinstance(m, dict)]
    return []


def _resolve_onnx_and_labels(body: dict, require_labels: bool = True) -> tuple[str, list[str], dict]:
    model_id = str(body.get("model_id") or "").strip()
    model_onnx = str(body.get("model_onnx") or "").strip()
    if not model_onnx and not model_id:
        raise ApiError(400, "请提供 model_onnx 或 model_id")

    models = _read_manifest_models()
    entry = None
    if model_id:
        for m in models:
            aliases = m.get("aliases") if isinstance(m.get("aliases"), list) else []
            if str(m.get("model_id") or "") == model_id or model_id in aliases:
                entry = m
                break
    if entry is None and model_onnx:
        for m in models:
            if m.get("path") == model_onnx:
                entry = m
                break

    onnx_path = model_onnx or (str(entry.get("path")) if entry and entry.get("path") else "")
    if model_id and not model_onnx and entry is None:
        raise ApiError(400, f"manifest 中未找到模型: {model_id}")
    if not onnx_path or not Path(onnx_path).is_file():
        raise ApiError(400, f"模型 ONNX 文件不存在: {onnx_path or '(空)'}")

    labels = body.get("model_labels")
    if not (isinstance(labels, list) and labels):
        labels = entry.get("labels") if entry else None
    if labels is None:
        labels = []
    if require_labels and (not isinstance(labels, list) or not labels or not all(isinstance(x, str) and x for x in labels)):
        raise ApiError(400, "未找到模型 labels，请指定 model_labels 或含 labels 的 model_id")
    return str(Path(onnx_path).resolve()), [str(x) for x in labels], (entry or {})


def predict_frame_labels(bgr_frame, session, model_labels, target_labels, min_conf: float = 0.45, imgsz: int = 640) -> list[dict]:
    """Run YOLO ONNX postprocess on one BGR frame and map English class names to target indices."""
    dets = benchmark_util.run_onnx_detections(
        session, bgr_frame, imgsz=imgsz, model_labels=model_labels, min_conf=min_conf, nms_iou=0.45
    )
    orig_h, orig_w = bgr_frame.shape[:2]
    target_map = {name: idx for idx, name in enumerate(target_labels)}
    out = []
    for x1, y1, x2, y2, score, mci in dets:
        if mci < 0 or mci >= len(model_labels):
            continue
        en = model_labels[mci]
        tcls = target_map.get(en)
        if tcls is None:
            continue
        w = (x2 - x1) / float(orig_w)
        h = (y2 - y1) / float(orig_h)
        if w <= 0.002 or h <= 0.002:
            continue
        cx = ((x1 + x2) / 2.0) / float(orig_w)
        cy = ((y1 + y2) / 2.0) / float(orig_h)
        cx = min(1.0, max(0.0, cx))
        cy = min(1.0, max(0.0, cy))
        w = min(1.0, max(0.0, w))
        h = min(1.0, max(0.0, h))
        out.append({
            "cls": int(tcls),
            "cx": round(cx, 6),
            "cy": round(cy, 6),
            "w": round(w, 6),
            "h": round(h, 6),
        })
    return out


def _can_fill_queue(pos_count: int, neg_count: int, target_count: int) -> bool:
    cur_pos = min(pos_count, target_count)
    cur_neg = min(neg_count, math.floor(cur_pos * 3.0 / 7.0 + 1e-9))
    return cur_pos + cur_neg >= target_count


def samples_from_stream(body: dict) -> dict:
    if not isinstance(body, dict):
        raise ApiError(400, "请求体必须是 JSON 对象")
    source_url = str(body.get("source_url") or "").strip()
    if not source_url:
        raise ApiError(400, "source_url 不能为空")

    target_labels = body.get("target_labels")
    if not isinstance(target_labels, list) or not target_labels or not all(isinstance(t, str) and t for t in target_labels):
        raise ApiError(400, "target_labels 必须是非空字符串数组")

    count = _validate_int_field(body, "count", 60, 1, 500)
    try:
        interval_sec = float(body.get("interval_sec", 2.0))
    except (TypeError, ValueError):
        raise ApiError(400, "interval_sec 必须是数字")
    if not math.isfinite(interval_sec) or interval_sec < 0:
        raise ApiError(400, "interval_sec 必须 >= 0")
    try:
        min_conf = float(body.get("min_conf", 0.45))
    except (TypeError, ValueError):
        raise ApiError(400, "min_conf 必须是数字")

    default_max_dur = min(600.0, max(30.0, count * interval_sec * 3.0))
    try:
        max_duration_sec = float(body.get("max_duration_sec", default_max_dur))
    except (TypeError, ValueError):
        max_duration_sec = default_max_dur
    max_duration_sec = max(1.0, max_duration_sec)

    onnx_path, model_labels, _ = _resolve_onnx_and_labels(body, require_labels=True)

    import cv2

    cap = cv2.VideoCapture(source_url)
    if not cap.isOpened():
        cap.release()
        raise ApiError(400, f"无法打开视频流: {source_url}")

    start = time.monotonic()
    frames_read = 0
    pos_items: list[dict] = []
    neg_items: list[dict] = []
    try:
        session = _get_onnx_session(onnx_path)
        fps = cap.get(cv2.CAP_PROP_FPS)
        if 1.0 <= fps <= 120.0:
            step = max(1, int(round(fps * interval_sec)))
        else:
            step = 1

        eof = False
        while not eof and (time.monotonic() - start) < max_duration_sec:
            if _can_fill_queue(len(pos_items), len(neg_items), count):
                break

            # Grab (skip decode) intermediate frames, then decode one sample frame
            skip_n = max(0, step - 1)
            for _ in range(skip_n):
                if not cap.grab():
                    eof = True
                    break
                frames_read += 1
            if eof and skip_n > 0:
                break

            ret, frame = cap.read()
            if not ret or frame is None:
                break
            frames_read += 1

            try:
                lbls = predict_frame_labels(frame, session, model_labels, target_labels, min_conf=min_conf, imgsz=benchmark_effective_imgsz(session, 640))
            except ValueError as exc:
                raise ApiError(400, f"模型输出与 labels 不匹配: {exc}")

            # Bound buffered negatives in memory; final merge enforces <=30% ratio
            if not lbls and len(neg_items) >= count:
                continue
            ok_enc, buf = cv2.imencode(".jpg", frame, [int(cv2.IMWRITE_JPEG_QUALITY), 88])
            if not ok_enc:
                continue
            item = {
                "file_ext": "jpg",
                "image_base64": base64.b64encode(buf.tobytes()).decode("ascii"),
                "labels": lbls,
            }
            if lbls:
                pos_items.append(item)
            else:
                neg_items.append(item)
    finally:
        cap.release()

    take_pos = min(len(pos_items), count)
    max_neg_ratio = math.floor(take_pos * 0.3 / 0.7 + 1e-9)
    take_neg = min(len(neg_items), max_neg_ratio, max(0, count - take_pos))

    samples = pos_items[:take_pos] + neg_items[:take_neg]
    n_neg_final = take_neg
    n_total_final = len(samples)
    return {
        "samples": samples,
        "captured_count": n_total_final,
        "source_url": source_url,
        "model_onnx": onnx_path,
        "note": f"共从源读取 {frames_read} 帧，保留 {n_total_final} 张预标注样本（其中负样本背景帧 {n_neg_final} 张）",
    }


def export_job_onnx(job_id: str, body: dict | None) -> dict:
    body = body if isinstance(body, dict) else {}
    job_dir = _job_dir(job_id)
    meta = _read_meta(job_dir)
    if meta is None:
        raise ApiError(404, "任务不存在")
    best_pt = job_dir / "run" / "weights" / "best.pt"
    if not best_pt.is_file():
        raise ApiError(400, "该任务尚未生成 best.pt 权重")

    imgsz = _validate_int_field(body, "imgsz", 640, 32, 2048)
    eval_target = (job_dir / "weights" / f"eval_{int(best_pt.stat().st_mtime)}.onnx").resolve()
    labels = _export_onnx_and_labels(job_dir, best_pt.resolve(), eval_target, imgsz)
    return {"onnx_path": str(eval_target), "labels": labels}


def _collect_val_image_files(cfg: dict, yaml_dir: Path) -> tuple[list[Path], Path]:
    value = cfg.get("val")
    items = value if isinstance(value, list) else ([value] if value else [])
    root = cfg.get("path")
    root_path = Path(str(root)) if root else yaml_dir
    if not root_path.is_absolute():
        root_path = yaml_dir / root_path

    candidates = []
    for item in items:
        if item:
            p = Path(str(item))
            candidates.extend([p] if p.is_absolute() else [root_path / p, yaml_dir / p])
    candidates.extend([yaml_dir / "val", yaml_dir / "images" / "val"])

    for cand in candidates:
        imgs = _list_image_files(cand)
        if imgs:
            return imgs, _labels_dir_for_images(cand, "val")
    raise ApiError(400, "验证集目录下未找到图片")


def _read_gt_normalized(txt_path: Path, num_classes: int):
    import numpy as np

    boxes, classes = [], []
    for lb in _parse_label_txt(txt_path):
        cls = int(lb["cls"])
        cx, cy, w, h = lb["cx"], lb["cy"], lb["w"], lb["h"]
        if cls < 0 or cls >= num_classes or w <= 0 or h <= 0:
            continue
        x1 = min(1.0, max(0.0, cx - w / 2.0))
        y1 = min(1.0, max(0.0, cy - h / 2.0))
        x2 = min(1.0, max(0.0, cx + w / 2.0))
        y2 = min(1.0, max(0.0, cy + h / 2.0))
        if x2 <= x1 or y2 <= y1:
            continue
        boxes.append([x1, y1, x2, y2])
        classes.append(cls)
    return np.asarray(boxes, dtype=np.float64).reshape(-1, 4), np.asarray(classes, dtype=np.int64).reshape(-1)


def benchmark_onnx(body: dict) -> dict:
    if not isinstance(body, dict):
        raise ApiError(400, "请求体必须是 JSON 对象")
    data_yaml_raw = str(body.get("data_yaml") or "").strip()
    if not data_yaml_raw or not Path(data_yaml_raw).is_file():
        raise ApiError(400, f"data_yaml 文件不存在: {data_yaml_raw}")
    target_labels = body.get("target_labels")
    if not isinstance(target_labels, list) or not target_labels or not all(isinstance(t, str) and t for t in target_labels):
        raise ApiError(400, "target_labels 必须是非空字符串数组")

    try:
        min_conf = float(body.get("min_conf", 0.2))
        eval_threshold = float(body.get("eval_threshold", 0.3))
    except (TypeError, ValueError):
        raise ApiError(400, "min_conf / eval_threshold 必须是数字")
    max_images = _validate_int_field(body, "max_images", 100, 1, 10000)

    onnx_path, model_labels, _ = _resolve_onnx_and_labels(body, require_labels=True)
    session = _get_onnx_session(onnx_path)

    import cv2
    import numpy as np

    data_yaml = Path(data_yaml_raw).resolve()
    cfg = load_yaml_file(data_yaml)
    val_images, val_labels_dir = _collect_val_image_files(cfg, data_yaml.parent)
    n = len(val_images)
    if n > max_images:
        indices = sorted({(i * n) // max_images for i in range(max_images)})
    else:
        indices = list(range(n))

    target_map = {name: idx for idx, name in enumerate(target_labels)}
    gt_per_img, pred_per_img = [], []
    ignored_model_labels = set()
    evaluated = 0

    for idx in indices:
        img_path = val_images[idx]
        bgr = cv2.imread(str(img_path))
        if bgr is None:
            continue
        orig_h, orig_w = bgr.shape[:2]

        label_file = val_labels_dir / f"{img_path.stem}.txt"
        gt_b, gt_c = _read_gt_normalized(label_file, len(target_labels))

        dets = benchmark_util.run_onnx_detections(
            session, bgr, imgsz=640, model_labels=model_labels, min_conf=min_conf, nms_iou=0.45
        )
        p_boxes, p_scores, p_cls = [], [], []
        for x1, y1, x2, y2, score, mci in dets:
            if mci < 0 or mci >= len(model_labels):
                continue
            en = model_labels[mci]
            tcls = target_map.get(en)
            if tcls is None:
                ignored_model_labels.add(en)
                continue
            nx1 = min(1.0, max(0.0, x1 / orig_w))
            ny1 = min(1.0, max(0.0, y1 / orig_h))
            nx2 = min(1.0, max(0.0, x2 / orig_w))
            ny2 = min(1.0, max(0.0, y2 / orig_h))
            if nx2 <= nx1 or ny2 <= ny1:
                continue
            p_boxes.append([nx1, ny1, nx2, ny2])
            p_scores.append(float(score))
            p_cls.append(tcls)

        gt_per_img.append((gt_b, gt_c))
        pred_per_img.append((
            np.asarray(p_boxes, dtype=np.float64).reshape(-1, 4),
            np.asarray(p_scores, dtype=np.float64).reshape(-1),
            np.asarray(p_cls, dtype=np.int64).reshape(-1),
        ))
        evaluated += 1

    if evaluated == 0:
        raise ApiError(400, "验证集图片读取失败，未能评测任何图片")

    map50, map5095, per_class = compute_map_at_ious(gt_per_img, pred_per_img, len(target_labels))
    prec, rec = benchmark_util.compute_precision_recall(
        gt_per_img, pred_per_img, len(target_labels), score_threshold=eval_threshold, iou_threshold=0.5
    )
    per_class_named = {}
    for k, v in per_class.items():
        ki = int(k)
        key = target_labels[ki] if 0 <= ki < len(target_labels) else str(k)
        per_class_named[key] = round(float(v), 5)

    labels_matched = [t for t in target_labels if t in model_labels]
    result = {
        "map50": round(float(map50), 5),
        "map5095": round(float(map5095), 5),
        "precision": round(float(prec), 5),
        "recall": round(float(rec), 5),
        "per_class_ap50": per_class_named,
        "evaluated_images": evaluated,
        "labels_matched": labels_matched,
    }
    warnings = []
    if ignored_model_labels:
        warnings.append(f"模型部分检出类别不在 target_labels 中已忽略: {', '.join(sorted(ignored_model_labels))}")
    unmatched_target = [t for t in target_labels if t not in model_labels]
    if unmatched_target:
        warnings.append(f"目标类别在模型 labels 中不存在（无法检出该类）: {', '.join(unmatched_target)}")
    if warnings:
        result["warnings"] = warnings
    return result


# ---------------------------------------------------------------------------
# HTTP server
# ---------------------------------------------------------------------------

class TrainingHTTPServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True


class TrainingHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "TrainingWorker/1.0"

    def handle_one_request(self) -> None:
        # Handler instances are reused across keep-alive requests on one connection.
        # Never carry a cached request body into the next request.
        self.__dict__.pop("_raw_body", None)
        super().handle_one_request()

    def _send_json(self, status: int, payload) -> None:
        try:
            body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            if status >= 400:
                self.close_connection = True
                self.send_header("Connection", "close")
            self.send_header("Access-Control-Allow-Origin", "*")
            self.send_header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
            self.send_header("Access-Control-Allow-Headers", "Content-Type, Authorization")
            self.end_headers()
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError, OSError):
            pass

    def _read_body(self) -> bytes:
        if hasattr(self, "_raw_body"):
            return self._raw_body
        length_raw = self.headers.get("Content-Length")
        if not length_raw:
            self._raw_body = b""
            return self._raw_body
        try:
            length = int(length_raw)
        except ValueError:
            raise ApiError(400, "无效的 Content-Length")
        if length < 0:
            raise ApiError(400, "无效的 Content-Length")
        self._raw_body = self.rfile.read(length) if length > 0 else b""
        return self._raw_body

    def _read_json_body(self) -> dict:
        raw = self._read_body()
        if not raw:
            return {}
        try:
            data = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            raise ApiError(400, "无效的 JSON 请求体")
        if not isinstance(data, dict):
            raise ApiError(400, "请求体必须是 JSON 对象")
        return data

    def do_OPTIONS(self) -> None:
        self.send_response(204)
        self.send_header("Content-Length", "0")
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
        self.send_header("Access-Control-Allow-Headers", "Content-Type, Authorization")
        self.end_headers()

    def do_GET(self) -> None:
        self._handle("GET")

    def do_POST(self) -> None:
        self._handle("POST")

    def _handle(self, method: str) -> None:
        try:
            if method in ("POST", "PUT", "PATCH"):
                self._read_body()
            parsed = urlsplit(self.path)
            path = unquote(parsed.path)
            if len(path) > 1 and path.endswith("/"):
                path = path.rstrip("/")
            query = parse_qs(parsed.query)

            status, payload = self._route(method, path, query)
            self._send_json(status, payload)
        except ApiError as exc:
            self._send_json(exc.status, {"error": exc.message})
        except Exception as exc:
            self._send_json(500, {"error": str(exc)})

    def _route(self, method: str, path: str, query: dict):
        if method == "GET" and path == "/health":
            return 200, health_info()

        if method == "GET" and path == "/api/v1/datasets":
            return 200, {"items": list_datasets()}

        if method == "GET" and path == "/api/v1/datasets/samples":
            ds_id = (query.get("id") or [""])[0]
            yaml_param = (query.get("yaml") or [""])[0]
            limit = (query.get("limit") or ["12"])[0]
            return 200, dataset_samples(ds_id, yaml_param=yaml_param, limit=limit)

        if method == "POST" and path == "/api/v1/datasets/import":
            name = (query.get("name") or [""])[0]
            body = self._read_body()
            return 200, import_dataset_zip(name, body)

        if method == "POST" and path == "/api/v1/datasets/register":
            return 200, register_dataset(self._read_json_body())

        if method == "POST" and path == "/api/v1/datasets/create-from-samples":
            return 200, create_dataset_from_samples(self._read_json_body())

        if method == "POST" and path == "/api/v1/datasets/samples-from-stream":
            return 200, samples_from_stream(self._read_json_body())

        if method == "POST" and path == "/api/v1/benchmark":
            return 200, benchmark_onnx(self._read_json_body())

        if path == "/api/v1/jobs":
            if method == "GET":
                return 200, {"items": list_jobs()}
            if method == "POST":
                return 201, create_job(self._read_json_body())

        m = re.fullmatch(r"/api/v1/jobs/([^/]+)(/(stop|publish|export))?", path)
        if m:
            job_id, action = m.group(1), m.group(3)
            if action is None and method == "GET":
                job_dir = _job_dir(job_id)
                meta = _read_meta(job_dir)
                if meta is None:
                    raise ApiError(404, "任务不存在")
                meta = _reconcile_meta(job_dir, meta)
                return 200, job_detail(job_dir, meta)
            if action == "stop" and method == "POST":
                return 200, stop_job(job_id)
            if action == "publish" and method == "POST":
                return 200, publish_job(job_id, self._read_json_body())
            if action == "export" and method == "POST":
                return 200, export_job_onnx(job_id, self._read_json_body())

        raise ApiError(404, f"未知路径: {method} {path}")


def main() -> None:
    start_dispatcher()
    addr = os.environ.get("TRAINING_HTTP_ADDR", DEFAULT_ADDR)
    if ":" in addr:
        host, port_s = addr.rsplit(":", 1)
    else:
        host, port_s = "0.0.0.0", addr
    server = TrainingHTTPServer((host, int(port_s)), TrainingHandler)
    print(f"Training worker listening on http://{host}:{int(port_s)}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()


if __name__ == "__main__":
    main()

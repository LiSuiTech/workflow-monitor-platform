"""Subprocess entrypoint for one fine-tuning job.

Usage: python train_runner.py <job_dir>
Reads <job_dir>/job.json, runs Ultralytics YOLO fine-tuning and exports nothing
here (export happens on publish). Writes progress to <job_dir>/progress.json and
Ultralytics artifacts under <job_dir>/run/.
"""
from __future__ import annotations

import json
import os
import sys
import tempfile
import time
import traceback
from pathlib import Path

PROTECTED_OVERRIDE_KEYS = ("data", "project", "name", "exist_ok")


def atomic_write_json(path: Path, payload: dict) -> None:
    fd, tmp_name = tempfile.mkstemp(prefix=path.name + ".", suffix=".tmp", dir=str(path.parent))
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            json.dump(payload, fh, ensure_ascii=False, indent=2)
            fh.flush()
        os.replace(tmp_name, path)
    finally:
        if os.path.exists(tmp_name):
            try:
                os.unlink(tmp_name)
            except OSError:
                pass


def read_meta_latest(meta_path: Path) -> dict:
    for attempt in range(4):
        try:
            data = json.loads(meta_path.read_text(encoding="utf-8"))
            if isinstance(data, dict):
                return data
        except (json.JSONDecodeError, OSError):
            pass
        time.sleep(0.05 * (attempt + 1))
    return {}


def merge_meta(meta_path: Path, updates: dict) -> dict:
    meta = read_meta_latest(meta_path)
    meta.update(updates)
    atomic_write_json(meta_path, meta)
    return meta


def names_to_labels(names) -> list[str]:
    if isinstance(names, dict):
        def sort_key(k):
            s = str(k)
            return (0, int(s)) if s.lstrip("-").isdigit() else (1, s)

        return [str(names[k]) for k in sorted(names.keys(), key=sort_key)]
    if isinstance(names, (list, tuple)):
        return [str(n) for n in names]
    return []


def build_train_overrides(job_dir, params: dict) -> dict:
    job_dir = Path(job_dir).resolve()
    overrides = {"verbose": False, "plots": True}
    user_overrides = params.get("overrides")
    if isinstance(user_overrides, dict):
        for key, val in user_overrides.items():
            if key in PROTECTED_OVERRIDE_KEYS:
                continue
            overrides[key] = val

    for key in ("epochs", "imgsz", "batch", "patience", "device",
                "lr0", "fraction", "close_mosaic", "warmup_epochs", "scale", "mosaic", "erasing"):
        val = params.get(key)
        if val is not None and val != "":
            if key in ("epochs", "imgsz", "batch", "patience", "close_mosaic") and not isinstance(val, bool):
                overrides[key] = int(val)
            else:
                overrides[key] = val

    overrides["data"] = params["data_yaml"]
    overrides["project"] = str(job_dir)
    overrides["name"] = "run"
    overrides["exist_ok"] = True
    return overrides


def main() -> int:
    job_dir = Path(sys.argv[1]).resolve()
    meta_path = job_dir / "job.json"
    meta = read_meta_latest(meta_path)
    params = meta["params"]

    cfg_dir = job_dir / ".ultralytics"
    cfg_dir.mkdir(parents=True, exist_ok=True)
    os.environ.setdefault("YOLO_CONFIG_DIR", str(cfg_dir))
    os.chdir(job_dir)

    from ultralytics import YOLO

    start = time.time()
    labels = list(meta.get("labels") or [])
    merge_meta(meta_path, {
        "status": "running",
        "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    })

    try:
        model = YOLO(params["base_model"])
        labels = names_to_labels(getattr(model, "names", None)) or labels
        if labels:
            merge_meta(meta_path, {"labels": labels})
    except Exception as exc:
        traceback.print_exc()
        merge_meta(meta_path, {
            "status": "failed",
            "error": str(exc),
            "finished_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        })
        return 1

    overrides = build_train_overrides(job_dir, params)
    total_epochs = int(overrides.get("epochs", int(params["epochs"])))
    prog_state = {"last_write": 0.0, "batch_counter": 0, "map50": 0.0, "map5095": 0.0, "box_loss": 0.0, "cls_loss": 0.0}

    def on_train_batch_end(trainer) -> None:
        now = time.time()
        prog_state["batch_counter"] += 1
        if now - prog_state["last_write"] < 2.0:
            return
        prog_state["last_write"] = now
        try:
            bpe = max(1, len(getattr(trainer, "train_loader", []) or []))
        except Exception:
            bpe = 150
        cur_ep = min(int(getattr(trainer, "epoch", 0)) + 1, int(total_epochs))
        frac_in_ep = (prog_state["batch_counter"] % bpe) / float(bpe)
        overall_pct = min(99.5, (cur_ep - 1 + frac_in_ep) / max(1, int(total_epochs)) * 100.0)
        box_loss, cls_loss = 0.0, 0.0
        tloss = getattr(trainer, "tloss", None)
        if isinstance(tloss, dict):
            box_loss = float(tloss.get("box_loss", 0.0) or 0.0)
            cls_loss = float(tloss.get("cls_loss", 0.0) or 0.0)
        prog_state["box_loss"] = box_loss
        prog_state["cls_loss"] = cls_loss
        try:
            atomic_write_json(job_dir / "progress.json", {
                "epoch": cur_ep,
                "total_epochs": int(total_epochs),
                "percent": round(overall_pct, 1),
                "map50": round(prog_state["map50"], 5),
                "map5095": round(prog_state["map5095"], 5),
                "box_loss": round(box_loss, 5),
                "cls_loss": round(cls_loss, 5),
                "batch_in_epoch": int(prog_state["batch_counter"] % bpe),
                "batches_per_epoch": bpe,
                "elapsed_sec": round(now - start, 1),
                "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            })
        except Exception:
            pass

    def on_fit_epoch_end(trainer) -> None:
        epoch = min(int(getattr(trainer, "epoch", 0)) + 1, int(total_epochs))
        metrics = getattr(trainer, "metrics", {}) or {}
        map50 = float(metrics.get("metrics/mAP50(B)", 0.0) or 0.0)
        map5095 = float(metrics.get("metrics/mAP50-95(B)", 0.0) or 0.0)
        box_loss, cls_loss = 0.0, 0.0
        tloss = getattr(trainer, "tloss", None)
        if isinstance(tloss, dict):
            box_loss = float(tloss.get("box_loss", 0.0) or 0.0)
            cls_loss = float(tloss.get("cls_loss", 0.0) or 0.0)
        loss_items = getattr(trainer, "loss_items", None)
        if isinstance(loss_items, dict):
            if box_loss == 0.0:
                box_loss = float(loss_items.get("box_loss", 0.0) or 0.0)
            if cls_loss == 0.0:
                cls_loss = float(loss_items.get("cls_loss", 0.0) or 0.0)
        if box_loss == 0.0:
            for k, v in metrics.items():
                if k.endswith("train/box_loss"):
                    box_loss = float(v or 0.0)
                elif k.endswith("train/cls_loss"):
                    cls_loss = float(v or 0.0)
        best_fit = float(getattr(trainer, "best_fitness", 0.0) or 0.0)
        prog_state["map50"] = map50
        prog_state["map5095"] = map5095
        prog_state["box_loss"] = box_loss
        prog_state["cls_loss"] = cls_loss
        atomic_write_json(job_dir / "progress.json", {
            "epoch": epoch,
            "total_epochs": int(total_epochs),
            "percent": round(min(100.0, epoch * 100.0 / max(1, int(total_epochs))), 1),
            "map50": round(map50, 5),
            "map5095": round(map5095, 5),
            "box_loss": round(box_loss, 5),
            "cls_loss": round(cls_loss, 5),
            "best_fitness": round(best_fit, 5),
            "elapsed_sec": round(time.time() - start, 1),
            "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        })

    model.add_callback("on_fit_epoch_end", on_fit_epoch_end)
    model.add_callback("on_train_batch_end", on_train_batch_end)
    atomic_write_json(job_dir / "progress.json", {
        "epoch": 1, "total_epochs": int(total_epochs), "percent": 0.0,
        "map50": 0.0, "map5095": 0.0, "box_loss": 0.0, "cls_loss": 0.0,
        "elapsed_sec": 0.0, "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    })
    try:
        model.train(**overrides)
    except Exception as exc:
        traceback.print_exc()
        merge_meta(meta_path, {
            "status": "failed",
            "error": str(exc),
            "finished_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        })
        return 1

    run_dir = job_dir / "run"
    best_pt = run_dir / "weights" / "best.pt"
    results_csv = run_dir / "results.csv"
    best_map50, best_map5095 = 0.0, 0.0
    if results_csv.exists():
        lines = results_csv.read_text(encoding="utf-8").strip().splitlines()
        if len(lines) > 1:
            header = [h.strip() for h in lines[0].split(",")]
            for line in lines[1:]:
                vals = line.split(",")
                row = dict(zip(header, vals))
                try:
                    m50 = float(row.get("metrics/mAP50(B)", 0) or 0)
                    m95 = float(row.get("metrics/mAP50-95(B)", 0) or 0)
                    best_map50 = max(best_map50, m50)
                    best_map5095 = max(best_map5095, m95)
                except ValueError:
                    continue

    last_map50, last_map5095 = best_map50, best_map5095
    if results_csv.exists():
        lines = results_csv.read_text(encoding="utf-8").strip().splitlines()
        if len(lines) > 1:
            header = [h.strip() for h in lines[0].split(",")]
            last_row = dict(zip(header, lines[-1].split(",")))
            try:
                last_map50 = float(last_row.get("metrics/mAP50(B)", best_map50) or best_map50)
                last_map5095 = float(last_row.get("metrics/mAP50-95(B)", best_map5095) or best_map5095)
            except ValueError:
                pass
    atomic_write_json(job_dir / "progress.json", {
        "epoch": int(total_epochs), "total_epochs": int(total_epochs), "percent": 100.0,
        "map50": round(last_map50, 5), "map5095": round(last_map5095, 5),
        "box_loss": round(prog_state.get("box_loss", 0.0), 5),
        "cls_loss": prog_state.get("cls_loss", 0.0),
        "elapsed_sec": round(time.time() - start, 1),
        "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    })
    final_labels = labels or names_to_labels(getattr(model, "names", None))
    merge_meta(meta_path, {
        "status": "succeeded",
        "error": "",
        "finished_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "best_pt": str(best_pt) if best_pt.exists() else "",
        "best_metrics": {"map50": round(best_map50, 5), "map5095": round(best_map5095, 5)},
        "labels": final_labels,
    })
    print(f"TRAIN DONE best_pt={best_pt} map50={best_map50:.4f} map5095={best_map5095:.4f}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

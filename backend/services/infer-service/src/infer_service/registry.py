from __future__ import annotations

import logging
import threading
import time

import numpy as np
from collections import OrderedDict
from dataclasses import dataclass, field
from typing import Any

from infer_service.config import ModelSpec
from infer_service.preprocessing import decode_rgb24, letterbox
from infer_service.yolo import postprocess_yolo

LOGGER = logging.getLogger(__name__)


@dataclass
class SessionHandle:
    spec: ModelSpec
    session: Any
    provider: str
    semaphore: threading.Semaphore
    run_lock: threading.Lock = field(default_factory=threading.Lock)


class ModelRegistry:
    def __init__(self, specs: tuple[ModelSpec, ...], max_loaded: int = 4, session_factory: Any = None) -> None:
        if max_loaded <= 0:
            raise ValueError("max_loaded must be positive")
        self._specs = {spec.model_id: spec for spec in specs}
        self._aliases = {
            alias: spec.model_id
            for spec in specs
            for alias in spec.aliases
        }
        self._max_loaded = max_loaded
        self._sessions: OrderedDict[str, SessionHandle] = OrderedDict()
        self._lock = threading.RLock()
        self._session_factory = session_factory

    def resolve(self, model_id: str) -> str:
        with self._lock:
            if model_id in self._specs:
                return model_id
            if model_id in self._aliases:
                return self._aliases[model_id]
        raise KeyError(model_id)

    def reload_specs(self, specs: tuple[ModelSpec, ...]) -> None:
        with self._lock:
            self._specs = {spec.model_id: spec for spec in specs}
            self._aliases = {
                alias: spec.model_id
                for spec in specs
                for alias in spec.aliases
            }
            for key in list(self._sessions):
                spec = self._specs.get(key)
                handle = self._sessions[key]
                if spec is None or (
                    spec.path != handle.spec.path
                    or spec.version != handle.spec.version
                    or spec.labels != handle.spec.labels
                    or spec.input_width != handle.spec.input_width
                    or spec.input_height != handle.spec.input_height
                ):
                    self._sessions.pop(key, None)

    def infer(
        self,
        *,
        model_id: str,
        frame_data: bytes,
        pixel_format: int,
        width: int,
        height: int,
        labels: tuple[str, ...],
        confidence_threshold: float,
        iou_threshold: float,
    ) -> tuple[list[dict], ModelSpec, str, int]:
        model_id = self.resolve(model_id)
        if not 0 <= confidence_threshold <= 1 or not 0 < iou_threshold <= 1:
            raise ValueError("confidence_threshold must be in [0,1] and iou_threshold in (0,1]")
        handle = self._get_or_load(model_id)
        pixels = decode_rgb24(frame_data, width, height, pixel_format)
        prepared = letterbox(pixels, handle.spec.input_width, handle.spec.input_height)
        started = time.perf_counter_ns()
        with handle.semaphore:
            input_name = handle.session.get_inputs()[0].name
            # DirectML 融合节点不支持同一会话多线程并发 Run，强制串行提交（GPU 单块仅约 12ms）。
            if handle.provider == "DmlExecutionProvider":
                with handle.run_lock:
                    outputs = handle.session.run(None, {input_name: prepared.tensor})
            else:
                outputs = handle.session.run(None, {input_name: prepared.tensor})
        elapsed_ms = (time.perf_counter_ns() - started) // 1_000_000
        detections = postprocess_yolo(
            outputs[0],
            labels=handle.spec.labels,
            requested_labels=labels,
            confidence_threshold=confidence_threshold,
            iou_threshold=iou_threshold,
            letterbox=prepared,
            source_width=width,
            source_height=height,
        )
        return detections, handle.spec, handle.provider, elapsed_ms

    def warm(self, model_id: str) -> dict:
        handle = self._get_or_load(self.resolve(model_id))
        return {
            "model_id": handle.spec.model_id,
            "version": handle.spec.version,
            "labels": list(handle.spec.labels),
            "execution_provider": handle.provider,
            "loaded": True,
        }

    def list_models(self) -> list[dict]:
        with self._lock:
            return [
                {
                    "model_id": spec.model_id,
                    "version": spec.version,
                    "labels": list(spec.labels),
                    "execution_provider": self._sessions[spec.model_id].provider if spec.model_id in self._sessions else "",
                    "loaded": spec.model_id in self._sessions,
                }
                for spec in self._specs.values()
            ]

    def _get_or_load(self, model_id: str) -> SessionHandle:
        with self._lock:
            if model_id in self._sessions:
                handle = self._sessions.pop(model_id)
                self._sessions[model_id] = handle
                return handle
            if model_id not in self._specs:
                raise KeyError(model_id)
            spec = self._specs[model_id]
            if not spec.path.is_file():
                raise FileNotFoundError(f"model file does not exist: {spec.path}")
            session, provider = self._create_session(spec)
            self._sessions[model_id] = SessionHandle(spec, session, provider, threading.Semaphore(spec.max_concurrency))
            while len(self._sessions) > self._max_loaded:
                evicted_id, evicted = self._sessions.popitem(last=False)
                LOGGER.info("evicting model %s (%s)", evicted_id, evicted.spec.path)
                del evicted
            return self._sessions[model_id]

    def _create_session(self, spec: ModelSpec) -> tuple[Any, str]:
        import onnxruntime as ort

        available = ort.get_available_providers()
        missing = [provider for provider in spec.providers if provider not in available]
        if missing and spec.strict_providers:
            raise RuntimeError(f"required execution providers unavailable for {spec.model_id}: {missing}")
        if missing:
            LOGGER.warning("model %s falling back from unavailable providers: %s", spec.model_id, missing)
        providers = [provider for provider in spec.providers if provider in available]
        if "CPUExecutionProvider" in available and "CPUExecutionProvider" not in providers:
            providers.append("CPUExecutionProvider")
        if not providers:
            raise RuntimeError(f"no requested execution provider is available for {spec.model_id}")
        options = ort.SessionOptions()
        import os as _os
        intra_threads = 1
        try:
            intra_threads = int(_os.getenv("ORT_INTRA_OP_THREADS", "1"))
        except ValueError:
            intra_threads = 1
        if intra_threads < 1:
            intra_threads = 1
        options.intra_op_num_threads = intra_threads
        factory = self._session_factory or ort.InferenceSession
        session = factory(str(spec.path), sess_options=options, providers=providers)
        if providers[0] == "DmlExecutionProvider" and self._session_factory is None:
            try:
                input_name = session.get_inputs()[0].name
                dummy = np.zeros((1, 3, spec.input_height, spec.input_width), dtype=np.float32)
                session.run(None, {input_name: dummy})
            except Exception as exc:
                LOGGER.warning("DmlExecutionProvider warmup failed for %s (%s); falling back to CPU", spec.model_id, exc)
                providers = ["CPUExecutionProvider"]
                session = factory(str(spec.path), sess_options=options, providers=providers)
        return session, providers[0]

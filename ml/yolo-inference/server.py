from __future__ import annotations

import logging
import os
import signal
import sys
import threading
import time
from concurrent import futures
from pathlib import Path

import grpc
from grpc_health.v1 import health, health_pb2, health_pb2_grpc

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT / "infer-service" / "src"))

from infer_service.config import ModelSpec, load_manifest
from infer_service.registry import ModelRegistry
from inference.v1 import inference_pb2, inference_pb2_grpc

LOGGER = logging.getLogger("yolo-inference")

# 平台标签可能是中文。推理侧把中文请求标签还原成 YOLO 英文类别，
# 返回时再映射回中文，便于阈值、告警和画面叠加直接显示「人」。
ZH_TO_EN = {
    "人": "person",
    "行人": "person",
    "人员": "person",
    "自行车": "bicycle",
    "车": "car",
    "汽车": "car",
    "小汽车": "car",
    "摩托车": "motorcycle",
    "电动车": "motorcycle",
    "电动车/摩托车": "motorcycle",
    "公交车": "bus",
    "卡车": "truck",
    "货车": "truck",
    "安全帽": "hardhat",
    "未戴安全帽": "no-hardhat",
    "反光衣": "safety vest",
    "未穿反光衣": "no-safety vest",
    "未戴口罩": "no-mask",
    "手套": "gloves",
    "未戴手套": "no-gloves",
    "安全鞋": "safety shoes",
    "护目镜": "goggles",
    "未戴护目镜": "no-goggles",
    "挖掘机": "excavator",
    "装载机": "wheel loader",
    "自卸车": "dump truck",
    "施工机械": "excavator",
}
EN_TO_ZH = {
    "person": "人",
    "bicycle": "自行车",
    "car": "小汽车",
    "motorcycle": "电动车/摩托车",
    "bus": "公交车",
    "truck": "货车",
    "hardhat": "安全帽",
    "no-hardhat": "未戴安全帽",
    "safety vest": "反光衣",
    "no-safety vest": "未穿反光衣",
    "no-mask": "未戴口罩",
    "gloves": "手套",
    "no-gloves": "未戴手套",
    "safety shoes": "安全鞋",
    "goggles": "护目镜",
    "no-goggles": "未戴护目镜",
    "excavator": "挖掘机",
    "wheel loader": "装载机",
    "dump truck": "自卸车",
}


class AliasRegistry(ModelRegistry):
    def __init__(self, specs, max_loaded=4):
        super().__init__(specs, max_loaded)
        self.default_id = specs[0].model_id if specs else ""

    def resolve(self, model_id: str) -> str:
        if not model_id and self.default_id:
            return self.default_id
        # 非空但未知的 model_id 必须抛 KeyError（gRPC NOT_FOUND），
        # 不能静默换用默认模型，否则模型库绑定失效且误报难以排查。
        return super().resolve(model_id)

    def reload_specs(self, specs) -> None:
        super().reload_specs(tuple(specs))
        self.default_id = specs[0].model_id if specs else ""


def translate_requested(labels: tuple[str, ...]) -> tuple[str, ...]:
    if not labels:
        return ()
    out = []
    for label in labels:
        mapped = ZH_TO_EN.get(label, label)
        if mapped not in out:
            out.append(mapped)
    return tuple(out)


class InferenceService(inference_pb2_grpc.InferenceServiceServicer):
    def __init__(self, registry: AliasRegistry, manifest: Path | None = None) -> None:
        self.registry = registry
        self.count = 0
        self.manifest = manifest
        self.manifest_mtime = manifest.stat().st_mtime if manifest and manifest.exists() else None
        self.last_reload_check = 0.0
        self.reload_lock = threading.Lock()

    def maybe_reload_manifest(self) -> None:
        if self.manifest is None:
            return
        now = time.monotonic()
        if now - self.last_reload_check < 2.0:
            return
        with self.reload_lock:
            self.last_reload_check = now
            try:
                mtime = self.manifest.stat().st_mtime
            except OSError:
                return
            if self.manifest_mtime is not None and mtime == self.manifest_mtime:
                return
            try:
                specs = load_manifest(self.manifest)
            except Exception as exc:
                LOGGER.warning("manifest reload failed %s: %s", self.manifest, exc)
                self.manifest_mtime = mtime
                return
            if specs:
                self.registry.reload_specs(specs)
                self.manifest_mtime = mtime
                LOGGER.info("reloaded model manifest %s (%d models)", self.manifest, len(specs))

    def Infer(self, request, context):
        self.maybe_reload_manifest()
        started = time.perf_counter()
        try:
            resolved = self.registry.resolve(request.model_id)
            requested = translate_requested(tuple(request.labels))
            confidence = request.confidence_threshold
            # runtime 故意把 confidence 传 0，把阈值过滤留给平台。
            # 这里仍丢掉极低分候选，避免画面被噪声框淹没。
            if confidence <= 0:
                confidence = float(os.getenv("YOLO_MIN_CONFIDENCE", "0.25"))
            iou = request.iou_threshold if request.iou_threshold > 0 else 0.45
            detections, spec, provider, elapsed_ms = self.registry.infer(
                model_id=resolved,
                frame_data=request.frame_data,
                pixel_format=request.pixel_format,
                width=request.width,
                height=request.height,
                labels=requested,
                confidence_threshold=confidence,
                iou_threshold=iou,
            )
        except KeyError:
            context.abort(grpc.StatusCode.NOT_FOUND, f"unknown model_id: {request.model_id}")
        except (ValueError, FileNotFoundError) as exc:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, str(exc))
        except Exception as exc:
            LOGGER.exception("inference failed for model %s", request.model_id)
            context.abort(grpc.StatusCode.INTERNAL, f"inference failed: {exc}")

        rendered = []
        for item in detections:
            label = EN_TO_ZH.get(item["label"], item["label"])
            rendered.append(
                inference_pb2.Detection(
                    label=label,
                    confidence=item["confidence"],
                    box=inference_pb2.BoundingBox(**item["box"]),
                    attributes={"raw_label": item["label"]},
                )
            )
        self.count += 1
        wall_ms = (time.perf_counter() - started) * 1000
        if self.count % 200 == 0:
            summary = ",".join(f"{d.label}:{d.confidence:.2f}" for d in rendered[:8]) or "-"
            LOGGER.info(
                "infer #%d frame=%s model=%s size=%sx%s detections=%d [%s] model_ms=%s wall_ms=%.1f provider=%s",
                self.count,
                request.frame_id,
                request.model_id,
                request.width,
                request.height,
                len(rendered),
                summary,
                elapsed_ms,
                wall_ms,
                provider,
            )
        return inference_pb2.InferResponse(
            request_id=request.request_id,
            model_id=request.model_id,
            model_version=spec.version,
            execution_provider=provider,
            frame_id=request.frame_id,
            inference_time_ms=elapsed_ms,
            detections=rendered,
        )

    def ListModels(self, request, context):
        del request, context
        return inference_pb2.ListModelsResponse(
            models=[inference_pb2.ModelInfo(**item) for item in self.registry.list_models()]
        )

    def WarmModel(self, request, context):
        try:
            item = self.registry.warm(self.registry.resolve(request.model_id))
        except KeyError:
            context.abort(grpc.StatusCode.NOT_FOUND, f"unknown model_id: {request.model_id}")
        except Exception as exc:
            context.abort(grpc.StatusCode.INTERNAL, str(exc))
        item["model_id"] = request.model_id or item["model_id"]
        return inference_pb2.ModelInfo(**item)


def main() -> None:
    logging.basicConfig(
        level=os.getenv("LOG_LEVEL", "INFO"),
        format="%(asctime)s %(levelname)s %(name)s %(message)s",
    )
    manifest = Path(os.getenv("MODEL_MANIFEST", str(ROOT / "models.json"))).resolve()
    specs = load_manifest(manifest)
    if not specs:
        raise SystemExit(f"no models in {manifest}")
    registry = AliasRegistry(specs, int(os.getenv("MAX_LOADED_MODELS", "2")))
    address = os.getenv("GRPC_ADDRESS", "0.0.0.0:50051")
    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=int(os.getenv("GRPC_WORKERS", "4"))),
        options=[
            ("grpc.max_receive_message_length", 64 * 1024 * 1024),
            ("grpc.max_send_message_length", 64 * 1024 * 1024),
        ],
    )
    inference_pb2_grpc.add_InferenceServiceServicer_to_server(InferenceService(registry, manifest), server)
    health_service = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(health_service, server)
    health_service.set("", health_pb2.HealthCheckResponse.SERVING)
    health_service.set("inference.v1.InferenceService", health_pb2.HealthCheckResponse.SERVING)
    server.add_insecure_port(address)
    server.start()
    LOGGER.info("YOLO inference listening on %s manifest=%s default=%s", address, manifest, registry.default_id)
    stopped = threading.Event()

    def stop(signum, frame) -> None:
        del signum, frame
        if not stopped.is_set():
            stopped.set()
            server.stop(grace=5)

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    server.wait_for_termination()


if __name__ == "__main__":
    main()


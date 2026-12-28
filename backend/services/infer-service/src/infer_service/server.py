from __future__ import annotations

import logging
from concurrent import futures

import grpc
from grpc_health.v1 import health, health_pb2, health_pb2_grpc

from infer_service.config import Settings
from infer_service.registry import ModelRegistry
from inference.v1 import inference_pb2, inference_pb2_grpc

LOGGER = logging.getLogger(__name__)


class InferenceService(inference_pb2_grpc.InferenceServiceServicer):
    def __init__(self, registry: ModelRegistry) -> None:
        self.registry = registry

    def Infer(self, request, context):
        try:
            detections, spec, provider, elapsed_ms = self.registry.infer(
                model_id=request.model_id,
                frame_data=request.frame_data,
                pixel_format=request.pixel_format,
                width=request.width,
                height=request.height,
                labels=tuple(request.labels),
                confidence_threshold=request.confidence_threshold,
                iou_threshold=request.iou_threshold,
            )
        except KeyError:
            context.abort(grpc.StatusCode.NOT_FOUND, f"unknown model_id: {request.model_id}")
        except (ValueError, FileNotFoundError) as exc:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, str(exc))
        except Exception as exc:
            LOGGER.exception("inference failed for model %s", request.model_id)
            context.abort(grpc.StatusCode.INTERNAL, f"inference failed: {exc}")
        return inference_pb2.InferResponse(
            request_id=request.request_id,
            model_id=spec.model_id,
            model_version=spec.version,
            execution_provider=provider,
            frame_id=request.frame_id,
            inference_time_ms=elapsed_ms,
            detections=[
                inference_pb2.Detection(
                    label=item["label"],
                    confidence=item["confidence"],
                    box=inference_pb2.BoundingBox(**item["box"]),
                    attributes=item["attributes"],
                )
                for item in detections
            ],
        )

    def ListModels(self, request, context):
        del request, context
        return inference_pb2.ListModelsResponse(
            models=[inference_pb2.ModelInfo(**item) for item in self.registry.list_models()]
        )

    def WarmModel(self, request, context):
        try:
            item = self.registry.warm(request.model_id)
        except KeyError:
            context.abort(grpc.StatusCode.NOT_FOUND, f"unknown model_id: {request.model_id}")
        except (ValueError, FileNotFoundError) as exc:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, str(exc))
        except Exception as exc:
            LOGGER.exception("model warm-up failed for model %s", request.model_id)
            context.abort(grpc.StatusCode.INTERNAL, f"model warm-up failed: {exc}")
        return inference_pb2.ModelInfo(**item)


def create_server(settings: Settings, registry: ModelRegistry | None = None) -> grpc.Server:
    registry = registry or ModelRegistry(settings.models, settings.max_loaded_models)
    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=settings.grpc_workers),
        options=[
            ("grpc.max_receive_message_length", settings.max_message_bytes),
            ("grpc.max_send_message_length", settings.max_message_bytes),
        ],
    )
    inference_pb2_grpc.add_InferenceServiceServicer_to_server(InferenceService(registry), server)
    health_service = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(health_service, server)
    health_service.set("", health_pb2.HealthCheckResponse.SERVING)
    health_service.set("inference.v1.InferenceService", health_pb2.HealthCheckResponse.SERVING)
    if settings.tls_certificate and settings.tls_private_key:
        credentials = grpc.ssl_server_credentials(
            [(settings.tls_private_key.read_bytes(), settings.tls_certificate.read_bytes())]
        )
        server.add_secure_port(settings.listen_address, credentials)
    else:
        LOGGER.warning("starting gRPC without TLS; use a trusted private network or configure TLS")
        server.add_insecure_port(settings.listen_address)
    return server

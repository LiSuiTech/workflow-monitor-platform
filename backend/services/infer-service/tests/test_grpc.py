import socket
from pathlib import Path

import grpc
from grpc_health.v1 import health_pb2, health_pb2_grpc

from infer_service.config import ModelSpec, Settings
from infer_service.server import create_server
from inference.v1 import inference_pb2, inference_pb2_grpc


class FakeRegistry:
    def list_models(self):
        return [{"model_id": "general", "version": "1", "labels": ["person"], "execution_provider": "CPUExecutionProvider", "loaded": True}]

    def warm(self, model_id):
        assert model_id == "general"
        return self.list_models()[0]

    def infer(self, **_kwargs):
        spec = ModelSpec("general", Path("unused.onnx"), "1", ("person",))
        detection = {"label": "person", "confidence": 0.9, "box": {"x1": 0.1, "y1": 0.1, "x2": 0.5, "y2": 0.8}, "attributes": {}}
        return [detection], spec, "CPUExecutionProvider", 3


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def test_grpc_inference_models_and_health():
    port = free_port()
    server = create_server(Settings(listen_address=f"127.0.0.1:{port}"), FakeRegistry())
    server.start()
    try:
        channel = grpc.insecure_channel(f"127.0.0.1:{port}")
        grpc.channel_ready_future(channel).result(timeout=5)
        stub = inference_pb2_grpc.InferenceServiceStub(channel)
        models = stub.ListModels(inference_pb2.ListModelsRequest(), timeout=5)
        assert models.models[0].model_id == "general"
        warmed = stub.WarmModel(inference_pb2.WarmModelRequest(model_id="general"), timeout=5)
        assert warmed.loaded is True
        response = stub.Infer(
            inference_pb2.InferRequest(
                request_id="req-1",
                workflow_id="wf",
                workflow_version=1,
                stream_id="cam",
                frame_id=1,
                timestamp_unix_ms=1,
                model_id="general",
                frame_data=bytes([0, 0, 0]),
                pixel_format=inference_pb2.PIXEL_FORMAT_RGB24,
                width=1,
                height=1,
                confidence_threshold=0.5,
                iou_threshold=0.5,
            ),
            timeout=5,
        )
        assert response.request_id == "req-1"
        assert response.detections[0].label == "person"
        health = health_pb2_grpc.HealthStub(channel).Check(health_pb2.HealthCheckRequest(service=""), timeout=5)
        assert health.status == health_pb2.HealthCheckResponse.SERVING
        channel.close()
    finally:
        server.stop(grace=0)

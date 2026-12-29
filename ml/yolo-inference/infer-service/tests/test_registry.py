from pathlib import Path

import numpy as np

from infer_service.config import ModelSpec
from infer_service.registry import ModelRegistry


class FakeInput:
    name = "images"


class FakeSession:
    def get_inputs(self):
        return [FakeInput()]

    def run(self, _outputs, inputs):
        assert inputs["images"].shape == (1, 3, 640, 640)
        return [np.array([[[320, 320, 100, 100, 0.9, 0.1]]], dtype=np.float32)]


def test_model_is_loaded_once_and_reused(tmp_path):
    model_path = tmp_path / "model.onnx"
    model_path.write_bytes(b"test fixture")
    spec = ModelSpec("general", model_path, "1.0", ("person", "car"))
    calls = []

    def factory(path, **kwargs):
        calls.append((Path(path), kwargs))
        return FakeSession()

    registry = ModelRegistry((spec,), session_factory=factory)
    assert registry.warm("general")["loaded"] is True
    assert registry.warm("general")["loaded"] is True
    assert len(calls) == 1
    arguments = {
        "model_id": "general",
        "frame_data": bytes(12),
        "pixel_format": 1,
        "width": 2,
        "height": 2,
        "labels": ("person",),
        "confidence_threshold": 0.5,
        "iou_threshold": 0.5,
    }
    first = registry.infer(**arguments)
    second = registry.infer(**arguments)
    assert len(calls) == 1
    assert first[0][0]["label"] == second[0][0]["label"] == "person"
    assert registry.list_models()[0]["loaded"] is True
    assert registry.list_models()[0]["execution_provider"] == "CPUExecutionProvider"


def test_model_alias_shares_session_and_unknown_raises(tmp_path):
    model_path = tmp_path / "model.onnx"
    model_path.write_bytes(b"test fixture")
    spec = ModelSpec("yolo11n", model_path, "11", ("person", "car"), aliases=("model-uuid-1",))
    calls = []

    def factory(path, **kwargs):
        calls.append(path)
        return FakeSession()

    registry = ModelRegistry((spec,), session_factory=factory)
    assert registry.resolve("model-uuid-1") == "yolo11n"
    registry.warm("model-uuid-1")
    registry.infer(
        model_id="model-uuid-1",
        frame_data=bytes(12),
        pixel_format=1,
        width=2,
        height=2,
        labels=("car",),
        confidence_threshold=0.5,
        iou_threshold=0.45,
    )
    assert len(calls) == 1

    try:
        registry.resolve("unknown-model")
    except KeyError:
        pass
    else:
        raise AssertionError("unknown model_id must raise KeyError")

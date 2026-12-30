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


def test_reload_specs_evicts_changed_model_session(tmp_path):
    p1 = tmp_path / "m1.onnx"
    p2 = tmp_path / "m2.onnx"
    p1.write_bytes(b"a")
    p2.write_bytes(b"b")
    created = []

    def factory(path, **kwargs):
        created.append(str(path))
        return FakeSession()

    s1 = ModelSpec("m", p1, "1", ("car",), input_width=640, input_height=640)
    registry = ModelRegistry((s1,), session_factory=factory)
    registry.warm("m")
    registry.reload_specs((s1,))
    registry.warm("m")
    assert len(created) == 1

    s2 = ModelSpec("m", p2, "2", ("car",), input_width=960, input_height=960)
    registry.reload_specs((s2,))
    registry.warm("m")
    assert len(created) == 2 and created[-1] == str(p2)

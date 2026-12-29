import json

import pytest

from infer_service.config import load_manifest


def test_manifest_loads_relative_model_path(tmp_path):
    manifest = tmp_path / "models.json"
    manifest.write_text(json.dumps({"models": [{"model_id": "general", "path": "model.onnx", "labels": ["person"]}]}))
    models = load_manifest(manifest)
    assert len(models) == 1
    assert models[0].path == (tmp_path / "model.onnx").resolve()
    assert models[0].providers == ("CPUExecutionProvider",)


def test_manifest_rejects_duplicate_model_ids(tmp_path):
    manifest = tmp_path / "models.json"
    value = {"model_id": "same", "path": "model.onnx", "labels": ["person"]}
    manifest.write_text(json.dumps([value, value]))
    with pytest.raises(ValueError, match="unique"):
        load_manifest(manifest)


def test_missing_manifest_starts_with_empty_registry(tmp_path):
    assert load_manifest(tmp_path / "missing.json") == ()


def test_manifest_alias_must_not_collide(tmp_path):
    manifest = tmp_path / "models.json"
    value = {"model_id": "same", "aliases": ["other"], "path": "model.onnx", "labels": ["person"]}
    manifest.write_text(json.dumps({"models": [value, {"model_id": "other", "path": "model2.onnx", "labels": ["person"]}]}))
    with pytest.raises(ValueError, match="unique"):
        load_manifest(manifest)


def test_manifest_loads_aliases(tmp_path):
    manifest = tmp_path / "models.json"
    manifest.write_text(json.dumps({"models": [{"model_id": "yolo11n", "aliases": ["uuid-1"], "path": "model.onnx", "labels": ["person"]}]}))
    models = load_manifest(manifest)
    assert models[0].aliases == ("uuid-1",)

from __future__ import annotations

import json
import os
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any


@dataclass(frozen=True)
class ModelSpec:
    model_id: str
    path: Path
    version: str
    labels: tuple[str, ...]
    input_width: int = 640
    input_height: int = 640
    providers: tuple[str, ...] = ("CPUExecutionProvider",)
    strict_providers: bool = False
    max_concurrency: int = 1
    aliases: tuple[str, ...] = ()

    @classmethod
    def from_dict(cls, value: dict[str, Any], root: Path) -> ModelSpec:
        labels = tuple(str(item).strip() for item in value["labels"] if str(item).strip())
        aliases = tuple(str(item).strip() for item in value.get("aliases", []) if str(item).strip())
        if not value.get("model_id") or not value.get("path") or not labels:
            raise ValueError("model_id, path and non-empty labels are required")
        if len(set(labels)) != len(labels):
            raise ValueError(f"duplicate labels for model {value['model_id']}")
        width = int(value.get("input_width", 640))
        height = int(value.get("input_height", 640))
        concurrency = int(value.get("max_concurrency", 1))
        if width <= 0 or height <= 0 or concurrency <= 0:
            raise ValueError("input dimensions and max_concurrency must be positive")
        model_path = Path(value["path"])
        if not model_path.is_absolute():
            model_path = root / model_path
        return cls(
            model_id=str(value["model_id"]),
            path=model_path.resolve(),
            version=str(value.get("version", "1")),
            labels=labels,
            input_width=width,
            input_height=height,
            providers=tuple(value.get("providers", ["CPUExecutionProvider"])),
            strict_providers=bool(value.get("strict_providers", False)),
            max_concurrency=concurrency,
            aliases=aliases,
        )


@dataclass(frozen=True)
class Settings:
    listen_address: str = "0.0.0.0:50051"
    model_manifest: Path = Path("deploy/models.json")
    max_loaded_models: int = 4
    max_message_bytes: int = 64 * 1024 * 1024
    grpc_workers: int = 8
    tls_certificate: Path | None = None
    tls_private_key: Path | None = None
    models: tuple[ModelSpec, ...] = field(default_factory=tuple)

    @classmethod
    def from_env(cls) -> Settings:
        manifest = Path(os.getenv("MODEL_MANIFEST", "deploy/models.json")).resolve()
        settings = cls(
            listen_address=os.getenv("GRPC_ADDRESS", "0.0.0.0:50051"),
            model_manifest=manifest,
            max_loaded_models=int(os.getenv("MAX_LOADED_MODELS", "4")),
            max_message_bytes=int(os.getenv("MAX_MESSAGE_BYTES", str(64 * 1024 * 1024))),
            grpc_workers=int(os.getenv("GRPC_WORKERS", "8")),
            tls_certificate=optional_path(os.getenv("TLS_CERTIFICATE")),
            tls_private_key=optional_path(os.getenv("TLS_PRIVATE_KEY")),
        )
        if settings.max_loaded_models <= 0 or settings.grpc_workers <= 0:
            raise ValueError("MAX_LOADED_MODELS and GRPC_WORKERS must be positive")
        if bool(settings.tls_certificate) != bool(settings.tls_private_key):
            raise ValueError("TLS_CERTIFICATE and TLS_PRIVATE_KEY must be configured together")
        object.__setattr__(settings, "models", load_manifest(manifest))
        return settings


def optional_path(value: str | None) -> Path | None:
    return Path(value).resolve() if value else None


def load_manifest(path: Path) -> tuple[ModelSpec, ...]:
    if not path.exists():
        return ()
    raw = json.loads(path.read_text(encoding="utf-8"))
    values = raw.get("models") if isinstance(raw, dict) else raw
    if not isinstance(values, list):
        raise TypeError("model manifest must be a list or an object with a models list")
    models = tuple(ModelSpec.from_dict(item, path.parent) for item in values)
    identifiers = [model.model_id for model in models]
    for model in models:
        identifiers.extend(model.aliases)
    if len(set(identifiers)) != len(identifiers):
        raise ValueError("model_id and alias must be unique")
    return models

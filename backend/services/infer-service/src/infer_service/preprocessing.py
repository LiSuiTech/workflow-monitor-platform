from __future__ import annotations

from dataclasses import dataclass

import numpy as np
from PIL import Image


@dataclass(frozen=True)
class Letterbox:
    tensor: np.ndarray
    scale: float
    pad_x: int
    pad_y: int


def decode_rgb24(data: bytes, width: int, height: int, pixel_format: int) -> np.ndarray:
    if width <= 0 or height <= 0 or len(data) != width * height * 3:
        raise ValueError("frame_data length must equal width * height * 3")
    pixels = np.frombuffer(data, dtype=np.uint8).reshape(height, width, 3)
    if pixel_format == 2:  # BGR24
        pixels = pixels[:, :, ::-1]
    elif pixel_format != 1:  # RGB24
        raise ValueError("pixel_format must be RGB24 or BGR24")
    return pixels


def letterbox(pixels: np.ndarray, output_width: int, output_height: int) -> Letterbox:
    height, width = pixels.shape[:2]
    scale = min(output_width / width, output_height / height)
    resized_width = max(1, round(width * scale))
    resized_height = max(1, round(height * scale))
    image = Image.fromarray(pixels, "RGB").resize((resized_width, resized_height), Image.Resampling.BILINEAR)
    canvas = Image.new("RGB", (output_width, output_height), (114, 114, 114))
    pad_x = (output_width - resized_width) // 2
    pad_y = (output_height - resized_height) // 2
    canvas.paste(image, (pad_x, pad_y))
    tensor = np.asarray(canvas, dtype=np.float32).transpose(2, 0, 1)[None] / 255.0
    return Letterbox(np.ascontiguousarray(tensor), scale, pad_x, pad_y)

import numpy as np
import pytest

from infer_service.preprocessing import decode_rgb24, letterbox


def test_decode_rgb24_validates_frame_size():
    with pytest.raises(ValueError, match=r"width \* height \* 3"):
        decode_rgb24(b"123", 2, 2, 1)


def test_decode_bgr24_converts_to_rgb():
    pixels = decode_rgb24(bytes([10, 20, 30]), 1, 1, 2)
    assert pixels.tolist() == [[[30, 20, 10]]]


def test_letterbox_preserves_aspect_ratio():
    pixels = np.zeros((100, 200, 3), dtype=np.uint8)
    result = letterbox(pixels, 640, 640)
    assert result.tensor.shape == (1, 3, 640, 640)
    assert result.scale == 3.2
    assert result.pad_x == 0
    assert result.pad_y == 160
    assert result.tensor.dtype == np.float32

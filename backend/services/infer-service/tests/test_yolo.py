import numpy as np

from infer_service.preprocessing import Letterbox
from infer_service.yolo import nms, postprocess_yolo


def test_postprocess_filters_labels_and_restores_coordinates():
    # cx, cy, width, height + person, car. A 100x200 pixel person box
    # is centered in a 200x200 letterboxed 640x640 tensor.
    output = np.array([[320, 480, 100, 200, 0.9, 0.1], [100, 100, 50, 50, 0.2, 0.95]], dtype=np.float32)
    detections = postprocess_yolo(
        output,
        labels=("person", "car"),
        requested_labels=("person",),
        confidence_threshold=0.5,
        iou_threshold=0.5,
        letterbox=Letterbox(np.empty((1, 3, 640, 640)), 3.2, 0, 160),
        source_width=200,
        source_height=100,
    )
    assert len(detections) == 1
    assert detections[0]["label"] == "person"
    assert detections[0]["confidence"] == 0.8999999761581421
    assert detections[0]["box"]["x1"] >= 0
    assert detections[0]["box"]["x2"] <= 1


def test_postprocess_accepts_transposed_output_and_empty_labels():
    output = np.zeros((6, 2), dtype=np.float32)
    output[:, 0] = [100, 100, 50, 50, 0.8, 0.1]
    detections = postprocess_yolo(
        output,
        labels=("person", "car"),
        requested_labels=(),
        confidence_threshold=0.5,
        iou_threshold=0.5,
        letterbox=Letterbox(np.empty((1, 3, 100, 100)), 1.0, 0, 0),
        source_width=100,
        source_height=100,
    )
    assert len(detections) == 1


def test_nms_suppresses_only_overlap():
    boxes = np.array([[0, 0, 10, 10], [1, 1, 11, 11], [20, 20, 30, 30]], dtype=float)
    scores = np.array([0.9, 0.8, 0.7])
    assert set(nms(boxes, scores, 0.5).tolist()) == {0, 2}

from __future__ import annotations

import numpy as np

from infer_service.preprocessing import Letterbox


def postprocess_yolo(
    output: np.ndarray,
    *,
    labels: tuple[str, ...],
    requested_labels: tuple[str, ...],
    confidence_threshold: float,
    iou_threshold: float,
    letterbox: Letterbox,
    source_width: int,
    source_height: int,
) -> list[dict]:
    rows = np.asarray(output)
    if rows.ndim == 3 and rows.shape[0] == 1:
        rows = rows[0]
    if rows.size == 0:
        return []
    if rows.ndim != 2:
        raise ValueError(f"YOLO output must be two-dimensional, got {rows.shape}")
    expected_columns = 4 + len(labels)
    if rows.shape[1] == expected_columns:
        pass
    elif rows.shape[0] == expected_columns:
        rows = rows.T
    else:
        raise ValueError(f"YOLO output {rows.shape} does not contain 4 box values + {len(labels)} classes")
    boxes_xywh = rows[:, :4].astype(np.float64)
    class_ids = np.argmax(rows[:, 4:], axis=1)
    scores = np.max(rows[:, 4:], axis=1)
    selected = scores >= confidence_threshold
    if requested_labels:
        requested = set(requested_labels)
        selected &= np.array([labels[class_id] in requested for class_id in class_ids])
    indices = np.flatnonzero(selected)
    if indices.size == 0:
        return []
    boxes = np.empty((indices.size, 4), dtype=np.float64)
    boxes[:, 0] = boxes_xywh[indices, 0] - boxes_xywh[indices, 2] / 2
    boxes[:, 1] = boxes_xywh[indices, 1] - boxes_xywh[indices, 3] / 2
    boxes[:, 2] = boxes_xywh[indices, 0] + boxes_xywh[indices, 2] / 2
    boxes[:, 3] = boxes_xywh[indices, 1] + boxes_xywh[indices, 3] / 2
    boxes[:, [0, 2]] = (boxes[:, [0, 2]] - letterbox.pad_x) / letterbox.scale
    boxes[:, [1, 3]] = (boxes[:, [1, 3]] - letterbox.pad_y) / letterbox.scale
    boxes[:, [0, 2]] = boxes[:, [0, 2]].clip(0, source_width) / source_width
    boxes[:, [1, 3]] = boxes[:, [1, 3]].clip(0, source_height) / source_height
    scores = scores[indices]
    class_ids = class_ids[indices]
    keep: list[int] = []
    for class_id in np.unique(class_ids):
        members = np.flatnonzero(class_ids == class_id)
        keep.extend(members[nms(boxes[members], scores[members], iou_threshold)].tolist())
    detections: list[dict] = []
    for index in sorted(keep, key=lambda item: float(scores[item]), reverse=True):
        x1, y1, x2, y2 = boxes[index]
        if x2 <= x1 or y2 <= y1:
            continue
        detections.append(
            {
                "label": labels[int(class_ids[index])],
                "confidence": float(scores[index]),
                "box": {"x1": float(x1), "y1": float(y1), "x2": float(x2), "y2": float(y2)},
                "attributes": {},
            }
        )
    return detections


def nms(boxes: np.ndarray, scores: np.ndarray, threshold: float) -> np.ndarray:
    order = np.argsort(-scores)
    keep: list[int] = []
    while order.size:
        current = int(order[0])
        keep.append(current)
        if order.size == 1:
            break
        remaining = order[1:]
        iou = intersection_over_union(boxes[current], boxes[remaining])
        order = remaining[iou <= threshold]
    return np.asarray(keep, dtype=np.int64)


def intersection_over_union(box: np.ndarray, others: np.ndarray) -> np.ndarray:
    top_left = np.maximum(box[:2], others[:, :2])
    bottom_right = np.minimum(box[2:], others[:, 2:])
    intersection = np.prod(np.maximum(0.0, bottom_right - top_left), axis=1)
    box_area = max(0.0, float((box[2] - box[0]) * (box[3] - box[1])))
    other_areas = np.maximum(0.0, others[:, 2] - others[:, 0]) * np.maximum(0.0, others[:, 3] - others[:, 1])
    union = box_area + other_areas - intersection
    return np.divide(intersection, union, out=np.zeros_like(intersection), where=union > 0)

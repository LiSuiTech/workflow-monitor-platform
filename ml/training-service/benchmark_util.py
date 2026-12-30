"""ONNX YOLO preprocessing/postprocessing and COCO-style mAP helpers (numpy only)."""
from __future__ import annotations

import numpy as np


def letterbox(img, new_shape=640, color=(114, 114, 114)):
    """Resize and pad BGR image to square (or (h, w)); returns (out, scale, pad_left, pad_top)."""
    import cv2

    if isinstance(new_shape, int):
        new_h = new_w = new_shape
    else:
        new_h, new_w = new_shape
    h, w = img.shape[:2]
    scale = min(new_w / w, new_h / h)
    resized_w = int(round(w * scale))
    resized_h = int(round(h * scale))
    pad_left = (new_w - resized_w) // 2
    pad_top = (new_h - resized_h) // 2

    out = np.full((new_h, new_w, 3), color, dtype=np.uint8)
    resized = cv2.resize(img, (resized_w, resized_h), interpolation=cv2.INTER_LINEAR)
    out[pad_top:pad_top + resized_h, pad_left:pad_left + resized_w] = resized
    return out, scale, float(pad_left), float(pad_top)


def preprocess_bgr(bgr, imgsz: int = 640):
    lb, scale, pad_x, pad_y = letterbox(bgr, imgsz)
    rgb = lb[:, :, ::-1].transpose(2, 0, 1)
    tensor = np.ascontiguousarray(np.expand_dims(rgb, axis=0), dtype=np.float32) / 255.0
    return tensor, scale, pad_x, pad_y


def nms_indices(boxes: np.ndarray, scores: np.ndarray, iou_th: float = 0.45) -> list[int]:
    """Greedy NMS on xyxy pixel boxes. Returns kept indices sorted by score desc."""
    if len(boxes) == 0:
        return []
    order = np.argsort(-scores, kind="stable")
    x1 = boxes[:, 0]
    y1 = boxes[:, 1]
    x2 = boxes[:, 2]
    y2 = boxes[:, 3]
    areas = np.maximum(0.0, x2 - x1) * np.maximum(0.0, y2 - y1)
    keep: list[int] = []
    while order.size > 0:
        i = int(order[0])
        keep.append(i)
        if order.size == 1:
            break
        rest = order[1:]
        xx1 = np.maximum(x1[i], x1[rest])
        yy1 = np.maximum(y1[i], y1[rest])
        xx2 = np.minimum(x2[i], x2[rest])
        yy2 = np.minimum(y2[i], y2[rest])
        inter = np.maximum(0.0, xx2 - xx1) * np.maximum(0.0, yy2 - yy1)
        union = areas[i] + areas[rest] - inter
        iou = np.where(union > 0, inter / np.maximum(union, 1e-12), 0.0)
        order = rest[iou <= iou_th]
    return keep



def effective_imgsz(session, fallback: int = 640) -> int:
    try:
        shp = session.get_inputs()[0].shape
        if len(shp) >= 4 and isinstance(shp[2], int) and isinstance(shp[3], int) and shp[2] == shp[3] and shp[2] > 0:
            return int(shp[2])
    except Exception:
        pass
    return int(fallback or 640)


def run_onnx_detections(session, bgr, imgsz: int = 640, model_labels=None, min_conf: float = 0.45, nms_iou: float = 0.45) -> list[tuple]:
    imgsz = effective_imgsz(session, imgsz)
    """Run ONNX YOLO session and return list of (x1, y1, x2, y2, score, model_cls_idx) in original pixels."""
    model_labels = list(model_labels or [])
    nc = len(model_labels)
    if nc == 0:
        raise ValueError("model_labels 不能为空")

    orig_h, orig_w = bgr.shape[:2]
    tensor, scale, pad_x, pad_y = preprocess_bgr(bgr, imgsz)
    input_name = session.get_inputs()[0].name
    outputs = session.run(None, {input_name: tensor})
    out = np.asarray(outputs[0], dtype=np.float32)
    if out.ndim == 3:
        out = out[0]
    elif out.ndim != 2:
        raise ValueError(f"ONNX 输出维度异常: {out.shape}")

    if out.shape[0] == 4 + nc and out.shape[1] != 4 + nc:
        out = out.T
    elif out.shape[0] == 4 + nc and out.shape[1] == 4 + nc:
        out = out.T

    if out.shape[1] != 4 + nc:
        raise ValueError(f"ONNX 输出列数 {out.shape[1]} 与 labels 数量 ({nc}) 不匹配（期望 4+{nc}={4 + nc}）")

    cx = out[:, 0]
    cy = out[:, 1]
    bw = out[:, 2]
    bh = out[:, 3]
    cls_scores = out[:, 4:]
    best_cls = np.argmax(cls_scores, axis=1)
    scores = cls_scores[np.arange(cls_scores.shape[0]), best_cls]
    mask = scores >= float(min_conf)
    if not np.any(mask):
        return []

    cx, cy, bw, bh = cx[mask], cy[mask], bw[mask], bh[mask]
    scores, best_cls = scores[mask], best_cls[mask]
    x1 = (cx - bw / 2.0 - pad_x) / scale
    y1 = (cy - bh / 2.0 - pad_y) / scale
    x2 = (cx + bw / 2.0 - pad_x) / scale
    y2 = (cy + bh / 2.0 - pad_y) / scale

    boxes = np.stack([x1, y1, x2, y2], axis=1)
    boxes[:, [0, 2]] = np.clip(boxes[:, [0, 2]], 0.0, float(orig_w))
    boxes[:, [1, 3]] = np.clip(boxes[:, [1, 3]], 0.0, float(orig_h))

    results = []
    for cls_idx in np.unique(best_cls):
        sub = np.where(best_cls == cls_idx)[0]
        kept_local = nms_indices(boxes[sub], scores[sub], nms_iou)
        for li in kept_local:
            gi = int(sub[li])
            bx1, by1, bx2, by2 = (float(v) for v in boxes[gi])
            if bx2 - bx1 <= 0 or by2 - by1 <= 0:
                continue
            results.append((bx1, by1, bx2, by2, float(scores[gi]), int(cls_idx)))
    results.sort(key=lambda r: -r[4])
    return results


def _iou_1_to_many(box: np.ndarray, boxes: np.ndarray) -> np.ndarray:
    if boxes.size == 0:
        return np.zeros((0,), dtype=np.float64)
    b = np.asarray(box, dtype=np.float64)
    others = np.asarray(boxes, dtype=np.float64)
    xx1 = np.maximum(b[0], others[:, 0])
    yy1 = np.maximum(b[1], others[:, 1])
    xx2 = np.minimum(b[2], others[:, 2])
    yy2 = np.minimum(b[3], others[:, 3])
    inter = np.maximum(0.0, xx2 - xx1) * np.maximum(0.0, yy2 - yy1)
    area_b = max(0.0, float(b[2] - b[0])) * max(0.0, float(b[3] - b[1]))
    areas_o = np.maximum(0.0, others[:, 2] - others[:, 0]) * np.maximum(0.0, others[:, 3] - others[:, 1])
    union = area_b + areas_o - inter
    return np.where(union > 0, inter / np.maximum(union, 1e-12), 0.0)


def compute_map_at_ious(gt_per_img, pred_per_img, num_classes, iou_ths=None):
    """COCO-style 101-point interpolated AP per class.

    gt_per_img: list of (boxes Nx4 ndarray, classes N ndarray)
    pred_per_img: list of (boxes Nx4 ndarray, scores N ndarray, classes N ndarray)
    Returns (map50, map5095, per_class_ap50_dict keyed by class index).
    """
    if iou_ths is None:
        iou_ths = list(np.arange(0.5, 1.0, 0.05))
    else:
        iou_ths = [float(t) for t in iou_ths]
    ths = [float(t) for t in iou_ths]
    if not ths:
        ths = [0.5]

    gts = []
    preds = []
    for boxes, cls in gt_per_img:
        gts.append((np.asarray(boxes, dtype=np.float64).reshape(-1, 4), np.asarray(cls).reshape(-1)))
    for boxes, scores, cls in pred_per_img:
        preds.append((
            np.asarray(boxes, dtype=np.float64).reshape(-1, 4),
            np.asarray(scores, dtype=np.float64).reshape(-1),
            np.asarray(cls).reshape(-1),
        ))

    idx50 = min(range(len(ths)), key=lambda i: abs(ths[i] - 0.5))
    query_recalls = np.linspace(0.0, 1.0, 101)

    ap50_per_class = {}
    mean_ap_per_class = []

    for cls_id in range(int(num_classes)):
        gt_by_img = [gt_boxes[gt_cls == cls_id] for gt_boxes, gt_cls in gts]
        npos = sum(len(g) for g in gt_by_img)
        if npos == 0:
            continue

        flat_preds = []
        for img_idx, (p_boxes, p_scores, p_cls) in enumerate(preds):
            sel = np.where(p_cls == cls_id)[0]
            for i in sel:
                flat_preds.append((img_idx, float(p_scores[i]), p_boxes[i]))
        flat_preds.sort(key=lambda item: -item[1])

        ap_list = []
        for th in ths:
            # Independent matched-GT flags for every IoU threshold.
            used = [np.zeros(len(g), dtype=bool) for g in gt_by_img]
            tp = np.zeros(len(flat_preds), dtype=np.float64)
            fp = np.zeros(len(flat_preds), dtype=np.float64)
            for k, (img_idx, _, box) in enumerate(flat_preds):
                avail = np.where(~used[img_idx])[0]
                if avail.size == 0:
                    fp[k] = 1.0
                    continue
                ious = _iou_1_to_many(box, gt_by_img[img_idx][avail])
                best_local = int(np.argmax(ious))
                if float(ious[best_local]) >= th:
                    gt_idx = int(avail[best_local])
                    used[img_idx][gt_idx] = True
                    tp[k] = 1.0
                else:
                    fp[k] = 1.0

            if len(flat_preds) == 0:
                ap_list.append(0.0)
                continue
            tp_cum = np.cumsum(tp)
            fp_cum = np.cumsum(fp)
            rec = tp_cum / float(npos)
            prec = tp_cum / np.maximum(tp_cum + fp_cum, 1e-12)
            p101 = [float(np.max(prec[rec >= r])) if np.any(rec >= r) else 0.0 for r in query_recalls]
            ap_list.append(sum(p101) / 101.0)

        ap50_per_class[cls_id] = ap_list[idx50]
        mean_ap_per_class.append(sum(ap_list) / len(ap_list))

    if not ap50_per_class:
        return 0.0, 0.0, {}
    map50 = sum(ap50_per_class.values()) / len(ap50_per_class)
    map5095 = sum(mean_ap_per_class) / len(mean_ap_per_class)
    return float(map50), float(map5095), ap50_per_class


def compute_precision_recall(gt_per_img, pred_per_img, num_classes, score_threshold=0.3, iou_threshold=0.5):
    """Macro-averaged P/R over classes that have GT boxes, matching at IoU >= iou_threshold."""
    gts = [
        (np.asarray(boxes, dtype=np.float64).reshape(-1, 4), np.asarray(cls).reshape(-1))
        for boxes, cls in gt_per_img
    ]
    preds = [
        (
            np.asarray(boxes, dtype=np.float64).reshape(-1, 4),
            np.asarray(scores, dtype=np.float64).reshape(-1),
            np.asarray(cls).reshape(-1),
        )
        for boxes, scores, cls in pred_per_img
    ]

    precisions, recalls = [], []
    for cls_id in range(int(num_classes)):
        gt_by_img = [gb[gc == cls_id] for gb, gc in gts]
        npos = sum(len(g) for g in gt_by_img)
        if npos == 0:
            continue
        tp_total = fp_total = 0
        for img_idx, (pb, ps, pc) in enumerate(preds):
            sel = np.where((pc == cls_id) & (ps >= float(score_threshold)))[0]
            order = sel[np.argsort(-ps[sel], kind="stable")] if len(sel) else sel
            used = np.zeros(len(gt_by_img[img_idx]), dtype=bool)
            for pi in order:
                avail = np.where(~used)[0]
                if avail.size == 0:
                    fp_total += 1
                    continue
                ious = _iou_1_to_many(pb[pi], gt_by_img[img_idx][avail])
                best_local = int(np.argmax(ious))
                if float(ious[best_local]) >= iou_threshold:
                    used[int(avail[best_local])] = True
                    tp_total += 1
                else:
                    fp_total += 1
        tp = float(tp_total)
        fp = float(fp_total)
        fn = float(max(0, npos - tp_total))
        precisions.append(tp / (tp + fp) if (tp + fp) > 0 else 0.0)
        recalls.append(tp / (tp + fn) if (tp + fn) > 0 else 0.0)

    if not precisions:
        return 0.0, 0.0
    return float(sum(precisions) / len(precisions)), float(sum(recalls) / len(recalls))

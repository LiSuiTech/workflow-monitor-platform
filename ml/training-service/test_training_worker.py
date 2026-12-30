"""Stdlib unittest tests for training_worker.py and train_runner.py (no real training).

All filesystem roots are temporary directories; tests never touch the production
jobs/datasets/manifest directories or port 50052.

Run:
    PYTHONDONTWRITEBYTECODE=1 python -m unittest test_training_worker.py -v
"""
from __future__ import annotations

import base64
import http.client
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
import types
import unittest
import zipfile
from io import BytesIO
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import training_worker as worker  # noqa: E402
import train_runner  # noqa: E402
import benchmark_util  # noqa: E402


class TrainingWorkerTestBase(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.httpd = worker.TrainingHTTPServer(("127.0.0.1", 0), worker.TrainingHandler)
        cls.port = cls.httpd.server_address[1]
        cls.server_thread = threading.Thread(target=cls.httpd.serve_forever, daemon=True)
        cls.server_thread.start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.httpd.shutdown()
        cls.httpd.server_close()
        cls.server_thread.join(timeout=5)

    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.datasets_dir = self.root / "datasets"
        self.jobs_dir = self.root / "jobs"
        self.weights_dir = self.root / "weights"
        self.datasets_dir.mkdir(parents=True)
        self.jobs_dir.mkdir(parents=True)
        self.weights_dir.mkdir(parents=True)
        (self.weights_dir / "yolo11n.pt").write_bytes(b"pt-bytes")
        self.manifest_path = self.root / "models" / "models.json"

        self._patches = mock.patch.multiple(
            worker,
            DATASETS_DIR=self.datasets_dir,
            JOBS_DIR=self.jobs_dir,
            WEIGHTS_DIR=self.weights_dir,
            MANIFEST_PATH=self.manifest_path,
            TRAINING_PYTHON=sys.executable,
        )
        self._patches.start()
        self._external_procs: list[subprocess.Popen] = []
        self._reset_worker_state()
        self.addCleanup(self._cleanup)

    def _reset_worker_state(self) -> None:
        with worker._LOCK:
            worker._PROCS.clear()
            worker._adopted_pids.clear()
            worker._active_job_id = None

    def _cleanup(self) -> None:
        with worker._LOCK:
            procs = list(worker._PROCS.values())
            worker._PROCS.clear()
            worker._adopted_pids.clear()
            worker._active_job_id = None
        for proc in procs:
            try:
                proc.kill()
            except Exception:
                pass
        for proc in procs + self._external_procs:
            try:
                proc.wait(timeout=3)
            except Exception:
                try:
                    proc.kill()
                    proc.wait(timeout=2)
                except Exception:
                    pass
        self._patches.stop()
        self.tmp.cleanup()

    def http(self, method: str, path: str, body=None, headers=None, conn=None):
        own_conn = conn is None
        conn = conn or http.client.HTTPConnection("127.0.0.1", self.port, timeout=10)
        hdrs = dict(headers or {})
        payload = body
        if isinstance(body, (dict, list)):
            payload = json.dumps(body, ensure_ascii=False).encode("utf-8")
            hdrs.setdefault("Content-Type", "application/json")
        elif isinstance(body, str):
            payload = body.encode("utf-8")
        conn.request(method, path, body=payload, headers=hdrs)
        resp = conn.getresponse()
        raw = resp.read()
        data = json.loads(raw.decode("utf-8")) if raw else None
        result = (resp.status, data, dict(resp.getheaders()))
        if own_conn:
            conn.close()
        return result

    def write_dataset_yaml(self, directory: Path, stem: str = "data", names_body: str = "names:\n  0: person\n  1: car\n", n_train: int = 2) -> Path:
        directory.mkdir(parents=True, exist_ok=True)
        (directory / "images" / "train").mkdir(parents=True, exist_ok=True)
        (directory / "images" / "val").mkdir(parents=True, exist_ok=True)
        for i in range(n_train):
            (directory / "images" / "train" / f"{i}.jpg").write_bytes(b"img")
        yaml_path = directory / f"{stem}.yaml"
        yaml_path.write_text(f"train: images/train\nval: images/val\n{names_body}", encoding="utf-8")
        return yaml_path


class DatasetTests(TrainingWorkerTestBase):
    def test_list_datasets_parsing_depth_and_friendly_names(self) -> None:
        d1 = self.datasets_dir / "alpha"
        (d1 / "images" / "train").mkdir(parents=True)
        (d1 / "images" / "val").mkdir(parents=True)
        for i in range(3):
            (d1 / "images" / "train" / f"{i}.jpg").write_bytes(b"img")
        (d1 / "images" / "train" / "notes.txt").write_text("ignore", encoding="utf-8")
        (d1 / "images" / "val" / "v1.png").write_bytes(b"img")
        (d1 / "alpha.yaml").write_text(
            "train: images/train\nval: images/val\nnames: [cat, dog]\n", encoding="utf-8"
        )

        mini = self.datasets_dir / "visdrone6-mini"
        (mini / "imgs" / "tr").mkdir(parents=True)
        for i in range(5):
            (mini / "imgs" / "tr" / f"{i}.JPEG").write_bytes(b"img")
        (mini / "visdrone6-mini.yaml").write_text(
            "path: .\ntrain: imgs/tr\nval: imgs/missing\nnames:\n  1: car\n  0: person\n  10: bus\n",
            encoding="utf-8",
        )

        full = self.datasets_dir / "group" / "visdrone6"
        full.mkdir(parents=True)
        (full / "visdrone6.yaml").write_text("names:\n  0: person\n", encoding="utf-8")

        deep = self.datasets_dir / "a" / "b" / "c" / "d"
        deep.mkdir(parents=True)
        (deep / "deep.yaml").write_text("names: [x]\n", encoding="utf-8")

        status, data, hdrs = self.http("GET", "/api/v1/datasets")
        self.assertEqual(status, 200)
        self.assertEqual(hdrs.get("Access-Control-Allow-Origin"), "*")
        by_id = {item["id"]: item for item in data["items"]}
        self.assertIn("alpha", by_id)
        self.assertNotIn("deep", by_id)

        alpha = by_id["alpha"]
        self.assertEqual(alpha["train_count"], 3)
        self.assertEqual(alpha["val_count"], 1)
        self.assertEqual(alpha["classes"], ["cat", "dog"])
        self.assertEqual(alpha["data_yaml"], str((d1 / "alpha.yaml").resolve()))
        self.assertEqual(alpha["name"], "alpha")
        self.assertEqual(alpha["source"], "dir")

        m = by_id["visdrone6-mini"]
        self.assertEqual(m["name"], "无人机 6 类快速数据集 (2400 张)")
        self.assertEqual(m["train_count"], 5)
        self.assertEqual(m["val_count"], 0)
        self.assertEqual(m["classes"], ["person", "car", "bus"])

        f = by_id["visdrone6"]
        self.assertEqual(f["name"], "无人机 6 类全量数据集 (6471 张)")
        self.assertEqual(f["train_count"], 0)

    def test_yaml_loader_dict_and_quoted_names(self) -> None:
        yml = self.root / "t.yaml"
        yml.write_text(
            "path: '/tmp/my # data' # trailing comment\n"
            "train: 'images/train'\n"
            "val: val\n"
            "names: {0: 'person', 1: \"bicycle\"}\n",
            encoding="utf-8",
        )
        cfg = worker.load_yaml_file(yml)
        self.assertEqual(cfg["path"], "/tmp/my # data")
        self.assertEqual(cfg["train"], "images/train")
        self.assertEqual(cfg["names"], {"0": "person", "1": "bicycle"})

    def test_import_dataset_zip_flattens_single_top_dir_and_guards_zip_slip(self) -> None:
        buf = BytesIO()
        with zipfile.ZipFile(buf, "w") as zf:
            zf.writestr("pack/images/train/a.jpg", b"a")
            zf.writestr("pack/images/train/b.jpg", b"b")
            zf.writestr("pack/data.yaml", "path: .\ntrain: images/train\nval: images/val\nnames: [p, q]\n")
        status, data, _ = self.http(
            "POST", "/api/v1/datasets/import?name=my-import", body=buf.getvalue(),
            headers={"Content-Type": "application/zip"},
        )
        self.assertEqual(status, 200)
        self.assertIn("id", data)
        self.assertIn("data_yaml", data)
        self.assertNotIn("item", data)
        self.assertEqual(data["id"], "data")
        self.assertEqual(data["train_count"], 2)
        self.assertEqual(data["classes"], ["p", "q"])
        self.assertEqual(data["source"], "dir")
        self.assertEqual(Path(data["data_yaml"]), (self.datasets_dir / "my-import" / "data.yaml").resolve())
        self.assertFalse((self.datasets_dir / "my-import" / "pack").exists())

        evil = BytesIO()
        with zipfile.ZipFile(evil, "w") as zf:
            zf.writestr("../evil.txt", b"evil")
            zf.writestr("ok/data.yaml", "names: [a]\n")
        status, data, _ = self.http("POST", "/api/v1/datasets/import?name=evil", body=evil.getvalue())
        self.assertEqual(status, 400)
        self.assertIn("error", data)
        self.assertFalse((self.datasets_dir / "evil.txt").exists())
        self.assertFalse((self.root / "evil.txt").exists())

        no_yaml = BytesIO()
        with zipfile.ZipFile(no_yaml, "w") as zf:
            zf.writestr("a.txt", b"hi")
        status, data, _ = self.http("POST", "/api/v1/datasets/import?name=no-yaml", body=no_yaml.getvalue())
        self.assertEqual(status, 400)
        self.assertIn("error", data)

    def test_register_external_dataset(self) -> None:
        ext_dir = self.root / "external" / "ds_ext"
        yaml_path = self.write_dataset_yaml(ext_dir, stem="extdata", names_body="names: {1: bicycle, 0: person}\n", n_train=4)

        st, info, _ = self.http("POST", "/api/v1/datasets/register", body={"path": str(yaml_path)})
        self.assertEqual(st, 200, info)
        self.assertEqual(info["source"], "registered")
        self.assertEqual(info["classes"], ["person", "bicycle"])
        self.assertEqual(info["train_count"], 4)
        self.assertTrue((self.datasets_dir / ".registered_yamls.json").is_file())

        # Re-register dedupes
        st, _, _ = self.http("POST", "/api/v1/datasets/register", body={"path": str(yaml_path)})
        self.assertEqual(st, 200)
        registered = json.loads((self.datasets_dir / ".registered_yamls.json").read_text(encoding="utf-8"))
        self.assertEqual(registered, [str(yaml_path.resolve())])

        st, data, _ = self.http("GET", "/api/v1/datasets")
        self.assertEqual(st, 200)
        matches = [i for i in data["items"] if i["data_yaml"] == str(yaml_path.resolve())]
        self.assertEqual(len(matches), 1)
        self.assertEqual(matches[0]["source"], "registered")

        # Bad suffix, missing file, yaml without names/train/images
        txt = ext_dir / "bad.txt"
        txt.write_text("names: [a]\n", encoding="utf-8")
        self.assertEqual(self.http("POST", "/api/v1/datasets/register", body={"path": str(txt)})[0], 400)
        self.assertEqual(self.http("POST", "/api/v1/datasets/register", body={"path": str(ext_dir / "missing.yaml")})[0], 400)
        bare_dir = self.root / "bare_dir"
        bare_dir.mkdir()
        bare = bare_dir / "bare.yaml"
        bare.write_text("foo: bar\n", encoding="utf-8")
        self.assertEqual(self.http("POST", "/api/v1/datasets/register", body={"path": str(bare)})[0], 400)

    def test_create_from_samples(self) -> None:
        jpg_b64 = base64.b64encode(b"\xff\xd8\xff\xe0fake-jpg-bytes").decode()
        samples = []
        for i in range(12):
            s = {
                "file_ext": "jpg" if i % 2 == 0 else "png",
                "image_base64": jpg_b64,
            }
            if i == 0:
                # valid + out-of-bounds boxes: only valid one kept
                s["labels"] = [
                    {"cls": 0, "cx": 0.5, "cy": 0.5, "w": 0.2, "h": 0.1},
                    {"cls": 1, "cx": 0.95, "cy": 0.5, "w": 0.2, "h": 0.2},
                ]
            elif i == 1:
                s["boxes"] = [[1, 0.25, 0.75, 0.1, 0.2], [0, 0.5, 0.5, -0.1, 0.2]]
            else:
                s["labels"] = [{"cls": i % 2, "cx": 0.4, "cy": 0.4, "w": 0.2, "h": 0.2}]
            samples.append(s)

        body = {
            "name": "样本测试集A",
            "class_names": ["person", "car"],
            "label_mapping": {"person": "人", "car": "车"},
            "samples": samples,
        }
        st, info, _ = self.http("POST", "/api/v1/datasets/create-from-samples", body=body)
        self.assertEqual(st, 200, info)
        self.assertEqual(info["sample_count"], 12)
        self.assertEqual(info["train_count"] + info["val_count"], 12)
        self.assertEqual(info["val_count"], 2)
        self.assertEqual(info["train_count"], 10)
        self.assertEqual(info["classes"], ["person", "car"])
        self.assertEqual(info["label_mapping"], {"person": "人", "car": "车"})

        ds_dir = self.datasets_dir / "样本测试集A"
        for sub in ("images/train", "images/val", "labels/train", "labels/val"):
            self.assertTrue((ds_dir / sub).is_dir())
        self.assertTrue((ds_dir / "样本测试集A.yaml").is_file())
        self.assertTrue((ds_dir / "label_mapping.json").is_file())

        all_txt = "\n".join(p.read_text(encoding="utf-8") for p in (ds_dir / "labels").rglob("*.txt"))
        self.assertIn("0 0.500000 0.500000 0.200000 0.100000", all_txt)
        self.assertIn("1 0.250000 0.750000 0.100000 0.200000", all_txt)
        self.assertNotIn("0.950000", all_txt)
        self.assertNotIn("-0.100000", all_txt)

        # Duplicate name -> 409 exact error
        st, err, _ = self.http("POST", "/api/v1/datasets/create-from-samples", body=body)
        self.assertEqual(st, 409)
        self.assertEqual(err, {"error": "同名数据集已存在"})

        # Small sample set (<10): all train, val dir exists and is empty
        small = {**body, "name": "small-set", "samples": samples[:3]}
        st, s_info, _ = self.http("POST", "/api/v1/datasets/create-from-samples", body=small)
        self.assertEqual(st, 200)
        self.assertEqual(s_info["train_count"], 3)
        self.assertEqual(s_info["val_count"], 0)
        self.assertTrue((self.datasets_dir / "small-set" / "images" / "val").is_dir())

        # Validation errors
        self.assertEqual(self.http("POST", "/api/v1/datasets/create-from-samples", body={**body, "name": "../bad"})[0], 400)
        self.assertEqual(self.http("POST", "/api/v1/datasets/create-from-samples", body={**body, "name": "bad-ext", "samples": [{**samples[0], "file_ext": "gif"}]})[0], 400)
        self.assertEqual(self.http("POST", "/api/v1/datasets/create-from-samples", body={**body, "name": "empty", "samples": []})[0], 400)
        st, _, _ = self.http("POST", "/api/v1/datasets/create-from-samples", body={**body, "name": "bad-b64", "samples": [{"image_base64": "@@@"}]})
        self.assertEqual(st, 400)
        self.assertFalse((self.datasets_dir / "bad-b64").exists())

        # Appears in GET /api/v1/datasets with label_mapping
        _, listed, _ = self.http("GET", "/api/v1/datasets")
        found = [i for i in listed["items"] if i["id"] == "样本测试集A"]
        self.assertEqual(len(found), 1)
        self.assertEqual(found[0]["label_mapping"], {"person": "人", "car": "车"})


class DatasetOriginAndSamplesTests(TrainingWorkerTestBase):
    def test_origin_fields_for_visdrone_registered_samples_and_zip(self) -> None:
        # visdrone6 & visdrone6-mini without origin.json
        for stem in ("visdrone6", "visdrone6-mini"):
            self.write_dataset_yaml(self.datasets_dir / stem, stem=stem)
        _, data, _ = self.http("GET", "/api/v1/datasets")
        by_id = {it["id"]: it for it in data["items"]}
        for stem in ("visdrone6", "visdrone6-mini"):
            it = by_id[stem]
            self.assertEqual(it["origin"], "public_visdrone")
            self.assertEqual(it["origin_desc"], "公开无人机数据集 VisDrone2019-DET（非本平台实拍采集）")
            self.assertIn("6471", it["extra_note"])
            self.assertIn("2400", it["extra_note"])

        # registered external yaml -> custom_path, plus label_file_count check
        ext_dir = self.root / "ext_labels"
        (ext_dir / "images" / "train").mkdir(parents=True)
        (ext_dir / "labels" / "train").mkdir(parents=True)
        for i in range(4):
            (ext_dir / "images" / "train" / f"{i}.jpg").write_bytes(b"x")
        for i in range(3):
            (ext_dir / "labels" / "train" / f"{i}.txt").write_text("0 0.5 0.5 0.1 0.1\n", encoding="utf-8")
        ext_yaml = ext_dir / "ext.yaml"
        ext_yaml.write_text("train: images/train\nval: images/val\nnames: [person]\n", encoding="utf-8")
        st, _, _ = self.http("POST", "/api/v1/datasets/register", body={"path": str(ext_yaml)})
        self.assertEqual(st, 200)
        _, data, _ = self.http("GET", "/api/v1/datasets")
        ext_item = next(it for it in data["items"] if it["data_yaml"] == str(ext_yaml.resolve()))
        self.assertEqual(ext_item["source"], "registered")
        self.assertEqual(ext_item["origin"], "custom_path")
        self.assertEqual(ext_item["origin_desc"], "用户指定的宿主机已有数据集 YAML")
        self.assertEqual(ext_item["label_file_count"], 3)
        self.assertEqual(ext_item["train_count"], 4)

        # create-from-samples -> writes origin.json platform_alarms
        jpg_b64 = base64.b64encode(b"\xff\xd8\xff\xe0abc").decode()
        st, created, _ = self.http("POST", "/api/v1/datasets/create-from-samples", body={
            "name": "告警集1",
            "class_names": ["person"],
            "samples": [{"image_base64": jpg_b64, "labels": []} for _ in range(4)],
        })
        self.assertEqual(st, 200)
        origin_file = self.datasets_dir / "告警集1" / "origin.json"
        self.assertTrue(origin_file.is_file())
        saved_origin = json.loads(origin_file.read_text(encoding="utf-8"))
        self.assertEqual(saved_origin["origin"], "platform_alarms")
        self.assertEqual(created["origin"], "platform_alarms")
        self.assertEqual(created["origin_desc"], "由平台历史事件告警的抓拍图与检测框自动整理生成")
        self.assertIn("extra_note", created)
        self.assertEqual(created["label_file_count"], created["train_count"])
        _, data, _ = self.http("GET", "/api/v1/datasets")
        listed = next(it for it in data["items"] if it["id"] == "告警集1")
        self.assertEqual(listed["origin"], "platform_alarms")

        # zip import -> default origin.json written (zip_upload), and existing origin.json not overwritten
        buf = BytesIO()
        with zipfile.ZipFile(buf, "w") as zf:
            zf.writestr("d.yaml", "names: [a]\n")
        st, zinfo, _ = self.http("POST", "/api/v1/datasets/import?name=zip-default", body=buf.getvalue())
        self.assertEqual(st, 200)
        self.assertEqual(zinfo["origin"], "zip_upload")
        self.assertEqual(zinfo["origin_desc"], "用户上传的 YOLO 数据集压缩包")
        self.assertTrue((self.datasets_dir / "zip-default" / "origin.json").is_file())

        buf2 = BytesIO()
        with zipfile.ZipFile(buf2, "w") as zf:
            zf.writestr("z.yaml", "names: [a]\n")
            zf.writestr("origin.json", json.dumps({"origin": "custom_origin", "origin_desc": "包内自带说明", "extra_note": "N1"}))
        st, zinfo2, _ = self.http("POST", "/api/v1/datasets/import?name=zip-pre", body=buf2.getvalue())
        self.assertEqual(st, 200)
        self.assertEqual(zinfo2["origin"], "custom_origin")
        self.assertEqual(zinfo2["origin_desc"], "包内自带说明")
        self.assertEqual(zinfo2["extra_note"], "N1")

    def test_samples_preview_sampling_labels_counts_and_corrupt_skip(self) -> None:
        from PIL import Image

        ds_dir = self.datasets_dir / "ds-preview"
        train_img = ds_dir / "images" / "train"
        train_lbl = ds_dir / "labels" / "train"
        train_img.mkdir(parents=True)
        train_lbl.mkdir(parents=True)

        def img_name(i: int) -> str:
            return f"img_{i:02d}." + ("png" if i % 3 == 0 else "jpg")

        for i in range(20):
            color = ((i * 37) % 256, (i * 53) % 256, (i * 91) % 256, 255)
            im = Image.new("RGBA", (800, 450), color)
            if i % 3 == 0:
                im.save(train_img / img_name(i), format="PNG")
            else:
                im.convert("RGB").save(train_img / img_name(i), format="JPEG")
            if i == 0:
                continue  # missing .txt for img_00.jpg
            if i % 2 == 0:
                text = "0 0.5 0.5 0.2 0.2\n"
            else:
                text = "1 0.3 0.4 0.1 0.1\n0 0.6 0.6 0.1 0.1\n"
            train_lbl.joinpath(f"img_{i:02d}.txt").write_text(text, encoding="utf-8")
        # Add an out-of-range class line (should be ignored by class_counts)
        with open(train_lbl / "img_19.txt", "a", encoding="utf-8") as fh:
            fh.write("99 0.5 0.5 0.1 0.1\n")
        (ds_dir / "data.yaml").write_text("path: .\ntrain: images/train\nval: images/val\nnames: [person, car]\n", encoding="utf-8")

        # label_file_count on list endpoint
        _, listed, _ = self.http("GET", "/api/v1/datasets")
        prev_item = next(it for it in listed["items"] if it["id"] == "data")
        self.assertEqual(prev_item["label_file_count"], 19)

        # Clear id match note: two datasets could share stem 'data' in tests, look up via yaml fallback too
        st, resp, _ = self.http("GET", "/api/v1/datasets/samples?id=data&limit=5")
        self.assertEqual(st, 200, resp)
        self.assertEqual(resp["sample_count_total"], 20)
        self.assertEqual(resp["classes"], ["person", "car"])
        self.assertEqual(resp["class_counts"], {"person": 19, "car": 10})
        # Explicit yaml query fallback
        st, resp, _ = self.http("GET", f"/api/v1/datasets/samples?yaml={ds_dir / 'data.yaml'}&limit=5")
        self.assertEqual(st, 200, resp)
        self.assertEqual(resp["sample_count_total"], 20)
        self.assertEqual(resp["class_counts"], {"person": 19, "car": 10})
        self.assertEqual(len(resp["samples"]), 5)
        expected_names = [img_name(i) for i in (0, 4, 8, 12, 16)]
        self.assertEqual([s["filename"] for s in resp["samples"]], expected_names)

        for s in resp["samples"]:
            self.assertEqual(s["width"], 480)
            self.assertEqual(s["height"], 270)
            raw = base64.b64decode(s["image_base64"])
            with Image.open(BytesIO(raw)) as im2:
                self.assertEqual(im2.format, "JPEG")
                self.assertEqual(im2.size, (480, 270))
            for lb in s["labels"]:
                self.assertIsInstance(lb["cls"], int)
                for key in ("cx", "cy", "w", "h"):
                    self.assertIsInstance(lb[key], float)
                    self.assertGreaterEqual(lb[key], 0.0)
                    self.assertLessEqual(lb[key], 1.0)

        first = resp["samples"][0]
        self.assertEqual(first["labels"], [])
        second = resp["samples"][1]  # img_04.jpg even -> 1 person box
        self.assertEqual(len(second["labels"]), 1)
        self.assertEqual(second["labels"][0]["cls"], 0)

        # Corrupt one of the sampled images -> skipped, endpoint still 200
        (train_img / img_name(0)).write_bytes(b"not-a-valid-jpeg")
        st, resp2, _ = self.http("GET", f"/api/v1/datasets/samples?yaml={ds_dir / 'data.yaml'}&limit=5")
        self.assertEqual(st, 200)
        self.assertEqual(len(resp2["samples"]), 4)
        self.assertNotIn(img_name(0), [s["filename"] for s in resp2["samples"]])

        # Fallback to val when train is empty; 404 when dataset has no images at all
        empty_ds = self.datasets_dir / "ds-val-only"
        (empty_ds / "images" / "train").mkdir(parents=True)
        (empty_ds / "images" / "val").mkdir(parents=True)
        (empty_ds / "labels" / "train").mkdir(parents=True)
        Image.new("RGB", (320, 240), (10, 20, 30)).save(empty_ds / "images" / "val" / "v.jpg")
        v_yaml = empty_ds / "valonly.yaml"
        v_yaml.write_text("train: images/train\nval: images/val\nnames: [a]\n", encoding="utf-8")
        st, vresp, _ = self.http("GET", f"/api/v1/datasets/samples?yaml={v_yaml}&limit=3")
        self.assertEqual(st, 200)
        self.assertEqual(len(vresp["samples"]), 1)
        self.assertEqual(vresp["sample_count_total"], 1)

        none_ds = self.datasets_dir / "ds-no-images"
        (none_ds / "images" / "train").mkdir(parents=True)
        none_yaml = none_ds / "none.yaml"
        none_yaml.write_text("train: images/train\nval: images/val\nnames: [a]\n", encoding="utf-8")
        st, err, _ = self.http("GET", f"/api/v1/datasets/samples?yaml={none_yaml}")
        self.assertEqual(st, 404)
        self.assertEqual(err, {"error": "数据集目录下未找到图片"})
        self.assertEqual(self.http("GET", "/api/v1/datasets/samples?id=no-such-dataset-xyz")[0], 404)


class JobQueueTests(TrainingWorkerTestBase):
    def _use_fake_runner(self) -> Path:
        # Behaves like train_runner.py: sets status=running then sleeps
        script = self.root / "fake_train_runner.py"
        script.write_text(
            "import sys, time, json\n"
            "from pathlib import Path\n"
            "job_dir = Path(sys.argv[1])\n"
            "meta_path = job_dir / 'job.json'\n"
            "meta = json.loads(meta_path.read_text(encoding='utf-8'))\n"
            "meta['status'] = 'running'\n"
            "meta['started_at'] = '2026-12-29T12:00:00Z'\n"
            "meta_path.write_text(json.dumps(meta), encoding='utf-8')\n"
            "time.sleep(30)\n",
            encoding="utf-8",
        )
        p = mock.patch.object(worker, "TRAINING_RUNNER_PATH", str(script))
        p.start()
        self.addCleanup(p.stop)
        return script

    def _wait_running(self, job_id: str, timeout: float = 5.0) -> None:
        deadline = time.time() + timeout
        while time.time() < deadline:
            meta = worker._read_meta(self.jobs_dir / job_id) or {}
            if meta.get("status") == "running":
                return
            time.sleep(0.05)
        self.fail(f"job {job_id} did not enter running within {timeout}s")

    def _create_queued(self, job_id: str, created_at: str | None = None, yaml_path: Path | None = None, **extra) -> dict:
        if yaml_path is None:
            yaml_path = self.write_dataset_yaml(self.datasets_dir / "dsq", names_body="names:\n  1: car\n  0: person\n")
        body = {"job_id": job_id, "name": job_id, "base_model": "yolo11n.pt", "data_yaml": str(yaml_path), "epochs": 3, "imgsz": 640, "batch": 4}
        body.update(extra)
        st, job, _ = self.http("POST", "/api/v1/jobs", body=body)
        self.assertEqual(st, 201, job)
        if created_at is not None:
            job_dir = self.jobs_dir / job_id
            meta = json.loads((job_dir / "job.json").read_text(encoding="utf-8"))
            meta["created_at"] = created_at
            (job_dir / "job.json").write_text(json.dumps(meta), encoding="utf-8")
            job["created_at"] = created_at
        return job

    def test_fifo_order_queue_positions_and_auto_next_after_stop(self) -> None:
        self._use_fake_runner()
        # Create in non-FIFO order and with colliding created_at to exercise (created_at, job_id) sort
        self._create_queued("job-c", "2026-12-29T10:00:05Z")
        self._create_queued("job-b", "2026-12-29T10:00:00Z")
        self._create_queued("job-a", "2026-12-29T10:00:00Z")

        self.assertEqual(list(worker._PROCS.keys()), [])

        def positions():
            _, d, _ = self.http("GET", "/api/v1/jobs")
            return {j["job_id"]: j["queue_position"] for j in d["items"]}

        self.assertEqual(positions(), {"job-a": 1, "job-b": 2, "job-c": 3})

        worker._dispatch_once()
        self.assertEqual(list(worker._PROCS.keys()), ["job-a"])
        meta_a = json.loads((self.jobs_dir / "job-a" / "job.json").read_text(encoding="utf-8"))
        self.assertGreater(meta_a["pid"], 0)
        self.assertIn(meta_a["status"], ("queued", "running"))
        self.assertNotIn("job-b", worker._PROCS)

        # Idempotent dispatch while busy does not start another
        worker._dispatch_once()
        self.assertEqual(list(worker._PROCS.keys()), ["job-a"])

        # queue_position is 0 for running, 1 and 2 for remaining queued
        deadline = time.time() + 3
        while time.time() < deadline:
            _, detail, _ = self.http("GET", "/api/v1/jobs/job-a")
            if detail["status"] == "running":
                break
            time.sleep(0.05)
        self.assertEqual(detail["status"], "running")
        self.assertEqual(detail["queue_position"], 0)
        self.assertEqual(detail["labels"], ["person", "car"])
        self.assertEqual(positions()["job-b"], 1)
        self.assertEqual(positions()["job-c"], 2)

        # Stop running job-a -> dispatcher auto-starts job-b next
        st, stopped_a, _ = self.http("POST", "/api/v1/jobs/job-a/stop", body="{}")
        self.assertEqual(st, 200)
        self.assertEqual(stopped_a["status"], "stopped")
        worker._dispatch_once()
        self.assertIn("job-b", worker._PROCS)
        self.assertNotIn("job-c", worker._PROCS)
        self._wait_running("job-b")

        # Stop running job-b -> next is job-c
        st, _, _ = self.http("POST", "/api/v1/jobs/job-b/stop", body="{}")
        self.assertEqual(st, 200)
        worker._dispatch_once()
        self.assertIn("job-c", worker._PROCS)
        self._wait_running("job-c")
        self.http("POST", "/api/v1/jobs/job-c/stop", body="{}")

    def test_stop_queued_job_only_marks_stopped(self) -> None:
        self._use_fake_runner()
        self._create_queued("q1", "2026-12-29T10:00:01Z")
        self._create_queued("q2", "2026-12-29T10:00:02Z")
        st, j1, _ = self.http("GET", "/api/v1/jobs/q1")
        self.assertEqual(j1["queue_position"], 1)

        st, stopped, _ = self.http("POST", "/api/v1/jobs/q1/stop", body="{}")
        self.assertEqual(st, 200)
        self.assertEqual(stopped["status"], "stopped")
        self.assertTrue(stopped["finished_at"])
        self.assertEqual(stopped["queue_position"], 0)
        self.assertEqual(worker._PROCS, {})

        _, j2, _ = self.http("GET", "/api/v1/jobs/q2")
        self.assertEqual(j2["queue_position"], 1)

        self.http("POST", "/api/v1/jobs/q2/stop", body="{}")
        worker._dispatch_once()
        self.assertEqual(worker._PROCS, {})
        self.assertEqual(worker._read_meta(self.jobs_dir / "q2")["status"], "stopped")

    def _spawn_orphan_sleep(self) -> subprocess.Popen:
        proc = subprocess.Popen(
            [sys.executable, "-c", "import time; time.sleep(30)"],
            start_new_session=True,
        )
        self._external_procs.append(proc)
        return proc

    def test_orphan_adoption_blocks_queue_and_conservative_finalize(self) -> None:
        self._use_fake_runner()
        orphan_proc = self._spawn_orphan_sleep()
        orphan_dir = self.jobs_dir / "orphan-job"
        orphan_dir.mkdir()
        (orphan_dir / "job.json").write_text(json.dumps({
            "job_id": "orphan-job",
            "name": "外部运行任务",
            "status": "running",
            "created_at": "2026-12-29T09:00:00Z",
            "pid": orphan_proc.pid,
            "params": {"epochs": 5},
        }), encoding="utf-8")
        self._create_queued("queued-next", "2026-12-29T09:05:00Z")

        # Fresh worker memory (simulating restart)
        self._reset_worker_state()
        worker._dispatch_once()
        self.assertEqual(worker._adopted_pids.get("orphan-job"), orphan_proc.pid)
        self.assertEqual(worker._active_job_id, "orphan-job")
        self.assertEqual(worker._PROCS, {})
        worker._dispatch_once()
        self.assertEqual(worker._PROCS, {})
        self.assertEqual(worker._read_meta(self.jobs_dir / "queued-next")["status"], "queued")

        # Simulate crash exit without train_runner updating status; epoch 3 < 5 and no finished_at
        run_dir = orphan_dir / "run"
        run_dir.mkdir()
        (run_dir / "results.csv").write_text(
            "epoch,train/box_loss,metrics/mAP50(B),metrics/mAP50-95(B)\n1,1.0,0.1,0.05\n3,0.8,0.2,0.1\n",
            encoding="utf-8",
        )
        orphan_proc.kill()
        orphan_proc.wait(timeout=5)
        self._external_procs.remove(orphan_proc)

        worker._dispatch_once()
        orphan_meta = worker._read_meta(orphan_dir)
        self.assertEqual(orphan_meta["status"], "failed")
        self.assertEqual(orphan_meta["error"], "训练进程意外退出")
        self.assertTrue(orphan_meta["finished_at"])
        # Freed slot starts next FIFO job
        self.assertIn("queued-next", worker._PROCS)
        self._wait_running("queued-next")
        self.http("POST", "/api/v1/jobs/queued-next/stop", body="{}")

    def test_orphan_terminal_status_respected_and_epoch_complete_marked_succeeded(self) -> None:
        self._use_fake_runner()
        # Case A: train_runner already wrote succeeded before exit -> respect it
        p1 = self._spawn_orphan_sleep()
        d1 = self.jobs_dir / "orphan-succ"
        d1.mkdir()
        (d1 / "job.json").write_text(json.dumps({
            "job_id": "orphan-succ", "status": "running", "created_at": "2026-12-29T09:00:00Z",
            "pid": p1.pid, "params": {"epochs": 2},
        }), encoding="utf-8")
        worker._dispatch_once()
        self.assertIn("orphan-succ", worker._adopted_pids)
        meta = worker._read_meta(d1)
        meta.update({"status": "succeeded", "finished_at": "2026-12-29T10:00:00Z"})
        (d1 / "job.json").write_text(json.dumps(meta), encoding="utf-8")
        p1.kill()
        p1.wait(timeout=5)
        self._external_procs.remove(p1)
        worker._dispatch_once()
        self.assertEqual(worker._read_meta(d1)["status"], "succeeded")
        self.assertNotIn("orphan-succ", worker._adopted_pids)

        # Case B: status still running, but results.csv reached total epochs -> succeeded
        d2 = self.jobs_dir / "orphan-complete"
        (d2 / "run").mkdir(parents=True)
        (d2 / "job.json").write_text(json.dumps({
            "job_id": "orphan-complete", "status": "running", "created_at": "2026-12-29T09:01:00Z",
            "pid": 99999999, "params": {"epochs": 2},
        }), encoding="utf-8")
        (d2 / "run" / "results.csv").write_text("epoch,metrics/mAP50(B)\n1,0.5\n2,0.6\n", encoding="utf-8")
        worker._dispatch_once()
        meta2 = worker._read_meta(d2)
        self.assertEqual(meta2["status"], "succeeded")
        self.assertEqual(meta2["error"], "")

    def test_start_dispatcher_idempotent(self) -> None:
        release = threading.Event()
        entered = threading.Event()

        def fake_loop():
            entered.set()
            release.wait(timeout=5)

        old_thread = worker._dispatcher_thread
        worker._dispatcher_thread = None
        try:
            with mock.patch.object(worker, "_dispatcher_loop", side_effect=fake_loop):
                t1 = worker.start_dispatcher()
                t2 = worker.start_dispatcher()
                self.assertIs(t1, t2)
                self.assertTrue(t1.daemon)
                self.assertTrue(entered.wait(timeout=2))
                self.assertTrue(t1.is_alive())
        finally:
            release.set()
            if worker._dispatcher_thread is not None:
                worker._dispatcher_thread.join(timeout=3)
            worker._dispatcher_thread = old_thread

    def test_overrides_validation_labels_and_base_model_relaxation(self) -> None:
        yaml_path = self.write_dataset_yaml(self.datasets_dir / "ds-ov", names_body="names:\n  1: car\n  0: person\n")
        base_body = {
            "base_model": "yolo11m.pt", "data_yaml": str(yaml_path),
            "epochs": 4, "imgsz": 640, "batch": 8, "job_id": "ov-job",
        }
        ov = {"freeze": 10, "optimizer": "AdamW", "cos_lr": True, "weights_note": "abc", "multi_scale": [0.5, 1.0]}
        st, job, _ = self.http("POST", "/api/v1/jobs", body={**base_body, "overrides": ov})
        self.assertEqual(st, 201, job)
        # yolo11m.pt not in WEIGHTS_DIR -> pass model name as-is for auto-download
        self.assertEqual(job["params"]["base_model"], "yolo11m.pt")
        self.assertEqual(job["params"]["overrides"], ov)
        self.assertEqual(job["overrides"], ov)
        self.assertEqual(job["labels"], ["person", "car"])
        self.assertEqual(job["status"], "queued")
        self.assertEqual(job["queue_position"], 1)
        self.assertNotIn("pid", worker._read_meta(self.jobs_dir / "ov-job"))

        for bad_ov in ["not-dict", ["a"], {"x": {"nested": 1}}, {"x": "a" * 201}, {"x": [{"a": 1}]}, {"bad key!": 1}]:
            st, data, _ = self.http("POST", "/api/v1/jobs", body={**base_body, "job_id": "bad-ov", "overrides": bad_ov})
            self.assertEqual(st, 400, bad_ov)
            self.assertIn("error", data)

        for bad_base in ["sub/dir.pt", "bad name.pt", "/absolutely/missing/model.pt"]:
            st, _, _ = self.http("POST", "/api/v1/jobs", body={**base_body, "job_id": "bad-bm", "base_model": bad_base})
            self.assertEqual(st, 400, bad_base)

        # Local weight uses resolved absolute path; running jobs don't trigger 409
        st, j2, _ = self.http("POST", "/api/v1/jobs", body={**base_body, "job_id": "ov-job-2", "base_model": "yolo11n.pt"})
        self.assertEqual(st, 201)
        self.assertEqual(j2["params"]["base_model"], str((self.weights_dir / "yolo11n.pt").resolve()))
        self.assertEqual(j2["queue_position"], 2)

        # Duplicate job_id -> 409
        self.assertEqual(self.http("POST", "/api/v1/jobs", body={**base_body, "job_id": "ov-job"})[0], 409)

    def test_base_models_in_health(self) -> None:
        (self.weights_dir / "custom.pt").write_bytes(b"c")
        jdir = self.jobs_dir / "ft-done"
        (jdir / "run" / "weights").mkdir(parents=True)
        (jdir / "run" / "weights" / "best.pt").write_bytes(b"best")
        (jdir / "job.json").write_text(json.dumps({
            "job_id": "ft-done", "name": "无人机微调v1", "status": "succeeded", "created_at": "2026-12-29T01:00:00Z",
        }), encoding="utf-8")
        jdir2 = self.jobs_dir / "ft-nobest"
        jdir2.mkdir()
        (jdir2 / "job.json").write_text(json.dumps({"job_id": "ft-nobest", "status": "failed", "created_at": "2026-12-29T02:00:00Z"}), encoding="utf-8")

        st, h, _ = self.http("GET", "/health")
        self.assertEqual(st, 200)
        models = h["base_models"]
        self.assertEqual(models[0], {
            "id": "yolo11n.pt", "name": "yolo11n.pt", "label": "YOLO11n 通用轻量模型",
            "path": str((self.weights_dir / "yolo11n.pt").resolve()),
        })
        self.assertEqual(models[1]["id"], "yolo11s.pt")
        self.assertEqual(models[1]["path"], "yolo11s.pt")
        self.assertEqual(models[1]["label"], "YOLO11s 均衡小模型")
        self.assertEqual(models[2]["id"], "yolo11m.pt")
        self.assertEqual(models[2]["path"], "yolo11m.pt")
        self.assertEqual(models[2]["label"], "YOLO11m 高精度模型")
        ids = [m["id"] for m in models]
        self.assertEqual(ids.count("yolo11n.pt"), 1)
        self.assertIn("custom.pt", ids)
        self.assertEqual(models[-1]["id"], "ft-done:best.pt")
        self.assertEqual(models[-1]["name"], "无人机微调v1 · best.pt")
        self.assertEqual(models[-1]["label"], "微调权重：无人机微调v1")
        self.assertEqual(models[-1]["path"], str((jdir / "run" / "weights" / "best.pt").resolve()))


class JobScanTests(TrainingWorkerTestBase):
    def test_scan_sort_reconcile_results_and_log_tail(self) -> None:
        (self.jobs_dir / "not-a-job").mkdir()
        d_older = self.jobs_dir / "older"
        d_older.mkdir()
        (d_older / "job.json").write_text(json.dumps({"job_id": "older", "status": "succeeded", "created_at": "2026-12-28T01:00:00Z"}), encoding="utf-8")
        d_live = self.jobs_dir / "live"
        d_live.mkdir()
        (d_live / "job.json").write_text(json.dumps({"job_id": "live", "status": "running", "created_at": "2026-12-26T01:00:00Z", "pid": os.getpid()}), encoding="utf-8")

        newest = self.jobs_dir / "newer"
        (newest / "run" / "weights").mkdir(parents=True)
        (newest / "job.json").write_text(json.dumps({"job_id": "newer", "status": "succeeded", "created_at": "2026-12-29T01:00:00Z"}), encoding="utf-8")
        (newest / "progress.json").write_text(json.dumps({"epoch": 2, "total_epochs": 5, "percent": 40.0}), encoding="utf-8")
        (newest / "run" / "weights" / "best.pt").write_bytes(b"best")

        lines = [" epoch , time , train/box_loss , train/cls_loss , metrics/mAP50(B) , metrics/mAP50-95(B) "]
        for ep in range(1, 121):
            m50 = 0.99 if ep == 7 else round(ep * 0.001, 5)
            m95 = 0.55 if ep == 20 else round(ep * 0.0005, 5)
            lines.append(f" {ep} , 10 , 1.5 , 2.25 , {m50} , {m95} ")
        (newest / "run" / "results.csv").write_text("\n".join(lines) + "\n", encoding="utf-8")

        log_parts = [f"\x1b[32m{i:04d} progress bar\r\x1b[0m" for i in range(1500)]
        log_parts.append("\nFINAL LINE hello")
        (newest / "train.log").write_text("".join(log_parts), encoding="utf-8")

        stale_dir = self.jobs_dir / "stale"
        stale_dir.mkdir()
        (stale_dir / "job.json").write_text(json.dumps({
            "job_id": "stale", "status": "running", "created_at": "2026-12-27T01:00:00Z", "pid": 99999999,
        }), encoding="utf-8")

        status, data, _ = self.http("GET", "/api/v1/jobs")
        self.assertEqual(status, 200)
        ids = [j["job_id"] for j in data["items"]]
        self.assertEqual(ids, ["newer", "older", "stale", "live"])
        by_id = {j["job_id"]: j for j in data["items"]}
        self.assertEqual(by_id["stale"]["status"], "failed")
        self.assertEqual(by_id["stale"]["error"], "训练进程意外退出")
        self.assertEqual(by_id["live"]["status"], "running")
        self.assertEqual(by_id["newer"]["queue_position"], 0)
        self.assertEqual(by_id["newer"]["labels"], [])

        st, detail, _ = self.http("GET", "/api/v1/jobs/newer")
        self.assertEqual(st, 200)
        self.assertEqual(detail["best_metrics"], {"map50": 0.99, "map5095": 0.55})
        self.assertEqual(len(detail["history"]), 100)
        self.assertIsInstance(detail["log_tail"], str)
        self.assertNotIn("\x1b", detail["log_tail"])
        self.assertTrue(detail["log_tail"].endswith("FINAL LINE hello"))
        self.assertEqual(self.http("GET", "/api/v1/jobs/missing")[0], 404)
        self.assertEqual(self.http("GET", "/api/v1/unknown")[0], 404)


class KeepAliveHTTPTest(TrainingWorkerTestBase):
    def test_keepalive_after_post_stop_options(self) -> None:
        d = self.jobs_dir / "kj"
        d.mkdir()
        (d / "job.json").write_text(json.dumps({"job_id": "kj", "status": "queued", "created_at": "2026-12-29T00:00:00Z"}), encoding="utf-8")
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=10)
        try:
            st, body, _ = self.http("POST", "/api/v1/jobs/kj/stop", body="{}", conn=conn)
            self.assertEqual(st, 200)
            self.assertEqual(body["status"], "stopped")
            st, detail, _ = self.http("GET", "/api/v1/jobs/kj", conn=conn)
            self.assertEqual(st, 200)
            conn.request("OPTIONS", "/api/v1/jobs")
            r = conn.getresponse()
            self.assertEqual(r.status, 204)
            self.assertEqual(r.getheader("Access-Control-Allow-Origin"), "*")
            r.read()
            st, jobs, _ = self.http("GET", "/api/v1/jobs", conn=conn)
            self.assertEqual(st, 200)
        finally:
            conn.close()


class PublishTests(TrainingWorkerTestBase):
    def setUp(self) -> None:
        super().setUp()
        self.job_dir = self.jobs_dir / "job-pub"
        wdir = self.job_dir / "run" / "weights"
        wdir.mkdir(parents=True)
        self.best_pt = wdir / "best.pt"
        self.best_pt.write_bytes(b"best-pt")
        (self.job_dir / "job.json").write_text(json.dumps({
            "job_id": "job-pub", "name": "publish-test", "status": "succeeded",
            "created_at": "2026-12-29T00:00:00Z", "params": {},
            "label_mapping": {"person": "人", "car": "车"},
        }), encoding="utf-8")

        outer = self

        class FakeYOLO:
            export_calls = 0

            def __init__(self, model_path):
                self.model_path = model_path
                self.names = {0: "person", 1: "car"}

            def export(self, format="onnx", imgsz=640, simplify=True, opset=17):
                outer.assertEqual(format, "onnx")
                outer.assertTrue(simplify)
                outer.assertEqual(opset, 17)
                FakeYOLO.export_calls += 1
                out = Path(self.model_path).with_suffix(".onnx")
                out.write_bytes(f"onnx-{FakeYOLO.export_calls}-imgsz-{imgsz}".encode())
                return str(out)

        fake_mod = types.ModuleType("ultralytics")
        fake_mod.YOLO = FakeYOLO
        self.fake_yolo = FakeYOLO
        patcher = mock.patch.dict(sys.modules, {"ultralytics": fake_mod})
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_publish_manifest_atomic_update_and_reuse(self) -> None:
        self.manifest_path.parent.mkdir(parents=True, exist_ok=True)
        self.manifest_path.write_text(json.dumps({
            "models": [
                {"model_id": "existing", "version": "v1", "path": "/keep.onnx"},
                {"model_id": "dup-id", "version": "old", "path": "/old.onnx"},
            ]
        }), encoding="utf-8")

        cwd_before = os.getcwd()
        st, resp, _ = self.http("POST", "/api/v1/jobs/job-pub/publish", body={"model_id": "dup-id", "imgsz": 768})
        self.assertEqual(st, 200, resp)
        self.assertEqual(resp["labels"], ["person", "car"])
        self.assertEqual(os.getcwd(), cwd_before)
        onnx_path = Path(resp["onnx_path"])
        self.assertTrue(onnx_path.is_file())
        self.assertFalse((self.job_dir / "run" / "weights" / "best.onnx").exists())

        manifest = json.loads(self.manifest_path.read_text(encoding="utf-8"))
        self.assertEqual([m["model_id"] for m in manifest["models"]].count("dup-id"), 1)
        meta = json.loads((self.job_dir / "job.json").read_text(encoding="utf-8"))
        self.assertEqual(meta["status"], "succeeded")
        self.assertTrue(meta["published"])

        time.sleep(0.02)
        os.utime(onnx_path, None)
        st, _, _ = self.http("POST", "/api/v1/jobs/job-pub/publish", body={"model_id": "dup-id", "imgsz": 768})
        self.assertEqual(st, 200)
        self.assertEqual(self.fake_yolo.export_calls, 1)

        st, resp640, _ = self.http("POST", "/api/v1/jobs/job-pub/publish", body={"model_id": "dup-id", "imgsz": 640})
        self.assertEqual(st, 200)
        self.assertEqual(self.fake_yolo.export_calls, 2)
        self.assertNotEqual(Path(resp640["onnx_path"]), onnx_path)

    def test_publish_without_best_pt_returns_400(self) -> None:
        d = self.jobs_dir / "no-best"
        d.mkdir()
        (d / "job.json").write_text(json.dumps({"job_id": "no-best", "status": "failed"}), encoding="utf-8")
        st, data, _ = self.http("POST", "/api/v1/jobs/no-best/publish", body={"model_id": "m1"})
        self.assertEqual(st, 400)
        self.assertEqual(data, {"error": "该任务尚未生成 best.pt 权重"})


class TrainRunnerLogicTests(unittest.TestCase):
    def test_build_train_overrides_precedence_and_protected_keys(self) -> None:
        job_dir = Path("/tmp/fake-job-xyz")
        params = {
            "data_yaml": "/real/data.yaml",
            "epochs": 8, "imgsz": 640, "batch": 16, "patience": 5, "device": "mps",
            "overrides": {
                "epochs": 99, "batch": 128, "device": "cpu",
                "data": "/evil.yaml", "project": "/evil", "name": "evil", "exist_ok": False,
                "lr0": 0.01, "mosaic": 0.4, "freeze": [1, 2, 3], "optimizer": "AdamW",
            },
        }
        ov = train_runner.build_train_overrides(job_dir, params)
        self.assertEqual(ov["data"], "/real/data.yaml")
        self.assertEqual(ov["project"], str(job_dir.resolve()))
        self.assertEqual(ov["name"], "run")
        self.assertIs(ov["exist_ok"], True)
        # Top-level params win conflicts
        self.assertEqual(ov["epochs"], 8)
        self.assertEqual(ov["batch"], 16)
        self.assertEqual(ov["device"], "mps")
        # Extra keys from overrides pass through
        self.assertEqual(ov["lr0"], 0.01)
        self.assertEqual(ov["mosaic"], 0.4)
        self.assertEqual(ov["freeze"], [1, 2, 3])
        self.assertEqual(ov["optimizer"], "AdamW")

        # When params has no explicit batch, overrides batch is kept
        ov2 = train_runner.build_train_overrides(job_dir, {"data_yaml": "/d.yaml", "overrides": {"batch": 4}})
        self.assertEqual(ov2["batch"], 4)

    def test_merge_meta_preserves_concurrent_pid(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            meta_path = Path(td) / "job.json"
            meta_path.write_text(json.dumps({"status": "queued", "pid": 111}), encoding="utf-8")
            # Simulate worker writing pid concurrently right before runner merges
            meta_path.write_text(json.dumps({"status": "running", "pid": 222}), encoding="utf-8")
            merged = train_runner.merge_meta(meta_path, {"labels": ["person", "car"]})
            self.assertEqual(merged["pid"], 222)
            self.assertEqual(merged["labels"], ["person", "car"])
            on_disk = json.loads(meta_path.read_text(encoding="utf-8"))
            self.assertEqual(on_disk["pid"], 222)

    def test_runner_main_writes_labels_and_preserves_pid(self) -> None:
        captured = {}

        class FakeYOLO:
            def __init__(self, model_path):
                self.names = {1: "car", 0: "person"}

            def add_callback(self, name, fn):
                captured["callback"] = name

            def train(self, **kwargs):
                captured["train_kwargs"] = kwargs
                # Simulate concurrent pid update from worker during training
                mp = job_dir / "job.json"
                cur = json.loads(mp.read_text(encoding="utf-8"))
                cur["pid"] = 777
                mp.write_text(json.dumps(cur), encoding="utf-8")

        fake_mod = types.ModuleType("ultralytics")
        fake_mod.YOLO = FakeYOLO

        with tempfile.TemporaryDirectory() as td:
            job_dir = Path(td)
            (job_dir / "job.json").write_text(json.dumps({
                "job_id": "jr", "status": "queued", "pid": 777,
                "params": {
                    "base_model": "yolo11n.pt", "data_yaml": "/data.yaml",
                    "epochs": 2, "imgsz": 640, "batch": 8, "patience": 3, "device": "mps",
                    "overrides": {"mosaic": 0.5, "project": "/should/not/win"},
                },
            }), encoding="utf-8")

            prev_cwd = os.getcwd()
            try:
                with mock.patch.dict(sys.modules, {"ultralytics": fake_mod}), mock.patch.object(sys, "argv", ["train_runner.py", str(job_dir)]):
                    rc = train_runner.main()
            finally:
                os.chdir(prev_cwd)

            self.assertEqual(rc, 0)
            final = json.loads((job_dir / "job.json").read_text(encoding="utf-8"))
            self.assertEqual(final["status"], "succeeded")
            self.assertEqual(final["labels"], ["person", "car"])
            self.assertEqual(final["pid"], 777)
            tk = captured["train_kwargs"]
            self.assertEqual(tk["mosaic"], 0.5)
            self.assertEqual(tk["project"], str(job_dir.resolve()))
            self.assertEqual(tk["data"], "/data.yaml")


class TestKeepAliveDistinctPostBodies(unittest.TestCase):
    def test_two_different_post_bodies_on_same_connection(self):
        import http.client
        import json
        import threading
        from http.server import ThreadingHTTPServer

        class DummyServer(ThreadingHTTPServer):
            daemon_threads = True
            allow_reuse_address = True

        class Handler(worker.TrainingHandler):
            def _route(self, method, path, query):
                if method == "POST" and path == "/echo":
                    body = self._read_json_body()
                    return 200, body
                return 404, {"error": "not found"}

        server = DummyServer(("127.0.0.1", 0), Handler)
        t = threading.Thread(target=server.serve_forever, daemon=True)
        t.start()
        try:
            conn = http.client.HTTPConnection("127.0.0.1", server.server_port, timeout=5)
            conn.request("POST", "/echo", body=json.dumps({"tag": "first", "n": 1}), headers={"Content-Type": "application/json"})
            r1 = conn.getresponse()
            b1 = json.loads(r1.read().decode("utf-8"))
            conn.request("POST", "/echo", body=json.dumps({"tag": "second", "n": 2}), headers={"Content-Type": "application/json"})
            r2 = conn.getresponse()
            b2 = json.loads(r2.read().decode("utf-8"))
            self.assertEqual((r1.status, b1), (200, {"tag": "first", "n": 1}))
            self.assertEqual((r2.status, b2), (200, {"tag": "second", "n": 2}))
            conn.close()
        finally:
            server.shutdown()
            server.server_close()


class MapComputationTests(unittest.TestCase):
    def _arr(self, rows):
        import numpy as np
        return np.asarray(rows, dtype=np.float64).reshape(-1, 4)

    def test_perfect_predictions_map_one(self) -> None:
        import numpy as np
        gt = [(self._arr([[0, 0, 0.5, 0.5], [0.5, 0.5, 1, 1]]), np.array([0, 0]))]
        pred = [(self._arr([[0, 0, 0.5, 0.5], [0.5, 0.5, 1, 1]]), np.array([0.9, 0.8]), np.array([0, 0]))]
        m50, m95, pc = benchmark_util.compute_map_at_ious(gt, pred, 1)
        self.assertAlmostEqual(m50, 1.0, places=6)
        self.assertAlmostEqual(m95, 1.0, places=6)
        self.assertAlmostEqual(pc[0], 1.0, places=6)

    def test_half_misplaced_boxes_drop_map(self) -> None:
        import numpy as np
        # 4 GT boxes, 2 predicted accurately and 2 predicted at completely wrong positions
        gt = [(self._arr([
            [0.05, 0.05, 0.2, 0.2], [0.25, 0.05, 0.4, 0.2],
            [0.45, 0.05, 0.6, 0.2], [0.65, 0.05, 0.8, 0.2],
        ]), np.array([0, 0, 0, 0]))]
        pred = [(self._arr([
            [0.05, 0.05, 0.2, 0.2], [0.25, 0.05, 0.4, 0.2],
            [0.05, 0.6, 0.2, 0.8], [0.65, 0.6, 0.8, 0.8],
        ]), np.array([0.99, 0.98, 0.97, 0.96]), np.array([0, 0, 0, 0]))]
        m50, _, _ = benchmark_util.compute_map_at_ious(gt, pred, 1)
        self.assertLess(m50, 0.8)
        self.assertGreater(m50, 0.1)

    def test_class_without_gt_not_counted_in_denominator(self) -> None:
        import numpy as np
        gt = [(self._arr([[0.1, 0.1, 0.4, 0.4]]), np.array([0]))]  # only class 0 has GT
        pred = [(self._arr([[0.1, 0.1, 0.4, 0.4]]), np.array([0.9]), np.array([0]))]
        m50, m95, pc = benchmark_util.compute_map_at_ious(gt, pred, 2)
        self.assertAlmostEqual(m50, 1.0, places=6)
        self.assertAlmostEqual(m95, 1.0, places=6)
        self.assertEqual(set(pc.keys()), {0})

    def test_independent_used_flags_per_iou_threshold(self) -> None:
        import numpy as np
        # IoU for 1D offset d on unit box: (1-d)/(1+d) = 0.6 -> d = 0.25 (passes 0.5, fails 0.75)
        gt = [(self._arr([[0.0, 0.0, 1.0, 1.0]]), np.array([0]))]
        pred = [(self._arr([
            [0.25, 0.0, 1.25, 1.0],   # exact IoU = 0.75/1.25 = 0.6
            [0.0, 0.0, 1.0, 1.0],     # exact IoU = 1.0
        ]), np.array([0.9, 0.8]), np.array([0, 0]))]

        m50, m5095, pc = benchmark_util.compute_map_at_ious(gt, pred, 1, iou_ths=[0.5, 0.75])
        self.assertAlmostEqual(m50, 1.0, places=5)
        self.assertAlmostEqual(pc[0], 1.0, places=5)
        # At 0.75 AP is 0.5; mean of 1.0 and 0.5 = 0.75. Shared used flags would make second threshold 0.0.
        self.assertAlmostEqual(m5095, 0.75, places=4)

        only_75_m50, only_75_95, _ = benchmark_util.compute_map_at_ious(gt, pred, 1, iou_ths=[0.75])
        self.assertAlmostEqual(only_75_95, 0.5, places=4)


class InferencePostprocessTests(unittest.TestCase):
    def test_letterbox_nms_and_target_label_remap(self) -> None:
        import numpy as np

        class FakeInput:
            name = "images"

        class FakeSession:
            def get_inputs(self):
                return [FakeInput()]

            def run(self, output_names, feed):
                # Square 640 input -> scale=1, pad=0. Two overlapping model-cls 0 boxes + one model-cls 1 box.
                # Output shape [1, 4+2, 4] (4 candidates)
                out = np.zeros((1, 6, 4), dtype=np.float32)
                boxes = [
                    (100, 100, 80, 80), (104, 102, 80, 80), (400, 400, 100, 60), (600, 10, 20, 20),
                ]
                scores = [(0.9, 0.1), (0.8, 0.2), (0.1, 0.85), (0.2, 0.3)]
                for i, ((cx, cy, w, h), (s0, s1)) in enumerate(zip(boxes, scores)):
                    out[0, 0:4, i] = [cx, cy, w, h]
                    out[0, 4, i] = s0
                    out[0, 5, i] = s1
                return [out]

        frame = np.zeros((640, 640, 3), dtype=np.uint8)
        # target order swapped vs model_labels
        lbls = worker.predict_frame_labels(
            frame, FakeSession(), model_labels=["person", "car"], target_labels=["car", "person"], min_conf=0.45
        )
        # High score (0.9) in NMS cluster kept, duplicate (0.8) suppressed; car (0.85) kept; 4th low score dropped
        self.assertEqual(len(lbls), 2)
        by_cls = {lb["cls"]: lb for lb in lbls}
        self.assertIn(1, by_cls)  # model class 0 'person' -> target index 1
        self.assertIn(0, by_cls)  # model class 1 'car' -> target index 0
        self.assertAlmostEqual(by_cls[1]["cx"], 100 / 640, places=5)
        self.assertAlmostEqual(by_cls[1]["w"], 80 / 640, places=5)
        self.assertAlmostEqual(by_cls[0]["cx"], 400 / 640, places=5)
        self.assertAlmostEqual(by_cls[0]["h"], 60 / 640, places=5)

        # Label count mismatch raises clear ValueError
        bad_frame = np.zeros((640, 640, 3), dtype=np.uint8)
        with self.assertRaises(ValueError):
            worker.predict_frame_labels(
                bad_frame, FakeSession(), model_labels=["person", "car", "dog"], target_labels=["person"], min_conf=0.45
            )


class ExportStreamBenchmarkTests(TrainingWorkerTestBase):
    def test_export_does_not_touch_manifest_or_job_json(self) -> None:
        job_dir = self.jobs_dir / "job-exp"
        wdir = job_dir / "run" / "weights"
        wdir.mkdir(parents=True)
        best_pt = wdir / "best.pt"
        best_pt.write_bytes(b"best-pt-content")
        meta_bytes = json.dumps({"job_id": "job-exp", "status": "succeeded", "created_at": "2026-12-29T00:00:00Z"}).encode("utf-8")
        (job_dir / "job.json").write_bytes(meta_bytes)

        self.manifest_path.parent.mkdir(parents=True, exist_ok=True)
        sentinel = json.dumps({"models": [{"model_id": "keep-only"}]}).encode("utf-8")
        self.manifest_path.write_bytes(sentinel)

        class FakeYOLO:
            calls = 0

            def __init__(self, model_path):
                self.model_path = model_path
                self.names = {1: "car", 0: "person"}

            def export(self, format="onnx", imgsz=640, simplify=True, opset=17):
                FakeYOLO.calls += 1
                out = Path(self.model_path).with_suffix(".onnx")
                out.write_bytes(b"eval-onnx")
                return str(out)

        fake_mod = types.ModuleType("ultralytics")
        fake_mod.YOLO = FakeYOLO
        with mock.patch.dict(sys.modules, {"ultralytics": fake_mod}):
            st, resp, _ = self.http("POST", "/api/v1/jobs/job-exp/export", body="")
            self.assertEqual(st, 200, resp)
            self.assertEqual(resp["labels"], ["person", "car"])
            onnx_path = Path(resp["onnx_path"])
            self.assertTrue(onnx_path.is_file())
            self.assertTrue(onnx_path.name.startswith("eval_"))
            self.assertEqual(onnx_path.parent, (job_dir / "weights").resolve())

            # Second export reuses existing newer onnx
            st, resp2, _ = self.http("POST", "/api/v1/jobs/job-exp/export", body={"imgsz": 640})
            self.assertEqual(st, 200)
            self.assertEqual(resp2["onnx_path"], str(onnx_path))
            self.assertEqual(FakeYOLO.calls, 1)

        # Manifest untouched and job.json untouched (no published_model_id / published)
        self.assertEqual(self.manifest_path.read_bytes(), sentinel)
        self.assertEqual((job_dir / "job.json").read_bytes(), meta_bytes)

    def _make_video_and_manifest(self, frames: int = 30) -> tuple[Path, Path]:
        import cv2
        import numpy as np

        video_path = self.root / "sample_src.mp4"
        writer = cv2.VideoWriter(str(video_path), cv2.VideoWriter_fourcc(*"mp4v"), 10.0, (96, 64))
        self.assertTrue(writer.isOpened())
        for i in range(frames):
            frame = np.full((64, 96, 3), ((i * 7) % 255, 80, 120), dtype=np.uint8)
            writer.write(frame)
        writer.release()

        onnx_path = self.root / "prelabel_model.onnx"
        onnx_path.write_bytes(b"fake-onnx")
        self.manifest_path.parent.mkdir(parents=True, exist_ok=True)
        self.manifest_path.write_text(json.dumps({
            "models": [{
                "model_id": "prelabel-m",
                "path": str(onnx_path),
                "labels": ["person", "car"],
                "aliases": ["prelabel-alias"],
            }]
        }), encoding="utf-8")
        return video_path, onnx_path

    def test_samples_from_stream_count_mapping_and_neg_cap(self) -> None:
        video_path, onnx_path = self._make_video_and_manifest(frames=30)

        fake_session = object()
        calls = {"n": 0}

        def fake_detections(session, bgr, **kwargs):
            self.assertIs(session, fake_session)
            calls["n"] += 1
            if calls["n"] % 2 == 1:
                return [
                    (0.0, 0.0, 32.0, 32.0, 0.9, 1),     # model label index 1 -> 'car'
                    (48.0, 16.0, 80.0, 48.0, 0.85, 0),   # model label index 0 -> 'person'
                ]
            return []  # background frame

        with mock.patch.object(worker, "_get_onnx_session", return_value=fake_session), \
             mock.patch.object(worker.benchmark_util, "run_onnx_detections", side_effect=fake_detections):
            # Use alias in model_id to exercise manifest aliases matching; labels read from manifest
            st, resp, _ = self.http("POST", "/api/v1/datasets/samples-from-stream", body={
                "source_url": str(video_path),
                "count": 10,
                "interval_sec": 0,
                "model_id": "prelabel-alias",
                "target_labels": ["car", "person"],
                "min_conf": 0.3,
                "max_duration_sec": 30,
            })
            self.assertEqual(st, 200, resp)
            self.assertEqual(resp["captured_count"], 10)
            self.assertEqual(len(resp["samples"]), 10)
            self.assertEqual(resp["model_onnx"], str(onnx_path.resolve()))
            self.assertIn("共从源读取", resp["note"])
            self.assertIn("负样本背景帧 3 张", resp["note"])

            neg_samples = [s for s in resp["samples"] if not s["labels"]]
            pos_samples = [s for s in resp["samples"] if s["labels"]]
            self.assertEqual(len(neg_samples), 3)
            self.assertLessEqual(len(neg_samples) / len(resp["samples"]), 0.3 + 1e-9)

            for s in resp["samples"]:
                self.assertEqual(s["file_ext"], "jpg")
                import base64
                self.assertTrue(base64.b64decode(s["image_base64"]).startswith(b"\xff\xd8"))

            for s in pos_samples:
                self.assertEqual(len(s["labels"]), 2)
                by_cls = {lb["cls"]: lb for lb in s["labels"]}
                # model 'car' -> target index 0; model 'person' -> target index 1
                self.assertIn(0, by_cls)
                self.assertIn(1, by_cls)
                self.assertAlmostEqual(by_cls[0]["w"], 32.0 / 96.0, places=5)
                self.assertAlmostEqual(by_cls[0]["h"], 0.5, places=5)
                self.assertAlmostEqual(by_cls[1]["cx"], 64.0 / 96.0, places=5)

        # All-background video -> background ratio stays <=30%
        with mock.patch.object(worker, "_get_onnx_session", return_value=fake_session), \
             mock.patch.object(worker.benchmark_util, "run_onnx_detections", return_value=[]):
            st, resp_all_neg, _ = self.http("POST", "/api/v1/datasets/samples-from-stream", body={
                "source_url": str(video_path), "count": 10, "interval_sec": 0,
                "model_onnx": str(onnx_path), "model_labels": ["person", "car"],
                "target_labels": ["person", "car"], "max_duration_sec": 20,
            })
            self.assertEqual(st, 200)
            samples = resp_all_neg["samples"]
            neg_ratio = sum(1 for s in samples if not s["labels"]) / max(1, len(samples))
            self.assertLessEqual(neg_ratio, 0.3 + 1e-9)

        # Bad stream URL -> 400; unknown model_id -> 400
        st, err, _ = self.http("POST", "/api/v1/datasets/samples-from-stream", body={
            "source_url": str(self.root / "no-such-video.mp4"), "count": 5,
            "model_onnx": str(onnx_path), "model_labels": ["person"], "target_labels": ["person"],
        })
        self.assertEqual(st, 400)
        self.assertIn("无法打开视频流", err["error"])
        self.assertEqual(self.http("POST", "/api/v1/datasets/samples-from-stream", body={
            "source_url": str(video_path), "model_id": "not-in-manifest", "target_labels": ["person"],
        })[0], 400)

    def test_benchmark_endpoint_end_to_end_mock_detections(self) -> None:
        from PIL import Image

        ds = self.datasets_dir / "bench-ds"
        (ds / "images" / "val").mkdir(parents=True)
        (ds / "labels" / "val").mkdir(parents=True)
        for i in range(4):
            Image.new("RGB", (100, 100), (i * 30, 100, 150)).save(ds / "images" / "val" / f"v_{i}.jpg")
            (ds / "labels" / "val" / f"v_{i}.txt").write_text("0 0.5 0.5 0.4 0.4\n", encoding="utf-8")
        yaml_path = ds / "bench.yaml"
        yaml_path.write_text("path: .\ntrain: images/train\nval: images/val\nnames:\n  0: person\n", encoding="utf-8")

        onnx_path = self.root / "bench.onnx"
        onnx_path.write_bytes(b"onnx")
        self.manifest_path.parent.mkdir(parents=True, exist_ok=True)
        self.manifest_path.write_text(json.dumps({
            "models": [{"model_id": "bench-m", "path": str(onnx_path), "labels": ["person"], "aliases": []}]
        }), encoding="utf-8")

        with mock.patch.object(worker, "_get_onnx_session", return_value=object()), \
             mock.patch.object(worker.benchmark_util, "run_onnx_detections", return_value=[(30.0, 30.0, 70.0, 70.0, 0.95, 0)]):
            st, resp, _ = self.http("POST", "/api/v1/benchmark", body={
                "model_id": "bench-m", "data_yaml": str(yaml_path), "target_labels": ["person"], "max_images": 4,
            })
            self.assertEqual(st, 200, resp)
            self.assertEqual(resp["map50"], 1.0)
            self.assertEqual(resp["map5095"], 1.0)
            self.assertEqual(resp["precision"], 1.0)
            self.assertEqual(resp["recall"], 1.0)
            self.assertEqual(resp["per_class_ap50"], {"person": 1.0})
            self.assertEqual(resp["evaluated_images"], 4)
            self.assertEqual(resp["labels_matched"], ["person"])

    def test_job_labels_fallback_and_custom_origin_override(self) -> None:
        yaml_path = self.write_dataset_yaml(self.datasets_dir / "ds-lbl", names_body="names:\n  1: car\n  0: person\n")
        jd = self.jobs_dir / "hist-job"
        jd.mkdir()
        (jd / "job.json").write_text(json.dumps({
            "job_id": "hist-job", "status": "succeeded", "created_at": "2026-12-29T00:00:00Z",
            "labels": [], "params": {"data_yaml": str(yaml_path)},
        }), encoding="utf-8")
        st, detail, _ = self.http("GET", "/api/v1/jobs/hist-job")
        self.assertEqual(st, 200)
        self.assertEqual(detail["labels"], ["person", "car"])
        self.assertEqual(worker.job_summary(jd, worker._read_meta(jd))["labels"], ["person", "car"])

        jpg_b64 = base64.b64encode(b"\xff\xd8\xff\xe0abc").decode()
        st, info, _ = self.http("POST", "/api/v1/datasets/create-from-samples", body={
            "name": "自定义来源集", "class_names": ["person"],
            "origin": "custom_stream_prelabel", "origin_desc": "实时流预标注样本整理",
            "samples": [{"image_base64": jpg_b64, "labels": []}],
        })
        self.assertEqual(st, 200)
        self.assertEqual(info["origin"], "custom_stream_prelabel")
        self.assertEqual(info["origin_desc"], "实时流预标注样本整理")
        self.assertIn("extra_note", info)


if __name__ == "__main__":
    unittest.main()


class TestMPSBridgeDelegation(unittest.TestCase):
    def test_mps_job_delegated_to_bridge_and_stop_forwards(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            jobs_dir = Path(tmp)
            job_dir = jobs_dir / "job-mps-1"
            job_dir.mkdir()
            worker.atomic_write_json(job_dir / "job.json", {
                "job_id": "job-mps-1", "name": "mps test", "status": "queued",
                "created_at": "2026-12-29T12:00:00Z",
                "params": {"base_model": "yolo11n.pt", "data_yaml": "/tmp/a.yaml", "epochs": 5, "device": "mps"},
            })
            worker.atomic_write_json(jobs_dir / "job-mps-1" / "data.yaml.txt", {})

            posts = []
            def fake_post(path, payload, timeout=10.0):
                posts.append((path, payload))
                if path == "/start":
                    meta = json.loads((job_dir / "job.json").read_text())
                    meta["status"] = "running"
                    worker.atomic_write_json(job_dir / "job.json", meta)
                    return 200, {"ok": True, "pid": 999999}
                return 200, {"ok": True}

            with mock.patch.dict(os.environ, {"HOST_MPS_BRIDGE_URL": "http://fake-bridge:50053"}), \
                 mock.patch.object(worker, "_bridge_post", side_effect=fake_post), \
                 mock.patch.object(worker, "_bridge_health", return_value={"mps": True, "running": False}), \
                 mock.patch.object(worker, "JOBS_DIR", str(jobs_dir)), \
                 mock.patch.object(worker.subprocess, "Popen", side_effect=AssertionError("should not spawn local process")), \
                 mock.patch.object(worker, "_read_meta", side_effect=lambda d: json.loads((d / "job.json").read_text())):
                worker._BRIDGE_JOBS.clear()
                ok = worker._start_job(job_dir, {"status": "queued", "params": {"device": "mps"}})
                self.assertTrue(ok)
                self.assertEqual(posts[0][0], "/start")
                self.assertTrue(json.loads((job_dir / "job.json").read_text()).get("bridge"))
                self.assertIn("job-mps-1", worker._BRIDGE_JOBS)

                with mock.patch.object(worker, "_update_meta", side_effect=lambda d, u: self._apply_update(d, u)), \
                     mock.patch.object(worker, "job_detail", side_effect=lambda d, m, queue_position=0: m):
                    out = worker.stop_job("job-mps-1")
                    self.assertEqual(out["status"], "stopped")
                self.assertIn(("/stop", {"job_id": "job-mps-1"}), posts)
            worker._BRIDGE_JOBS.clear()

    @staticmethod
    def _apply_update(d, u):
        p = d / "job.json"
        m = json.loads(p.read_text())
        m.update(u)
        worker.atomic_write_json(p, m)
        return m


class TestBridgeHealthNoFalseFail(unittest.TestCase):
    def test_health_unreachable_never_fails_bridge_job(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            jd = Path(tmp) / "bj1"
            jd.mkdir()
            meta = {"job_id": "bj1", "status": "running", "bridge": True,
                    "params": {"data_yaml": "/tmp/a.yaml"}}
            worker.atomic_write_json(jd / "job.json", meta)
            # simulate bridge unreachable (timeout / connection refused)
            with mock.patch.object(worker, "_bridge_url", return_value="http://127.0.0.1:1"), \
                 mock.patch.object(worker, "_BRIDGE_HEALTH_CACHE", (0.0, {})):
                out = worker._reconcile_meta(jd, meta)
            self.assertEqual(out["status"], "running", "must stay running when bridge health probe is unreachable")
            # clean any terminal write

# SPDX-License-Identifier: CPAL-1.0
# The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
# “License”); you may not use this file except in compliance with the License. You may obtain a copy
# of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
# Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
# computer network and provide for limited attribution for the Original Developer. In addition,
# Exhibit A has been modified to be consistent with Exhibit B.
# Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
# KIND, either express or implied. See the License for the specific language governing rights and
# limitations under the License.
# The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
# The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
# Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

import io
import json
import sys
import tempfile
import threading
import time
import unittest
import zipfile
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import Request, urlopen

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "scripts" / "board"))
sys.path.insert(0, str(REPO_ROOT / "tools"))

import debug_capture as dc  # noqa: E402
import dev_server  # noqa: E402


class DebugCaptureEngineTests(unittest.TestCase):
    def test_all_7_anomaly_detectors_and_hints(self) -> None:
        an = dc.AnomalyAnalyzer()

        # Frame 1: 正常检出 + 临界漏检 + ROI 边缘截断 + 同类高重叠交叉
        ev1 = an.analyze_frame({
            "frame_id": 1,
            "signal_generation": 1,
            "hdmi_locked": True,
            "lock_state": "locked",
            "roi_px": {"x": 100, "y": 100, "width": 800, "height": 500},
            "boxes": [
                {"x1": 102, "y1": 200, "x2": 220, "y2": 360, "score": 0.88, "class_id": 0, "class_name": "person", "is_locked_target": True, "appearance_sim": 0.90},
                {"x1": 140, "y1": 210, "x2": 250, "y2": 360, "score": 0.85, "class_id": 0, "class_name": "person"},
            ],
            "near_miss_boxes": [
                {"x1": 500, "y1": 300, "x2": 560, "y2": 400, "score": 0.19, "class_id": 0, "class_name": "person"},
            ],
            "timings_ms": {"board_total_ms": 14.0},
        }, roi_mode="rect")
        self.assertIn("NEAR_MISS_BELOW_CONF", ev1)
        self.assertIn("ROI_EDGE_CLIP", ev1)
        self.assertIn("TRACK_ID_SWITCH_SUSPECT", ev1)

        # Frame 2 & 3: 稳定耗时基线 + 外推
        for fid in (2, 3):
            an.analyze_frame({
                "frame_id": fid,
                "signal_generation": 1,
                "hdmi_locked": True,
                "lock_state": "coasting",
                "boxes": [{"x1": 200, "y1": 200, "x2": 280, "y2": 340, "score": 0.8, "class_id": 0, "is_predicted": True}],
                "near_miss_boxes": [],
                "timings_ms": {"board_total_ms": 15.0},
            })
        self.assertGreaterEqual(an.counts["TRACK_COASTING"], 2)

        # Frame 4: 突降 0 框 + 锁定丢失 + 延迟尖峰 + HDMI 代次变化
        ev4 = an.analyze_frame({
            "frame_id": 4,
            "signal_generation": 2,
            "hdmi_locked": True,
            "lock_state": "lost",
            "boxes": [],
            "near_miss_boxes": [],
            "timings_ms": {"board_total_ms": 62.0},
        })
        self.assertIn("SUDDEN_DROP_TO_ZERO", ev4)
        self.assertIn("TRACK_LOST", ev4)
        self.assertIn("INFER_LATENCY_SPIKE", ev4)
        self.assertIn("HDMI_GEN_CHANGE", ev4)

        hints = an.generate_root_cause_hints({"simulated": True})
        self.assertGreaterEqual(len(hints), 6)

    def test_dual_jpeg_no_exif_max_16_cap_zip_and_3_session_prune(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for s_idx in range(4):
                sess = dc.DebugCaptureSession(root, "window_10s", {"simulated": True, "active_model_id": "y26"})
                # 尝试注入 22 帧异常，验证严格封顶 16 组双图
                for f_idx in range(22):
                    sess.ingest_frame({
                        "frame_id": f_idx + 1,
                        "signal_generation": 1,
                        "hdmi_locked": True,
                        "simulated": True,
                        "source_width": 1920,
                        "source_height": 1080,
                        "roi_px": {"x": 0, "y": 0, "width": 1920, "height": 1080},
                        "boxes": [{"x1": 200 + f_idx * 5, "y1": 200, "x2": 320 + f_idx * 5, "y2": 420, "score": 0.88, "class_id": 0, "class_name": "person", "track_id": 1}],
                        "near_miss_boxes": [{"x1": 600, "y1": 300, "x2": 680, "y2": 420, "score": 0.21, "class_id": 0, "class_name": "person"}],
                        "timings_ms": {"board_total_ms": 15.0},
                    })
                summary = sess.finalize([{"timestamp": "2026-12-19T00:00:00Z", "level": "info", "source": "vision", "message": "ok"}])
                self.assertLessEqual(summary["keyframe_pairs_saved"], dc.MAX_KEYFRAME_PAIRS)
                self.assertLessEqual(summary["zip_size_bytes"], dc.MAX_ZIP_BYTES)
                # 仅在最后一轮校验 zip 内容与干净无 EXIF JPEG
                if s_idx == 3:
                    zp = dc.validate_session_zip_path(root, summary["session_id"])
                    assert zp is not None
                    with zipfile.ZipFile(zp, "r") as zf:
                        names = set(zf.namelist())
                        self.assertIn("summary.json", names)
                        self.assertIn("frames.jsonl", names)
                        self.assertIn("logs.txt", names)
                        self.assertIn("README_ZH.txt", names)
                        self.assertIn("frames/raw_001.jpg", names)
                        self.assertIn("frames/overlay_001.jpg", names)
                        raw_jpg = zf.read("frames/raw_001.jpg")
                        ov_jpg = zf.read("frames/overlay_001.jpg")
                        if dc.HAS_PILLOW:
                            self.assertTrue(raw_jpg.startswith(b"\xff\xd8\xff"))
                            self.assertTrue(ov_jpg.startswith(b"\xff\xd8\xff"))
                            self.assertNotIn(b"Exif\x00\x00", raw_jpg)
                            self.assertNotEqual(raw_jpg, ov_jpg)
                time.sleep(0.02)

            # 滚动清理：写入 4 个会话后只保留最近 3 个
            saved = dc.list_saved_sessions(root)
            self.assertEqual(len(saved), 3)

            # 路径穿越防护
            self.assertIsNone(dc.validate_session_and_frame_path(root, "../evil", "raw_001.jpg"))
            self.assertIsNone(dc.validate_session_and_frame_path(root, saved[0]["session_id"], "../summary.json"))


class DevServerDebugCaptureHttpTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.srv = dev_server.create_server("127.0.0.1", 0, self.tmp.name, str(REPO_ROOT / "web" / "dist"))
        self.port = self.srv.server_address[1]
        self.thread = threading.Thread(target=self.srv.serve_forever, daemon=True)
        self.thread.start()
        self.base = f"http://127.0.0.1:{self.port}"

    def tearDown(self) -> None:
        self.srv.shutdown()
        self.srv.server_close()
        self.tmp.cleanup()

    def _json_req(self, method: str, path: str, body: dict | None = None) -> tuple[int, dict]:
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = Request(self.base + path, data=data, headers={"Content-Type": "application/json"}, method=method)
        try:
            with urlopen(req, timeout=8) as resp:
                return resp.status, json.loads(resp.read().decode("utf-8"))
        except HTTPError as e:
            return e.code, json.loads(e.read().decode("utf-8"))

    def test_single_and_window_capture_frame_preview_zip_and_delete(self) -> None:
        # 1. 单帧双图瞬抓
        code, res = self._json_req("POST", "/api/v1/debug-capture/start", {"mode": "single"})
        self.assertEqual(code, 200)
        sid = res["session"]["session_id"]
        self.assertEqual(res["session"]["keyframe_pairs_saved"], 1)

        # 2. 获取原图与叠加图 JPEG + 拦截非法路径
        for fname in ("raw_001.jpg", "overlay_001.jpg"):
            qs = urlencode({"session_id": sid, "file": fname})
            with urlopen(f"{self.base}/api/v1/debug-capture/frame?{qs}", timeout=5) as r:
                self.assertEqual(r.status, 200)
                self.assertEqual(r.headers.get("Content-Type"), "image/jpeg")
                self.assertGreater(len(r.read()), 100)

        with self.assertRaises(HTTPError) as ctx:
            urlopen(f"{self.base}/api/v1/debug-capture/frame?session_id={sid}&file=../summary.json", timeout=5)
        self.assertEqual(ctx.exception.code, 400)

        # 3. 下载 .zip 诊断包
        with urlopen(f"{self.base}/api/v1/debug-capture/download?session_id={sid}", timeout=5) as r:
            self.assertEqual(r.status, 200)
            zbytes = r.read()
        with zipfile.ZipFile(io.BytesIO(zbytes), "r") as zf:
            self.assertIn("frames/raw_001.jpg", zf.namelist())
            self.assertIn("frames/overlay_001.jpg", zf.namelist())
            self.assertIn("summary.json", zf.namelist())

        # 4. 启动短时窗口抓拍（1.2s）并轮询完成
        code2, _ = self._json_req("POST", "/api/v1/debug-capture/start", {"mode": "window_10s", "duration_sec": 1.2})
        self.assertEqual(code2, 202)
        deadline = time.monotonic() + 8.0
        st = None
        while time.monotonic() < deadline:
            _, st = self._json_req("GET", "/api/v1/debug-capture/status")
            if not st["recording"]:
                break
            time.sleep(0.15)
        self.assertIsNotNone(st)
        self.assertFalse(st["recording"])
        self.assertGreaterEqual(len(st["sessions"]), 2)
        win_sess = st["sessions"][0]
        self.assertGreaterEqual(win_sess["frames_analyzed"], 3)
        self.assertGreaterEqual(win_sess["anomaly_counts"]["NEAR_MISS_BELOW_CONF"], 1)

        # 5. 删除会话
        code_del, _ = self._json_req("POST", "/api/v1/debug-capture/delete", {"session_id": sid})
        self.assertEqual(code_del, 200)


if __name__ == "__main__":
    unittest.main()

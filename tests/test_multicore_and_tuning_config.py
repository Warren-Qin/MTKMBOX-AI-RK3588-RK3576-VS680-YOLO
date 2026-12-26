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

import copy
import json
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "tools"))
import dev_server  # noqa: E402


class MultiCoreAndTuningConfigTests(unittest.TestCase):
    def setUp(self) -> None:
        self.default_cfg = json.loads((REPO_ROOT / "deploy" / "config" / "default.json").read_text(encoding="utf-8"))

    def test_default_is_safe_single_core_and_validator_enforces_bounds(self) -> None:
        self.assertEqual(self.default_cfg["vision"]["inference_mode"], "single_core")
        self.assertEqual(self.default_cfg["vision"]["worker_threads"], 1)
        self.assertEqual(self.default_cfg["vision"]["out_of_order_policy"], "drop_stale")
        self.assertTrue(self.default_cfg["tracker"]["enabled"])
        self.assertIsNone(dev_server.validate_config(self.default_cfg))

        # 合法 3 核并发与自定义跟踪参数应通过
        good = copy.deepcopy(self.default_cfg)
        good["vision"]["inference_mode"] = "multi_core"
        good["vision"]["worker_threads"] = 3
        good["vision"]["out_of_order_policy"] = "reorder_strict"
        good["tracker"]["appearance_weight"] = 0.55
        good["tracker"]["max_coast_frames"] = 25
        self.assertIsNone(dev_server.validate_config(good))

        # 非法线程数 (>3) 必须拒绝
        bad_threads = copy.deepcopy(good)
        bad_threads["vision"]["worker_threads"] = 5
        self.assertIsNotNone(dev_server.validate_config(bad_threads))

        # low_conf >= high_conf 必须拒绝
        bad_trk = copy.deepcopy(good)
        bad_trk["tracker"]["low_conf_threshold"] = 0.55
        bad_trk["tracker"]["high_conf_threshold"] = 0.50
        self.assertIsNotNone(dev_server.validate_config(bad_trk))

        # 非法防乱序策略必须拒绝
        bad_ooo = copy.deepcopy(good)
        bad_ooo["vision"]["out_of_order_policy"] = "random"
        self.assertIsNotNone(dev_server.validate_config(bad_ooo))

    def test_http_switch_multicore_and_tracker_toggle_live(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            srv = dev_server.create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"))
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                def req(method: str, path: str, body=None):
                    data = json.dumps(body).encode("utf-8") if body is not None else None
                    r = Request(base + path, data=data, headers={"Content-Type": "application/json"}, method=method)
                    try:
                        with urlopen(r, timeout=5) as resp:
                            return resp.status, json.loads(resp.read().decode("utf-8"))
                    except HTTPError as e:
                        return e.code, json.loads(e.read().decode("utf-8"))

                _, cfg = req("GET", "/api/v1/config")
                cfg["vision"]["inference_mode"] = "multi_core"
                cfg["vision"]["worker_threads"] = 3
                cfg["vision"]["out_of_order_policy"] = "drop_stale"
                cfg["tracker"]["enabled"] = False
                code, _ = req("PUT", "/api/v1/config", cfg)
                self.assertEqual(code, 200)

                _, st = req("GET", "/api/v1/status")
                self.assertEqual(st["vision"]["inference_mode"], "multi_core")
                self.assertEqual(st["vision"]["worker_threads"], 3)

                _, frm = req("GET", "/api/v1/detections/latest")
                self.assertTrue(all(b.get("track_id", 0) == 0 for b in frm["boxes"]))

                # 恢复 tracker.enabled=True 后重新输出有效 track_id
                cfg["tracker"]["enabled"] = True
                code2, _ = req("PUT", "/api/v1/config", cfg)
                self.assertEqual(code2, 200)
                _, frm2 = req("GET", "/api/v1/detections/latest")
                self.assertTrue(len(frm2["boxes"]) > 0 and all(b.get("track_id", 0) > 0 for b in frm2["boxes"]))
            finally:
                srv.shutdown()
                srv.server_close()


if __name__ == "__main__":
    unittest.main()

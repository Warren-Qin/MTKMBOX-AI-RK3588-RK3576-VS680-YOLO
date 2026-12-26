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

import gzip
import json
import random
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path
from urllib.request import Request, urlopen

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "scripts" / "board"))
sys.path.insert(0, str(REPO_ROOT / "tools"))

import ota_updater  # noqa: E402
import dev_server  # noqa: E402


class IncrementalOtaEngineTests(unittest.TestCase):
    def test_cdc_binary_delta_handles_mid_file_shift_and_saves_bandwidth(self) -> None:
        rng = random.Random(12345)
        old_parts = []
        for _ in range(120):
            old_parts.append(rng.randbytes(4094))
            old_parts.append(b"\x02\x00")
        old_bytes = b"".join(old_parts)
        # 在 200KB 处插入 37 字节位移 + 修改 2KB，验证 CDC 抗位移且大幅省流
        new_bytes = old_bytes[: 200 * 1024] + b"SHIFT_37_BYTES_PAYLOAD_FOR_CDC_TEST!!" + rng.randbytes(2048) + old_bytes[202 * 1024 :]

        patch = ota_updater.create_chunk_delta(old_bytes, new_bytes)
        gz_full = gzip.compress(new_bytes, compresslevel=9)
        self.assertLess(len(patch), len(gz_full) * 0.08, f"patch={len(patch)} vs gz={len(gz_full)}")

        rebuilt = ota_updater.apply_chunk_delta(old_bytes, patch)
        self.assertEqual(rebuilt, new_bytes)

        # 篡改补丁或基线不匹配必须拒绝
        with self.assertRaises(ValueError):
            ota_updater.apply_chunk_delta(b"wrong_base" + old_bytes[10:], patch)

    def test_path_traversal_rejected(self) -> None:
        for bad in ("../escape", "/etc/passwd", "bin/../../evil", ""):
            with self.assertRaises(ValueError):
                ota_updater.safe_rel_path(bad)

    def test_publish_check_apply_and_rollback_cli(self) -> None:
        script = REPO_ROOT / "scripts" / "board" / "ota_updater.py"
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            v1_dir = root / "install"
            v2_dir = root / "v2_src"
            repo_dir = root / "server"
            bak_dir = root / "backups"
            (v1_dir / "bin").mkdir(parents=True)
            (v1_dir / "web").mkdir(parents=True)
            (v2_dir / "bin").mkdir(parents=True)
            (v2_dir / "web").mkdir(parents=True)

            rng = random.Random(999)
            big_unchanged = b"".join([rng.randbytes(4094) + b"\x01\x00" for _ in range(80)])
            big_patched_v1 = b"".join([rng.randbytes(4094) + b"\x01\x00" for _ in range(100)])
            big_patched_v2 = big_patched_v1[: 160 * 1024] + b"NEW_FIX_19_BYTES!!!" + big_patched_v1[160 * 1024 :]

            (v1_dir / "bin" / "aiyolo-ctl").write_bytes(big_unchanged)
            (v1_dir / "bin" / "aiyolo-vision").write_bytes(big_patched_v1)
            (v1_dir / "web" / "index.html").write_text("<h1>v1</h1>", encoding="utf-8")
            (v1_dir / "VERSION").write_text("1.0.0\n", encoding="utf-8")

            (v2_dir / "bin" / "aiyolo-ctl").write_bytes(big_unchanged)
            (v2_dir / "bin" / "aiyolo-vision").write_bytes(big_patched_v2)
            (v2_dir / "web" / "index.html").write_text("<h1>v2</h1>", encoding="utf-8")
            (v2_dir / "web" / "extra.js").write_text("console.log('added')", encoding="utf-8")

            pub = subprocess.run(
                [sys.executable, str(script), "publish", "--prev-dir", str(v1_dir), "--new-dir", str(v2_dir),
                 "--out-dir", str(repo_dir), "--version", "1.1.0", "--notes", "test release"],
                capture_output=True, text=True, check=True,
            )
            pub_info = json.loads(pub.stdout)
            self.assertGreater(pub_info["saved_pct"], 90.0)

            manifest_path = str(repo_dir / "update-manifest.json")
            chk = subprocess.run(
                [sys.executable, str(script), "check", "--install-dir", str(v1_dir), "--manifest-url", manifest_path],
                capture_output=True, text=True, check=True,
            )
            plan = json.loads(chk.stdout)
            self.assertTrue(plan["has_update"])
            self.assertEqual(plan["unchanged_count"], 1)
            self.assertEqual(plan["patch_count"], 1)
            self.assertEqual(plan["full_count"], 2)  # index.html + extra.js
            self.assertEqual(plan["services_to_restart"], ["aiyolo-vision"])
            self.assertGreater(plan["saved_pct"], 90.0)

            app = subprocess.run(
                [sys.executable, str(script), "apply", "--install-dir", str(v1_dir),
                 "--manifest-url", manifest_path, "--backup-dir", str(bak_dir)],
                capture_output=True, text=True, check=True,
            )
            app_evs = [json.loads(line) for line in app.stdout.splitlines() if line.strip()]
            snap_name = app_evs[-1]["snapshot"]
            self.assertEqual((v1_dir / "VERSION").read_text(encoding="utf-8").strip(), "1.1.0")
            self.assertEqual((v1_dir / "bin" / "aiyolo-vision").read_bytes(), big_patched_v2)
            self.assertTrue((v1_dir / "web" / "extra.js").is_file())

            # 升级后再次检查应 0 字节无更新
            chk2 = subprocess.run(
                [sys.executable, str(script), "check", "--install-dir", str(v1_dir), "--manifest-url", manifest_path],
                capture_output=True, text=True, check=True,
            )
            plan2 = json.loads(chk2.stdout)
            self.assertFalse(plan2["has_update"])
            self.assertEqual(plan2["incremental_download_bytes"], 0)

            # 回滚后应恢复旧文件并删除新增的 extra.js
            subprocess.run(
                [sys.executable, str(script), "rollback", "--install-dir", str(v1_dir),
                 "--snapshot-dir", str(bak_dir / snap_name)],
                capture_output=True, text=True, check=True,
            )
            self.assertEqual((v1_dir / "VERSION").read_text(encoding="utf-8").strip(), "1.0.0")
            self.assertEqual((v1_dir / "bin" / "aiyolo-vision").read_bytes(), big_patched_v1)
            self.assertFalse((v1_dir / "web" / "extra.js").exists())


class DevServerOtaApiTests(unittest.TestCase):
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

    def _req(self, method: str, path: str, body: dict | None = None) -> dict:
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = Request(self.base + path, data=data, headers={"Content-Type": "application/json"}, method=method)
        with urlopen(req, timeout=10) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def test_ota_check_apply_and_rollback_http_flow(self) -> None:
        st0 = self._req("GET", "/api/v1/ota/status")
        self.assertEqual(st0["current_version"], "1.0.0")

        chk = self._req("POST", "/api/v1/ota/check", {})
        self.assertTrue(chk["plan"]["has_update"])
        self.assertEqual(chk["plan"]["target_version"], "1.1.0")
        self.assertGreater(chk["plan"]["saved_pct"], 85.0)
        self.assertEqual(chk["plan"]["unchanged_count"], 2)
        self.assertGreaterEqual(chk["plan"]["patch_count"], 1)

        self._req("POST", "/api/v1/ota/apply", {})
        deadline = time.monotonic() + 10.0
        st1 = None
        while time.monotonic() < deadline:
            st1 = self._req("GET", "/api/v1/ota/status")
            if not st1["running"]:
                break
            time.sleep(0.1)
        self.assertIsNotNone(st1)
        self.assertEqual(st1["status"], "succeeded", st1)
        self.assertEqual(st1["current_version"], "1.1.0")
        self.assertGreaterEqual(len(st1["snapshots"]), 1)

        self._req("POST", "/api/v1/ota/rollback", {"snapshot": st1["snapshots"][0]["snapshot"]})
        deadline2 = time.monotonic() + 10.0
        st2 = None
        while time.monotonic() < deadline2:
            st2 = self._req("GET", "/api/v1/ota/status")
            if not st2["running"]:
                break
            time.sleep(0.1)
        self.assertIsNotNone(st2)
        self.assertEqual(st2["status"], "succeeded", st2)
        self.assertEqual(st2["current_version"], "1.0.0")


if __name__ == "__main__":
    unittest.main()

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

"""测试 P0–P2 全链路加固：
1. RFC 8032 Ed25519 官方测试向量 + OTA 签名清单验签与篡改拦截；
2. OTA 安全服务重启顺序（aiyolo-control 永远排最后）与回滚服务记录；
3. network_manager apply-eth 参数校验与无命令行明文密码；
4. dev_server 新增路由：INT8 校准图 .zip 上传（含 Zip-Slip 拦截）、静态单图验证、一键自检、二次确认软重启与增强日志脱敏。
"""

from __future__ import annotations

import io
import json
import os
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch
import urllib.error
import urllib.request
import zipfile
from pathlib import Path

from PIL import Image

REPO_ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.join(REPO_ROOT, "scripts", "board"))
sys.path.insert(0, os.path.join(REPO_ROOT, "tools"))

import network_manager as netmgr  # noqa: E402
import ota_updater as ota  # noqa: E402
from dev_server import create_server, redact_text  # noqa: E402


class TestOtaEd25519AndRestartOrder(unittest.TestCase):
    def test_rfc8032_vector1_ed25519(self) -> None:
        # RFC 8032 Section 7.1 TEST 1 (empty message)
        seed = bytes.fromhex("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60")
        want_pub = bytes.fromhex("d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a")
        want_sig = bytes.fromhex(
            "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e06522490155"
            "5fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b"
        )
        got_pub = ota.ed25519_public_key(seed)
        self.assertEqual(got_pub, want_pub)
        got_sig = ota.ed25519_sign(seed, b"")
        self.assertEqual(got_sig, want_sig)
        self.assertTrue(ota.ed25519_verify(got_pub, b"", got_sig))
        self.assertFalse(ota.ed25519_verify(got_pub, b"tampered", got_sig))

    def test_service_restart_order_puts_control_last(self) -> None:
        ordered = ota.order_services_for_restart(["aiyolo-control", "aiyolo-vision", "aiyolo-mtkmbox", "aiyolo-control"])
        self.assertEqual(ordered, ["aiyolo-mtkmbox", "aiyolo-vision", "aiyolo-control"])

    # No real service changes on a developer machine or CI runner.
    @patch.object(ota.shutil, "which", return_value=None)
    def test_signed_ota_publish_verify_tamper_reject_and_rollback(self, _which) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            v1 = root / "v1"
            v2 = root / "v2"
            repo = root / "repo"
            inst = root / "installed"
            baks = root / "backups"
            for d in (v1 / "bin", v2 / "bin", inst / "bin"):
                d.mkdir(parents=True, exist_ok=True)

            (v1 / "bin" / "aiyolo-ctl").write_bytes(b"CTL_V1_" + b"A" * 8000)
            (v1 / "bin" / "aiyolo-vision").write_bytes(b"VIS_V1_" + b"B" * 8000)
            (v2 / "bin" / "aiyolo-ctl").write_bytes(b"CTL_V2_" + b"A" * 8000)
            (v2 / "bin" / "aiyolo-vision").write_bytes(b"VIS_V2_" + b"B" * 8000)

            (inst / "bin" / "aiyolo-ctl").write_bytes((v1 / "bin" / "aiyolo-ctl").read_bytes())
            (inst / "bin" / "aiyolo-vision").write_bytes((v1 / "bin" / "aiyolo-vision").read_bytes())
            (inst / "VERSION").write_text("1.0.0\n", encoding="utf-8")

            priv_file = root / "ota_priv.hex"
            pub_file = root / "ota_pub.hex"
            self.assertEqual(ota.main(["keygen", "--priv-out", str(priv_file), "--pub-out", str(pub_file)]), 0)
            self.assertEqual(
                ota.main([
                    "publish",
                    "--prev-dir", str(v1),
                    "--new-dir", str(v2),
                    "--out-dir", str(repo),
                    "--version", "1.1.0",
                    "--sign-key", str(priv_file),
                ]),
                0,
            )

            manifest_path = repo / "update-manifest.json"
            manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
            self.assertEqual(manifest["signature_alg"], "ed25519")
            self.assertTrue(ota.verify_manifest_signature_if_configured(manifest, str(pub_file)))

            # Apply with valid pubkey succeeds and orders aiyolo-control last
            rc = ota.main([
                "apply",
                "--install-dir", str(inst),
                "--manifest-url", str(manifest_path),
                "--backup-dir", str(baks),
                "--pubkey", str(pub_file),
                "--restart-services",
            ])
            self.assertEqual(rc, 0)
            self.assertEqual((inst / "VERSION").read_text(encoding="utf-8").strip(), "1.1.0")

            snaps = list(baks.glob("ota_*"))
            self.assertEqual(len(snaps), 1)
            snap_meta = json.loads((snaps[0] / "snapshot.json").read_text(encoding="utf-8"))
            self.assertEqual(snap_meta["services_to_restart"][-1], "aiyolo-control")

            # Rollback restores v1.0.0 cleanly
            rc_rb = ota.main([
                "rollback",
                "--install-dir", str(inst),
                "--snapshot-dir", str(snaps[0]),
                "--restart-services",
            ])
            self.assertEqual(rc_rb, 0)
            self.assertEqual((inst / "VERSION").read_text(encoding="utf-8").strip(), "1.0.0")

            # Tampering manifest MUST fail verification
            manifest["release_notes"] = "evil tampered notes"
            with self.assertRaises(ValueError):
                ota.verify_manifest_signature_if_configured(manifest, str(pub_file))


class TestNetworkAndRedactionHardening(unittest.TestCase):
    def test_apply_eth_rejects_invalid_cidr_and_hostname(self) -> None:
        rc1 = netmgr.main(["apply-eth", "--mode", "static", "--static-ip", "not-a-cidr"])
        self.assertEqual(rc1, 2)
        rc2 = netmgr.main(["apply-eth", "--mode", "dhcp", "--hostname", "bad host!"])
        self.assertEqual(rc2, 2)

    def test_expanded_secret_redaction(self) -> None:
        txt = "psk=MyWifi99 passphrase=abcd secret=xyz cookie=sid123 wifi_password=topsecret"
        out = redact_text(txt)
        for leaked in ("MyWifi99", "abcd", "xyz", "sid123", "topsecret"):
            self.assertNotIn(leaked, out)


class TestDevServerP2Routes(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.srv = create_server("127.0.0.1", 0, self.tmp.name, os.path.join(REPO_ROOT, "web", "dist"), require_auth=False)
        self.port = self.srv.server_address[1]
        self.thread = threading.Thread(target=self.srv.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self) -> None:
        self.srv.shutdown()
        self.srv.server_close()
        self.tmp.cleanup()

    def _req(self, method: str, path: str, body: bytes | None = None, content_type: str = "application/json") -> tuple[int, dict]:
        url = f"http://127.0.0.1:{self.port}{path}"
        headers = {"Content-Type": content_type}
        req = urllib.request.Request(url, data=body, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=5) as resp:
                return resp.status, json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            return exc.code, json.loads(exc.read().decode("utf-8"))

    def _make_png(self, w: int = 320, h: int = 180) -> bytes:
        buf = io.BytesIO()
        Image.new("RGB", (w, h), (30, 80, 120)).save(buf, format="PNG")
        return buf.getvalue()

    def test_calibration_zip_upload_and_zipslip_block(self) -> None:
        # 1. 合法校准图压缩包
        zbuf = io.BytesIO()
        with zipfile.ZipFile(zbuf, "w") as zf:
            zf.writestr("img1.png", self._make_png(160, 120))
            zf.writestr("nested/img2.png", self._make_png(160, 120))
            zf.writestr("readme.txt", b"ignored")
        st, data = self._req("POST", "/api/v1/models/calibration-upload?label=scene_test", zbuf.getvalue(), "application/zip")
        self.assertEqual(st, 200)
        self.assertTrue(data["ok"])
        self.assertEqual(data["image_count"], 2)
        self.assertEqual(data["calibration_label"], "scene_test")

        # 2. Zip-Slip 穿越攻击必须拦截
        bad_buf = io.BytesIO()
        with zipfile.ZipFile(bad_buf, "w") as zf:
            zf.writestr("../escape.png", self._make_png(32, 32))
        st2, data2 = self._req("POST", "/api/v1/models/calibration-upload?label=evil", bad_buf.getvalue(), "application/zip")
        self.assertEqual(st2, 400)
        self.assertIn("Zip-Slip", data2["error"])

    def test_static_test_image_and_selfcheck_and_guarded_reboot(self) -> None:
        # 1. 静态单图测试
        st, data = self._req("POST", "/api/v1/models/test-image", self._make_png(640, 360), "image/png")
        self.assertEqual(st, 200)
        self.assertEqual(data["image_width"], 640)
        self.assertEqual(data["image_height"], 360)
        self.assertTrue(data["preview_data_url"].startswith("data:image/jpeg;base64,"))

        st_bad, _ = self._req("POST", "/api/v1/models/test-image", b"not-an-image", "image/png")
        self.assertEqual(st_bad, 400)

        # 2. 一键硬件与服务自检
        st_sc, sc = self._req("GET", "/api/v1/system/selfcheck")
        self.assertEqual(st_sc, 200)
        self.assertEqual(len(sc["items"]), 8)
        self.assertTrue(sc["simulated"])

        # 3. 二次确认软重启
        st_p1, _ = self._req("POST", "/api/v1/system/power", json.dumps({"action": "reboot", "confirm": "NO"}).encode())
        self.assertEqual(st_p1, 400)
        st_p2, p2 = self._req("POST", "/api/v1/system/power", json.dumps({"action": "reboot", "confirm": "REBOOT"}).encode())
        self.assertEqual(st_p2, 202)
        self.assertTrue(p2["ok"])


if __name__ == "__main__":
    unittest.main()

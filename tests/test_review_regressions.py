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

import hashlib
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "scripts" / "m0"))
sys.path.insert(0, str(REPO_ROOT / "tools"))

from rknn_model_check import (  # noqa: E402
    compute_letterbox,
    compute_roi_px,
    is_valid_model_id,
    map_box_model_to_source,
    map_source_to_model,
)
from dev_server import SimState, create_server, validate_config  # noqa: E402


class ReviewRegressionTests(unittest.TestCase):
    def test_fixed_center_px_320_across_resolutions(self) -> None:
        r1080 = compute_roi_px(1920, 1080, "center_px", 0.0, 0.0, 1.0, 1.0, 320, 320)
        self.assertEqual((r1080.x, r1080.y, r1080.width, r1080.height), (800, 380, 320, 320))

        r720 = compute_roi_px(1280, 720, "center_px", 0.0, 0.0, 1.0, 1.0, 320, 320)
        self.assertEqual((r720.x, r720.y, r720.width, r720.height), (480, 200, 320, 320))

        r4k = compute_roi_px(3840, 2160, "center_px", 0.0, 0.0, 1.0, 1.0, 320, 320)
        self.assertEqual((r4k.x, r4k.y, r4k.width, r4k.height), (1760, 920, 320, 320))

        lb = compute_letterbox(r1080.width, r1080.height, 320, 320)
        self.assertAlmostEqual(lb.scale, 1.0, places=6)
        self.assertAlmostEqual(lb.pad_x, 0.0, places=6)
        self.assertAlmostEqual(lb.pad_y, 0.0, places=6)
        mx, my = map_source_to_model(960, 540, r1080, lb)
        self.assertAlmostEqual(mx, 160.0, places=4)
        self.assertAlmostEqual(my, 160.0, places=4)
        mapped = map_box_model_to_source(60, 40, 260, 280, r1080, lb, 1920, 1080)
        self.assertEqual(mapped, (860.0, 420.0, 1060.0, 660.0))

    def test_r07_model_id_safety_and_convert_cli_rejection(self) -> None:
        for bad in (".", "..", ".uploads", ".hidden", "index.json", "a..b", "foo/bar", "foo\\bar", "-dash", ""):
            self.assertFalse(is_valid_model_id(bad), f"expected invalid model id: {bad!r}")
        for good in ("yolov8n-320-int8", "yolo26_v1.0", "A1"):
            self.assertTrue(is_valid_model_id(good), f"expected valid model id: {good!r}")

        with tempfile.TemporaryDirectory() as tmp:
            dummy = Path(tmp) / "dummy.rknn"
            dummy.write_bytes(b"RKNN")
            proc = subprocess.run(
                [
                    sys.executable,
                    str(REPO_ROOT / "scripts" / "board" / "convert_model.py"),
                    "--input",
                    str(dummy),
                    "--output-dir",
                    tmp,
                    "--id",
                    "..",
                    "--arch",
                    "yolov8",
                    "--size",
                    "320",
                ],
                capture_output=True,
                text=True,
                encoding="utf-8",
                check=False,
            )
            self.assertNotEqual(proc.returncode, 0)

    def test_r09_independent_network_rollback_preserves_threshold(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            state = SimState(tmp, str(REPO_ROOT / "deploy" / "config" / "default.json"), str(REPO_ROOT / "web" / "dist"))
            orig_host = state.cfg["network"]["hostname"]

            # 模拟先改主机名保存，再在倒计时期间改检测阈值保存
            state.cfg["network"]["hostname"] = "aiyolo-temp-host"
            state._write_atomic(state.cfg_bak_path, state.cfg)
            state.cfg["detection"]["confidence_threshold"] = 0.63
            state._write_atomic(state.cfg_path, state.cfg)

            # 仅回滚网络配置，非网络参数（阈值 0.63）必须保留，主机名必须还原
            rolled = state.rollback_network_only_locked()
            self.assertEqual(rolled["network"]["hostname"], orig_host)
            self.assertAlmostEqual(rolled["detection"]["confidence_threshold"], 0.63, places=4)

    def test_r12_r14_config_validation_rules(self) -> None:
        default_cfg = json.loads((REPO_ROOT / "deploy" / "config" / "default.json").read_text(encoding="utf-8"))
        self.assertIsNone(validate_config(json.loads(json.dumps(default_cfg))))

        # R12: core0_1_2 与 core0_1 均合法，非法值拒绝
        for mask in ("core0", "core0_1", "core0_1_2", "auto", "CORE_0_1_2"):
            c = json.loads(json.dumps(default_cfg))
            c["vision"]["npu_core_mask"] = mask
            self.assertIsNone(validate_config(c), f"expected valid mask {mask}")
        c_bad = json.loads(json.dumps(default_cfg))
        c_bad["vision"]["npu_core_mask"] = "core99"
        self.assertIsNotNone(validate_config(c_bad))

        # 320x320 center_px 合法
        c_px = json.loads(json.dumps(default_cfg))
        c_px["detection"]["roi"] = {"mode": "center_px", "x": 0.0, "y": 0.0, "width": 1.0, "height": 1.0, "pixel_width": 320, "pixel_height": 320}
        self.assertIsNone(validate_config(c_px))

        # R14: 启用未在板端接入执行的动作必须被拒绝
        c_act = json.loads(json.dumps(default_cfg))
        c_act["mtkmbox"]["triggers"].append({
            "id": "bad-act",
            "name": "未支持动作",
            "enabled": True,
            "button": "side2",
            "edge": "on_press",
            "action": "local_webhook",
            "target": "http://127.0.0.1:9999",
        })
        self.assertIsNotNone(validate_config(c_act))

    def test_r08_write_protection_mode_on_dev_server(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            srv = create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"), require_auth=False, protect_writes=True)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                # 1. GET 只读接口免密放行
                with urlopen(f"{base}/api/v1/status", timeout=5) as resp:
                    self.assertEqual(resp.status, 200)
                with urlopen(f"{base}/api/v1/config", timeout=5) as resp:
                    cfg = json.loads(resp.read().decode("utf-8"))

                # 2. 未登录写操作必须返回 401
                req = Request(
                    f"{base}/api/v1/config",
                    data=json.dumps(cfg).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="PUT",
                )
                with self.assertRaises(HTTPError) as ctx:
                    urlopen(req, timeout=5)
                self.assertEqual(ctx.exception.code, 401)

                # 3. 初始化密码并登录后 PUT 放行
                urlopen(
                    Request(
                        f"{base}/api/v1/auth/setup",
                        data=json.dumps({"password": "admin-pass-123"}).encode("utf-8"),
                        headers={"Content-Type": "application/json"},
                        method="POST",
                    ),
                    timeout=5,
                ).read()
                login_res = json.loads(
                    urlopen(
                        Request(
                            f"{base}/api/v1/auth/login",
                            data=json.dumps({"password": "admin-pass-123"}).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="POST",
                        ),
                        timeout=5,
                    ).read().decode("utf-8")
                )
                token = login_res["token"]
                cfg["vision"]["npu_core_mask"] = "core0_1_2"
                req_ok = Request(
                    f"{base}/api/v1/config",
                    data=json.dumps(cfg).encode("utf-8"),
                    headers={"Content-Type": "application/json", "Authorization": f"Bearer {token}"},
                    method="PUT",
                )
                with urlopen(req_ok, timeout=5) as resp:
                    self.assertEqual(resp.status, 200)
                    saved = json.loads(resp.read().decode("utf-8"))
                    self.assertEqual(saved["vision"]["npu_core_mask"], "core0_1_2")
            finally:
                srv.shutdown()
                srv.server_close()

    def test_deploy_units_and_install_script_contracts(self) -> None:
        ctl_unit = (REPO_ROOT / "deploy" / "systemd" / "aiyolo-control.service").read_text(encoding="utf-8")
        self.assertIn("-protect-writes=true", ctl_unit)
        self.assertIn("/etc/aiyolo/ota_pubkey.hex", ctl_unit)

        mtk_unit = (REPO_ROOT / "deploy" / "systemd" / "aiyolo-mtkmbox.service").read_text(encoding="utf-8")
        mtk_exec = next(ln for ln in mtk_unit.splitlines() if ln.startswith("ExecStart="))
        self.assertNotIn("--baud", mtk_exec)

        install_sh = (REPO_ROOT / "deploy" / "scripts" / "install_board.sh").read_text(encoding="utf-8")
        self.assertNotIn("systemctl restart aiyolo-vision aiyolo-mtkmbox aiyolo-control || true", install_sh)
        self.assertNotIn("<400MB", install_sh)
        self.assertIn('ETC_DIR="/etc/aiyolo"', install_sh)
        self.assertIn('$ETC_DIR/ota_pubkey.hex', install_sh)
        # R02: 覆盖安装前强制检查 python3 与 v4l2-ctl，缺失时非零退出
        self.assertIn("REQUIRED_PKGS=()", install_sh)
        self.assertIn("command -v v4l2-ctl", install_sh)
        self.assertIn("exit 5", install_sh)
        # OPi 5 Plus OS 适配：最小权限 udev、双格式 polkit 与双 2.5G 网口 auto 发现
        self.assertIn("deploy/udev/99-aiyolo-rk3588.rules", install_sh)
        self.assertIn("deploy/polkit/49-aiyolo-nm.pkla", install_sh)
        self.assertIn("--eth-iface auto", install_sh)

        udev_rules = (REPO_ROOT / "deploy" / "udev" / "99-aiyolo-rk3588.rules").read_text(encoding="utf-8")
        self.assertIn('KERNEL=="rga"', udev_rules)
        self.assertIn('KERNEL=="rknpu"', udev_rules)
        self.assertIn('SUBSYSTEM=="dma_heap"', udev_rules)
        self.assertIn('ID_MM_DEVICE_IGNORE', udev_rules)
        self.assertNotIn('MODE="0666"', udev_rules)

        pkla_rules = (REPO_ROOT / "deploy" / "polkit" / "49-aiyolo-nm.pkla").read_text(encoding="utf-8")
        pkla_active = "\n".join(ln for ln in pkla_rules.splitlines() if not ln.lstrip().startswith("#"))
        js = (REPO_ROOT / "deploy/polkit/49-aiyolo-nm.rules").read_text(encoding="utf-8")
        for policy in (js, pkla_active):
            self.assertNotIn("org.freedesktop.NetworkManager.*", policy)
            self.assertNotIn('indexOf("org.freedesktop.NetworkManager.', policy)
            for permission in ("network-control", "settings.modify.system", "wifi.scan"):
                self.assertIn("org.freedesktop.NetworkManager." + permission, policy)
        self.assertIn('action.lookup("unit")', js)
        self.assertIn('action.lookup("verb")', js)
        self.assertNotIn("--subsystem-match=tty ", install_sh)
        self.assertIn('--hostname "$BOX_HOSTNAME" --eth-iface auto', install_sh)
        for pid in ("55d3", "55d4"):
            self.assertIn(f'ATTR{{idProduct}}=="{pid}"', udev_rules)
            self.assertIn(f'ATTRS{{idProduct}}=="{pid}"', udev_rules)
        self.assertIn("org.freedesktop.login1.reboot", pkla_active)
        # 严禁在不支持按 unit 过滤的旧版 .pkla 生效规则中放开全系统通配 systemd manage-units
        self.assertNotIn("org.freedesktop.systemd1.manage-units", pkla_active)

    def test_r05_e03_r09_r14_dev_server_guards_and_queue_wait_ms(self) -> None:
        default_cfg = json.loads((REPO_ROOT / "deploy" / "config" / "default.json").read_text(encoding="utf-8"))
        c_auto = json.loads(json.dumps(default_cfg))
        c_auto["mtkmbox"]["protocol"] = "auto"
        self.assertIsNone(validate_config(c_auto))

        with tempfile.TemporaryDirectory() as tmp:
            srv = create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"), require_auth=False)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                cfg = json.loads(urlopen(f"{base}/api/v1/config", timeout=5).read().decode("utf-8"))

                # R05: 普通 PUT /api/v1/config 不允许更改 active_model_id
                c_mod = json.loads(json.dumps(cfg))
                c_mod["detection"]["active_model_id"] = "unverified-model"
                with self.assertRaises(HTTPError) as cm_mod:
                    urlopen(Request(f"{base}/api/v1/config", data=json.dumps(c_mod).encode("utf-8"), headers={"Content-Type": "application/json"}, method="PUT"), timeout=5)
                self.assertEqual(cm_mod.exception.code, 400)

                # E03: 普通 PUT /api/v1/config 不允许关闭 require_first_boot_edid
                c_edid = json.loads(json.dumps(cfg))
                c_edid["system"]["require_first_boot_edid"] = False
                with self.assertRaises(HTTPError) as cm_edid:
                    urlopen(Request(f"{base}/api/v1/config", data=json.dumps(c_edid).encode("utf-8"), headers={"Content-Type": "application/json"}, method="PUT"), timeout=5)
                self.assertEqual(cm_edid.exception.code, 403)

                # R09: 未 apply 时调用 /api/v1/network/confirm 必须 409 拒绝
                with self.assertRaises(HTTPError) as cm_net:
                    urlopen(Request(f"{base}/api/v1/network/confirm", data=b"{}", headers={"Content-Type": "application/json"}, method="POST"), timeout=5)
                self.assertEqual(cm_net.exception.code, 409)

                # queue_wait_ms 必须随检测帧输出
                fr = json.loads(urlopen(f"{base}/api/v1/detections/latest", timeout=5).read().decode("utf-8"))
                self.assertIn("queue_wait_ms", fr["timings_ms"])
            finally:
                srv.shutdown()
                srv.server_close()

    def test_t03_convert_model_same_id_content_addressed_isolation(self) -> None:
        """T03: 同 ID 模型重新转换/导入 B 时，必须写入按内容摘要命名的候选文件，绝不覆盖已确认旧版 A 权重与清单。"""
        with tempfile.TemporaryDirectory() as tmp:
            tdir = Path(tmp)
            out_dir = tdir / "demo320"
            src_a = tdir / "src_a.onnx"
            src_b = tdir / "src_b.onnx"
            src_a.write_bytes(b"ONNX_V1_" + b"A" * 1024)
            src_b.write_bytes(b"ONNX_V2_" + b"B" * 1024)

            # 首次转换得到 A 并模拟为已确认版本 confirmed_manifest.json
            r1 = subprocess.run(
                [
                    sys.executable,
                    str(REPO_ROOT / "scripts" / "board" / "convert_model.py"),
                    "--input", str(src_a),
                    "--output-dir", str(tdir),
                    "--id", "demo320",
                    "--arch", "yolov8",
                    "--precision", "fp16",
                    "--size", "320",
                    "--dry-run-sim",
                ],
                capture_output=True,
                text=True,
                encoding="utf-8",
                timeout=30,
            )
            self.assertEqual(r1.returncode, 0, msg=r1.stderr + "\n" + r1.stdout)
            man_a = json.loads((out_dir / "manifest.json").read_text(encoding="utf-8"))
            sha_a = man_a["sha256"]
            file_a = man_a["model_file"]
            self.assertIn(sha_a[:12], file_a)
            bytes_a_before = (out_dir / file_a).read_bytes()
            compat_before = (out_dir / "demo320.rknn").read_bytes()
            (out_dir / "confirmed_manifest.json").write_text(json.dumps(man_a, indent=2), encoding="utf-8")

            # 同 ID 重新转换 B（含默认模式）：绝不能覆盖 A 的 .rknn、兼容文件、confirmed_manifest.json 或 manifest.json！
            r2 = subprocess.run(
                [
                    sys.executable,
                    str(REPO_ROOT / "scripts" / "board" / "convert_model.py"),
                    "--input", str(src_b),
                    "--output-dir", str(tdir),
                    "--id", "demo320",
                    "--arch", "yolov8",
                    "--precision", "fp16",
                    "--size", "640",
                    "--dry-run-sim",
                ],
                capture_output=True,
                text=True,
                encoding="utf-8",
                timeout=30,
            )
            self.assertEqual(r2.returncode, 0, msg=r2.stderr + "\n" + r2.stdout)
            cand_b = json.loads((out_dir / "candidate_manifest.json").read_text(encoding="utf-8"))
            sha_b = cand_b["sha256"]
            file_b = cand_b["model_file"]
            self.assertNotEqual(sha_a, sha_b)
            self.assertNotEqual(file_a, file_b)
            self.assertIn(sha_b[:12], file_b)
            # 旧版 A 文件与兼容文件原样未变、manifest.json 与 confirmed_manifest.json 仍指向 A
            self.assertEqual((out_dir / file_a).read_bytes(), bytes_a_before)
            self.assertEqual((out_dir / "demo320.rknn").read_bytes(), compat_before)
            self.assertEqual(json.loads((out_dir / "manifest.json").read_text(encoding="utf-8"))["sha256"], sha_a)
            self.assertEqual(json.loads((out_dir / "confirmed_manifest.json").read_text(encoding="utf-8"))["sha256"], sha_a)
            # 不可变候选清单 candidates/<shaB12>/manifest.json 存在且指向 B
            ver_cand = json.loads((out_dir / "candidates" / sha_b[:12] / "manifest.json").read_text(encoding="utf-8"))
            self.assertEqual(ver_cand["sha256"], sha_b)

    def test_t07_t10_dev_server_rollback_protection_and_strict_tx_confirm(self) -> None:
        """T07 + T10: 配置回滚不得篡改 active_model_id 与 require_first_boot_edid；网络 confirm 拒绝空/旧 tx_id。"""
        with tempfile.TemporaryDirectory() as tmp:
            srv = create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"), require_auth=False)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                cfg0 = json.loads(urlopen(f"{base}/api/v1/config", timeout=5).read().decode("utf-8"))
                orig_model = cfg0["detection"]["active_model_id"]
                self.assertTrue(cfg0["system"].get("require_first_boot_edid", True))

                # 篡改历史备份中的受保护字段，并触发一次正常保存产生备份后再回滚
                c1 = json.loads(json.dumps(cfg0))
                c1["detection"]["confidence_threshold"] = 0.55
                urlopen(Request(f"{base}/api/v1/config", data=json.dumps(c1).encode("utf-8"), headers={"Content-Type": "application/json"}, method="PUT"), timeout=5).read()

                # 故意把 .prev 里的 active_model_id 改坏且把 require_first_boot_edid 改成 false
                bak_path = Path(tmp) / "config.json.prev"
                bak = json.loads(bak_path.read_text(encoding="utf-8"))
                bak["detection"]["active_model_id"] = "tampered-old-model"
                bak["system"]["require_first_boot_edid"] = False
                bak_path.write_text(json.dumps(bak), encoding="utf-8")

                # 调用 rollback：普通参数（confidence_threshold）应回滚，受保护字段必须保留！
                rb = json.loads(urlopen(Request(f"{base}/api/v1/config/rollback", data=b"{}", headers={"Content-Type": "application/json"}, method="POST"), timeout=5).read().decode("utf-8"))
                self.assertAlmostEqual(rb["detection"]["confidence_threshold"], cfg0["detection"]["confidence_threshold"], places=3)
                self.assertEqual(rb["detection"]["active_model_id"], orig_model)
                self.assertTrue(rb["system"]["require_first_boot_edid"])

                # T10: apply 后空 tx_id 与错误/旧 tx_id 均必须 409 拒绝，仅匹配当前 tx_id 才 200 放行
                g1 = json.loads(urlopen(Request(f"{base}/api/v1/network/apply", data=b"{}", headers={"Content-Type": "application/json"}, method="POST"), timeout=5).read().decode("utf-8"))
                tx1 = g1["tx_id"]
                self.assertTrue(tx1)
                for bad_body in (b"{}", json.dumps({"tx_id": ""}).encode(), json.dumps({"tx_id": "tx-stale-wrong"}).encode()):
                    with self.assertRaises(HTTPError) as cm:
                        urlopen(Request(f"{base}/api/v1/network/confirm", data=bad_body, headers={"Content-Type": "application/json"}, method="POST"), timeout=5)
                    self.assertEqual(cm.exception.code, 409)
                # 新发起 tx2 后，旧 tx1 必须被 409 拒绝，tx2 才 200 成功
                g2 = json.loads(urlopen(Request(f"{base}/api/v1/network/apply", data=b"{}", headers={"Content-Type": "application/json"}, method="POST"), timeout=5).read().decode("utf-8"))
                tx2 = g2["tx_id"]
                self.assertNotEqual(tx1, tx2)
                with self.assertRaises(HTTPError) as cm_old:
                    urlopen(Request(f"{base}/api/v1/network/confirm", data=json.dumps({"tx_id": tx1}).encode(), headers={"Content-Type": "application/json"}, method="POST"), timeout=5)
                self.assertEqual(cm_old.exception.code, 409)
                ok_g = json.loads(urlopen(Request(f"{base}/api/v1/network/confirm", data=json.dumps({"tx_id": tx2}).encode(), headers={"Content-Type": "application/json"}, method="POST"), timeout=5).read().decode("utf-8"))
                self.assertFalse(ok_g["pending"])
            finally:
                srv.shutdown()
                srv.server_close()

    def test_f03_f08_dev_server_model_switch_sync_and_cross_restart_tx_id(self) -> None:
        """F03 + F08: dev_server 模型切换返回并保护版本摘要；跨重启独立实例的网络 tx_id 唯一且拒绝旧实例编号。"""
        with tempfile.TemporaryDirectory() as tmp1, tempfile.TemporaryDirectory() as tmp2:
            srv1 = create_server("127.0.0.1", 0, tmp1, str(REPO_ROOT / "web" / "dist"), require_auth=False)
            srv2 = create_server("127.0.0.1", 0, tmp2, str(REPO_ROOT / "web" / "dist"), require_auth=False)
            t1 = threading.Thread(target=srv1.serve_forever, daemon=True)
            t2 = threading.Thread(target=srv2.serve_forever, daemon=True)
            t1.start()
            t2.start()
            base1 = f"http://127.0.0.1:{srv1.server_address[1]}"
            base2 = f"http://127.0.0.1:{srv2.server_address[1]}"
            try:
                # F03: 切换模型后返回 active_model_sha256 / active_model_manifest_sha256 / config_version
                cfg0 = json.loads(urlopen(f"{base1}/api/v1/config", timeout=5).read().decode("utf-8"))
                sw = json.loads(
                    urlopen(
                        Request(
                            f"{base1}/api/v1/models/switch",
                            data=json.dumps({"model_id": "yolo26n-coco80-416-int8-sample"}).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="POST",
                        ),
                        timeout=5,
                    ).read().decode("utf-8")
                )
                self.assertEqual(sw["active_model_id"], "yolo26n-coco80-416-int8-sample")
                self.assertTrue(sw.get("active_model_sha256"))
                self.assertTrue(sw.get("active_model_manifest_sha256"))
                self.assertGreater(sw.get("config_version", 0), cfg0["config_version"])

                # 仅同步 ID 但缺少新摘要 -> 必须 400（后端保护不放宽）
                stale_cfg = json.loads(json.dumps(cfg0))
                stale_cfg["detection"]["active_model_id"] = sw["active_model_id"]
                stale_cfg["detection"]["confidence_threshold"] = 0.52
                with self.assertRaises(HTTPError) as cm_stale:
                    urlopen(
                        Request(
                            f"{base1}/api/v1/config",
                            data=json.dumps(stale_cfg).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="PUT",
                        ),
                        timeout=5,
                    )
                self.assertEqual(cm_stale.exception.code, 400)

                # 补齐摘要与清单摘要并修改阈值 + 320 预设 -> 200
                synced_cfg = json.loads(json.dumps(stale_cfg))
                synced_cfg["detection"]["active_model_sha256"] = sw["active_model_sha256"]
                synced_cfg["detection"]["active_model_manifest_sha256"] = sw["active_model_manifest_sha256"]
                synced_cfg["detection"]["roi"] = {"mode": "center_px", "x": 0, "y": 0, "width": 1, "height": 1, "pixel_width": 320, "pixel_height": 320}
                saved = json.loads(
                    urlopen(
                        Request(
                            f"{base1}/api/v1/config",
                            data=json.dumps(synced_cfg).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="PUT",
                        ),
                        timeout=5,
                    ).read().decode("utf-8")
                )
                self.assertAlmostEqual(saved["detection"]["confidence_threshold"], 0.52, places=3)

                # F08: 两个独立服务实例各自发起第一笔网络变更，tx_id 必须不同，且实例 1 的 tx_id 提交给实例 2 必须 409 拒绝
                g1 = json.loads(urlopen(Request(f"{base1}/api/v1/network/apply", data=b"{}", headers={"Content-Type": "application/json"}, method="POST"), timeout=5).read().decode("utf-8"))
                g2 = json.loads(urlopen(Request(f"{base2}/api/v1/network/apply", data=b"{}", headers={"Content-Type": "application/json"}, method="POST"), timeout=5).read().decode("utf-8"))
                self.assertNotEqual(g1["tx_id"], g2["tx_id"])
                with self.assertRaises(HTTPError) as cm_cross:
                    urlopen(
                        Request(
                            f"{base2}/api/v1/network/confirm",
                            data=json.dumps({"tx_id": g1["tx_id"]}).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="POST",
                        ),
                        timeout=5,
                    )
                self.assertEqual(cm_cross.exception.code, 409)
                st2_after = json.loads(urlopen(f"{base2}/api/v1/network/status", timeout=5).read().decode("utf-8"))
                self.assertTrue(st2_after["pending"])
                self.assertEqual(st2_after["tx_id"], g2["tx_id"])
            finally:
                srv1.shutdown()
                srv1.server_close()
                srv2.shutdown()
                srv2.server_close()

    def test_r4_additional_first_boot_fail_recoverable_flag_only_when_factory_backup_valid(self) -> None:
        """附加检查: 首次绑定失败后保守暂停（仅留原厂备份、尚无有效绑定）时，仅原厂备份完整有效才标记 recoverable_via_factory_restore=True。"""
        sys.path.insert(0, str(REPO_ROOT / "scripts" / "board"))
        import edid_cloner as ec  # noqa: E402

        with tempfile.TemporaryDirectory() as tmp:
            state_dir = Path(tmp) / "edid_state"
            state_dir.mkdir(parents=True, exist_ok=True)
            factory_raw, _ = ec.build_safe_cloned_edid(
                ec.build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK3588 DEFAULT", "FACT01"),
                "1080p60",
                2,
            )
            fb_sha = hashlib.sha256(factory_raw).hexdigest()
            # 模拟新设备首次写入失败：原厂 F 已完整落盘，尚未提交 binding_state.json -> 保守进入暂停（store_state=corrupt_binding）
            (state_dir / "factory_backup.bin").write_bytes(factory_raw)
            (state_dir / "factory_backup.json").write_text(
                json.dumps({"sha256": fb_sha, "byte_length": len(factory_raw), "block_count": 2}),
                encoding="utf-8",
            )
            snap_ok = ec.build_status_snapshot(state_dir)
            self.assertEqual(snap_ok["store_state"], "corrupt_binding")
            self.assertTrue(snap_ok["factory_backup_valid"])
            self.assertTrue(snap_ok["recoverable_via_factory_restore"])

            # 破坏原厂备份文件 -> 绝不可再提示可通过恢复原厂恢复！
            (state_dir / "factory_backup.bin").write_bytes(b"CORRUPTED_BACKUP")
            snap_bad = ec.build_status_snapshot(state_dir)
            self.assertFalse(snap_bad["factory_backup_valid"])
            self.assertFalse(snap_bad["recoverable_via_factory_restore"])

    def test_r5_g01_and_g05_dev_server_confirmed_model_conflict_and_pause_invalidation(self) -> None:
        """G01 + G05: dev_server.py 隔离已确认生效模型与同 ID 候选、3 元组切换 409 冲突保护、暂停检测整帧失效。"""
        sys.path.insert(0, str(REPO_ROOT / "tools"))
        import dev_server  # noqa: E402

        with tempfile.TemporaryDirectory() as tmp:
            srv = dev_server.create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"), require_auth=False, enforce_first_boot_edid=False)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                def post_json(path: str, obj: dict) -> dict:
                    return json.loads(
                        urlopen(
                            Request(
                                f"{base}{path}",
                                data=json.dumps(obj).encode("utf-8"),
                                headers={"Content-Type": "application/json"},
                                method="POST",
                            ),
                            timeout=5,
                        ).read().decode("utf-8")
                    )

                sha_a = "a" * 64
                sha_b = "b" * 64
                sha_c = "c" * 64
                m_a = {
                    "schema_version": "1.0",
                    "id": "demo320",
                    "name": "DemoA-320",
                    "version": "1.0.0",
                    "arch": "yolov8",
                    "model_file": "demo_a.rknn",
                    "sha256": sha_a,
                    "target_platform": "rk3588",
                    "input": {
                        "width": 320,
                        "height": 320,
                        "channels": 3,
                        "color_order": "RGB",
                        "dtype": "uint8",
                        "normalize": {"mean": [0, 0, 0], "std": [255, 255, 255]},
                    },
                    "quantization": {"mode": "int8_asymmetric_u8", "calibration_dataset": "cal"},
                    "output_layout": "yolov8_dfl_3branch",
                    "decoder_version": "yolov8_dfl_v1",
                    "classes": ["person"],
                }
                self.assertTrue(post_json("/api/v1/models/validate", m_a)["valid"])
                sw_a = post_json("/api/v1/models/switch", {"model_id": "demo320"})
                msha_a = sw_a["active_model_manifest_sha256"]

                # 同 ID 登记候选 B (640x640 BGR dog)，尚未切换 -> active_model 与诊断包必须仍报告 A (320x320 RGB person)！
                m_b = {
                    **m_a,
                    "name": "DemoB-640",
                    "model_file": "demo_b.rknn",
                    "sha256": sha_b,
                    "input": {
                        "width": 640,
                        "height": 640,
                        "channels": 3,
                        "color_order": "BGR",
                        "dtype": "uint8",
                        "normalize": {"mean": [0, 0, 0], "std": [255, 255, 255]},
                    },
                    "classes": ["dog"],
                }
                self.assertTrue(post_json("/api/v1/models/validate", m_b)["valid"])
                ml = json.loads(urlopen(f"{base}/api/v1/models", timeout=5).read().decode("utf-8"))
                self.assertEqual(ml["active_model"]["input"]["width"], 320)
                self.assertEqual(ml["active_model"]["input"]["color_order"], "RGB")
                self.assertEqual(ml["active_model"]["classes"], ["person"])
                cand_b = next(m for m in ml["models"] if m["id"] == "demo320")
                self.assertFalse(cand_b["is_active_version"])
                self.assertEqual(cand_b["input"]["width"], 640)
                msha_b = cand_b["manifest_sha256"]

                diag = json.loads(urlopen(f"{base}/api/v1/feedback/diagnostic-bundle", timeout=5).read().decode("utf-8"))
                self.assertEqual(diag["diagnostics"]["model_input"], "320x320 RGB uint8")
                self.assertEqual(diag["diagnostics"]["active_model_manifest_sha256"], msha_a)

                # 另一会话登记候选 C -> 用 B 的 3 元组提交切换必须 409 Conflict 且绝不切到 C！
                m_c = {**m_a, "name": "DemoC-Cat", "model_file": "demo_c.rknn", "sha256": sha_c, "classes": ["cat"]}
                self.assertTrue(post_json("/api/v1/models/validate", m_c)["valid"])
                with self.assertRaises(HTTPError) as cm409:
                    post_json("/api/v1/models/switch", {"model_id": "demo320", "sha256": sha_b, "manifest_sha256": msha_b})
                self.assertEqual(cm409.exception.code, 409)
                ml_after = json.loads(urlopen(f"{base}/api/v1/models", timeout=5).read().decode("utf-8"))
                self.assertEqual(ml_after["active_model_manifest_sha256"], msha_a)

                # G05: 正常出帧带 vision_instance_id / model_sha256 / model_manifest_sha256；暂停检测后整帧失效 (frame_id=0)
                st_live = json.loads(urlopen(f"{base}/api/v1/status", timeout=5).read().decode("utf-8"))
                fr_live = json.loads(urlopen(f"{base}/api/v1/detections/latest", timeout=5).read().decode("utf-8"))
                self.assertTrue(st_live["vision"]["detection_enabled"])
                self.assertGreater(fr_live["frame_id"], 0)
                self.assertEqual(fr_live["vision_instance_id"], st_live["vision"]["vision_instance_id"])
                self.assertEqual(fr_live["model_manifest_sha256"], msha_a)

                cfg = json.loads(urlopen(f"{base}/api/v1/config", timeout=5).read().decode("utf-8"))
                cfg["detection"]["enabled"] = False
                urlopen(
                    Request(
                        f"{base}/api/v1/config",
                        data=json.dumps(cfg).encode("utf-8"),
                        headers={"Content-Type": "application/json"},
                        method="PUT",
                    ),
                    timeout=5,
                ).read()
                st_paused = json.loads(urlopen(f"{base}/api/v1/status", timeout=5).read().decode("utf-8"))
                fr_paused = json.loads(urlopen(f"{base}/api/v1/detections/latest", timeout=5).read().decode("utf-8"))
                self.assertFalse(st_paused["vision"]["detection_enabled"])
                self.assertEqual(fr_paused["frame_id"], 0)
                self.assertEqual(fr_paused["roi_px"]["width"], 0)
                self.assertEqual(fr_paused["letterbox"]["input_width"], 0)
                self.assertEqual(fr_paused["model_manifest_sha256"], "")
            finally:
                srv.shutdown()
                srv.server_close()


if __name__ == "__main__":
    unittest.main()

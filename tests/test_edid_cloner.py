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
import stat
import subprocess
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "scripts" / "board"))
sys.path.insert(0, str(REPO_ROOT / "tools"))

from edid_cloner import (  # noqa: E402
    build_exact_cloned_edid,
    build_safe_cloned_edid,
    build_synthetic_sample_monitor_edid,
    parse_edid,
    scan_drm_hdmi_outputs,
    verify_edid_checksums,
)
from dev_server import create_server  # noqa: E402


def _make_valid_multiblock_edid(blocks: int, mfg: str = "DEL", prod: int = 0x3344, name: str = "MULTI BLK") -> bytes:
    """构造结构合法、校验和与声明扩展块数完全一致的 1/2/3/4 块（128/256/384/512 B）EDID 样本。"""
    base_256 = bytearray(build_synthetic_sample_monitor_edid(mfg, prod, name, "SNMULTI01"))
    b0 = bytearray(base_256[:128])
    ext_count = blocks - 1
    b0[126] = ext_count
    b0[127] = (256 - (sum(b0[:127]) % 256)) % 256
    out = bytes(b0)
    if ext_count >= 1:
        out += bytes(base_256[128:256])
    for idx in range(2, blocks):
        ext = bytearray(128)
        ext[0] = 0x02  # CEA-861 extension tag
        ext[1] = 0x03
        ext[2] = 0x04
        ext[3] = 0x00
        ext[4] = idx  # 区分不同块内容
        ext[127] = (256 - (sum(ext[:127]) % 256)) % 256
        out += bytes(ext)
    ok, errs = verify_edid_checksums(out)
    assert ok, f"multiblock fixture invalid: {errs}"
    return out


class MockV4l2CtlHarness:
    """跨平台真实外部子进程模拟 v4l2-ctl（零 dry-run 旁路，完整校验命令参数与二进制读写）。"""

    SCRIPT_BODY = r'''
import json
import sys
from pathlib import Path

state_file = Path(sys.argv[1])
args = sys.argv[2:]
st = json.loads(state_file.read_text(encoding="utf-8"))
st.setdefault("calls", []).append(args)

def save():
    state_file.write_text(json.dumps(st), encoding="utf-8")

# 解析 --get-edid / --set-edid / --clear-edid
get_flag = any(a.startswith("--get-edid") for a in args)
clear_flag = any(a.startswith("--clear-edid") for a in args)
set_arg = next((a for a in args if a.startswith("--set-edid=")), None)

if clear_flag:
    st["clear_called"] = True
    st["hw_hex"] = ""
    save()
    sys.exit(0)

if set_arg is not None:
    if st.get("fail_set_remaining", 0) > 0:
        st["fail_set_remaining"] -= 1
        save()
        sys.stderr.write("mock v4l2-ctl: VIDIOC_S_EDID failed (injected)\n")
        sys.exit(1)
    # --set-edid=file=<path>,format=raw
    spec = set_arg[len("--set-edid="):]
    file_path = ""
    for part in spec.split(","):
        if part.startswith("file="):
            file_path = part[len("file="):]
    raw = Path(file_path).read_bytes()
    trunc = int(st.get("truncate_set_to", 0) or 0)
    if trunc > 0:
        raw = raw[:trunc]
    st["hw_hex"] = raw.hex()
    save()
    sys.exit(0)

if get_flag:
    if st.get("fail_get_remaining", 0) > 0:
        st["fail_get_remaining"] -= 1
        save()
        sys.stderr.write("mock v4l2-ctl: VIDIOC_G_EDID failed (injected)\n")
        sys.exit(1)
    raw = bytes.fromhex(st.get("hw_hex", ""))
    trunc = int(st.get("truncate_get_to", 0) or 0)
    if trunc > 0:
        raw = raw[:trunc]
    save()
    sys.stdout.buffer.write(raw)
    sys.stdout.buffer.flush()
    sys.exit(0)

save()
sys.stderr.write("mock v4l2-ctl: unknown invocation\n")
sys.exit(2)
'''

    def __init__(self, workdir: Path, initial_factory_edid: bytes) -> None:
        self.workdir = workdir
        self.workdir.mkdir(parents=True, exist_ok=True)
        self.state_file = workdir / "mock_v4l2_state.json"
        self.py_file = workdir / "mock_v4l2_ctl.py"
        self.py_file.write_text(self.SCRIPT_BODY, encoding="utf-8")
        self.set_state(hw_edid=initial_factory_edid)
        if os.name == "nt":
            self.bin_path = workdir / "mock_v4l2_ctl.cmd"
            self.bin_path.write_text(
                f'@echo off\r\n"{sys.executable}" "{self.py_file}" "{self.state_file}" %*\r\n',
                encoding="utf-8",
            )
        else:
            self.bin_path = workdir / "mock_v4l2_ctl.sh"
            self.bin_path.write_text(
                f'#!/usr/bin/env bash\nexec "{sys.executable}" "{self.py_file}" "{self.state_file}" "$@"\n',
                encoding="utf-8",
            )
            self.bin_path.chmod(self.bin_path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)

    def read_state(self) -> dict:
        return json.loads(self.state_file.read_text(encoding="utf-8"))

    def set_state(self, **kwargs) -> None:
        st = self.read_state() if self.state_file.is_file() else {"calls": [], "clear_called": False}
        if "hw_edid" in kwargs:
            st["hw_hex"] = kwargs.pop("hw_edid").hex()
        st.update(kwargs)
        self.state_file.write_text(json.dumps(st), encoding="utf-8")

    def hw_bytes(self) -> bytes:
        return bytes.fromhex(self.read_state().get("hw_hex", ""))

    def calls(self) -> list:
        return list(self.read_state().get("calls", []))


def _run_edid_cli(*args: str) -> subprocess.CompletedProcess:
    return subprocess.run(
        [sys.executable, str(REPO_ROOT / "scripts" / "board" / "edid_cloner.py"), *args],
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
    )


class EdidClonerUnitTests(unittest.TestCase):
    def test_exact_1to1_clone_is_byte_and_sha256_identical(self) -> None:
        raw = build_synthetic_sample_monitor_edid("DEL", 0xA1B2, "DELL AW2725DF", "SN99887766")
        exact_bytes, rep = build_exact_cloned_edid(raw)
        self.assertEqual(exact_bytes, raw)
        self.assertTrue(rep["byte_exact_match"])
        self.assertEqual(rep["source"]["sha256"], rep["cloned"]["sha256"])
        self.assertEqual(rep["stripped_features"], [])
        self.assertEqual(rep["mode"], "exact")

    def test_parse_and_safe_clamp_256b_and_128b_profiles(self) -> None:
        raw = build_synthetic_sample_monitor_edid("DEL", 0xA1B2, "DELL AW2725DF", "SN99887766")
        src = parse_edid(raw)
        self.assertTrue(src["valid"])
        self.assertEqual(src["manufacturer_id"], "DEL")
        self.assertEqual(src["product_code_hex"], "0xA1B2")
        self.assertEqual(src["monitor_name"], "DELL AW2725DF")
        self.assertEqual(src["serial_text"], "SN99887766")
        self.assertEqual(src["color_depth_bpc"], 10)
        self.assertTrue(src["flags"]["has_hdmi21_hf_vsdb"])
        self.assertTrue(src["flags"]["has_hdr_metadata"])
        self.assertTrue(src["flags"]["has_deep_color"])

        # 1. 256B 1080p60 稳接裁剪
        cloned60, rep60 = build_safe_cloned_edid(raw, profile="1080p60", blocks=2)
        self.assertEqual(len(cloned60), 256)
        ok60, errs60 = verify_edid_checksums(cloned60)
        self.assertTrue(ok60, errs60)
        c60 = rep60["cloned"]
        self.assertEqual(c60["manufacturer_id"], "DEL")
        self.assertEqual(c60["product_code_hex"], "0xA1B2")
        self.assertEqual(c60["monitor_name"], "DELL AW2725DF")
        self.assertEqual(c60["serial_text"], "SN99887766")
        self.assertEqual(c60["color_depth_bpc"], 8)
        self.assertFalse(c60["flags"]["has_hdmi21_hf_vsdb"])
        self.assertFalse(c60["flags"]["has_hdr_metadata"])
        self.assertFalse(c60["flags"]["has_deep_color"])
        self.assertEqual((c60["timings"][0]["width"], c60["timings"][0]["height"], c60["timings"][0]["refresh_hz"]), (1920, 1080, 60.0))
        self.assertGreaterEqual(len(rep60["stripped_features"]), 4)

        # 2. 256B 1080p120 高刷裁剪
        cloned120, rep120 = build_safe_cloned_edid(raw, profile="1080p120", blocks=2)
        self.assertEqual(len(cloned120), 256)
        self.assertTrue(verify_edid_checksums(cloned120)[0])
        self.assertEqual(rep120["cloned"]["timings"][0]["refresh_hz"], 120.0)
        self.assertEqual(rep120["cloned"]["timings"][0]["pixel_clock_mhz"], 297.0)

        # 3. 128B 单块极致兼容裁剪
        cloned128, rep128 = build_safe_cloned_edid(raw, profile="1080p60", blocks=1)
        self.assertEqual(len(cloned128), 128)
        self.assertTrue(verify_edid_checksums(cloned128)[0])
        self.assertEqual(rep128["cloned"]["block_count"], 1)
        self.assertEqual(rep128["cloned"]["declared_extensions"], 0)
        self.assertEqual(rep128["cloned"]["monitor_name"], "DELL AW2725DF")

    def test_rejects_corrupted_header_length_and_checksum(self) -> None:
        raw = bytearray(build_synthetic_sample_monitor_edid())
        bad_chk = bytes(raw[:-1] + bytes([(raw[-1] ^ 0x01)]))
        self.assertFalse(verify_edid_checksums(bad_chk)[0])
        with self.assertRaises(ValueError):
            build_safe_cloned_edid(bad_chk)

        bad_hdr = bytearray(raw)
        bad_hdr[0] = 0xAA
        self.assertFalse(verify_edid_checksums(bytes(bad_hdr))[0])
        with self.assertRaises(ValueError):
            build_safe_cloned_edid(bytes(bad_hdr))

        with self.assertRaises(ValueError):
            build_safe_cloned_edid(b"short-bytes")

    def test_cli_captures_from_drm_sysfs_and_refuses_apply_without_flag(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_p = Path(tmp)
            drm_dir = tmp_p / "drm" / "card0-HDMI-A-1"
            drm_dir.mkdir(parents=True)
            (drm_dir / "status").write_text("connected\n", encoding="utf-8")
            (drm_dir / "edid").write_bytes(build_synthetic_sample_monitor_edid("SAM", 0x7051, "SAMSUNG G7", "SAMS001"))

            outputs = scan_drm_hdmi_outputs(tmp_p / "drm")
            self.assertEqual(len(outputs), 1)
            self.assertEqual(outputs[0]["monitor_name"], "SAMSUNG G7")

            state_dir = tmp_p / "state"
            proc_cap = subprocess.run(
                [
                    sys.executable,
                    str(REPO_ROOT / "scripts" / "board" / "edid_cloner.py"),
                    "capture",
                    "--state-dir",
                    str(state_dir),
                    "--drm-root",
                    str(tmp_p / "drm"),
                    "--profile",
                    "1080p60",
                    "--blocks",
                    "2",
                ],
                capture_output=True,
                text=True,
                encoding="utf-8",
                check=False,
            )
            self.assertEqual(proc_cap.returncode, 0, proc_cap.stderr + proc_cap.stdout)
            res = json.loads(proc_cap.stdout)
            self.assertTrue(res["ok"])
            # E01/E07: 只读采集仅写候选目录 candidates/，绝不点亮已确认绑定或驱动回读！
            self.assertTrue(res["candidate"]["byte_exact_match"])
            self.assertEqual(res["candidate"]["report"]["cloned"]["monitor_name"], "SAMSUNG G7")
            self.assertEqual((state_dir / "candidates" / "candidate.bin").read_bytes(), (drm_dir / "edid").read_bytes())
            self.assertFalse(res["state"]["has_confirmed_binding"])
            self.assertFalse(res["state"]["readback_verified"])
            self.assertFalse(res["state"]["runtime_readback"]["verified"])
            self.assertFalse(res["state"]["source_pc_verified"])

            # 未传 --allow-write 时 apply 必须拒绝
            proc_app = subprocess.run(
                [
                    sys.executable,
                    str(REPO_ROOT / "scripts" / "board" / "edid_cloner.py"),
                    "apply",
                    "--state-dir",
                    str(state_dir),
                ],
                capture_output=True,
                text=True,
                encoding="utf-8",
                check=False,
            )
            self.assertNotEqual(proc_app.returncode, 0)

    def test_http_edid_capture_guarded_apply_and_restore_flow(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            srv = create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"), require_auth=False)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                # 1. 默认 1:1 逐字节完整复刻采集（源与目标 SHA256 完全一致）
                cap_res = json.loads(
                    urlopen(
                        Request(
                            f"{base}/api/v1/hardware/edid/capture",
                            data=json.dumps({"mode": "exact"}).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="POST",
                        ),
                        timeout=5,
                    ).read().decode("utf-8")
                )
                self.assertTrue(cap_res["ok"])
                self.assertTrue(cap_res["state"]["byte_exact_match"])
                self.assertEqual(
                    cap_res["state"]["report"]["source"]["sha256"],
                    cap_res["state"]["report"]["cloned"]["sha256"],
                )
                self.assertEqual(cap_res["state"]["report"]["cloned"]["monitor_name"], "AOC Q27G3XMN")

                # 1b. 可选兼容裁剪兜底模式
                cap_clamp = json.loads(
                    urlopen(
                        Request(
                            f"{base}/api/v1/hardware/edid/capture",
                            data=json.dumps({"mode": "safe_clamp", "profile": "1080p120", "blocks": 2}).encode("utf-8"),
                            headers={"Content-Type": "application/json"},
                            method="POST",
                        ),
                        timeout=5,
                    ).read().decode("utf-8")
                )
                self.assertTrue(cap_clamp["ok"])
                self.assertFalse(cap_clamp["state"]["byte_exact_match"])
                self.assertEqual(cap_clamp["state"]["report"]["cloned"]["color_depth_bpc"], 8)

                # 2. 默认 edid_write_enabled=False 时 apply 必须返回 403
                with self.assertRaises(HTTPError) as ctx:
                    urlopen(Request(f"{base}/api/v1/hardware/edid/apply", data=b"{}", method="POST"), timeout=5)
                self.assertEqual(ctx.exception.code, 403)

                # 3. 显式开启 system.edid_write_enabled=True 后 apply 成功并自动建备份，随后可一键恢复
                cfg = json.loads(urlopen(f"{base}/api/v1/config", timeout=5).read().decode("utf-8"))
                cfg["system"]["edid_write_enabled"] = True
                urlopen(
                    Request(
                        f"{base}/api/v1/config",
                        data=json.dumps(cfg).encode("utf-8"),
                        headers={"Content-Type": "application/json"},
                        method="PUT",
                    ),
                    timeout=5,
                ).read()

                app_res = json.loads(
                    urlopen(Request(f"{base}/api/v1/hardware/edid/apply", data=b"{}", method="POST"), timeout=5).read().decode("utf-8")
                )
                self.assertTrue(app_res["ok"])
                self.assertTrue(app_res["state"]["has_default_backup"])
                self.assertTrue(app_res["state"]["applied_to_hdmirx"])

                rst_res = json.loads(
                    urlopen(Request(f"{base}/api/v1/hardware/edid/restore", data=b"{}", method="POST"), timeout=5).read().decode("utf-8")
                )
                self.assertTrue(rst_res["ok"])
                self.assertFalse(rst_res["state"]["applied_to_hdmirx"])
                self.assertTrue(rst_res["state"]["has_default_backup"])
            finally:
                srv.shutdown()
                srv.server_close()

    def test_first_boot_edid_gate_blocks_until_real_monitor_provisioned(self) -> None:
        # 1. CLI (非 dry-run，走真实外部模拟 v4l2-ctl 子进程): 未插显示器时 ensure-boot 与 provision-first-boot 均返回 10
        with tempfile.TemporaryDirectory() as tmp:
            tmp_p = Path(tmp)
            empty_drm = tmp_p / "drm"
            (empty_drm / "card0-HDMI-A-1").mkdir(parents=True)
            (empty_drm / "card0-HDMI-A-1" / "status").write_text("disconnected\n", encoding="utf-8")
            state_dir = tmp_p / "edid_state"
            factory_edid = build_safe_cloned_edid(
                build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK3588 DEF", "FACT001"), "1080p60", 2
            )[0]
            mock_v4l2 = MockV4l2CtlHarness(tmp_p, factory_edid)

            # E02: --dry-run-no-v4l2 已彻底移除，传入必须非零退出
            p_dry = _run_edid_cli("provision-first-boot", "--state-dir", str(state_dir), "--dry-run-no-v4l2")
            self.assertNotEqual(p_dry.returncode, 0)

            p_boot0 = _run_edid_cli(
                "ensure-boot", "--state-dir", str(state_dir),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_boot0.returncode, 10)

            p_prov0 = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(empty_drm),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_prov0.returncode, 10)

            # 插入真实显示器 EDID 到 HDMI OUT -> provision-first-boot 1:1 采集、写入并回读核验
            real_edid = build_synthetic_sample_monitor_edid("AUS", 0x279A, "ROG PG27AQN", "ROG123456")
            (empty_drm / "card0-HDMI-A-1" / "status").write_text("connected\n", encoding="utf-8")
            (empty_drm / "card0-HDMI-A-1" / "edid").write_bytes(real_edid)

            p_prov1 = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(empty_drm),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_prov1.returncode, 0, p_prov1.stdout + p_prov1.stderr)
            res1 = json.loads(p_prov1.stdout)
            self.assertTrue(res1["ok"] and res1["readback_verified"] and res1["first_boot_bound"] and res1["hardware_verified_active"])
            self.assertEqual(mock_v4l2.hw_bytes(), real_edid)
            rev_id = res1["binding"]["revision_id"]
            self.assertEqual((state_dir / "revisions" / rev_id / "raw.bin").read_bytes(), real_edid)

            # E08: 确认命令使用统一的 --get-edid=pad=0,format=raw 与 --set-edid=file=...,format=raw
            all_calls = mock_v4l2.calls()
            self.assertTrue(any("--get-edid=pad=0,format=raw" in c for c in all_calls))
            self.assertTrue(any(any(a.startswith("--set-edid=file=") and a.endswith(",format=raw") for a in c) for c in all_calls))

            # 拔掉 HDMI OUT 显示器并清空模拟硬件当前身份（模拟断电重启）-> ensure-boot 返回 0 且逐字节写回同一份 1:1 EDID
            (empty_drm / "card0-HDMI-A-1" / "status").write_text("disconnected\n", encoding="utf-8")
            (empty_drm / "card0-HDMI-A-1" / "edid").unlink()
            mock_v4l2.set_state(hw_edid=factory_edid)

            p_boot1 = _run_edid_cli(
                "ensure-boot", "--state-dir", str(state_dir),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_boot1.returncode, 0, p_boot1.stdout + p_boot1.stderr)
            self.assertEqual(mock_v4l2.hw_bytes(), real_edid)

        # 2. HTTP 首启门控：enforce_first_boot_edid=True 时未完成采集前 vision.running=False 且无检出框；完成 provision 后立即解锁
        with tempfile.TemporaryDirectory() as tmp:
            srv = create_server("127.0.0.1", 0, tmp, str(REPO_ROOT / "web" / "dist"), require_auth=False, enforce_first_boot_edid=True)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                st0 = json.loads(urlopen(f"{base}/api/v1/status", timeout=5).read().decode("utf-8"))
                self.assertFalse(st0["vision"]["running"])
                self.assertFalse(st0["vision"]["edid_provisioned"])
                self.assertEqual(st0["vision"]["edid_gate_state"], "waiting_hdmi_out_monitor")
                fr0 = json.loads(urlopen(f"{base}/api/v1/detections/latest", timeout=5).read().decode("utf-8"))
                self.assertEqual(fr0["boxes"], [])

                prov = json.loads(urlopen(Request(f"{base}/api/v1/hardware/edid/provision", data=b"{}", method="POST"), timeout=5).read().decode("utf-8"))
                self.assertTrue(prov["ok"])
                self.assertTrue(prov["state"]["edid_provisioned"])
                self.assertTrue(prov["state"]["byte_exact_match"])

                st1 = json.loads(urlopen(f"{base}/api/v1/status", timeout=5).read().decode("utf-8"))
                self.assertTrue(st1["vision"]["running"])
                self.assertTrue(st1["vision"]["edid_provisioned"])
                self.assertEqual(st1["vision"]["edid_gate_state"], "provisioned")
            finally:
                srv.shutdown()
                srv.server_close()

    def test_e01_candidate_isolation_and_failed_reconfigure_preserve_binding_a_across_reboot(self) -> None:
        """E01 完整矩阵：已绑定 A -> 只读采 B / 生成裁剪候选 / 写 B 失败 / 写 B 且恢复 A 失败 -> 重启始终恢复 A。"""
        with tempfile.TemporaryDirectory() as tmp:
            tmp_p = Path(tmp)
            drm = tmp_p / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c1.mkdir(parents=True)
            state_dir = tmp_p / "state"
            factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FAC1"), "1080p60", 2)[0]
            edid_a = build_synthetic_sample_monitor_edid("AOC", 0x2701, "MONITOR A", "SN-AAAA")
            edid_b = build_synthetic_sample_monitor_edid("MSI", 0x3202, "MONITOR B", "SN-BBBB")
            mock_v4l2 = MockV4l2CtlHarness(tmp_p, factory)

            # 首次绑定 A
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            (c1 / "edid").write_bytes(edid_a)
            p0 = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p0.returncode, 0, p0.stdout)
            self.assertEqual(mock_v4l2.hw_bytes(), edid_a)

            # 场景 1: 接 B 只点只读采集 -> 硬件仍为 A，下次重启仍重载 A
            (c1 / "edid").write_bytes(edid_b)
            p_cap_b = _run_edid_cli(
                "capture", "--state-dir", str(state_dir), "--drm-root", str(drm), "--mode", "exact",
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path),
            )
            self.assertEqual(p_cap_b.returncode, 0, p_cap_b.stdout)
            self.assertEqual(mock_v4l2.hw_bytes(), edid_a)
            mock_v4l2.set_state(hw_edid=factory)
            p_boot_after_cap = _run_edid_cli(
                "ensure-boot", "--state-dir", str(state_dir),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_boot_after_cap.returncode, 0)
            self.assertEqual(mock_v4l2.hw_bytes(), edid_a)

            # 场景 2: 写 B 失败，自动恢复旧版 A 成功 -> 返回 5，active_binding 仍为 A，重启仍重载 A
            mock_v4l2.set_state(fail_set_remaining=1)
            p_fail_b = _run_edid_cli(
                "apply", "--state-dir", str(state_dir), "--drm-root", str(drm), "--allow-write",
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_fail_b.returncode, 5)
            fb_json = json.loads(p_fail_b.stdout)
            self.assertFalse(fb_json["ok"])
            self.assertTrue(fb_json["previous_binding_preserved"])
            self.assertTrue(fb_json["previous_binding_restored"])
            self.assertTrue(fb_json["hardware_verified_active"])
            self.assertEqual(mock_v4l2.hw_bytes(), edid_a)
            mock_v4l2.set_state(hw_edid=factory)
            p_boot_after_fail = _run_edid_cli(
                "ensure-boot", "--state-dir", str(state_dir),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_boot_after_fail.returncode, 0)
            self.assertEqual(mock_v4l2.hw_bytes(), edid_a)

            # 场景 3: 写 B 失败且恢复 A 也失败 -> hardware_verified_active=False（通知视觉暂停采集），但磁盘仍保留 A
            mock_v4l2.set_state(fail_set_remaining=2)
            p_fail_both = _run_edid_cli(
                "apply", "--state-dir", str(state_dir), "--drm-root", str(drm), "--allow-write",
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_fail_both.returncode, 5)
            fb2 = json.loads(p_fail_both.stdout)
            self.assertFalse(fb2["hardware_verified_active"])
            self.assertFalse(fb2["previous_binding_restored"])
            st_after = json.loads(_run_edid_cli("status", "--state-dir", str(state_dir)).stdout)
            self.assertFalse(st_after["runtime_readback"]["verified"])
            self.assertEqual(st_after["active_binding"]["sha256"], hashlib.sha256(edid_a).hexdigest())

            # 场景 4: 只生成兼容裁剪候选 -> 重启仍重载原字节 A
            p_clamp = _run_edid_cli("capture", "--state-dir", str(state_dir), "--drm-root", str(drm), "--mode", "safe_clamp", "--profile", "1080p60", "--blocks", "2")
            self.assertEqual(p_clamp.returncode, 0)
            mock_v4l2.set_state(hw_edid=factory)
            p_boot_clamp = _run_edid_cli(
                "ensure-boot", "--state-dir", str(state_dir),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_boot_clamp.returncode, 0)
            self.assertEqual(mock_v4l2.hw_bytes(), edid_a)

    def test_e02_source_eligibility_multimonitor_repeat_provision_and_non_exact_cannot_grant_first_boot(self) -> None:
        """E02 完整矩阵：disconnected 残留字节拒绝、双屏歧义拒绝、重复首绑拒绝、safe_clamp/file_import 不可授予首绑资格。"""
        with tempfile.TemporaryDirectory() as tmp:
            tmp_p = Path(tmp)
            drm = tmp_p / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c2 = drm / "card0-HDMI-A-2"
            c1.mkdir(parents=True)
            c2.mkdir(parents=True)
            state_dir = tmp_p / "state"
            factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FAC2"), "1080p60", 2)[0]
            edid1 = build_synthetic_sample_monitor_edid("SAM", 0x1111, "MON ONE", "SN1")
            edid2 = build_synthetic_sample_monitor_edid("LGD", 0x2222, "MON TWO", "SN2")
            mock_v4l2 = MockV4l2CtlHarness(tmp_p, factory)

            # 1. disconnected 但残留有效 EDID 字节 -> 必须返回 10 拒绝
            (c1 / "status").write_text("disconnected\n", encoding="utf-8")
            (c1 / "edid").write_bytes(edid1)
            p_disc = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_disc.returncode, 10)

            # 2. 两台显示器均 connected -> 未指定 --connector 必须返回 11 拒绝；指定 card0-HDMI-A-2 成功绑定 MON TWO
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            (c2 / "status").write_text("connected\n", encoding="utf-8")
            (c2 / "edid").write_bytes(edid2)
            p_amb = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_amb.returncode, 11)

            p_sel = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(drm), "--connector", "card0-HDMI-A-2",
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_sel.returncode, 0, p_sel.stdout)
            self.assertEqual(mock_v4l2.hw_bytes(), edid2)

            # 3. 已首绑后再次点击 provision-first-boot -> 必须返回 12 拒绝，不得绕过手动覆写护栏
            p_rep = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(state_dir), "--drm-root", str(drm), "--connector", "card0-HDMI-A-1",
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_rep.returncode, 12)
            self.assertEqual(mock_v4l2.hw_bytes(), edid2)

            # 4. 独立新目录验证 safe_clamp 与 file_import 不能完成真实首绑
            for mode_args in (
                ["--drm-root", str(drm), "--connector", "card0-HDMI-A-1", "--mode", "safe_clamp", "--profile", "1080p60", "--blocks", "2"],
                ["--input-file", str(c1 / "edid"), "--mode", "exact"],
                ["--simulate-sample", "--mode", "exact"],
            ):
                sdir = tmp_p / f"non_first_{abs(hash(tuple(mode_args))) % 100000}"
                mv = MockV4l2CtlHarness(sdir.parent / (sdir.name + "_v4l"), factory)
                p_c = _run_edid_cli("capture", "--state-dir", str(sdir), *mode_args)
                self.assertEqual(p_c.returncode, 0, p_c.stdout)
                p_a = _run_edid_cli(
                    "apply", "--state-dir", str(sdir), "--drm-root", str(drm), "--allow-write",
                    "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
                )
                self.assertEqual(p_a.returncode, 0, p_a.stdout)
                app_res = json.loads(p_a.stdout)
                self.assertFalse(app_res["first_boot_bound"], f"expected first_boot_bound=False for {mode_args}")
                # ensure-boot 必须拒绝非真实 1:1 首绑
                p_b = _run_edid_cli(
                    "ensure-boot", "--state-dir", str(sdir),
                    "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
                )
                self.assertEqual(p_b.returncode, 10)

    def test_e04_truncated_extension_and_384_512b_rejected_pre_write_and_readback_mismatch(self) -> None:
        """E04 完整矩阵：截断扩展块拒绝、384/512B 写前拒绝且不触碰设备、驱动回读截断拒绝提交。"""
        raw256 = _make_valid_multiblock_edid(2)
        raw384 = _make_valid_multiblock_edid(3)
        raw512 = _make_valid_multiblock_edid(4)

        # 1. 声明 1 个扩展块却被截断为 128B -> verify_edid_checksums 必须返回 False
        ok_trunc, errs_trunc = verify_edid_checksums(raw256[:128])
        self.assertFalse(ok_trunc)
        self.assertTrue(any("扩展块" in e or "extension" in e.lower() for e in errs_trunc))

        # 2. 384B / 512B 自身结构合法，但在 rk_hdmirx 两块上限下写前拒绝 (rc=8) 且零次调用 --set-edid
        self.assertTrue(verify_edid_checksums(raw384)[0])
        self.assertTrue(verify_edid_checksums(raw512)[0])
        with tempfile.TemporaryDirectory() as tmp:
            tmp_p = Path(tmp)
            drm = tmp_p / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c1.mkdir(parents=True)
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FAC4"), "1080p60", 2)[0]
            mock_v4l2 = MockV4l2CtlHarness(tmp_p, factory)

            for label, blob in (("384", raw384), ("512", raw512)):
                sdir = tmp_p / f"cap_{label}"
                (c1 / "edid").write_bytes(blob)
                before_calls = len(mock_v4l2.calls())
                p_over = _run_edid_cli(
                    "provision-first-boot", "--state-dir", str(sdir), "--drm-root", str(drm),
                    "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
                )
                self.assertEqual(p_over.returncode, 8, p_over.stdout)
                # 确认未执行任何 --set-edid 写入，避免触发无效 HPD
                new_calls = mock_v4l2.calls()[before_calls:]
                self.assertFalse(any(any(a.startswith("--set-edid") for a in c) for c in new_calls))
                self.assertFalse((sdir / "active_binding.json").exists())

            # 3. 驱动回读把 256B 截断为 128B -> 返回 7 且不提交 active_binding.json
            sdir_rb = tmp_p / "rb_trunc"
            (c1 / "edid").write_bytes(raw256)
            mock_v4l2.set_state(hw_edid=factory, truncate_set_to=128)
            p_rb = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(sdir_rb), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mock_v4l2.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_rb.returncode, 7, p_rb.stdout)
            self.assertFalse((sdir_rb / "active_binding.json").exists())

    def test_e05_factory_backup_validation_no_clear_edid_and_restore_pauses_auto_rebind(self) -> None:
        """E05 完整矩阵：拒绝 128B 垃圾原厂备份、无备份拒绝且不调用 --clear-edid、恢复后回读校验并暂停自动重绑。"""
        with tempfile.TemporaryDirectory() as tmp:
            tmp_p = Path(tmp)
            drm = tmp_p / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c1.mkdir(parents=True)
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            mon_a = build_synthetic_sample_monitor_edid("BEN", 0x2411, "ZOWIE XL2566K", "ZOW001")
            (c1 / "edid").write_bytes(mon_a)

            # 1. 硬件返回 128B 全零垃圾数据 -> 拒绝作为原厂备份 (rc=4)
            s_junk = tmp_p / "junk_bak"
            mv_junk = MockV4l2CtlHarness(tmp_p / "v_junk", b"\x00" * 128)
            p_j = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(s_junk), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mv_junk.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_j.returncode, 4, p_j.stdout)
            self.assertFalse((s_junk / "factory_backup.bin").exists())

            # 2. 无原厂备份时 restore 必须返回 2 且绝不调用 --clear-edid
            factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FAC5"), "1080p60", 2)[0]
            s_rst = tmp_p / "rst_flow"
            (tmp_p / "v_rst").mkdir(exist_ok=True)
            mv_rst = MockV4l2CtlHarness(tmp_p / "v_rst", factory)
            p_no_bak = _run_edid_cli(
                "restore", "--state-dir", str(s_rst),
                "--v4l2-ctl-bin", str(mv_rst.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_no_bak.returncode, 2)
            self.assertFalse(mv_rst.read_state().get("clear_called", False))

            # 3. 正常首绑 -> 执行 restore -> 写回并回读原厂备份 -> 随后 ensure-boot 返回 13（暂停自动重绑，不立刻覆写）
            p_ok = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(s_rst), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mv_rst.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_ok.returncode, 0, p_ok.stdout)
            self.assertEqual(mv_rst.hw_bytes(), mon_a)

            p_restored = _run_edid_cli(
                "restore", "--state-dir", str(s_rst),
                "--v4l2-ctl-bin", str(mv_rst.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_restored.returncode, 0, p_restored.stdout)
            r_json = json.loads(p_restored.stdout)
            self.assertTrue(r_json["ok"] and r_json["readback_verified"] and r_json["auto_rebind_paused"])
            self.assertEqual(mv_rst.hw_bytes(), factory)
            self.assertFalse(mv_rst.read_state().get("clear_called", False))

            # OUT 依然插着显示器，ensure-boot 必须返回 13 保持暂停，绝不立即自动重绑！
            p_boot_paused = _run_edid_cli(
                "ensure-boot", "--state-dir", str(s_rst),
                "--v4l2-ctl-bin", str(mv_rst.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p_boot_paused.returncode, 13, p_boot_paused.stdout)
            self.assertEqual(mv_rst.hw_bytes(), factory)

    def test_t01_corrupt_binding_missing_pointer_corrupt_flags_corrupt_raw_and_legacy_never_autobind_b(self) -> None:
        """T01 全故障注入矩阵：截断/清空/删除绑定指针、恢复后损坏标记、损坏 raw.bin 点首次按钮、中断提交与旧版文件均绝不自动换绑 B。"""
        factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FT01"), "1080p60", 2)[0]
        edid_a = build_synthetic_sample_monitor_edid("AOC", 0x2701, "MONITOR A", "SN-T01A")
        edid_b = build_synthetic_sample_monitor_edid("MSI", 0x3202, "MONITOR B", "SN-T01B")

        def setup_bound_a(base_dir: Path):
            drm = base_dir / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c1.mkdir(parents=True)
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            (c1 / "edid").write_bytes(edid_a)
            sd = base_dir / "state"
            mv = MockV4l2CtlHarness(base_dir / "v4l2", factory)
            p = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(sd), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(p.returncode, 0, p.stdout)
            return drm, c1, sd, mv, json.loads(p.stdout)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)

            # 1a. 截断/清空/移除 active_binding.json，保留 binding_state.json + revisions/A，接 B -> 仅恢复可证明的已提交 A，绝不绑 B
            for mode_name in ("truncate", "empty", "remove"):
                drm, c1, sd, mv, _ = setup_bound_a(root / f"ptr_{mode_name}")
                ptr = sd / "active_binding.json"
                if mode_name == "truncate":
                    ptr.write_text("{", encoding="utf-8")
                elif mode_name == "empty":
                    ptr.write_text("", encoding="utf-8")
                else:
                    ptr.unlink()
                (c1 / "edid").write_bytes(edid_b)
                mv.set_state(hw_edid=factory)
                r_boot = _run_edid_cli(
                    "ensure-boot", "--state-dir", str(sd),
                    "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
                )
                self.assertEqual(r_boot.returncode, 0, f"{mode_name}: {r_boot.stdout}")
                self.assertEqual(mv.hw_bytes(), edid_a, f"{mode_name} must restore A, never B")
                # 再点首次按钮必须 12 拒绝，绝不覆盖成 B
                r_prov = _run_edid_cli(
                    "provision-first-boot", "--state-dir", str(sd), "--drm-root", str(drm),
                    "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
                )
                self.assertEqual(r_prov.returncode, 12)
                self.assertEqual(mv.hw_bytes(), edid_a)

            # 1b. 删除 binding_state.json 与 active_binding.json（只留 revisions/A 历史痕迹），接 B -> 无法证明提交态，保持暂停 (rc=4)，绝不返回 10 或绑 B
            drm, c1, sd, mv, _ = setup_bound_a(root / "no_journal_only_rev")
            (sd / "binding_state.json").unlink()
            (sd / "active_binding.json").unlink()
            (c1 / "edid").write_bytes(edid_b)
            mv.set_state(hw_edid=factory)
            r_b = _run_edid_cli("ensure-boot", "--state-dir", str(sd), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node")
            self.assertEqual(r_b.returncode, 4, r_b.stdout)
            self.assertEqual(json.loads(r_b.stdout)["store_state"], "corrupt_binding")
            r_p = _run_edid_cli("provision-first-boot", "--state-dir", str(sd), "--drm-root", str(drm), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node")
            self.assertEqual(r_p.returncode, 4, r_p.stdout)
            self.assertEqual(mv.hw_bytes(), factory)

            # 2. 恢复原厂后损坏 runtime_flags.json（以及模拟恢复中途遗留 active_binding.json），接 B -> 仍保持 paused (rc=13)，绝不自动绑 B
            drm, c1, sd, mv, prov_res = setup_bound_a(root / "restore_corrupt_flags")
            r_rst = _run_edid_cli("restore", "--state-dir", str(sd), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node")
            self.assertEqual(r_rst.returncode, 0, r_rst.stdout)
            (sd / "runtime_flags.json").write_text("{corrupt", encoding="utf-8")
            # 模拟写完 binding_state.json 后尚未删除 active_binding.json 即断电的中断态
            (sd / "active_binding.json").write_text(json.dumps(prov_res["binding"]), encoding="utf-8")
            (c1 / "edid").write_bytes(edid_b)
            r_b2 = _run_edid_cli("ensure-boot", "--state-dir", str(sd), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node")
            self.assertEqual(r_b2.returncode, 13, r_b2.stdout)
            self.assertTrue(json.loads(r_b2.stdout)["auto_rebind_paused"])
            self.assertEqual(mv.hw_bytes(), factory)
            self.assertFalse((sd / "active_binding.json").exists())

            # 若连 binding_state.json 也损坏 -> rc=4 保持暂停，绝不返回 10 或绑 B
            (sd / "binding_state.json").write_text("{broken", encoding="utf-8")
            r_b3 = _run_edid_cli("ensure-boot", "--state-dir", str(sd), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node")
            self.assertEqual(r_b3.returncode, 4, r_b3.stdout)
            self.assertEqual(mv.hw_bytes(), factory)

            # 3. 保留指针，损坏 revisions/A/raw.bin，接 B -> ensure-boot=4 且手动点击首次按钮同样 rc=4 拒绝覆盖
            drm, c1, sd, mv, prov_res = setup_bound_a(root / "corrupt_raw")
            rev_id = prov_res["binding"]["revision_id"]
            (sd / "revisions" / rev_id / "raw.bin").write_bytes(b"\xFF" * 256)
            (c1 / "edid").write_bytes(edid_b)
            mv.set_state(hw_edid=factory)
            self.assertEqual(
                _run_edid_cli("ensure-boot", "--state-dir", str(sd), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node").returncode,
                4,
            )
            r_prov_corrupt = _run_edid_cli(
                "provision-first-boot", "--state-dir", str(sd), "--drm-root", str(drm),
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_prov_corrupt.returncode, 4, r_prov_corrupt.stdout)
            self.assertEqual(mv.hw_bytes(), factory)

            # 4. 旧版 v1 文件存在（无 v3 状态）-> 识别为 legacy_needs_migration (rc=14)，不自动首绑
            sd_leg = root / "legacy_v1"
            sd_leg.mkdir(parents=True)
            (sd_leg / "cloned_edid.bin").write_bytes(edid_a)
            mv_leg = MockV4l2CtlHarness(root / "v_leg", factory)
            r_leg = _run_edid_cli("ensure-boot", "--state-dir", str(sd_leg), "--v4l2-ctl-bin", str(mv_leg.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node")
            self.assertEqual(r_leg.returncode, 14, r_leg.stdout)
            self.assertEqual(json.loads(r_leg.stdout)["store_state"], "legacy_needs_migration")

    def test_t02_versioned_candidates_prewrite_recheck_stale_after_restore_and_safe_clamp_blocked(self) -> None:
        """T02 全矩阵：双页面先后预览 A/B、拔线提交、恢复后旧候选、source_raw 不一致、强制首绑禁 safe_clamp 替换、拔 OUT 冷启恢复 A。"""
        factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FT02"), "1080p60", 2)[0]
        edid_a = build_synthetic_sample_monitor_edid("AOC", 0x2701, "MONITOR A", "SN-T02A")
        edid_b = build_synthetic_sample_monitor_edid("MSI", 0x3202, "MONITOR B", "SN-T02B")
        sha_a = hashlib.sha256(edid_a).hexdigest()
        sha_b = hashlib.sha256(edid_b).hexdigest()

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            drm = root / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c1.mkdir(parents=True)
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            sd = root / "state"
            mv = MockV4l2CtlHarness(root / "v4l2", factory)

            # 1. 双页面先后预览 A 和 B：候选按唯一编号独立落盘
            (c1 / "edid").write_bytes(edid_a)
            cap_a = json.loads(_run_edid_cli("capture", "--state-dir", str(sd), "--drm-root", str(drm), "--mode", "exact").stdout)
            cid_a = cap_a["candidate_id"]
            (c1 / "edid").write_bytes(edid_b)
            cap_b = json.loads(_run_edid_cli("capture", "--state-dir", str(sd), "--drm-root", str(drm), "--mode", "exact").stdout)
            cid_b = cap_b["candidate_id"]
            self.assertNotEqual(cid_a, cid_b)

            # 1a. OUT 仍接 B，页面甲提交 A -> 写前检测实时显示器冲突 (rc=9)，零次写入设备！
            calls_before = len(mv.calls())
            r_conflict = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_a, "--expected-sha256", sha_a, "--expected-connector", "card0-HDMI-A-1",
                "--expected-mode", "exact", "--expected-bytes", "256", "--require-first-boot",
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_conflict.returncode, 9, r_conflict.stdout)
            self.assertEqual(len(mv.calls()), calls_before)
            self.assertEqual(mv.hw_bytes(), factory)

            # 1b. 拔掉 OUT 后提交 A -> 写前拒绝 (rc=10)，零次写入设备！
            (c1 / "status").write_text("disconnected\n", encoding="utf-8")
            r_unplug = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_a, "--expected-sha256", sha_a, "--require-first-boot",
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_unplug.returncode, 10, r_unplug.stdout)
            self.assertEqual(len(mv.calls()), calls_before)

            # 1c. 把 OUT 接回 A，页面甲提交 cid_a -> 精确写入并确认 A（而不是后来预览的 B）！
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            (c1 / "edid").write_bytes(edid_a)
            r_ok_a = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_a, "--expected-sha256", sha_a, "--expected-connector", "card0-HDMI-A-1",
                "--expected-mode", "exact", "--expected-bytes", "256", "--require-first-boot",
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_ok_a.returncode, 0, r_ok_a.stdout)
            self.assertEqual(mv.hw_bytes(), edid_a)

            # 2. 已确认 A 时，采集 B 的 safe_clamp 候选 -> 写前必须拒绝 (rc=15)，A 不被替换且不触发静默重绑！
            (c1 / "edid").write_bytes(edid_b)
            cap_clamp = json.loads(_run_edid_cli("capture", "--state-dir", str(sd), "--drm-root", str(drm), "--mode", "safe_clamp", "--profile", "1080p60", "--blocks", "2").stdout)
            calls_before2 = len(mv.calls())
            r_clamp = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cap_clamp["candidate_id"], "--expected-sha256", cap_clamp["candidate"]["sha256"],
                "--require-first-boot",
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_clamp.returncode, 15, r_clamp.stdout)
            self.assertEqual(len(mv.calls()), calls_before2)
            self.assertEqual(mv.hw_bytes(), edid_a)

            # 3. 篡改候选 source_raw.bin -> 写前必须拒绝 (rc=4)，零次写入！
            cap_b2 = json.loads(_run_edid_cli("capture", "--state-dir", str(sd), "--drm-root", str(drm), "--mode", "exact").stdout)
            cid_b2 = cap_b2["candidate_id"]
            (sd / "candidates" / cid_b2 / "source_raw.bin").write_bytes(edid_a)
            r_tamp = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_b2, "--expected-sha256", sha_b,
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_tamp.returncode, 4, r_tamp.stdout)
            self.assertEqual(len(mv.calls()), calls_before2)

            # 4. 拔掉 OUT 后正常冷启动恢复 A（确认正常路径不受影响）
            (c1 / "status").write_text("disconnected\n", encoding="utf-8")
            (c1 / "edid").unlink()
            mv.set_state(hw_edid=factory)
            r_cold = _run_edid_cli(
                "ensure-boot", "--state-dir", str(sd),
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_cold.returncode, 0, r_cold.stdout)
            self.assertEqual(mv.hw_bytes(), edid_a)

            # 5. 已绑定时采集 B -> 恢复原厂 -> 尝试提交恢复前的旧候选 B -> 写前拒绝 (rc=9, candidate_stale=True)
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            (c1 / "edid").write_bytes(edid_b)
            cap_pre_rst = json.loads(_run_edid_cli("capture", "--state-dir", str(sd), "--drm-root", str(drm), "--mode", "exact").stdout)
            self.assertEqual(
                _run_edid_cli("restore", "--state-dir", str(sd), "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node").returncode,
                0,
            )
            r_stale = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cap_pre_rst["candidate_id"], "--expected-sha256", sha_b,
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_stale.returncode, 9, r_stale.stdout)
            self.assertTrue(json.loads(r_stale.stdout).get("candidate_stale"))
            self.assertEqual(mv.hw_bytes(), factory)

    def test_t04_t05_factory_backup_half_missing_and_honest_readback_status(self) -> None:
        """T04 & T05 全矩阵：原厂备份丢失一半/全部/损坏时禁止把当前 IN(A) 重建为原厂；无设备调用与恢复回读失败不得报告已一致。"""
        factory = build_safe_cloned_edid(build_synthetic_sample_monitor_edid("RKP", 0x3588, "RK DEF", "FT04"), "1080p60", 2)[0]
        edid_a = build_synthetic_sample_monitor_edid("AOC", 0x2701, "MONITOR A", "SN-T04A")
        edid_b = build_synthetic_sample_monitor_edid("MSI", 0x3202, "MONITOR B", "SN-T04B")

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            drm = root / "drm"
            c1 = drm / "card0-HDMI-A-1"
            c1.mkdir(parents=True)
            (c1 / "status").write_text("connected\n", encoding="utf-8")
            (c1 / "edid").write_bytes(edid_a)
            sd = root / "state"
            mv = MockV4l2CtlHarness(root / "v4l2", factory)

            self.assertEqual(
                _run_edid_cli(
                    "provision-first-boot", "--state-dir", str(sd), "--drm-root", str(drm),
                    "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
                ).returncode,
                0,
            )
            orig_bak_bin = (sd / "factory_backup.bin").read_bytes()
            orig_bak_json = (sd / "factory_backup.json").read_text(encoding="utf-8")

            # 采集 B 候选用于写 B 测试
            (c1 / "edid").write_bytes(edid_b)
            cap_b = json.loads(_run_edid_cli("capture", "--state-dir", str(sd), "--drm-root", str(drm), "--mode", "exact").stdout)
            cid_b = cap_b["candidate_id"]
            sha_b = cap_b["candidate"]["sha256"]

            # 1. 仅删除 factory_backup.bin -> 必须拒绝写 B (rc=4)，严禁把当前 IN(A) 重建为原厂备份，且绝不报告 hardware_verified_active=True
            (sd / "factory_backup.bin").unlink()
            calls0 = len(mv.calls())
            r_no_bin = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_b, "--expected-sha256", sha_b,
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_no_bin.returncode, 4, r_no_bin.stdout)
            j_no_bin = json.loads(r_no_bin.stdout)
            self.assertFalse(j_no_bin["hardware_verified_active"])
            self.assertFalse(j_no_bin["device_touched"])
            self.assertEqual(j_no_bin["readback_bytes"], 0)
            self.assertFalse((sd / "factory_backup.bin").exists())
            self.assertEqual(len(mv.calls()), calls0)

            # 2. 仅删除 factory_backup.json -> 同样拒绝写 B 且 status 标示原厂备份无效
            (sd / "factory_backup.bin").write_bytes(orig_bak_bin)
            (sd / "factory_backup.json").unlink()
            st_half = json.loads(_run_edid_cli("status", "--state-dir", str(sd)).stdout)
            self.assertFalse(st_half["has_default_backup"])
            self.assertFalse(st_half["factory_backup_valid"])
            r_no_json = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_b, "--expected-sha256", sha_b,
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_no_json.returncode, 4, r_no_json.stdout)
            self.assertFalse(json.loads(r_no_json.stdout)["hardware_verified_active"])

            # 3. 同时删除 .bin 和 .json（但已有绑定 A）-> 同样严禁把当前 IN(A) 重建为原厂备份！
            (sd / "factory_backup.bin").unlink()
            r_no_both = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_b, "--expected-sha256", sha_b,
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_no_both.returncode, 4, r_no_both.stdout)
            self.assertFalse((sd / "factory_backup.bin").exists())
            self.assertEqual(len(mv.calls()), calls0)

            # 4. 破坏已有备份字节 -> 拒绝写 B，无设备调用且 hardware_verified_active=False
            (sd / "factory_backup.bin").write_bytes(bytes([b ^ 0xFF for b in orig_bak_bin]))
            (sd / "factory_backup.json").write_text(orig_bak_json, encoding="utf-8")
            r_bad_bak = _run_edid_cli(
                "apply", "--state-dir", str(sd), "--drm-root", str(drm), "--allow-write",
                "--candidate-id", cid_b, "--expected-sha256", sha_b,
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_bad_bak.returncode, 4, r_bad_bak.stdout)
            j_bad = json.loads(r_bad_bak.stdout)
            self.assertFalse(j_bad["hardware_verified_active"])
            self.assertEqual(j_bad["readback_bytes"], 0)
            self.assertEqual(len(mv.calls()), calls0)

            # 5. T05: 恢复原厂时写成功但读失败 (rc=7) -> status 绝不可继续显示 readback_verified=True 或 applied_to_hdmirx=True！
            (sd / "factory_backup.bin").write_bytes(orig_bak_bin)
            mv.set_state(fail_get_remaining=1)
            r_rst_fail = _run_edid_cli(
                "restore", "--state-dir", str(sd),
                "--v4l2-ctl-bin", str(mv.bin_path), "--v4l2-node", "/dev/video99", "--allow-virtual-node",
            )
            self.assertEqual(r_rst_fail.returncode, 7, r_rst_fail.stdout)
            j_rf = json.loads(r_rst_fail.stdout)
            self.assertFalse(j_rf["ok"])
            self.assertFalse(j_rf["readback_verified"])
            self.assertFalse(j_rf["hardware_verified_active"])
            st_after = json.loads(_run_edid_cli("status", "--state-dir", str(sd)).stdout)
            self.assertFalse(st_after["readback_verified"])
            self.assertFalse(st_after["applied_to_hdmirx"])
            self.assertFalse(st_after["runtime_readback"]["verified"])


if __name__ == "__main__":
    unittest.main()

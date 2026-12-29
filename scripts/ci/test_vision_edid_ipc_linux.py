#!/usr/bin/env python3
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

"""
Real-process Linux integration test for the compiled `aiyolo-vision` binary.

Verifies over an actual AF_UNIX socket against a running `aiyolo-vision --mode run`
process (with an isolated fake EDID helper script and temporary config/models/edid dirs):
  1. Initial STATUS exposes `vision_instance_id`, `last_switch_outcome`, and `capture_allowed=false`.
  2. EDID_APPLY wrong_hash (returns SHA C, 256B when SHA B, 256B requested) ->
     EDID_JOB state == "failed" AND STATUS capture_allowed == false (no wrong_hash active_rev_id).
  3. EDID_APPLY wrong_length (returns SHA B, 128B when SHA B, 256B requested) ->
     EDID_JOB state == "failed" AND STATUS capture_allowed == false (no wrong_length active_rev_id).
  4. EDID_APPLY matches (returns SHA B, 256B) ->
     EDID_JOB state == "completed" AND STATUS capture_allowed == true,
     edid_active_rev_id == "matches", edid_readback_bytes == 256.
  5. PAUSE + LATEST_FRAME returns an invalidated frame (frame_id == 0, empty model digests,
     zeroed roi_px/letterbox) and UNLOAD_MODEL echoes op_id + vision_instance_id.

Usage (Linux CI / Linux host):
    python3 scripts/ci/test_vision_edid_ipc_linux.py --vision-bin build/services/vision/aiyolo-vision
"""

from __future__ import annotations

import argparse
import json
import os
import signal
import socket
import stat
import subprocess
import sys
import tempfile
import time
from pathlib import Path

SHA_B = "b" * 64
SHA_C = "c" * 64

FAKE_EDID_HELPER = f'''#!/usr/bin/env python3
import json
import sys

args = sys.argv[1:]
cmd = args[0] if args else ""

def get_opt(flag: str, default: str = "") -> str:
    if flag in args:
        idx = args.index(flag)
        if idx + 1 < len(args):
            return args[idx + 1]
    return default

if cmd == "ensure-boot":
    print(json.dumps({{
        "ok": False,
        "store_state": "blank",
        "gate_state": "waiting_hdmi_out_monitor",
        "auto_rebind_paused": False,
        "error": "fake helper: waiting for monitor",
    }}))
    sys.exit(10)

if cmd == "provision-first-boot":
    print(json.dumps({{
        "ok": False,
        "gate_state": "waiting_hdmi_out_monitor",
        "error": "fake helper: no monitor attached on HDMI OUT",
    }}))
    sys.exit(2)

if cmd == "apply":
    cid = get_opt("--candidate-id")
    if cid == "wrong_hash":
        print(json.dumps({{
            "ok": True,
            "readback_verified": True,
            "hardware_verified_active": True,
            "first_boot_bound": True,
            "active_rev_id": "wrong_hash",
            "readback_sha256": "{SHA_C}",
            "readback_bytes": 256,
            "node": "/dev/video0",
        }}))
        sys.exit(0)
    if cid == "wrong_length":
        print(json.dumps({{
            "ok": True,
            "readback_verified": True,
            "hardware_verified_active": True,
            "first_boot_bound": True,
            "active_rev_id": "wrong_length",
            "readback_sha256": "{SHA_B}",
            "readback_bytes": 128,
            "node": "/dev/video0",
        }}))
        sys.exit(0)
    if cid == "matches":
        print(json.dumps({{
            "ok": True,
            "readback_verified": True,
            "hardware_verified_active": True,
            "first_boot_bound": True,
            "active_rev_id": "matches",
            "readback_sha256": "{SHA_B}",
            "readback_bytes": 256,
            "node": "/dev/video0",
        }}))
        sys.exit(0)
    print(json.dumps({{"ok": False, "error": f"unknown candidate_id: {{cid}}"}}))
    sys.exit(4)

print(json.dumps({{"ok": False, "error": f"unsupported cmd: {{cmd}}"}}))
sys.exit(2)
'''


def query_unix(sock_path: str, cmd: str, timeout: float = 5.0) -> dict:
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
        s.settimeout(timeout)
        s.connect(sock_path)
        s.sendall((cmd + "\n").encode("utf-8"))
        chunks: list[bytes] = []
        while True:
            data = s.recv(4096)
            if not data:
                break
            chunks.append(data)
            if b"\n" in data:
                break
    raw = b"".join(chunks).decode("utf-8").strip()
    assert raw, f"empty IPC response for {cmd!r}"
    return json.loads(raw)


def wait_for_socket(sock_path: str, proc: subprocess.Popen, timeout: float = 8.0) -> dict:
    deadline = time.monotonic() + timeout
    last_err: Exception | None = None
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            out, err = proc.communicate(timeout=2)
            raise RuntimeError(
                f"aiyolo-vision exited prematurely with rc={proc.returncode}\nstdout:\n{out}\nstderr:\n{err}"
            )
        if os.path.exists(sock_path):
            try:
                return query_unix(sock_path, "STATUS", timeout=2.0)
            except Exception as exc:
                last_err = exc
        time.sleep(0.05)
    raise RuntimeError(f"timed out waiting for {sock_path}: {last_err}")


def poll_edid_job(sock_path: str, req_id: int, timeout: float = 10.0) -> dict:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        resp = query_unix(sock_path, f"EDID_JOB {req_id}", timeout=3.0)
        assert resp.get("found") is True, f"EDID_JOB {req_id} not found: {resp}"
        if resp.get("done") is True:
            return resp
        time.sleep(0.05)
    raise RuntimeError(f"timed out polling EDID_JOB {req_id}")


def main() -> int:
    if sys.platform != "linux":
        print("This integration test requires Linux AF_UNIX and compiled aiyolo-vision binary.", file=sys.stderr)
        return 2

    parser = argparse.ArgumentParser(description="Real-process Linux EDID IPC test for aiyolo-vision")
    parser.add_argument("--vision-bin", required=True, help="Path to compiled aiyolo-vision executable")
    args = parser.parse_args()

    vision_bin = Path(args.vision_bin).resolve()
    if not vision_bin.is_file():
        print(f"aiyolo-vision binary not found: {vision_bin}", file=sys.stderr)
        return 2

    with tempfile.TemporaryDirectory(prefix="aiy_vis_ipc_") as td:
        tdir = Path(td)
        cfg_path = tdir / "config.json"
        models_dir = tdir / "models"
        edid_dir = tdir / "edid"
        models_dir.mkdir(parents=True, exist_ok=True)
        edid_dir.mkdir(parents=True, exist_ok=True)
        helper_path = tdir / "fake_edid_helper.py"
        sock_path = str(tdir / "vision.sock")

        helper_path.write_text(FAKE_EDID_HELPER, encoding="utf-8")
        helper_path.chmod(helper_path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)

        cfg_path.write_text(
            json.dumps(
                {
                    "schema_version": "1.0",
                    "vision": {"driver_match": "nonexistent_hdmirx_ci", "buffer_count": 4},
                    "detection": {"enabled": True, "active_model_id": ""},
                    "system": {"require_first_boot_edid": True, "edid_write_enabled": True},
                }
            ),
            encoding="utf-8",
        )

        proc = subprocess.Popen(
            [
                str(vision_bin),
                "--mode",
                "run",
                "--driver-match",
                "nonexistent_hdmirx_ci",
                "--config",
                str(cfg_path),
                "--models-dir",
                str(models_dir),
                "--edid-dir",
                str(edid_dir),
                "--edid-script",
                str(helper_path),
                "--socket",
                sock_path,
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        try:
            st0 = wait_for_socket(sock_path, proc)
            inst_id = st0.get("vision_instance_id", "")
            assert st0.get("running") is True, st0
            assert inst_id.startswith("vis-"), f"missing vision_instance_id: {st0}"
            assert st0.get("last_switch_outcome") == "idle", st0
            assert st0.get("capture_allowed") is False, st0
            # Legacy configs must remain off. Enabling a local output may
            # never bypass the hardware gate or fabricate displayed frames.
            loop = st0["hdmi_loopout"]
            assert loop["enabled"] is False and loop["state"] == "off", loop
            for enabled in (True, False):
                cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
                cfg["vision"]["hdmi_loopout"] = enabled
                cfg_path.write_text(json.dumps(cfg), encoding="utf-8")
                assert query_unix(sock_path, "RELOAD_CONFIG")["ok"]
                until = time.monotonic() + 5
                while True:
                    current = query_unix(sock_path, "STATUS")
                    loop = current["hdmi_loopout"]
                    assert not current["capture_allowed"] and current["vision_instance_id"] == inst_id
                    assert loop["displayed_frames"] == 0 and not loop["fps"]
                    if loop["enabled"] == enabled:
                        break
                    assert time.monotonic() < until, current
                    time.sleep(0.05)
                expected = "waiting_input" if loop["supported"] else "unsupported"
                assert loop["state"] == (expected if enabled else "off"), loop

            # 1) wrong_hash (SHA C, 256B when SHA B, 256B requested) -> job failed, capture_allowed false
            acc1 = query_unix(sock_path, f"EDID_APPLY wrong_hash {SHA_B} - exact 256")
            assert acc1.get("accepted") is True and acc1.get("vision_instance_id") == inst_id, acc1
            job1 = poll_edid_job(sock_path, int(acc1["req_id"]))
            st1 = query_unix(sock_path, "STATUS")
            assert job1.get("state") == "failed", job1
            assert job1.get("vision_instance_id") == inst_id, job1
            assert st1.get("capture_allowed") is False, st1
            assert st1.get("edid_active_rev_id") != "wrong_hash", st1

            # 2) wrong_length (SHA B, 128B when SHA B, 256B requested) -> job failed, capture_allowed false
            acc2 = query_unix(sock_path, f"EDID_APPLY wrong_length {SHA_B} - exact 256")
            assert acc2.get("accepted") is True, acc2
            job2 = poll_edid_job(sock_path, int(acc2["req_id"]))
            st2 = query_unix(sock_path, "STATUS")
            assert job2.get("state") == "failed", job2
            assert st2.get("capture_allowed") is False, st2
            assert st2.get("edid_active_rev_id") != "wrong_length", st2

            # 3) matches (SHA B, 256B) -> job completed, capture_allowed true, rev=matches, bytes=256
            acc3 = query_unix(sock_path, f"EDID_APPLY matches {SHA_B} - exact 256")
            assert acc3.get("accepted") is True, acc3
            job3 = poll_edid_job(sock_path, int(acc3["req_id"]))
            st3 = query_unix(sock_path, "STATUS")
            assert job3.get("state") == "completed", job3
            assert st3.get("capture_allowed") is True, st3
            assert st3.get("edid_verified_this_boot") is True, st3
            assert st3.get("edid_active_rev_id") == "matches", st3
            assert st3.get("edid_readback_sha256") == SHA_B, st3
            assert st3.get("edid_readback_bytes") == 256, st3

            # 4) G05 PAUSE + LATEST_FRAME invalidation & G03/G04 UNLOAD_MODEL op_id echo
            p_resp = query_unix(sock_path, "PAUSE")
            assert p_resp.get("ok") is True and p_resp.get("detection_enabled") is False, p_resp
            # The display switch must preserve a runtime pause, even though
            # detection.enabled is still true on disk (e.g. during conversion).
            for enabled in (True, False):
                cfg["vision"]["hdmi_loopout"] = enabled
                cfg_path.write_text(json.dumps(cfg), encoding="utf-8")
                assert query_unix(sock_path, "RELOAD_HDMI_LOOPOUT")["ok"]
                until = time.monotonic() + 5
                while True:
                    st = query_unix(sock_path, "STATUS")
                    assert st["detection_enabled"] is False and st["capture_allowed"] is True, st
                    assert st["vision_instance_id"] == inst_id and st["hdmi_loopout"]["state"] != "active", st
                    if st["hdmi_loopout"]["enabled"] is enabled:
                        break
                    assert time.monotonic() < until, st
                    time.sleep(0.05)
            lf = query_unix(sock_path, "LATEST_FRAME")
            assert lf.get("frame_id") == 0, lf
            assert lf.get("vision_instance_id") == inst_id, lf
            assert lf.get("model_sha256") == "" and lf.get("model_manifest_sha256") == "", lf
            assert lf.get("roi_px", {}).get("width") == 0 and lf.get("letterbox", {}).get("input_width") == 0, lf

            ul = query_unix(sock_path, "UNLOAD_MODEL op-ci-unload-1")
            assert ul.get("ok") is True and ul.get("model_loaded") is False, ul
            assert ul.get("op_id") == "op-ci-unload-1" and ul.get("vision_instance_id") == inst_id, ul
            st4 = query_unix(sock_path, "STATUS")
            assert st4.get("last_switch_op_id") == "op-ci-unload-1", st4
            assert st4.get("last_switch_outcome") == "succeeded", st4
            assert st4.get("detection_enabled") is False, st4

            print("[test_vision_edid_ipc_linux] ALL real-process aiyolo-vision IPC checks passed")
            return 0
        finally:
            proc.send_signal(signal.SIGTERM)
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=2)


if __name__ == "__main__":
    raise SystemExit(main())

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

"""Long EDID integration checks. All connector and video state is temporary."""
from contextlib import redirect_stdout
from hashlib import sha256
from io import StringIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from tests.test_edid_cloner import MockV4l2CtlHarness, _make_valid_multiblock_edid
import edid_cloner as edid


def with_hf_override(count):
    raw = bytearray(_make_valid_multiblock_edid(count))
    raw[126] = 1
    raw[127] = (-sum(raw[:127])) & 255
    raw[128:256] = bytes(128)
    raw[128:135] = bytes((2, 3, 7, 0, 0xe2, 0x78, count - 1))
    raw[255] = (-sum(raw[128:255])) & 255
    return bytes(raw)


class LongEdidTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.state = self.root / "state"
        self.v4l = self.root / "video4linux"
        self.node = self.v4l / "video77"
        self.node.mkdir(parents=True)
        (self.node / "name").write_text("stream_hdmirx\n")
        self.attr = self.node / "edid_max_blocks"
        self.attr.write_text("4\n")
        mock = patch.object(edid, "VIDEO_SYSFS", self.v4l)
        mock.start()
        self.addCleanup(mock.stop)
        self.conn = self.root / "drm" / "card1-HDMI-A-2"
        self.conn.mkdir(parents=True)
        (self.conn / "status").write_text("connected\n")
        self.source = self.conn / "edid"
        self.factory = _make_valid_multiblock_edid(2, name="FACTORY")
        self.rx = MockV4l2CtlHarness(self.root / "ctl", self.factory)

    def invoke(self, command, *options, expected=0):
        args = [command, "--state-dir", str(self.state), "--drm-root", str(self.conn.parent),
                "--v4l2-ctl-bin", str(self.rx.bin_path)]
        if command not in ("status", "capture"):
            args += ["--allow-virtual-node", "--v4l2-node", "/dev/video77"]
        buf = StringIO()
        with redirect_stdout(buf):
            rc = edid.main(args + list(options))
        result = json.loads(buf.getvalue())
        self.assertEqual(rc, expected, result.get("error"))
        return result

    def capture(self, raw):
        self.source.write_bytes(raw)
        item = self.invoke("capture", "--mode", "exact")["candidate"]
        self.assertEqual(item["byte_length"], len(raw))
        self.assertEqual(item["source_sha256"], sha256(raw).hexdigest())
        self.assertEqual(item["source_sha256"], item["sha256"])
        self.assertTrue(item["byte_exact_match"])
        return item

    def apply(self, item, expected=0):
        return self.invoke("apply", "--allow-write", "--require-first-boot",
                           "--candidate-id", item["candidate_id"],
                           "--expected-sha256", item["sha256"],
                           "--expected-source-sha256", item["source_sha256"],
                           "--expected-bytes", str(item["byte_length"]),
                           "--expected-connector", self.conn.name,
                           "--expected-mode", "exact", expected=expected)

    def test_old_or_ambiguous_driver_cannot_be_forced(self):
        self.source.write_bytes(_make_valid_multiblock_edid(3))
        another = self.v4l / "video88"
        another.mkdir()
        (another / "name").write_text("stream_hdmirx")
        (another / "edid_max_blocks").write_text("4")
        self.attr.unlink()
        for data in (None, b"2\n", b"8", b"4 blocks", b"\xff", b"0", b"3", b""):
            if data is not None:
                self.attr.write_bytes(data)
            st = self.invoke("status")
            self.assertEqual(st["max_driver_blocks"], 2)
            self.assertEqual(st["driver_capacity_reported"], data == b"2\n")
            cap = self.invoke("capture", "--max-driver-blocks", "4")["candidate"]
            self.assertTrue(cap["exceeds_driver_capacity"])
            failure = self.invoke("provision-first-boot", "--max-driver-blocks", "4", expected=8)
            self.assertFalse(failure["device_touched"])
            self.assertFalse(failure["hardware_verified_active"])
        self.attr.write_text("4\n")
        self.assertEqual(edid.driver_capacity("/dev/video77", 2), (2, True))
        self.assertEqual(edid.driver_capacity("/dev/video9"), (2, False))
        self.assertEqual(edid.driver_capacity("/dev/../video77"), (2, False))
        (self.node / "name").write_text("usb camera")
        self.assertEqual(edid.driver_capacity("/dev/video77"), (2, False))
        self.assertEqual(self.rx.calls(), [])
        self.assertFalse((self.state / "active_binding.json").exists())

    def test_exact_provision_reboot_and_restore(self):
        for count in (1, 2, 3, 4):
            with self.subTest(count=count):
                self.state = self.root / f"state{count}"
                raw = _make_valid_multiblock_edid(count)
                self.source.write_bytes(raw)
                st = self.invoke("status")
                self.assertEqual((st["max_driver_blocks"], st["driver_capacity_reported"]), (4, True))
                self.assertEqual(st["hdmi_outputs"][0]["edid_bytes"], count * 128)
                result = self.invoke("provision-first-boot")
                self.assertEqual(result["readback_sha256"], sha256(raw).hexdigest())
                self.assertEqual(result["readback_bytes"], len(raw))
                self.assertTrue(result["first_boot_bound"])
                self.assertTrue(result["binding"]["byte_exact_match"])
                self.assertEqual(self.rx.hw_bytes(), raw)
                self.assertEqual((self.state / "factory_backup.bin").read_bytes(), self.factory)
                rev = self.state / "revisions" / result["active_rev_id"]
                for name in ("source_raw.bin", "raw.bin"):
                    self.assertEqual((rev / name).read_bytes(), raw)
                (self.conn / "status").write_text("disconnected")
                self.rx.set_state(hw_edid=self.factory)
                reboot = self.invoke("ensure-boot")
                self.assertTrue(reboot["readback_verified"])
                self.assertEqual(self.rx.hw_bytes(), raw)
                self.assertTrue(self.invoke("restore")["restored_to_factory"])
                self.assertEqual(self.rx.hw_bytes(), self.factory)
                self.assertTrue(self.invoke("status")["auto_rebind_paused"])
                (self.conn / "status").write_text("connected")

    def test_candidate_requires_current_capability_and_full_readback(self):
        original = _make_valid_multiblock_edid(2, name="BOUND")
        self.source.write_bytes(original)
        first = self.invoke("provision-first-boot")
        raw = _make_valid_multiblock_edid(4)
        c = self.capture(raw)
        self.assertFalse(c["exceeds_driver_capacity"])
        before = self.rx.calls()
        self.attr.write_text("2")
        self.assertFalse(self.apply(c, expected=8)["device_touched"])
        self.assertEqual(before, self.rx.calls())
        self.attr.write_text("4")
        changed = bytearray(raw)
        changed[400] ^= 8
        changed[511] = (-sum(changed[384:511])) & 255
        self.source.write_bytes(changed)
        self.assertTrue(self.apply(c, expected=9)["source_changed"])
        self.assertEqual(before, self.rx.calls())
        self.source.write_bytes(raw)
        self.rx.set_state(truncate_set_to=256)
        fail = self.apply(c, expected=7)
        self.assertTrue(fail["previous_binding_restored"])
        self.assertEqual(self.rx.hw_bytes(), original)
        self.assertEqual(self.invoke("status")["active_binding"]["revision_id"], first["active_rev_id"])
        self.rx.set_state(truncate_set_to=0)
        self.assertTrue(self.apply(c)["readback_verified"])
        self.assertEqual(self.rx.hw_bytes(), raw)
        self.attr.write_text("2")
        status = self.invoke("status")
        self.assertTrue(status["historical_readback"]["verified"])
        self.assertFalse(status["readback_verified"])
        self.assertFalse(status["applied_to_hdmirx"])
        before = self.rx.calls()
        self.assertEqual(self.invoke("ensure-boot", expected=8)["gate_state"], "capacity_exceeded")
        self.assertEqual(before, self.rx.calls())
        self.assertEqual(self.invoke("status")["active_binding"]["byte_length"], 512)
        self.attr.write_text("4")
        self.assertTrue(self.invoke("ensure-boot")["readback_verified"])

    def test_capacity_loss_at_final_check_never_triggers_rollback_set(self):
        for old, new in ((2, 4), (4, 2)):
            with self.subTest(previous=old, target=new):
                self.state = self.root / f"context-{old}"
                self.attr.write_text("4")
                original = _make_valid_multiblock_edid(old, name="OLD")
                self.rx.set_state(hw_edid=self.factory)
                self.source.write_bytes(original)
                self.invoke("provision-first-boot")
                item = self.capture(_make_valid_multiblock_edid(new))
                before = self.rx.calls()
                # The capacity changes between preflight and the final SET guard.
                with patch.object(edid, "driver_capacity", side_effect=[(4, True), (2, False)]):
                    refused = self.apply(item, expected=8)
                self.assertFalse(refused["device_touched"])
                self.assertEqual(refused["gate_state"], "capacity_exceeded")
                self.assertTrue(refused["previous_binding_preserved"])
                self.assertEqual(self.rx.calls(), before)
                self.assertEqual(self.rx.hw_bytes(), original)

    def test_failed_first_long_write_can_restore_factory_without_auto_rebind(self):
        self.source.write_bytes(_make_valid_multiblock_edid(4))
        self.rx.set_state(truncate_set_to=256)
        result = self.invoke("provision-first-boot", expected=7)
        self.assertFalse(result["readback_verified"])
        self.assertFalse(result["hardware_verified_active"])
        status = self.invoke("status")
        self.assertIsNone(status["active_binding"])
        self.assertTrue(status["recoverable_via_factory_restore"])
        self.assertEqual((self.state / "factory_backup.bin").read_bytes(), self.factory)
        self.rx.set_state(truncate_set_to=0)
        self.assertTrue(self.invoke("restore")["restored_to_factory"])
        self.assertEqual(self.rx.hw_bytes(), self.factory)
        before = self.rx.calls()
        self.invoke("ensure-boot", expected=13)
        self.assertEqual(self.rx.calls(), before)
        self.assertTrue(self.invoke("provision-first-boot")["first_boot_bound"])

    def test_old_preview_and_fifth_block_are_never_written(self):
        self.attr.write_text("2")
        old = self.capture(_make_valid_multiblock_edid(3))
        self.attr.write_text("4")
        self.assertTrue(self.apply(old, expected=9)["candidate_stale"])
        big = self.capture(_make_valid_multiblock_edid(5))
        self.assertTrue(big["exceeds_driver_capacity"])
        self.assertFalse(self.apply(big, expected=8)["device_touched"])
        self.assertFalse(self.invoke("provision-first-boot", expected=8)["device_touched"])
        self.assertFalse(self.rx.calls())

    def test_hf_eeodb_preserves_all_bytes_and_rejects_incomplete_edid(self):
        for count in (3, 4):
            raw = with_hf_override(count)
            parsed = edid.parse_edid(raw)
            self.assertTrue(parsed["valid"])
            self.assertEqual(parsed["effective_extensions"], count - 1)
            self.assertEqual(parsed["declared_extensions"], 1)
            self.assertFalse(edid.verify_edid_checksums(raw[:256])[0])
            self.assertFalse(edid.verify_edid_checksums(raw + bytes(128))[0])
            invalid = bytearray(raw)
            invalid[-1] ^= 1
            self.assertFalse(edid.verify_edid_checksums(invalid)[0])
            item = self.capture(raw)
            self.assertTrue(self.apply(item)["readback_verified"])
            self.assertEqual(self.rx.hw_bytes(), raw)
        self.source.write_bytes(raw[:256])
        before = self.rx.calls()
        self.invoke("capture", "--connector", self.conn.name, expected=4)
        self.invoke("capture", expected=10)  # auto selection skips invalid sources
        self.assertEqual(self.rx.calls(), before)

    def test_downgrade_blocks_oversize_factory_restore(self):
        self.rx.set_state(hw_edid=_make_valid_multiblock_edid(4))
        self.source.write_bytes(_make_valid_multiblock_edid(2))
        self.invoke("provision-first-boot")
        before = self.rx.calls()
        self.attr.write_text("2")
        self.assertFalse(self.invoke("restore", expected=8)["device_touched"])
        self.assertEqual(self.rx.calls(), before)


if __name__ == "__main__":
    unittest.main()

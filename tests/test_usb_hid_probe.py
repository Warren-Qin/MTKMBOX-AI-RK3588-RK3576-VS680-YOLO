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

import json
import os
import sys
import unittest

sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "scripts", "m0")))
import usb_hid_probe as uhp  # noqa: E402

SAMPLES = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "tools", "samples"))


class TestUsbHidProbe(unittest.TestCase):
    def test_parse_boot_mouse_descriptor(self) -> None:
        hex_desc = "05010902a1010901a1000509190129031500250195037501810295017505810105010930093109381581257f750895038106c0c0"
        s = uhp.parse_hid_report_descriptor(bytes.fromhex(hex_desc))
        self.assertTrue(s.has_mouse_usage)
        self.assertFalse(s.has_keyboard_usage)
        self.assertFalse(s.has_vendor_page)
        self.assertEqual(s.max_input_bytes, 4)

    def test_parse_vendor_feature_and_report_id(self) -> None:
        # Report ID 1 mouse + UsagePage 0xFF00 Report ID 2 Feature 16 bytes
        desc = bytes([
            0x05, 0x01, 0x09, 0x02, 0xA1, 0x01,
            0x85, 0x01, 0x75, 0x08, 0x95, 0x04, 0x81, 0x06,
            0xC0,
            0x06, 0x00, 0xFF, 0x09, 0x01, 0xA1, 0x01,
            0x85, 0x02, 0x75, 0x08, 0x95, 0x10, 0xB1, 0x02,
            0xC0,
        ])
        s = uhp.parse_hid_report_descriptor(desc)
        self.assertTrue(s.has_vendor_page)
        self.assertEqual(s.report_ids, [1, 2])
        self.assertEqual(s.feature_bits_by_report_id["2"], 128)
        self.assertEqual(s.max_input_bytes, 5)  # 1B ReportID + 4B payload

    def test_endpoint_interval_to_hz(self) -> None:
        self.assertEqual(uhp.endpoint_interval_to_hz("high-speed", 1), 8000.0)
        self.assertEqual(uhp.endpoint_interval_to_hz("high-speed", 2), 4000.0)
        self.assertEqual(uhp.endpoint_interval_to_hz("high-speed", 4), 1000.0)
        self.assertEqual(uhp.endpoint_interval_to_hz("full-speed", 1), 1000.0)

    def test_compare_redacts_serial_and_flags_fhid_issues(self) -> None:
        with open(os.path.join(SAMPLES, "sample_usb_direct.json"), "r", encoding="utf-8") as f:
            direct = json.load(f)
        with open(os.path.join(SAMPLES, "sample_usb_boxed_fhid.json"), "r", encoding="utf-8") as f:
            boxed = json.load(f)
        rep = uhp.compare_snapshots(direct, boxed, data_source="simulated_fixture")
        serialized = json.dumps(rep, ensure_ascii=False)
        # 绝不能泄漏明文序列号
        self.assertNotIn("SYNTHETIC-DIRECT-SERIAL", serialized)
        self.assertNotIn("SYNTHETIC-BOXED-SERIAL", serialized)
        self.assertEqual(rep["serial_sha256_match"], False)
        self.assertEqual(rep["checks"]["bidir_rw"]["status"], "有差异")
        self.assertEqual(rep["checks"]["timing"]["status"], "未验证")
        self.assertEqual(rep["overall_status"], "有差异")


if __name__ == "__main__":
    unittest.main()

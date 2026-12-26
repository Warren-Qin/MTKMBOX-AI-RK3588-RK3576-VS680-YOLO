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
sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "tools")))
import concurrency_fault_matrix as cfm  # noqa: E402
import dev_server  # noqa: E402

REPO_ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))


class TestConfigAndIsolation(unittest.TestCase):
    def test_default_config_is_valid_and_safe(self) -> None:
        cfg_path = os.path.join(REPO_ROOT, "deploy", "config", "default.json")
        with open(cfg_path, "r", encoding="utf-8") as f:
            cfg = json.load(f)
        self.assertIsNone(dev_server.validate_config(cfg))
        self.assertFalse(cfg["system"]["record_video"])
        self.assertFalse(cfg["system"]["upload_cloud"])
        self.assertFalse(cfg["system"]["edid_write_enabled"])

    def test_rejects_out_of_bounds_and_cloud_recording(self) -> None:
        cfg_path = os.path.join(REPO_ROOT, "deploy", "config", "default.json")
        with open(cfg_path, "r", encoding="utf-8") as f:
            cfg = json.load(f)
        cfg["system"]["record_video"] = True
        self.assertIsNotNone(dev_server.validate_config(cfg))

    def test_log_redaction(self) -> None:
        raw = "login failed password=supersecret token:abc123 serial=SN998877"
        red = dev_server.redact_text(raw)
        self.assertNotIn("supersecret", red)
        self.assertNotIn("abc123", red)
        self.assertNotIn("SN998877", red)

    def test_mouse_bridge_systemd_isolation(self) -> None:
        issues = cfm.check_systemd_unit_isolation(os.path.join(REPO_ROOT, "deploy", "systemd"))
        self.assertEqual(issues, [])


if __name__ == "__main__":
    unittest.main()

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
import probe_hdmi_rx as phr  # noqa: E402

SAMPLES = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "tools", "samples"))


class TestHdmiReplay(unittest.TestCase):
    def test_replay_fixture_detects_drop_loss_and_res_change(self) -> None:
        res = phr.run_replay(os.path.join(SAMPLES, "sample_hdmi_replay.json"), expected_fps=60.0)
        self.assertEqual(res["data_source"], "simulated_replay")
        a = res["analysis"]
        self.assertEqual(a["captured_frames"], 6)
        self.assertEqual(a["dropped_driver_frames"], 2)  # seq 102 -> 105
        self.assertEqual(a["signal_loss_count"], 1)
        self.assertEqual(a["resolution_changes"], 1)  # 1920x1080 -> 1280x720
        self.assertEqual(a["generations_seen"], [1, 2])
        self.assertEqual(len(a["recovery_times_ms"]), 1)
        self.assertAlmostEqual(a["recovery_times_ms"][0], 450.0, places=1)

    def test_parse_dv_timings(self) -> None:
        sample = """
        DV timings:
            Active width: 1920
            Active height: 1080
            Pixelclock: 148500000 Hz (60.00 frames per second)
            60.00 fps
        """
        dv = phr.parse_v4l2_dv_timings(sample)
        self.assertTrue(dv["locked"])
        self.assertEqual(dv["width"], 1920)
        self.assertEqual(dv["height"], 1080)
        self.assertAlmostEqual(dv["fps"], 60.0, places=2)


if __name__ == "__main__":
    unittest.main()

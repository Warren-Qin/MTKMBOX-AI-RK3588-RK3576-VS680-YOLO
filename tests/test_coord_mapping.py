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

import math
import os
import sys
import unittest

sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "scripts", "m0")))
import rknn_model_check as rmc  # noqa: E402


class TestCoordMapping(unittest.TestCase):
    def test_full_frame_roundtrip_1080p(self) -> None:
        roi = rmc.compute_roi_px(1920, 1080, "full", 0, 0, 1, 1)
        self.assertEqual((roi.x, roi.y, roi.width, roi.height), (0, 0, 1920, 1080))
        lb = rmc.compute_letterbox(roi.width, roi.height, 640, 640)
        self.assertAlmostEqual(lb.scale, 640.0 / 1920.0, places=6)
        self.assertAlmostEqual(lb.pad_x, 0.0, places=6)
        self.assertAlmostEqual(lb.pad_y, (640.0 - 360.0) * 0.5, places=6)

        mx, my = rmc.map_source_to_model(960, 540, roi, lb)
        mapped = rmc.map_box_model_to_source(mx - 20, my - 10, mx + 20, my + 10, roi, lb, 1920, 1080)
        self.assertIsNotNone(mapped)
        x1, y1, x2, y2 = mapped  # type: ignore[misc]
        self.assertAlmostEqual((x1 + x2) * 0.5, 960.0, places=2)
        self.assertAlmostEqual((y1 + y2) * 0.5, 540.0, places=2)

    def test_roi_offset_and_edge_clamping(self) -> None:
        roi = rmc.compute_roi_px(1920, 1080, "rect", 0.25, 0.2, 0.5, 0.5)
        self.assertEqual((roi.x, roi.y, roi.width, roi.height), (480, 216, 960, 540))
        lb = rmc.compute_letterbox(roi.width, roi.height, 640, 640)
        # 故意构造超出 ROI 与补边边界的大框
        mapped = rmc.map_box_model_to_source(-50, -50, 700, 700, roi, lb, 1920, 1080)
        self.assertEqual(mapped, (480.0, 216.0, 1440.0, 756.0))
        # 完全落在 ROI 外侧的框应被舍弃
        self.assertIsNone(rmc.map_box_model_to_source(-200, -200, -100, -100, roi, lb, 1920, 1080))

    def test_720p_non_square_roi(self) -> None:
        roi = rmc.compute_roi_px(1280, 720, "rect", 0.1, 0.1, 0.3, 0.8)
        lb = rmc.compute_letterbox(roi.width, roi.height, 640, 640)
        self.assertGreater(lb.pad_x, 0.0)
        self.assertAlmostEqual(lb.pad_y, 0.0, places=6)
        self.assertTrue(math.isfinite(lb.scale))


if __name__ == "__main__":
    unittest.main()

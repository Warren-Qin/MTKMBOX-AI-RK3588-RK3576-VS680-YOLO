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

import os
import sys
import unittest

sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "scripts", "m0")))
import rknn_model_check as rmc  # noqa: E402


class TestYolov8Decoder(unittest.TestCase):
    def setUp(self) -> None:
        self.classes = ["person", "car", "bottle"]
        self.roi = rmc.compute_roi_px(1920, 1080, "full", 0, 0, 1, 1)
        self.lb = rmc.compute_letterbox(1920, 1080, 640, 640)

    def test_flat_decode_nms_and_class_filter(self) -> None:
        rows = [
            [320, 320, 80, 80, 0.91, 0.05, 0.04],
            [322, 320, 80, 80, 0.82, 0.05, 0.04],  # 同类高重叠，应被 NMS 抑制
            [322, 320, 80, 80, 0.10, 0.77, 0.05],  # 不同类，不应被抑制
            [120, 220, 30, 30, 0.12, 0.10, 0.08],  # 低置信度过滤
        ]
        dets = rmc.decode_yolov8_flat(rows, self.classes, 0.25, 0.45, self.roi, self.lb, 1920, 1080)
        self.assertEqual(len(dets), 2)
        self.assertEqual([d.class_id for d in dets], [0, 1])

        only_car = rmc.decode_yolov8_flat(rows, self.classes, 0.25, 0.45, self.roi, self.lb, 1920, 1080, enabled_class_ids=[1])
        self.assertEqual(len(only_car), 1)
        self.assertEqual(only_car[0].class_name, "car")

    def test_empty_frame(self) -> None:
        dets = rmc.decode_yolov8_flat([], self.classes, 0.25, 0.45, self.roi, self.lb, 1920, 1080)
        self.assertEqual(dets, [])

    def test_dfl_cell_decode_symmetric(self) -> None:
        # 16 bins; 将索引 2 设置极大 logit，则四边期望距离接近 2
        logits = []
        for _ in range(4):
            side = [-20.0] * 16
            side[2] = 20.0
            logits.extend(side)
        x1, y1, x2, y2 = rmc.decode_yolov8_dfl_cell(logits, grid_x=10, grid_y=10, stride=8, reg_max=16)
        self.assertAlmostEqual(x1, (10.5 - 2.0) * 8, places=2)
        self.assertAlmostEqual(y1, (10.5 - 2.0) * 8, places=2)
        self.assertAlmostEqual(x2, (10.5 + 2.0) * 8, places=2)
        self.assertAlmostEqual(y2, (10.5 + 2.0) * 8, places=2)

    def test_compare_fp32_vs_int8_map50(self) -> None:
        gt = [
            rmc.DetectionBox(100, 100, 200, 200, 1.0, 0, "person"),
            rmc.DetectionBox(400, 300, 520, 420, 1.0, 1, "car"),
        ]
        ref = [
            rmc.DetectionBox(101, 100, 201, 200, 0.90, 0, "person"),
            rmc.DetectionBox(402, 300, 520, 418, 0.88, 1, "car"),
        ]
        npu_good = [
            rmc.DetectionBox(104, 101, 204, 202, 0.86, 0, "person"),
            rmc.DetectionBox(405, 302, 522, 420, 0.82, 1, "car"),
        ]
        rep = rmc.compare_detection_sets(ref, npu_good, self.classes, gt_boxes=gt)
        self.assertEqual(rep["matched_count"], 2)
        self.assertTrue(rep["meets_2pp_threshold"])


if __name__ == "__main__":
    unittest.main()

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
import tracker_ref as trk  # noqa: E402


class TestTrackerAndInt8Decode(unittest.TestCase):
    def test_high_speed_same_class_crossing_and_occlusion_no_id_switch(self) -> None:
        tracker = trk.DynamicTracker()
        feat_a = [0.95, 0.05, 0.0, 0.0]
        feat_b = [0.05, 0.05, 0.95, 0.0]

        # 第 0 帧：两个同类 person 分居左右，锁定目标 A
        out0 = tracker.update([
            trk.TrackObs(100, 300, 180, 500, 0.90, 0, "person", feat_a),
            trk.TrackObs(820, 300, 900, 500, 0.88, 0, "person", feat_b),
        ], dt_sec=0.033)
        self.assertEqual(len(out0), 2)
        id_a = int(out0[0]["track_id"])
        tracker.lock_target(id_a)

        # 高速交叉飞行（含中间 2 帧目标 A 被 B 完全遮挡掉检！）
        dt = 0.033
        coasted = False
        for step in range(1, 18):
            ax = 100.0 + step * 42.0
            bx = 820.0 - step * 42.0
            obs = [trk.TrackObs(bx, 300, bx + 80, 500, 0.87, 0, "person", feat_b)]
            if step not in (8, 9):
                obs.append(trk.TrackObs(ax, 300, ax + 80, 500, 0.89, 0, "person", feat_a))
            outs = tracker.update(obs, dt_sec=dt)
            if step in (8, 9):
                self.assertEqual(tracker.lock_state, "coasting")
                self.assertTrue(any(o["track_id"] == id_a and o["is_predicted"] for o in outs))
                coasted = True

        self.assertTrue(coasted)
        self.assertEqual(tracker.lock_state, "locked")
        # 最终检查：锁定 ID 仍紧跟目标 A（已移到右侧 x > 700），没有跳到左侧 B
        final_a = [o for o in outs if o["track_id"] == id_a]
        self.assertEqual(len(final_a), 1)
        self.assertGreater(float(final_a[0]["x1"]), 680.0)

    def test_low_confidence_rescue_bytetrack(self) -> None:
        tracker = trk.DynamicTracker()
        o0 = tracker.update([trk.TrackObs(200, 200, 280, 360, 0.88, 0, "person", [1.0, 0.0])], dt_sec=0.033)
        tid = int(o0[0]["track_id"])
        tracker.lock_target(tid)
        # 置信度骤降至 0.24（低分档），仍应通过第二阶段关联救回且不丢锁
        o1 = tracker.update([trk.TrackObs(212, 202, 292, 362, 0.24, 0, "person", [1.0, 0.0])], dt_sec=0.033)
        self.assertEqual(len(o1), 1)
        self.assertEqual(o1[0]["track_id"], tid)
        self.assertEqual(tracker.lock_state, "locked")

    def test_hungarian_global_optimality_beats_greedy_and_handles_rect(self) -> None:
        # 贪心算法会选 (0->0:0.25, 1->1:0.65)=0.90；匈牙利必选全局最优 (0->1:0.28, 1->0:0.29)=0.57
        mat = [[0.25, 0.28], [0.29, 0.65]]
        pairs = sorted(trk.solve_hungarian_assignment(mat, max_cost=0.68))
        self.assertEqual(pairs, [(0, 1), (1, 0)])

        # 矩形矩阵 3x2 且含不可达超门限边：确保不可达行不抢占合法列
        rect = [
            [0.95, 10.0],  # 全超门限
            [0.40, 10.0],  # 合法配列 0
            [0.50, 0.30],  # 合法配列 1
        ]
        pairs_rect = sorted(trk.solve_hungarian_assignment(rect, max_cost=0.68))
        self.assertEqual(pairs_rect, [(1, 0), (2, 1)])

    def test_post_occlusion_velocity_no_explosion_under_gmc(self) -> None:
        tracker = trk.DynamicTracker()
        feat = [0.9, 0.1, 0.0, 0.0]
        dt = 0.05  # 20fps
        # 真实物理速度 vx=+200 px/s，每帧同时叠加相机平移 gmc_dx=+15 px
        x = 200.0
        o0 = tracker.update([trk.TrackObs(x, 300, x + 80, 460, 0.9, 0, "person", feat)], dt_sec=dt)
        tid = int(o0[0]["track_id"])
        tracker.lock_target(tid)

        for step in range(1, 10):
            x += 200.0 * dt + 15.0  # 目标物理位移 + 相机平移
            if step in (4, 5, 6, 7):
                # 连续 4 帧完全遮挡
                tracker.update([], dt_sec=dt, gmc_dx=15.0, gmc_dy=0.0)
            else:
                tracker.update([trk.TrackObs(x, 300, x + 80, 460, 0.9, 0, "person", feat)], dt_sec=dt, gmc_dx=15.0, gmc_dy=0.0)

        self.assertEqual(tracker.lock_state, "locked")
        # 验证速度估计稳定在真实物理速度 200 px/s 附近，无跨遮挡速度爆炸
        locked_tr = next(t for t in tracker.tracks if t.id == tid)
        self.assertGreater(locked_tr.vx, 120.0)
        self.assertLess(locked_tr.vx, 280.0)

    def test_gmc_translation_estimation_and_compensation(self) -> None:
        # 构造 16x16 背景带垂直亮条纹，向右平移 2 像素
        prev = [[100.0 if (x == 6 or x == 7) else 10.0 for x in range(16)] for _ in range(16)]
        curr = [[100.0 if (x == 8 or x == 9) else 10.0 for x in range(16)] for _ in range(16)]
        dx, dy = trk.estimate_gmc_translation_sad(prev, curr, max_shift=4)
        self.assertEqual((dx, dy), (2.0, 0.0))

    def test_native_int8_dfl_decode_skips_background_and_matches(self) -> None:
        gh, gw = 4, 4
        hw = gh * gw
        classes = ["person", "car"]
        roi = rmc.compute_roi_px(1920, 1080, "full", 0, 0, 1, 1)
        lb = rmc.compute_letterbox(1920, 1080, 640, 640)

        cls_scale, cls_zp = 1.0 / 127.0, -128
        box_scale, box_zp = 0.25, 0
        sum_scale, sum_zp = 1.0 / 127.0, -128

        cls_q = [-128] * (len(classes) * hw)
        sum_q = [-128] * hw
        box_q = [-80] * (64 * hw)

        # 仅在网格 (1, 1) -> idx=5 放置一个高分 person 目标，DFL 选 bin=8 (dist=2.0)
        idx = 5
        cls_q[0 * hw + idx] = -10  # score = (-10 - (-128))/127 = 118/127 ≈ 0.929
        sum_q[idx] = -10
        for side in range(4):
            box_q[(side * 16 + 2) * hw + idx] = 80

        # 使用 stride=160 使网格 (1,1) 中心落于 (240,240)，处于 16:9 补边后有效内容区 [140, 500] 内
        dets, skipped = rmc.decode_yolov8_dfl_3branch_i8(
            box_q, box_zp, box_scale,
            cls_q, cls_zp, cls_scale,
            gh, gw, 160, classes, 0.25, 0.45, roi, lb, 1920, 1080,
            score_sum_nchw=sum_q, sum_zp=sum_zp, sum_scale=sum_scale,
        )
        self.assertEqual(skipped, hw - 1)  # 15/16 背景网格在 INT8 阶段直接跳过
        self.assertEqual(len(dets), 1)
        self.assertEqual(dets[0].class_id, 0)
        self.assertGreater(dets[0].score, 0.9)


if __name__ == "__main__":
    unittest.main()

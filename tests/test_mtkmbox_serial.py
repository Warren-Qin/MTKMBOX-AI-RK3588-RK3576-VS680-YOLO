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
import mtkmbox_serial_probe as mtk  # noqa: E402


class TestMtkmboxSerial(unittest.TestCase):
    def test_parse_version_reply(self) -> None:
        proto, txt = mtk.parse_version_reply("km.version()\r\nkm.MAKCU\r\n>>>")
        self.assertEqual(proto, "makcu_ascii")
        self.assertEqual(txt, "km.MAKCU")
        proto2, _ = mtk.parse_version_reply("kmbox: Ferrum\r\n>>>")
        self.assertEqual(proto2, "ferrum_ascii")
        proto3, _ = mtk.parse_version_reply("")
        self.assertEqual(proto3, "no_reply")

    def test_parse_button_reply(self) -> None:
        self.assertIs(mtk.parse_button_reply("km.left()\r\n1\r\n>>>", "km.left()"), True)
        self.assertIs(mtk.parse_button_reply("0\r\n>>>", "km.side1()"), False)
        self.assertIsNone(mtk.parse_button_reply("ERROR\r\n>>>", "km.side2()"))

    def test_edge_trigger_and_debounce_latches_state(self) -> None:
        rules = [
            mtk.TriggerRule("r1", "侧键1启停检测", True, "side1", "on_press", "toggle_detection"),
            mtk.TriggerRule("r2", "侧键1释放日志", True, "side1", "on_release", "log_event"),
            mtk.TriggerRule("r3", "禁用规则", False, "left", "on_press", "stop_detection"),
        ]
        eng = mtk.EdgeTriggerEngine(rules, debounce_ms=20.0)
        self.assertEqual(eng.process(mtk.MouseButtonState(ts_ms=0.0)), [])
        ev1 = eng.process(mtk.MouseButtonState(side1=True, ts_ms=50.0))
        self.assertEqual(len(ev1), 1)
        self.assertEqual(ev1[0].action, "toggle_detection")
        # 10ms 快速点击释放：必须立即释放不卡键，触发 on_release
        ev2 = eng.process(mtk.MouseButtonState(side1=False, ts_ms=60.0))
        self.assertEqual(len(ev2), 1)
        self.assertEqual(ev2[0].edge, "on_release")
        # 消抖窗口 (20ms) 内抖动再次按下应被抑制（t=65 距 t=50 仅 15ms），但物理状态已同步
        self.assertEqual(eng.process(mtk.MouseButtonState(side1=True, ts_ms=65.0)), [])
        # 释放后超过消抖窗口再按 -> 正常触发 on_press
        self.assertEqual(len(eng.process(mtk.MouseButtonState(side1=False, ts_ms=80.0))), 1)
        ev4 = eng.process(mtk.MouseButtonState(side1=True, ts_ms=100.0))
        self.assertEqual(len(ev4), 1)
        self.assertEqual(ev4[0].edge, "on_press")
        # 禁用规则不应触发（保持 side1=True 以仅测试 left 按下）
        self.assertEqual(eng.process(mtk.MouseButtonState(left=True, side1=True, ts_ms=150.0)), [])

    def test_binary_stream_parser_handles_00_0a_0d_and_fragmentation(self) -> None:
        import struct

        parser = mtk.BinaryStreamParser()
        # 混合确认文本 + 0x00(全松) + 0x0A(right|side1='\n') + 0x0D(left|middle|side1='\r') + 22B km.mouse 帧
        stream = (
            b"km.buttons(1,0)\r\n>>> "
            + b"km." + bytes([0x00]) + b"\r\n>>> "
            + b"km." + bytes([0x0A]) + b"\r\n>>> "
            + b"km." + bytes([0x0D]) + b"\r\n>>> "
            + b"km.mouse" + bytes([0x11]) + struct.pack("<hhbBB", -120, 45, -2, 0, 0) + b"\r\n>>> "
        )
        events = []
        # 故意按 3 字节碎片逐段喂入，测试跨包拼接
        for i in range(0, len(stream), 3):
            events.extend(parser.feed(stream[i : i + 3], ts_ms=float(i)))

        self.assertEqual(len(events), 4)
        self.assertEqual(events[0]["type"], "buttons")
        self.assertEqual(events[0]["mask"], 0x00)
        self.assertFalse(events[0]["buttons"]["left"])

        self.assertEqual(events[1]["mask"], 0x0A)
        self.assertTrue(events[1]["buttons"]["right"])
        self.assertTrue(events[1]["buttons"]["side1"])
        self.assertFalse(events[1]["buttons"]["left"])

        self.assertEqual(events[2]["mask"], 0x0D)
        self.assertTrue(events[2]["buttons"]["left"])
        self.assertTrue(events[2]["buttons"]["middle"])
        self.assertTrue(events[2]["buttons"]["side1"])

        self.assertEqual(events[3]["type"], "mouse")
        self.assertEqual(events[3]["mask"], 0x11)
        self.assertTrue(events[3]["buttons"]["left"])
        self.assertTrue(events[3]["buttons"]["side2"])
        self.assertEqual((events[3]["dx"], events[3]["dy"], events[3]["wheel"]), (-120, 45, -2))


if __name__ == "__main__":
    unittest.main()

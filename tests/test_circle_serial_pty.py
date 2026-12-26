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

"""Linux PTY integration test. Never opens the actual CH343 port."""
import json
import os
import re
import select
import socket
import subprocess
import tempfile
import time
from pathlib import Path
import unittest


@unittest.skipUnless(os.getenv("MTK_BINARY"), "set MTK_BINARY to the Linux serial daemon")
class CircleSerialTest(unittest.TestCase):
    def test_motion(self):
        with tempfile.TemporaryDirectory() as tmp:
            master, slave = os.openpty()
            self.addCleanup(os.close, master)
            self.addCleanup(os.close, slave)
            cfg = Path(tmp) / "config.json"
            rule = dict(id="test", enabled=True, button="side1", edge="while_held", action="circle_test")
            cfg.write_text(json.dumps({"mtkmbox": dict(enabled=True, protocol="makcu_ascii",
                                                      poll_interval_ms=5, triggers=[rule])}))
            proc = subprocess.Popen([os.environ["MTK_BINARY"], "--mode", "run",
                                     "--config", str(cfg), "--port", os.ttyname(slave),
                                     "--socket", tmp + "/serial.sock"])
            def receive(seconds, until=None):
                end = time.monotonic() + seconds
                data = b""
                while select.select([master], [], [], max(0, end - time.monotonic()))[0]:
                    data += os.read(master, 4096)
                    if until and until in data:
                        break
                return data

            def button(mask):
                os.write(master, b"km." + bytes([mask]) + b"\r\n>>> ")

            try:
                self.assertEqual(receive(2, b"\n"), b"km.version()\r\n")
                os.write(master, b"km.MAKCU\r\n>>> ")
                self.assertEqual(receive(2, b"net.pcurve()\r\n"), b"km.echo(0)\r\nkm.buttons(1)\r\nnet.pcurve()\r\n")
                os.write(master, b"ERR\r\n")
                self.assertEqual(receive(2, b"net.trace()\r\n"), b"net.trace()\r\n")
                os.write(master, b"ERR\r\n")
                button(1)
                self.assertEqual(receive(.12), b"")
                button(8)
                raw = receive(3.3)
                button(0)
                raw += receive(.08)
                self.assertEqual(receive(.2), b"")
                lines = raw.splitlines(keepends=True)
                self.assertGreaterEqual(len(lines), 220)
                x = y = 0
                for i, line in enumerate(lines, 1):
                    m = re.fullmatch(rb"km\.move\((-?\d+),(-?\d+)\)\r\n", line)
                    self.assertIsNotNone(m)
                    dx, dy = map(int, m.groups())
                    self.assertLessEqual(max(abs(dx), abs(dy)), 8)
                    x, y = x + dx, y + dy
                    self.assertLessEqual(max(abs(x), abs(y)), 160)
                    if i >= 20:
                        self.assertAlmostEqual((x*x + y*y)**.5, 160, delta=.72)
                    if i in (20, 220):
                        self.assertEqual((x, y), (160, 0))
                print("PTY verified commands:", len(lines))
                def ipc(cmd):
                    with socket.socket(socket.AF_UNIX) as client:
                        client.settimeout(1)
                        client.connect(tmp + "/serial.sock")
                        client.sendall((cmd + "\n").encode())
                        return json.loads(client.recv(2048))["ok"]
                self.assertFalse(ipc("AUTO_CIRCLE 4 1"))
                button(16)
                self.assertEqual(receive(.08), b"")
                self.assertFalse(ipc("AUTO_CIRCLE 4 2"))
                self.assertTrue(ipc("AUTO_CIRCLE 4 1"))
                self.assertIn(b"km.move(", receive(.23))
                self.assertEqual(receive(.1), b"", "permit did not expire")
                self.assertTrue(ipc("AUTO_CIRCLE 4 1"))
                self.assertIn(b"km.move(", receive(.05))
                button(0)
                receive(.04)
                self.assertEqual(receive(.08), b"", "release did not stop")
                button(16)
                receive(.05)
                self.assertFalse(ipc("AUTO_CIRCLE 4 1"))
                self.assertTrue(ipc("AUTO_CIRCLE 4 2"))
                self.assertIn(b"km.move(", receive(.06))
                self.assertTrue(ipc("AUTO_STOP"))
                receive(.04)
                self.assertEqual(receive(.1), b"", "stop did not cancel")
                self.assertFalse(ipc("AUTO_POINT_UNTIL 4 2 97 42 -37"))
                self.assertFalse(ipc("AUTO_POINT_UNTIL 4 2 97 42 -37 -1"))
                self.assertFalse(ipc(f"AUTO_POINT_UNTIL 4 2 97 42 -37 {time.monotonic_ns()//1000 - 1}"))
                self.assertFalse(ipc("AUTO_POINT 4 1 97 42 -37"))
                self.assertFalse(ipc("AUTO_POINT 4 2 97 8193 -1"))
                self.assertFalse(ipc("AUTO_POINT 4 2 97 42 -37 extra"))
                self.assertFalse(ipc("AUTO_POINT 5 2 97 42 -37"))
                self.assertEqual(receive(.04), b"")
                self.assertTrue(ipc("AUTO_POINT 4 2 97 42 -37"))
                self.assertEqual(receive(.08), b"km.move(42,-37)\r\n")
                self.assertFalse(ipc("AUTO_POINT 4 2 97 4 3"))
                self.assertFalse(ipc("AUTO_POINT 4 2 96 5 3"))
                self.assertTrue(ipc(f"AUTO_POINT_UNTIL 4 2 98 4 3 {time.monotonic_ns()//1000 + 30000}"))
                self.assertEqual(receive(.05), b"km.move(4,3)\r\n")
                button(0)
                self.assertEqual(receive(.05), b"")
                self.assertFalse(ipc("AUTO_POINT 4 2 99 2 1"))
                button(16)
                receive(.05)
                self.assertTrue(ipc("AUTO_POINT 4 3 97 -159 0"))
                self.assertEqual(receive(.06), b"km.move(-159,0)\r\n")
            finally:
                proc.terminate()
                proc.wait(timeout=3)

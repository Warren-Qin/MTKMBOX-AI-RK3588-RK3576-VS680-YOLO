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

"""Linux PTY only. Saturate the virtual driver's transmit queue, never physical hardware."""
import json
import os
import select
import socket
import subprocess
import tempfile
import time
import unittest
from pathlib import Path


@unittest.skipUnless(os.getenv("MTK_BINARY"), "requires Linux serial service")
class FollowPressure(unittest.TestCase):
    def test_queue_full_drops_only_current_frame(self):
        with tempfile.TemporaryDirectory() as tmp:
            master, slave = os.openpty()
            self.addCleanup(os.close, master)
            self.addCleanup(os.close, slave)
            cfg = Path(tmp, "config.json")
            cfg.write_text(json.dumps({"mtkmbox": {"enabled": True, "protocol": "makcu_ascii",
                                                   "poll_interval_ms": 5, "triggers": []}}))
            addr = tmp + "/serial.sock"
            proc = subprocess.Popen([os.environ["MTK_BINARY"], "--mode", "run", "--config", str(cfg),
                                     "--port", os.ttyname(slave), "--socket", addr])
            def recv(marker):
                data = b""
                while marker not in data:
                    self.assertTrue(select.select([master], [], [], 2)[0], marker)
                    data += os.read(master, 4096)
                return data

            def ipc(command):
                with socket.socket(socket.AF_UNIX) as c:
                    c.settimeout(1)
                    c.connect(addr)
                    c.sendall((command + "\n").encode())
                    return json.loads(c.makefile().readline())

            def move(frame):
                return ipc(f"AUTO_POINT_UNTIL 4 1 {frame} 8 0 {time.monotonic_ns()//1000+25000}")

            try:
                recv(b"km.version()\r\n")
                os.write(master, b"km.MAKCU\r\n>>> ")
                recv(b"net.pcurve()\r\n")
                os.write(master, b"ERR\r\n")
                recv(b"net.trace()\r\n")
                os.write(master, b"ERR\r\nkm.\x10\r\n>>> ")
                time.sleep(.06)
                self.assertEqual(ipc("BUTTONS")["mask"], 16)
                os.set_blocking(slave, False)
                for _ in range(4):
                    for size in (4096, 1):
                        try:
                            while os.write(slave, b"x"*size):
                                pass
                        except BlockingIOError:
                            pass
                    time.sleep(.005)
                start = time.monotonic()
                result = move(1)
                print("full PTY queue response ms", round((time.monotonic()-start)*1000, 2), result)
                self.assertFalse(result["ok"])
                self.assertTrue(result.get("expired"))
                self.assertTrue(result.get("busy"))
                drained = b""
                while select.select([master], [], [], .02)[0]:
                    drained += os.read(master, 65536)
                self.assertNotIn(b"km.move", drained)
                self.assertFalse(move(1)["ok"])
                self.assertTrue(move(2)["ok"])
                self.assertEqual(recv(b"\n"), b"km.move(8,0)\r\n")
                os.write(master,b"km.\x00\r\n>>> ")
                time.sleep(.03)
                self.assertFalse(move(3)["ok"])
                st = ipc("STATUS")["follow_link"]
                self.assertEqual((st["busy"], st["writes"], st["disconnects"], st["side2_up"]), (1, 1, 0, 1))
                self.assertEqual(st["handshakes"], 1)
                self.assertEqual(st["peak_per_second"], 1)
                self.assertFalse(select.select([master], [], [], .05)[0])
            finally:
                proc.terminate()
                proc.wait(timeout=3)

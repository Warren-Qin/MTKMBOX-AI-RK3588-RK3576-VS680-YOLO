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

"""Verify speed negotiation using a dedicated Linux PTY, never a physical box."""
import json
import os
from pathlib import Path
import select
import socket
import subprocess
import tempfile
import termios
import time
import unittest


@unittest.skipUnless(os.getenv("MTK_BINARY"), "requires Linux serial service")
class BaudTest(unittest.TestCase):
    def check_negotiation(self, supported, requested=4000000, working=115200):
        with tempfile.TemporaryDirectory() as tmp:
            master, slave = os.openpty()
            self.addCleanup(os.close, master)
            self.addCleanup(os.close, slave)
            cfg = Path(tmp, "config.json")
            cfg.write_text(json.dumps({"mtkmbox": {"enabled": True, "protocol": "makcu_ascii",
                                                   "baud_rate": requested, "triggers": []}}))
            sock = tmp + "/mock.sock"
            proc = subprocess.Popen([os.environ["MTK_BINARY"], "--mode", "run",
                                     "--config", str(cfg), "--port", os.ttyname(slave),
                                     "--socket", sock], stdout=subprocess.DEVNULL)
            buf = bytearray()

            def line(want, rate):
                while b"\n" not in buf:
                    self.assertTrue(select.select([master], [], [], 2)[0], want)
                    buf.extend(os.read(master, 1024))
                raw, _, rest = buf.partition(b"\n")
                buf[:] = rest
                self.assertEqual(raw, (want + "\r").encode())
                self.assertEqual(termios.tcgetattr(slave)[5], getattr(termios, "B" + str(rate)))

            def respond(text):
                os.write(master, (text + "\r\n>>> ").encode())

            try:
                line("km.version()", requested)
                line("km.version()", working)
                respond("km.MAKCU")
                line("km.baud()", working)
                respond(f"km.baud({working})" if supported else "ERR")
                if supported:
                    line(f"km.baud({requested})", working)
                    line("km.version()", requested)
                    if supported == "ignore":
                        line("km.version()", working)
                    else:
                        working = requested
                    respond("km.MAKCU")
                line("km.echo(0)", working)
                line("km.buttons(1)", working)
                time.sleep(.03)
                with socket.socket(socket.AF_UNIX) as cli:
                    cli.settimeout(1)
                    cli.connect(sock)
                    cli.sendall(b"STATUS\n")
                    state = json.loads(cli.makefile().readline())
                self.assertEqual(state["active_baud_rate"], working)
                self.assertEqual(state["baud_rate"], requested)
                self.assertEqual(state["baud_fallback"], requested != working)
                self.assertTrue(state["handshake_ok"])
            finally:
                proc.terminate()
                proc.wait(timeout=3)

    def test_switch(self):
        self.check_negotiation(True)

    def test_switch_back(self):
        self.check_negotiation(True, 115200, 4000000)

    def test_unsupported(self):
        self.check_negotiation(False)

    def test_failed_switch_reverifies(self):
        self.check_negotiation("ignore")

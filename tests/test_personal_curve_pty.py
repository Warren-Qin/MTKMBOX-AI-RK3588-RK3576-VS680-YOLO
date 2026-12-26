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

"""Exercise Trace and humanize without using a real CH343 device or writing personal data."""
import json
import os
from pathlib import Path
import select
import socket
import subprocess
import tempfile
import time
import unittest


@unittest.skipUnless(os.getenv("MTK_BINARY"), "requires the Linux serial daemon")
class CurveTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.master, slave = os.openpty()
        self.addCleanup(os.close, self.master)
        self.addCleanup(os.close, slave)
        self.sock = tmp.name + "/serial.sock"
        cfg = Path(tmp.name, "config.json")
        cfg.write_text(json.dumps(dict(mtkmbox=dict(enabled=True, poll_interval_ms=5, triggers=[]))))
        proc = subprocess.Popen([os.environ["MTK_BINARY"], "--mode", "run",
                                 "--config", str(cfg), "--port", os.ttyname(slave),
                                 "--socket", self.sock], stdout=subprocess.DEVNULL)
        self.addCleanup(proc.wait, timeout=3)
        self.addCleanup(proc.terminate)
        self.buf = b""
        self.exchange("km.version()", "km.MAKCU\r\n>>> ")
        self.exchange("km.echo(0)")
        self.exchange("km.buttons(1)")

    def exchange(self, expected, reply=None):
        while b"\n" not in self.buf:
            self.assertTrue(select.select([self.master], [], [], 2)[0], expected)
            self.buf += os.read(self.master, 4096)
        raw, _, self.buf = self.buf.partition(b"\n")
        self.assertEqual(raw, (expected+"\r").encode())
        if reply is not None:
            os.write(self.master, (reply+"\r\n").encode())

    def ipc(self, cmd="CURVE"):
        with socket.socket(socket.AF_UNIX) as client:
            client.settimeout(1)
            client.connect(self.sock)
            client.sendall((cmd+"\n").encode())
            return json.loads(client.recv(4096))

    def result(self):
        for _ in range(80):
            c = self.ipc()["curve"]
            if not c["busy"]:
                self.assertNotIn("A1B2C3D4", str(c))
                return c
            time.sleep(.01)
        self.fail("pending curve request")

    def reply(self, mode="0,0", valid=True, human=0):
        self.exchange("net.pcurve()", "net.pcurve()\r\nPCURVE:" + ("1,12,976,A1B2C3D4" if valid else "0,0,0,00000000"))
        self.exchange("net.trace()", "TRACE:"+mode)
        self.exchange("net.ver()", "VER:261214A")
        self.exchange("km.humanize()", "HUMANIZE:"+str(human))

    def test_toggle_readback(self):
        self.reply()
        original = self.result()
        self.assertTrue(original["known"] and not original["enabled"])
        self.assertTrue(self.ipc("CURVE ON "+original["revision"])["ok"])
        self.reply()
        self.exchange("net.trace(5,1)", "OK")
        self.reply("5,1")
        c = self.result()
        self.assertTrue(c["enabled"] and not c["error"])
        self.assertFalse(self.ipc("CURVE OFF "+original["revision"])["ok"])
        self.assertTrue(self.ipc("CURVE OFF "+c["revision"])["ok"])
        self.reply("5,1")
        self.exchange("net.trace(0,0)", "OK")
        self.reply()
        c = self.result()
        self.assertTrue(c["valid"] and not c["enabled"] and not c["error"])

    def test_empty_and_buttons(self):
        self.reply(valid=False)
        c = self.result()
        self.assertTrue(c["known"] and not c["valid"])
        self.assertFalse(self.ipc("CURVE ON "+c["revision"])["ok"])
        os.write(self.master, b"km.\x10\r\n>>> ")
        time.sleep(.03)
        self.assertEqual(self.ipc("BUTTONS")["mask"], 16)
        self.assertFalse(self.ipc("CURVE READ")["ok"])
        self.assertFalse(select.select([self.master], [], [], .1)[0])

    def test_missing_malformed_and_fragmented(self):
        self.exchange("net.pcurve()")
        self.exchange("net.trace()")
        self.assertFalse(self.result()["known"])
        self.assertTrue(self.ipc("CURVE READ")["ok"])
        self.exchange("net.pcurve()", "PCURVE:1,4,100,notacrc")
        self.assertFalse(self.result()["known"])
        self.assertTrue(self.ipc("CURVE READ")["ok"])
        self.exchange("net.pcurve()")
        os.write(self.master, b"km.\x0a\r\n>>> PCUR")
        time.sleep(.01)
        os.write(self.master, b"VE:1,2,100,000000FF\r\n")
        self.exchange("net.trace()", "TRACE:5,0")
        self.exchange("net.ver()", "VER:261214C")
        self.exchange("km.humanize()", "ERR")
        self.exchange("km.move_limit()", "MOVE_LIMIT:2")
        c = self.result()
        self.assertEqual(self.ipc("BUTTONS")["mask"], 10)
        self.assertTrue(c["known"] and c["valid"] and not c["enabled"])
        self.assertEqual(c["humanize"], 2)

    def test_mismatch(self):
        self.reply()
        self.assertTrue(self.ipc("CURVE ON "+self.result()["revision"])["ok"])
        self.reply()
        self.exchange("net.trace(5,1)", "OK")
        self.reply()
        self.assertEqual(self.result()["error"], "unconfirmed")

    def test_standard_without_template(self):
        self.reply(valid=False, human=1)
        rev = self.result()["revision"]
        for bad in ["TRACE "+rev+" 5 1", "TRACE "+rev+" 2 101", "HUMAN "+rev+" 4"]:
            self.assertFalse(self.ipc("CURVE "+bad)["ok"])
        self.assertTrue(self.ipc("CURVE TRACE "+rev+" 2 35")["ok"])
        self.reply(valid=False, human=1)
        self.exchange("net.trace(2,35)", "OK")
        self.reply("2,35", valid=False, human=1)
        c = self.result()
        self.assertEqual((c["trace"], c["value"], c["humanize"], c["error"]), (2, 35, 1, ""))
        self.assertTrue(self.ipc("CURVE HUMAN "+c["revision"]+" 0")["ok"])
        self.reply("2,35", valid=False, human=1)
        self.exchange("km.humanize(0)", "HUMANIZE:0")
        self.reply("2,35", valid=False)
        c = self.result()
        self.assertEqual((c["humanize"], c["value"], c["error"]), (0, 35, ""))
        self.assertTrue(self.ipc("CURVE TRACE "+c["revision"]+" 2 0")["ok"])
        self.reply("2,35", valid=False)
        self.exchange("net.trace(2,0)", "OK")
        self.reply(valid=False)
        self.assertEqual(self.result()["error"], "")

    def test_legacy_limit(self):
        def legacy(level):
            self.exchange("net.pcurve()", "ERR")
            self.exchange("net.trace()", "TRACE:0,0")
            self.exchange("net.ver()", "ERR")
            self.exchange("km.humanize()", "ERR")
            self.exchange("km.move_limit()", "MOVE_LIMIT:"+str(level))
        legacy(1)
        c = self.result()
        self.assertFalse(c["model_known"])
        self.assertTrue(self.ipc("CURVE HUMAN "+c["revision"]+" 3")["ok"])
        legacy(1)
        self.exchange("km.move_limit(3)", "OK")
        legacy(3)
        self.assertEqual(self.result()["error"], "")

    def test_conflict_and_changed(self):
        self.reply("5,1")
        rev = self.result()["revision"]
        self.assertFalse(self.ipc("CURVE HUMAN "+rev+" 1")["ok"])
        self.assertTrue(self.ipc("CURVE TRACE "+rev+" 4 12")["ok"])
        self.reply("3,10")
        self.assertEqual(self.result()["error"], "changed")
        self.assertFalse(select.select([self.master], [], [], .1)[0])

    def test_no_retry_after_timeout(self):
        self.reply()
        self.assertTrue(self.ipc("CURVE TRACE "+self.result()["revision"]+" 3 20")["ok"])
        self.reply()
        self.exchange("net.trace(3,20)")
        self.reply("3,20")
        self.assertEqual(self.result()["error"], "unconfirmed")

    def upload(self, mismatch=False):
        import struct
        import zlib
        self.reply(valid=False)
        count = 48
        head = struct.pack("<4sBBHI", b"PSTR", 1, count, 16+20*count, 0)
        body = b"".join(struct.pack("<BBBBHH6H", k, 2, 1, 0, 240, 130,
                                   0, 0, 0, 65535, 8192, 0) for k in range(count))
        crc = zlib.crc32(head+body)
        data = head+body+struct.pack("<I", crc)
        self.assertTrue(self.ipc("CURVE INSTALL "+self.result()["revision"]+" "+data.hex().upper())["ok"])
        self.reply(valid=False)
        self.exchange(f"net.pcurve.begin({len(data)},{crc:08X})", f"OK PCURVE_BEGIN:{len(data)}")
        for pos in range(0, len(data), 32):
            chunk = data[pos:pos+32]
            self.exchange(f"net.pcurve.data({pos},{chunk.hex().upper()})", f"OK PCURVE_DATA:{pos+len(chunk)}")
        model = f"PCURVE:1,{count},{len(data)},{crc:08X}"
        self.exchange("net.pcurve.commit()", "OK "+model)
        if mismatch:
            self.reply()
            self.assertEqual(self.result()["error"], "unconfirmed")
            self.assertFalse(select.select([self.master], [], [], .1)[0])
            return

        def verify(trace):
            self.exchange("net.pcurve()", model)
            self.exchange("net.trace()", "TRACE:"+trace)
            self.exchange("net.ver()", "VER:261214A")
            self.exchange("km.humanize()", "HUMANIZE:0")
        verify("0,0")
        self.exchange("net.trace(5,1)", "OK")
        verify("5,1")
        c = self.result()
        self.assertTrue(c["enabled"] and not c["error"])
        self.assertNotIn(f"{crc:08X}", str(c))
        self.assertFalse(self.ipc("CURVE CLEAR "+c["revision"])["ok"])

    def test_install(self):
        self.upload()

    def test_install_bad_readback(self):
        self.upload(True)

    def test_clear(self):
        self.reply()
        self.assertTrue(self.ipc("CURVE CLEAR "+self.result()["revision"])["ok"])
        self.reply()
        self.exchange("net.pcurve.clear()", "OK PCURVE:0,0,0,00000000")
        self.reply(valid=False)
        c = self.result()
        self.assertFalse(c["valid"] or c["error"])

    def test_fixed_sample_requires_new_exclusive_middle(self):
        self.reply()
        self.result()
        self.assertFalse(self.ipc("SAMPLE_SHORT")["ok"])
        for cmd, delta in (("SHORT", 35), ("LONG", 240)):
            os.write(self.master, b"km.\x04\r\n>>> ")
            time.sleep(.04)
            self.assertTrue(self.ipc("SAMPLE_"+cmd)["ok"])
            self.exchange(f"km.move({delta},0)")
            self.assertFalse(self.ipc("SAMPLE_LONG")["ok"])
            os.write(self.master, b"km.\x00\r\n>>> ")
            time.sleep(.04)
        os.write(self.master, b"km.\x05\r\n>>> ")
        time.sleep(.04)
        self.assertFalse(self.ipc("SAMPLE_SHORT")["ok"])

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
import tempfile
import threading
import unittest
import urllib.error
import urllib.request

sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "tools")))
import dev_server  # noqa: E402


class TestDevServerApi(unittest.TestCase):
    def setUp(self) -> None:
        self.tmpdir = tempfile.TemporaryDirectory()
        self.srv = dev_server.create_server("127.0.0.1", 0, self.tmpdir.name, os.path.join(self.tmpdir.name, "no_dist"), require_auth=True)
        self.port = self.srv.server_address[1]
        self.thread = threading.Thread(target=self.srv.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self) -> None:
        self.srv.shutdown()
        self.srv.server_close()
        self.tmpdir.cleanup()

    def _req(self, method: str, path: str, body=None, token=None):
        url = f"http://127.0.0.1:{self.port}{path}"
        data = json.dumps(body).encode("utf-8") if body is not None else None
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = f"Bearer {token}"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=5) as resp:
                return resp.status, json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            return e.code, json.loads(e.read().decode("utf-8"))

    def test_button_stream(self) -> None:
        path = "/api/v1/mtkmbox/buttons/stream"
        self.assertEqual(self._req("GET", path)[0], 401)
        password = {"password": "local-sim-only"}
        self.assertEqual(self._req("POST", "/api/v1/auth/setup", password)[0], 200)
        tok = self._req("POST", "/api/v1/auth/login", password)[1]["token"]
        req = urllib.request.Request(f"http://127.0.0.1:{self.port}{path}",
                                     headers={"Authorization": f"Bearer {tok}"})
        with urllib.request.urlopen(req, timeout=3) as response:
            self.assertEqual(response.getheader("Cache-Control"), "no-store")

            def read_frame():
                line = response.readline()
                self.assertTrue(line.startswith(b"data: "))
                self.assertEqual(response.readline(), b"\n")
                return json.loads(line[6:])

            initial = read_frame()
            self.assertEqual(initial["mask"], 0)
            for pressed in (True, False):
                code, _ = self._req("POST", "/api/v1/sim/mtkmbox-button",
                                    {"button": "right", "pressed": pressed}, token=tok)
                self.assertEqual(code, 200)
                frame = read_frame()
                self.assertEqual(frame["mask"], 2 if pressed else 0)
                self.assertEqual(frame["presses"], [0, 1, 0, 0, 0])

    def test_auth_config_rollback_and_independence(self) -> None:
        # 1. 未鉴权访问受保护接口必须返回 401
        code, _ = self._req("GET", "/api/v1/status")
        self.assertEqual(code, 401)

        # 2. 初始化密码并登录
        code, _ = self._req("POST", "/api/v1/auth/setup", {"password": "TestPassword!23"})
        self.assertEqual(code, 200)
        code, login = self._req("POST", "/api/v1/auth/login", {"password": "TestPassword!23"})
        self.assertEqual(code, 200)
        tok = login["token"]

        # 3. 检查模拟标记显式存在
        code, st = self._req("GET", "/api/v1/status", token=tok)
        self.assertEqual(code, 200)
        self.assertTrue(st["simulated"])

        # 4. 停止视觉服务后鼠标桥接必须保持运行
        code, res = self._req("POST", "/api/v1/services/vision", {"action": "stop"}, token=tok)
        self.assertEqual(code, 200)
        self.assertFalse(res["vision_running"])
        self.assertTrue(res["mouse_running"])

        # 5. 修改配置并回滚
        code, cfg = self._req("GET", "/api/v1/config", token=tok)
        self.assertEqual(code, 200)
        orig_conf = cfg["detection"]["confidence_threshold"]
        cfg["detection"]["confidence_threshold"] = 0.65
        code, saved = self._req("PUT", "/api/v1/config", cfg, token=tok)
        self.assertEqual(code, 200)
        self.assertEqual(saved["detection"]["confidence_threshold"], 0.65)
        code, rolled = self._req("POST", "/api/v1/config/rollback", token=tok)
        self.assertEqual(code, 200)
        self.assertAlmostEqual(rolled["detection"]["confidence_threshold"], orig_conf)

        # 6. 确保无网络鼠标注入接口
        code, _ = self._req("POST", "/api/v1/mouse/inject", {"dx": 10}, token=tok)
        self.assertEqual(code, 404)

        # 7. 模拟 HDMI 拔线清空旧检测框并递增信号代次，且鼠标仍保持运行
        code, sim = self._req("POST", "/api/v1/sim/hdmi-lock", {"locked": False}, token=tok)
        self.assertEqual(code, 200)
        self.assertFalse(sim["hdmi_locked"])
        code, frm = self._req("GET", "/api/v1/detections/latest", token=tok)
        self.assertEqual(code, 200)
        self.assertEqual(frm["boxes"], [])
        self.assertEqual(frm["signal_generation"], sim["signal_generation"])

        # 8. 网络试应用进入倒计时并确认（T10：空 tx_id 必须 409 拒绝，传本次 tx_id 才返回 200）
        code, ng = self._req("POST", "/api/v1/network/apply", {}, token=tok)
        self.assertEqual(code, 200)
        self.assertTrue(ng["pending"])
        self.assertTrue(ng.get("tx_id"))
        code_empty, _ = self._req("POST", "/api/v1/network/confirm", {}, token=tok)
        self.assertEqual(code_empty, 409)
        code, ng2 = self._req("POST", "/api/v1/network/confirm", {"tx_id": ng["tx_id"]}, token=tok)
        self.assertEqual(code, 200)
        self.assertFalse(ng2["pending"])

        # 9. 导入脱敏 USB 对照报告（丢弃潜在明文 serial 字段）
        code, ures = self._req(
            "POST",
            "/api/v1/hardware/usb-report",
            {"device_label": "TestMouse", "overall_status": "有差异", "serial": "MUST-DROP", "checks": {}},
            token=tok,
        )
        self.assertEqual(code, 200)
        self.assertNotIn("serial", ures["report"])

        # 10. SSE 流首包校验
        req = urllib.request.Request(
            f"http://127.0.0.1:{self.port}/api/v1/detections/stream",
            headers={"Authorization": f"Bearer {tok}"},
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            first_line = resp.readline().decode("utf-8").strip()
            self.assertTrue(first_line.startswith("data: "))
            payload = json.loads(first_line[6:])
            self.assertTrue(payload["simulated"])

        # 11. 模型删除保护：禁止删除当前活跃模型；可删除非活跃模型
        code, ml = self._req("GET", "/api/v1/models", token=tok)
        active_id = ml["active_model_id"]
        code, _ = self._req("POST", "/api/v1/models/delete", {"model_id": active_id}, token=tok)
        self.assertEqual(code, 400)

        # 12. 出厂规则为空。显式配置一条测试规则后，模拟侧键切换检测。
        code, cfg_before = self._req("GET", "/api/v1/config", token=tok)
        self.assertEqual(cfg_before["mtkmbox"]["triggers"], [])
        det_before = cfg_before["detection"]["enabled"]
        cfg_before["mtkmbox"]["triggers"] = [{
            "id": "demo", "name": "Test", "enabled": True, "button": "side1",
            "edge": "on_press", "action": "toggle_detection",
        }]
        self.assertEqual(self._req("PUT", "/api/v1/config", cfg_before, token=tok)[0], 200)
        code, switched = self._req("PUT", "/api/v1/hardware/hdmi/loopout", {"enabled": True}, token=tok)
        self.assertEqual(code, 200)
        self.assertEqual(switched["mtkmbox"], cfg_before["mtkmbox"])
        code, mres = self._req("POST", "/api/v1/sim/mtkmbox-button", {"button": "side1", "pressed": True}, token=tok)
        self.assertEqual(code, 200)
        self.assertEqual(mres["detection_enabled"], not det_before)
        self.assertTrue(len(mres["fired_events"]) >= 1)

        # 13. 修改管理员密码后旧会话必须立即失效
        code, _ = self._req(
            "POST",
            "/api/v1/auth/change-password",
            {"old_password": "TestPassword!23", "new_password": "NewPassword!99"},
            token=tok,
        )
        self.assertEqual(code, 200)
        code, _ = self._req("GET", "/api/v1/status", token=tok)
        self.assertEqual(code, 401)
        code, relogin = self._req("POST", "/api/v1/auth/login", {"password": "NewPassword!99"})
        self.assertEqual(code, 200)
        self.assertIn("token", relogin)

    def test_loopout_isolated_switch(self) -> None:
        path = "/api/v1/hardware/hdmi/loopout"
        self.assertEqual(self._req("PUT", path, {"enabled": True})[0], 401)
        password = {"password": "local-sim-only"}
        self.assertEqual(self._req("POST", "/api/v1/auth/setup", password)[0], 200)
        tok = self._req("POST", "/api/v1/auth/login", password)[1]["token"]
        _, old = self._req("GET", "/api/v1/config", token=tok)
        self.assertFalse(old["vision"]["hdmi_loopout"])
        for invalid in ({}, {"enabled": 1}, {"enabled": None}, {"enabled": "false"},
                        {"enabled": True, "vision": {}}, [True]):
            self.assertEqual(self._req("PUT", path, invalid, token=tok)[0], 400)
        code, new = self._req("PUT", path, {"enabled": True}, token=tok)
        self.assertEqual(code, 200)
        self.assertTrue(new["vision"]["hdmi_loopout"])
        self.assertEqual(new["config_version"], old["config_version"] + 1)
        self.assertEqual(self._req("PUT", "/api/v1/config", old, token=tok)[0], 409)
        self.assertEqual(self._req("GET", "/api/v1/config", token=tok)[1], new)
        _, st = self._req("GET", "/api/v1/status", token=tok)
        output = st["vision"]["hdmi_loopout"]
        self.assertTrue(st["simulated"] and output["enabled"])
        self.assertFalse(output["supported"])
        self.assertEqual((output["state"], output["displayed_frames"]), ("unsupported", 0))
        _, rollback = self._req("POST", "/api/v1/config/rollback", token=tok)
        self.assertFalse(rollback["vision"]["hdmi_loopout"])

    def test_no_auth_direct_mode_default(self) -> None:
        with tempfile.TemporaryDirectory() as tmp2:
            srv2 = dev_server.create_server("127.0.0.1", 0, tmp2, os.path.join(tmp2, "no_dist"))
            port2 = srv2.server_address[1]
            t2 = threading.Thread(target=srv2.serve_forever, daemon=True)
            t2.start()
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{port2}/api/v1/auth/status", timeout=5) as r:
                    auth_st = json.loads(r.read().decode("utf-8"))
                self.assertFalse(auth_st["auth_required"])
                with urllib.request.urlopen(f"http://127.0.0.1:{port2}/api/v1/status", timeout=5) as r:
                    st = json.loads(r.read().decode("utf-8"))
                self.assertTrue(st["simulated"])
            finally:
                srv2.shutdown()
                srv2.server_close()


if __name__ == "__main__":
    unittest.main()

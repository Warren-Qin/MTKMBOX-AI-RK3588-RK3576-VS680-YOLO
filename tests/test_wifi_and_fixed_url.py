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

import io
import json
from contextlib import redirect_stdout
from unittest.mock import patch
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "scripts" / "board"))
sys.path.insert(0, str(REPO_ROOT / "tools"))

import network_manager  # noqa: E402
import dev_server  # noqa: E402


class WifiParserUnitTests(unittest.TestCase):
    def test_parse_nmcli_wifi_scan_dedup_and_escaped_colon(self) -> None:
        raw = "\n".join([
            ":Home\\:5G:65:WPA2:5180 MHz",
            "*:Home\\:5G:58:WPA2:5240 MHz",
            ":OfficeNet:82:WPA2 WPA3:2437 MHz",
            ":OfficeNet:40:WPA2:2412 MHz",
            "::90:WPA2:5180 MHz",
        ])
        nets = network_manager.parse_wifi_scan_output(raw)
        self.assertEqual(len(nets), 2)
        # 已连接项排第一，转义冒号正确还原
        self.assertEqual(nets[0]["ssid"], "Home:5G")
        self.assertTrue(nets[0]["connected"])
        self.assertEqual(nets[0]["band"], "5GHz")
        # 重复 SSID 取信号更强的 82%
        self.assertEqual(nets[1]["ssid"], "OfficeNet")
        self.assertEqual(nets[1]["signal"], 82)
        self.assertEqual(nets[1]["band"], "2.4GHz")

    def test_parse_saved_wifi_profiles(self) -> None:
        raw = "\n".join([
            "Wired connection 1:802-3-ethernet:yes",
            "HomeWiFi-5G:802-11-wireless:yes",
            "OldGuest:wifi:no",
        ])
        profs = network_manager.parse_saved_wifi_profiles(raw)
        self.assertEqual(profs, [
            {"name": "HomeWiFi-5G", "autoconnect": True},
            {"name": "OldGuest", "autoconnect": False},
        ])

    def test_dual_nic_orange_pi_5_plus_detection_and_nm_selection(self) -> None:
        """香橙派 5 Plus 双 2.5G 口（enP4p65s0 / enP3p49s0）：eth0 不存在时优先匹配实际插线口，且检出 unmanaged。"""
        with tempfile.TemporaryDirectory() as tmp:
            sys_net = Path(tmp)
            # 构造 lo、无线 wlan0（应跳过）、未插线 enP3p49s0、已插线 enP4p65s0
            (sys_net / "lo").mkdir()
            w = sys_net / "wlan0"
            (w / "device").mkdir(parents=True)
            (w / "wireless").mkdir()
            (w / "type").write_text("1\n", encoding="utf-8")

            nic1 = sys_net / "enP3p49s0"
            (nic1 / "device").mkdir(parents=True)
            (nic1 / "type").write_text("1\n", encoding="utf-8")
            (nic1 / "carrier").write_text("0\n", encoding="utf-8")
            (nic1 / "operstate").write_text("down\n", encoding="utf-8")

            nic2 = sys_net / "enP4p65s0"
            (nic2 / "device").mkdir(parents=True)
            (nic2 / "type").write_text("1\n", encoding="utf-8")
            (nic2 / "carrier").write_text("1\n", encoding="utf-8")
            (nic2 / "operstate").write_text("up\n", encoding="utf-8")

            eths = network_manager.discover_ethernet_interfaces(sys_net)
            self.assertEqual([e["name"] for e in eths], ["enP4p65s0", "enP3p49s0"])

            # 配置写 eth0 但板子是 enP4p65s0/enP3p49s0 -> 自动选中已插线的 enP4p65s0
            self.assertEqual(network_manager.select_ethernet_interface("eth0", sys_net=sys_net), "enP4p65s0")
            self.assertEqual(network_manager.select_ethernet_interface("auto", sys_net=sys_net), "enP4p65s0")
            # 显式指定存在的 enP3p49s0 -> 尊重用户显式配置
            self.assertEqual(network_manager.select_ethernet_interface("enP3p49s0", sys_net=sys_net), "enP3p49s0")

            # 双口 nmcli 匹配：只选已插线口 enP4p65s0 对应的连接，绝不误改未插线的 Wired connection 1
            nm_devs = "\n".join([
                "enP3p49s0:ethernet:unavailable:--",
                "enP4p65s0:ethernet:connected:Wired connection 2",
            ])
            nm_conns = "\n".join([
                "Wired connection 1:enP3p49s0:802-3-ethernet",
                "Wired connection 2:enP4p65s0:802-3-ethernet",
            ])
            cname, err = network_manager.select_ethernet_nm_connection(nm_conns, "enP4p65s0", nm_devs)
            self.assertEqual(cname, "Wired connection 2")
            self.assertEqual(err, "")

            # Netplan networkd 接管导致 unmanaged -> 明确报错提示切换 renderer
            nm_unmanaged = "enP4p65s0:ethernet:unmanaged:--\n"
            cname_u, err_u = network_manager.select_ethernet_nm_connection("", "enP4p65s0", nm_unmanaged)
            self.assertEqual(cname_u, "")
            self.assertIn("unmanaged", err_u)


    def test_no_cross_nic_fallback(self) -> None:
        nm = "eth0:ethernet:disconnected:--\neth1:ethernet:connected:Wired\n"
        for profiles in ("Wired:eth1:802-3-ethernet", "WiFi:eth0:802-11-wireless",
                         "A:eth0:ethernet\nB:eth0:ethernet"):
            ident, error = network_manager.select_ethernet_nm_connection(profiles, "eth0", nm)
            self.assertFalse(ident)
            self.assertTrue(error)
        with tempfile.TemporaryDirectory() as d:
            select = network_manager.select_ethernet_interface
            self.assertEqual(select("missing0", Path(d), nm), "missing0")
            self.assertEqual(select("auto", Path(d), nm), "eth1")

    def test_rollback_rejects_replaced_profile(self) -> None:
        with patch.object(network_manager.shutil, "which", return_value="/bin/nmcli"), \
                patch.object(network_manager, "_query_nm_dev_status", return_value="eth1:ethernet:connected:Wired"), \
                patch.object(network_manager, "run_cmd", return_value=(0, "new:eth1:ethernet", "")) as run, \
                redirect_stdout(io.StringIO()):
            rc = network_manager.main(["apply-eth", "--eth-iface", "eth1", "--mode", "dhcp",
                                       "--expected-uuid", "previous"])
        self.assertNotEqual(rc, 0)
        self.assertEqual(run.call_count, 1)
        self.assertIn("--active", run.call_args.args[0])

    def test_setup_fixed_uses_uuid_preserves_method_reports_failure(self) -> None:
        commands = []

        def fake(cmd, timeout):
            commands.append(cmd)
            if "--active" in cmd:
                return 0, "other:eth0:ethernet\nwanted:eth1:802-3-ethernet", ""
            if "modify" in cmd:
                return 1, "", "failed"
            return 0, "", ""

        output = io.StringIO()
        with patch.object(network_manager.shutil, "which", return_value="/bin/tool"), \
                patch.object(network_manager, "run_cmd", side_effect=fake), redirect_stdout(output):
            rc = network_manager.main(["setup-fixed", "--eth-iface", "eth1", "--hostname", "mtbox"])
        self.assertNotEqual(rc, 0)
        self.assertFalse(json.loads(output.getvalue())["fallback_wired_ip"])
        self.assertEqual(commands[-1][2:6], ["modify", "uuid", "wanted", "+ipv4.addresses"])
        self.assertNotIn("ipv4.method", commands[-1])


class DevServerWifiApiTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.srv = dev_server.create_server("127.0.0.1", 0, self.tmp.name, str(REPO_ROOT / "web" / "dist"))
        self.port = self.srv.server_address[1]
        self.thread = threading.Thread(target=self.srv.serve_forever, daemon=True)
        self.thread.start()
        self.base = f"http://127.0.0.1:{self.port}"

    def tearDown(self) -> None:
        self.srv.shutdown()
        self.srv.server_close()
        self.tmp.cleanup()

    def _req(self, method: str, path: str, body: dict | None = None) -> dict:
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = Request(self.base + path, data=data, headers={"Content-Type": "application/json"}, method=method)
        with urlopen(req, timeout=5) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def test_fixed_url_and_wifi_scan_connect_forget_no_pw_leak(self) -> None:
        st0 = self._req("GET", "/api/v1/network/wifi/status")
        self.assertEqual(st0["fixed_url"], "http://mtbox.local")
        self.assertEqual(st0["fallback_wired_ip"], "192.168.168.50")
        self.assertFalse(st0["wifi_connected"])

        scan = self._req("POST", "/api/v1/network/wifi/scan", {})
        self.assertGreaterEqual(len(scan["networks"]), 3)

        # 过短非空 WPA 密码应返回 400
        bad_req = Request(
            self.base + "/api/v1/network/wifi/connect",
            data=json.dumps({"ssid": "HomeWiFi-5G", "password": "123"}).encode("utf-8"),
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        with self.assertRaises(HTTPError) as ctx:
            urlopen(bad_req, timeout=5)
        self.assertEqual(ctx.exception.code, 400)

        secret_pw = "MySuperSecretWiFi999!"
        conn = self._req("POST", "/api/v1/network/wifi/connect", {"ssid": "HomeWiFi-5G", "password": secret_pw})
        self.assertTrue(conn["ok"])
        self.assertEqual(conn["fixed_url"], "http://mtbox.local")

        st1 = self._req("GET", "/api/v1/network/wifi/status")
        self.assertTrue(st1["wifi_connected"])
        self.assertEqual(st1["wifi_ssid"], "HomeWiFi-5G")
        self.assertTrue(any(p["name"] == "HomeWiFi-5G" and p["autoconnect"] for p in st1["saved_profiles"]))

        # 运行日志绝不能包含明文 Wi-Fi 密码
        logs = self._req("GET", "/api/v1/logs")
        all_log_text = json.dumps(logs, ensure_ascii=False)
        self.assertNotIn(secret_pw, all_log_text)

        fgt = self._req("POST", "/api/v1/network/wifi/forget", {"name": "HomeWiFi-5G"})
        self.assertTrue(fgt["ok"])
        st2 = self._req("GET", "/api/v1/network/wifi/status")
        self.assertFalse(st2["wifi_connected"])
        self.assertEqual(st2["saved_profiles"], [])


if __name__ == "__main__":
    unittest.main()

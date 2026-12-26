#!/usr/bin/env python3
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

"""Mt血手算力盒子系统 板端固定访问地址（mDNS + 直连备用 IP）与 Wi-Fi 配网管理脚本。

设计目标：
1. 客户插网线即可通过固定域名 `http://mtbox.local` 访问（不依赖路由器网段，切 Wi-Fi 后域名不变），
   同时为电脑直连网口保留备用静态别名 IP（默认 192.168.168.50/24）。
2. 通过 NetworkManager (`nmcli`) 安全执行 Wi-Fi 扫描、连接（开机自动重连）与忘记网络：
   - 严禁 shell=True 拼接命令，防止 SSID/密码注入；
   - 严禁向日志或 stdout 输出明文 Wi-Fi 密码。
3. 纯 Python 3 标准库实现，供 Go `aiyolo-ctl` 在香橙派 5 Plus 上调用。
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple


HOSTNAME_RE = re.compile(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
CIDR_RE = re.compile(r"^\d{1,3}(?:\.\d{1,3}){3}/\d{1,2}$")
IPV4_RE = re.compile(r"^\d{1,3}(?:\.\d{1,3}){3}$")


def run_cmd(cmd: List[str], timeout: int = 20) -> Tuple[int, str, str]:
    proc = subprocess.run(
        cmd,
        env={**os.environ, "LC_ALL": "C"},
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout,
        check=False,
    )
    return proc.returncode, proc.stdout, proc.stderr


def split_nmcli_escaped(line: str) -> List[str]:
    """解析 `nmcli -t` 的冒号分隔字段（正确处理 `\\:` 转义）。"""
    parts: List[str] = []
    buf: List[str] = []
    escaped = False
    for ch in line:
        if escaped:
            buf.append(ch)
            escaped = False
        elif ch == "\\":
            escaped = True
        elif ch == ":":
            parts.append("".join(buf))
            buf = []
        else:
            buf.append(ch)
    parts.append("".join(buf))
    return parts


def parse_wifi_scan_output(stdout: str) -> List[Dict[str, Any]]:
    """解析 `nmcli -t -f IN-USE,SSID,SIGNAL,SECURITY,FREQ dev wifi list` 并按 SSID 去重取最强信号。"""
    best_by_ssid: Dict[str, Dict[str, Any]] = {}
    for raw_line in stdout.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        fields = split_nmcli_escaped(line)
        if len(fields) < 5:
            continue
        in_use = fields[0].strip() == "*"
        ssid = fields[1].strip()
        if not ssid:
            continue  # 跳过隐藏空 SSID（前端支持手动输入）
        try:
            signal = max(0, min(100, int(fields[2].strip() or "0")))
        except ValueError:
            signal = 0
        security = fields[3].strip() or "OPEN"
        freq_raw = fields[4].strip()
        band = "5GHz" if freq_raw.startswith("5") or freq_raw.startswith("6") else "2.4GHz"
        item = {
            "ssid": ssid,
            "signal": signal,
            "security": security,
            "band": band,
            "connected": in_use,
        }
        prev = best_by_ssid.get(ssid)
        if prev is None or in_use or (not prev["connected"] and signal > prev["signal"]):
            best_by_ssid[ssid] = item

    return sorted(best_by_ssid.values(), key=lambda x: (not x["connected"], -int(x["signal"]), x["ssid"]))


def parse_saved_wifi_profiles(stdout: str) -> List[Dict[str, Any]]:
    """解析 `nmcli -t -f NAME,TYPE,AUTOCONNECT connection show` 中的已保存 Wi-Fi 配置。"""
    profiles: List[Dict[str, Any]] = []
    for raw_line in stdout.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        fields = split_nmcli_escaped(line)
        if len(fields) < 3:
            continue
        name, ctype, autoconn = fields[0].strip(), fields[1].strip(), fields[2].strip()
        if ctype in ("802-11-wireless", "wifi") and name:
            profiles.append({
                "name": name,
                "autoconnect": autoconn.lower() in ("yes", "true", "1"),
            })
    return profiles


def get_hostname_safe(fallback: str = "mtbox") -> str:
    try:
        rc, out, _ = run_cmd(["hostname"], timeout=3)
        if rc == 0 and out.strip():
            return out.strip()
    except Exception:
        pass
    return fallback


def get_iface_ipv4(iface: str) -> List[str]:
    if not shutil.which("ip"):
        return []
    rc, out, _ = run_cmd(["ip", "-4", "-o", "addr", "show", "dev", iface], timeout=5)
    if rc != 0:
        return []
    ips: List[str] = []
    for line in out.splitlines():
        m = re.search(r"inet\s+(\d+\.\d+\.\d+\.\d+/\d+)", line)
        if m:
            ips.append(m.group(1))
    return ips


def discover_ethernet_interfaces(sys_net: Path = Path("/sys/class/net")) -> List[Dict[str, Any]]:
    """探测本机物理有线以太网口（兼容香橙派 5 Plus 双 2.5G 口 enP4p65s0 / enP3p49s0 / eth0 / eth1）。"""
    found: List[Dict[str, Any]] = []
    if not sys_net.is_dir():
        return found
    for entry in sorted(sys_net.iterdir(), key=lambda p: p.name):
        name = entry.name
        if name == "lo":
            continue
        if (entry / "wireless").exists() or (entry / "phy80211").exists():
            continue
        if not (entry / "device").exists():
            continue
        # 仅保留标准以太网（ARPHRD_ETHER == 1）
        try:
            if (entry / "type").read_text(encoding="utf-8", errors="ignore").strip() != "1":
                continue
        except OSError:
            continue
        carrier = False
        try:
            carrier = (entry / "carrier").read_text(encoding="utf-8", errors="ignore").strip() == "1"
        except OSError:
            carrier = False
        operstate = "unknown"
        try:
            operstate = (entry / "operstate").read_text(encoding="utf-8", errors="ignore").strip().lower()
        except OSError:
            pass
        found.append({
            "name": name,
            "carrier": carrier,
            "operstate": operstate,
        })
    found.sort(key=lambda x: (not x["carrier"], x["operstate"] != "up", x["name"]))
    return found


def parse_nmcli_eth_devices(stdout: str) -> List[Dict[str, str]]:
    """解析 `nmcli -t -f DEVICE,TYPE,STATE,CONNECTION device status` 中的有线网口列表。"""
    devs: List[Dict[str, str]] = []
    for raw_line in stdout.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        fields = split_nmcli_escaped(line)
        if len(fields) < 3:
            continue
        dev, dtype, state = fields[0].strip(), fields[1].strip(), fields[2].strip()
        conn = fields[3].strip() if len(fields) >= 4 else ""
        if dtype == "ethernet" and dev:
            devs.append({"device": dev, "state": state.lower(), "connection": conn})
    return devs


def select_ethernet_interface(
    requested: str,
    sys_net: Path = Path("/sys/class/net"),
    nm_dev_stdout: str = "",
) -> str:
    """按实际插线与存在性解析目标有线网口：显式存在则尊重配置；auto 或 eth0 不存在时自动选择插线 2.5G 口。"""
    req = (requested or "").strip()
    sys_eths = discover_ethernet_interfaces(sys_net)
    sys_names = [d["name"] for d in sys_eths]
    nm_eths = parse_nmcli_eth_devices(nm_dev_stdout) if nm_dev_stdout else []
    nm_names = [d["device"] for d in nm_eths]

    if req and req.lower() != "auto":
        if req != "eth0" or req in sys_names or req in nm_names:
            return req

    # 优先选 NetworkManager 中已连接的物理网口（适配双 RTL8125 口任意插一个）
    for d in nm_eths:
        if d["state"] == "connected" and (not sys_names or d["device"] in sys_names):
            return d["device"]
    # 次选内核 carrier=1 且 operstate=up 的物理网口
    for d in sys_eths:
        if d["carrier"] or d["operstate"] == "up":
            return d["name"]
    if sys_eths:
        return sys_eths[0]["name"]
    if nm_eths:
        return nm_eths[0]["device"]
    return req if (req and req.lower() != "auto") else "eth0"


def select_ethernet_nm_connection(
    conn_show_stdout: str,
    target_iface: str,
    nm_dev_stdout: str = "",
) -> Tuple[str, str]:
    """只选择绑定该设备的有线连接，第一列可为测试用名称或实际下发用的 UUID。"""
    for d in parse_nmcli_eth_devices(nm_dev_stdout):
        if d["device"] == target_iface and d["state"] == "unmanaged":
            return "", (
                f"有线网卡 {target_iface} 当前处于 NetworkManager unmanaged 状态"
                "（可能由 Netplan/systemd-networkd 接管），请检查 Netplan renderer 设置"
            )
    matches = []
    for line in conn_show_stdout.splitlines():
        fields = split_nmcli_escaped(line.strip())
        if len(fields) == 3:
            ident, device, kind = fields
            if ident and device == target_iface and kind in ("802-3-ethernet", "ethernet"):
                matches.append(ident)
    if len(matches) != 1:
        return "", f"无法唯一确定 {target_iface} 对应的活动有线连接，请检查网线与 NetworkManager"
    return matches[0], ""


def active_wired_uuid(target: str, devices: str) -> Tuple[str, str]:
    # 连接名称可以重复，按 UUID 修改并限定激活网口，避免误改另一张网卡。
    rc, out, _ = run_cmd(["nmcli", "-t", "-f", "UUID,DEVICE,TYPE", "connection", "show", "--active"], timeout=8)
    return select_ethernet_nm_connection(out if rc == 0 else "", target, devices)


def detect_wifi_device() -> Optional[str]:
    if not shutil.which("nmcli"):
        return None
    rc, out, _ = run_cmd(["nmcli", "-t", "-f", "DEVICE,TYPE,STATE", "device", "status"], timeout=5)
    if rc != 0:
        return None
    for line in out.splitlines():
        fields = split_nmcli_escaped(line.strip())
        if len(fields) >= 2 and fields[1] == "wifi":
            return fields[0]
    return None


def _query_nm_dev_status() -> str:
    if not shutil.which("nmcli"):
        return ""
    rc, out, _ = run_cmd(["nmcli", "-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device", "status"], timeout=5)
    return out if rc == 0 else ""


def cmd_status(args: argparse.Namespace) -> int:
    hostname = args.hostname or get_hostname_safe("mtbox")
    fixed_url = f"http://{hostname}.local"
    has_nmcli = shutil.which("nmcli") is not None
    nm_dev_out = _query_nm_dev_status() if has_nmcli else ""
    eth_iface = select_ethernet_interface(args.eth_iface, nm_dev_stdout=nm_dev_out)
    eth_ips = get_iface_ipv4(eth_iface)
    eth_candidates = [d["name"] for d in discover_ethernet_interfaces()]
    nm_eth_unmanaged = any(
        d["device"] == eth_iface and d["state"] == "unmanaged"
        for d in parse_nmcli_eth_devices(nm_dev_out)
    )
    wifi_dev = detect_wifi_device() if has_nmcli else None
    wifi_connected = False
    wifi_ssid = ""
    wifi_signal = 0
    wifi_ips: List[str] = []
    saved_profiles: List[Dict[str, Any]] = []

    if has_nmcli:
        rc_p, out_p, _ = run_cmd(["nmcli", "-t", "-f", "NAME,TYPE,AUTOCONNECT", "connection", "show"], timeout=8)
        if rc_p == 0:
            saved_profiles = parse_saved_wifi_profiles(out_p)

    if wifi_dev:
        wifi_ips = get_iface_ipv4(wifi_dev)
        rc_w, out_w, _ = run_cmd(
            ["nmcli", "-t", "-f", "IN-USE,SSID,SIGNAL,SECURITY,FREQ", "dev", "wifi", "list", "--rescan", "no"],
            timeout=8,
        )
        if rc_w == 0:
            for item in parse_wifi_scan_output(out_w):
                if item["connected"]:
                    wifi_connected = True
                    wifi_ssid = item["ssid"]
                    wifi_signal = int(item["signal"])
                    break

    payload = {
        "simulated": False,
        "fixed_url": fixed_url,
        "alt_port_url": f"http://{hostname}.local:8080",
        "fallback_wired_ip": args.fallback_ip.split("/")[0],
        "hostname": hostname,
        "eth_iface": eth_iface,
        "eth_candidates": eth_candidates,
        "eth_ips": eth_ips,
        "nmcli_available": has_nmcli,
        "nm_eth_unmanaged": nm_eth_unmanaged,
        "wifi_hardware_present": wifi_dev is not None,
        "wifi_iface": wifi_dev or "",
        "wifi_connected": wifi_connected,
        "wifi_ssid": wifi_ssid,
        "wifi_signal": wifi_signal,
        "wifi_ips": wifi_ips,
        "saved_profiles": saved_profiles,
        "hardware_note": (
            f"已检测到无线网卡，可扫描并连接家中 Wi-Fi，连接成功后即可拔掉网线并继续使用 {fixed_url} 访问。"
            if wifi_dev
            else "未检测到无线网卡：香橙派 5 Plus 主板默认无板载 Wi-Fi 芯片，请先安装 M.2 E-Key Wi-Fi 模块（如 AP6275P / AX210）或 Linux 免驱 USB Wi-Fi 网卡。"
        ),
    }
    print(json.dumps(payload, ensure_ascii=False, indent=2))
    return 0


def cmd_scan(_: argparse.Namespace) -> int:
    if not shutil.which("nmcli"):
        print(json.dumps({"error": "系统未安装 NetworkManager (nmcli)，无法扫描 Wi-Fi"}, ensure_ascii=False))
        return 2
    wifi_dev = detect_wifi_device()
    if not wifi_dev:
        print(json.dumps({"error": "未检测到无线网卡（香橙派 5 Plus 需加装 M.2 或 USB Wi-Fi 模块）"}, ensure_ascii=False))
        return 3
    rc, out, err = run_cmd(
        ["nmcli", "-t", "-f", "IN-USE,SSID,SIGNAL,SECURITY,FREQ", "dev", "wifi", "list", "--rescan", "yes"],
        timeout=20,
    )
    if rc != 0:
        print(json.dumps({"error": f"扫描 Wi-Fi 失败: {err.strip() or out.strip()}"}, ensure_ascii=False))
        return 4
    networks = parse_wifi_scan_output(out)
    print(json.dumps({"simulated": False, "wifi_iface": wifi_dev, "networks": networks}, ensure_ascii=False, indent=2))
    return 0


def cmd_connect(args: argparse.Namespace) -> int:
    ssid = args.ssid.strip()
    if not ssid or len(ssid) > 64:
        print(json.dumps({"error": "Wi-Fi 名称 (SSID) 不能为空且不超过 64 字符"}, ensure_ascii=False))
        return 2
    if not shutil.which("nmcli"):
        print(json.dumps({"error": "系统未安装 NetworkManager (nmcli)"}, ensure_ascii=False))
        return 2
    wifi_dev = detect_wifi_device()
    if not wifi_dev:
        print(json.dumps({"error": "未检测到无线网卡（请确认已安装 M.2 或 USB Wi-Fi 模块）"}, ensure_ascii=False))
        return 3

    password = args.password
    if password == "-":
        password = sys.stdin.read().rstrip("\r\n")

    # 避免密码出现在 /proc/<pid>/cmdline：使用 0600 临时 passwd-file 后立即删除
    passwd_file = ""
    try:
        # 先创建或复用目标 Wi-Fi profile，再通过 passwd-file 安全激活
        rc_ex, _, _ = run_cmd(["nmcli", "connection", "show", "id", ssid], timeout=8)
        if rc_ex != 0:
            add_cmd = [
                "nmcli", "connection", "add",
                "type", "wifi",
                "ifname", wifi_dev,
                "con-name", ssid,
                "ssid", ssid,
                "autoconnect", "yes",
            ]
            if args.hidden:
                add_cmd.extend(["wifi.hidden", "yes"])
            if password:
                add_cmd.extend(["wifi-sec.key-mgmt", "wpa-psk"])
            rc_a, out_a, err_a = run_cmd(add_cmd, timeout=15)
            if rc_a != 0:
                print(json.dumps({"error": f"创建 Wi-Fi 配置失败: {err_a.strip() or out_a.strip()}"}, ensure_ascii=False))
                return 5
        else:
            mod_cmd = ["nmcli", "connection", "modify", "id", ssid, "connection.autoconnect", "yes"]
            if args.hidden:
                mod_cmd.extend(["802-11-wireless.hidden", "yes"])
            if password:
                mod_cmd.extend(["wifi-sec.key-mgmt", "wpa-psk"])
            run_cmd(mod_cmd, timeout=10)

        up_cmd = ["nmcli", "--wait", "25", "connection", "up", "id", ssid]
        if password:
            fd, passwd_file = tempfile.mkstemp(prefix="aiyolo_psk_", suffix=".nm")
            try:
                if os.name != "nt":
                    os.fchmod(fd, 0o600)
                with os.fdopen(fd, "w", encoding="utf-8") as pf:
                    pf.write(f"802-11-wireless-security.psk:{password}\n")
            except Exception:
                try:
                    os.close(fd)
                except OSError:
                    pass
                raise
            up_cmd.extend(["passwd-file", passwd_file])

        rc, out, err = run_cmd(up_cmd, timeout=30)
    finally:
        if passwd_file and os.path.exists(passwd_file):
            try:
                os.unlink(passwd_file)
            except OSError:
                pass

    if rc != 0:
        # 绝不在错误信息中回显明文密码
        msg = (err.strip() or out.strip() or "连接超时或密码错误").replace(password, "[REDACTED]") if password else (err.strip() or out.strip())
        print(json.dumps({"error": f"连接 Wi-Fi '{ssid}' 失败: {msg}"}, ensure_ascii=False))
        return 5

    wifi_ips = get_iface_ipv4(wifi_dev)
    hostname = get_hostname_safe("mtbox")
    print(json.dumps({
        "ok": True,
        "simulated": False,
        "ssid": ssid,
        "wifi_iface": wifi_dev,
        "wifi_ips": wifi_ips,
        "fixed_url": f"http://{hostname}.local",
        "message": f"已连接 Wi-Fi「{ssid}」并开启开机自动重连，拔掉网线后可继续访问 http://{hostname}.local",
    }, ensure_ascii=False, indent=2))
    return 0


def cmd_forget(args: argparse.Namespace) -> int:
    name = args.name.strip()
    if not name:
        print(json.dumps({"error": "请指定要删除的 Wi-Fi 配置名"}, ensure_ascii=False))
        return 2
    if not shutil.which("nmcli"):
        print(json.dumps({"error": "系统未安装 NetworkManager (nmcli)"}, ensure_ascii=False))
        return 2
    rc, out, err = run_cmd(["nmcli", "connection", "delete", "id", name], timeout=10)
    if rc != 0:
        print(json.dumps({"error": f"忘记网络失败: {err.strip() or out.strip()}"}, ensure_ascii=False))
        return 4
    print(json.dumps({"ok": True, "deleted": name}, ensure_ascii=False))
    return 0


def cmd_setup_fixed(args: argparse.Namespace) -> int:
    """配置固定 mDNS 主机名 (http://<hostname>.local) + 有线口备用直连别名 IP（保留路由器 DHCP）。"""
    hostname = args.hostname.strip()
    if not HOSTNAME_RE.match(hostname):
        print(json.dumps({"error": f"主机名不合法: {hostname}"}, ensure_ascii=False))
        return 2
    fallback_cidr = args.fallback_ip.strip()
    if fallback_cidr and not CIDR_RE.match(fallback_cidr):
        print(json.dumps({"error": f"备用直连 CIDR 不合法: {fallback_cidr}"}, ensure_ascii=False))
        return 2

    actions: List[str] = []
    errors: List[str] = []
    if shutil.which("hostnamectl") and run_cmd(["hostnamectl", "set-hostname", hostname], timeout=10)[0] == 0:
        actions.append(f"hostname={hostname}")
    else:
        errors.append("设置主机名失败")
    if shutil.which("systemctl") and run_cmd(["systemctl", "enable", "--now", "avahi-daemon"], timeout=15)[0] == 0:
        actions.append("avahi-daemon=enabled")
    else:
        errors.append("启用 avahi-daemon 失败")

    nm_dev_out = _query_nm_dev_status()
    target_eth = select_ethernet_interface(args.eth_iface, nm_dev_stdout=nm_dev_out)
    alias_ip = ""
    if fallback_cidr:
        if not shutil.which("nmcli"):
            errors.append("未安装 NetworkManager (nmcli)")
        else:
            uuid, err = active_wired_uuid(target_eth, nm_dev_out)
            if err:
                errors.append(err)
            else:
                # 只追加备用地址，保留用户已有静态地址、网关或 DHCP 模式。
                mod = ["nmcli", "connection", "modify", "uuid", uuid, "+ipv4.addresses", fallback_cidr]
                if run_cmd(mod, timeout=10)[0] != 0:
                    errors.append(f"{target_eth} 添加备用地址失败")
                elif run_cmd(["nmcli", "connection", "up", "uuid", uuid, "ifname", target_eth], timeout=15)[0] != 0:
                    errors.append(f"{target_eth} 激活备用地址失败")
                else:
                    alias_ip = fallback_cidr.split("/")[0]
                    actions.append(f"eth_fallback_alias={fallback_cidr} ({target_eth})")
    print(json.dumps({
        "ok": not errors,
        "error": "，".join(errors),
        "fixed_url": f"http://{hostname}.local",
        "eth_iface": target_eth,
        "fallback_wired_ip": alias_ip,
        "actions": actions,
    }, ensure_ascii=False, indent=2))
    return 3 if errors else 0


def cmd_apply_eth(args: argparse.Namespace) -> int:
    """下发有线网卡 DHCP / 静态 IP 与主机名变更（配合控制面 60s 失联自动回滚）。"""
    mode = args.mode.strip().lower()
    if mode not in ("dhcp", "static"):
        print(json.dumps({"error": f"不支持的网络模式: {mode}"}, ensure_ascii=False))
        return 2
    hostname = args.hostname.strip()
    if hostname and not HOSTNAME_RE.match(hostname):
        print(json.dumps({"error": f"主机名不合法: {hostname}"}, ensure_ascii=False))
        return 2
    if mode == "static":
        if not args.static_ip or not CIDR_RE.match(args.static_ip.strip()):
            print(json.dumps({"error": f"静态 IP CIDR 格式不合法: {args.static_ip}"}, ensure_ascii=False))
            return 2
        if args.gateway and not IPV4_RE.match(args.gateway.strip()):
            print(json.dumps({"error": f"网关 IPv4 格式不合法: {args.gateway}"}, ensure_ascii=False))
            return 2

    if not shutil.which("nmcli"):
        print(json.dumps({"error": "系统未安装 NetworkManager (nmcli)，无法下发有线网络配置"}, ensure_ascii=False))
        return 2

    nm_dev_out = _query_nm_dev_status()
    target_eth = select_ethernet_interface(args.eth_iface, nm_dev_stdout=nm_dev_out)
    conn_name, conn_err = active_wired_uuid(target_eth, nm_dev_out)
    if args.expected_uuid and (target_eth != args.eth_iface or conn_name != args.expected_uuid):
        print(json.dumps({"error": "回滚时网口或活动连接已变更，已停止操作以免误改其他连接"}, ensure_ascii=False))
        return 3
    if not conn_name:
        print(json.dumps({"error": conn_err or f"未找到有线网卡 {target_eth} 对应的 NetworkManager 连接"}, ensure_ascii=False))
        return 3

    if mode == "dhcp":
        mod = ["nmcli", "connection", "modify", "uuid", conn_name, "ipv4.method", "auto", "ipv4.addresses", "", "ipv4.gateway", "", "ipv4.dns", ""]
    else:
        mod = ["nmcli", "connection", "modify", "uuid", conn_name, "ipv4.method", "manual", "ipv4.addresses", args.static_ip.strip()]
        if args.gateway.strip():
            mod.extend(["ipv4.gateway", args.gateway.strip()])
        if args.dns.strip():
            mod.extend(["ipv4.dns", args.dns.strip().replace(",", " ")])

    rc_m, out_m, err_m = run_cmd(mod, timeout=10)
    if rc_m != 0:
        print(json.dumps({"error": f"修改有线配置失败: {err_m.strip() or out_m.strip()}"}, ensure_ascii=False))
        return 4
    rc_u, out_u, err_u = run_cmd(["nmcli", "connection", "up", "uuid", conn_name, "ifname", target_eth], timeout=15)
    if rc_u != 0:
        print(json.dumps({"error": f"激活有线配置失败: {err_u.strip() or out_u.strip()}"}, ensure_ascii=False))
        return 4
    if hostname and shutil.which("hostnamectl"):
        run_cmd(["hostnamectl", "set-hostname", hostname], timeout=8)

    print(json.dumps({
        "ok": True,
        "eth_iface": target_eth,
        "connection": conn_name,
        "mode": mode,
        "hostname": hostname or get_hostname_safe("mtbox"),
    }, ensure_ascii=False, indent=2))
    return 0


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Mt血手算力盒子系统 板端固定网址与 Wi-Fi 配网管理脚本")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_st = sub.add_parser("status", help="查询固定访问地址、有线与 Wi-Fi 状态")
    p_st.add_argument("--hostname", default="")
    p_st.add_argument("--eth-iface", default="auto")
    p_st.add_argument("--fallback-ip", default="192.168.168.50/24")

    sub.add_parser("wifi-scan", help="扫描周围 Wi-Fi 热点")

    p_conn = sub.add_parser("wifi-connect", help="连接指定 Wi-Fi 并设为开机自动重连")
    p_conn.add_argument("--ssid", required=True)
    p_conn.add_argument("--password", default="", help="传 '-' 可从 stdin 安全读取密码避免进程参数暴露")
    p_conn.add_argument("--hidden", action="store_true")

    p_fgt = sub.add_parser("wifi-forget", help="忘记已保存的 Wi-Fi 配置")
    p_fgt.add_argument("--name", required=True)

    p_fix = sub.add_parser("setup-fixed", help="配置固定 mDNS 网址与有线口直连备用 IP")
    p_fix.add_argument("--hostname", default="mtbox")
    p_fix.add_argument("--eth-iface", default="auto")
    p_fix.add_argument("--fallback-ip", default="192.168.168.50/24")

    p_eth = sub.add_parser("apply-eth", help="应用有线网卡 DHCP / 静态 IP 与主机名设置")
    p_eth.add_argument("--eth-iface", default="auto")
    p_eth.add_argument("--expected-uuid", default="", help="回滚仅允许操作本次实际下发的连接")
    p_eth.add_argument("--mode", required=True, choices=["dhcp", "static"])
    p_eth.add_argument("--static-ip", default="")
    p_eth.add_argument("--gateway", default="")
    p_eth.add_argument("--dns", default="")
    p_eth.add_argument("--hostname", default="")

    args = parser.parse_args(argv)
    if args.cmd == "status":
        return cmd_status(args)
    if args.cmd == "wifi-scan":
        return cmd_scan(args)
    if args.cmd == "wifi-connect":
        return cmd_connect(args)
    if args.cmd == "wifi-forget":
        return cmd_forget(args)
    if args.cmd == "apply-eth":
        return cmd_apply_eth(args)
    return cmd_setup_fixed(args)


if __name__ == "__main__":
    sys.exit(main())

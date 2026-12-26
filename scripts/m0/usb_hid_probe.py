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

"""AIyolo M0 通用 USB HID 描述符解析、f_hid 限制检查与脱敏对照报告工具。

隐私与安全约定：
- 绝不输出或落盘原始序列号（仅输出 `serial_present_*` 与 `serial_sha256_match`）。
- 绝不保存按键键值或鼠标移动轨迹。
- 严格区分 `board_live`、`host_probe` 与 `simulated_fixture`。
- 单纯“能移动”或 VID/PID 一致不能标记“该组合完整验证通过”。
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import sys
from dataclasses import dataclass, field, asdict
from datetime import datetime, timezone
from typing import Any, List, Optional, Tuple


@dataclass
class HidReportSummary:
    raw_len: int
    report_ids: List[int] = field(default_factory=list)
    usage_pages: List[str] = field(default_factory=list)
    collections: int = 0
    has_mouse_usage: bool = False
    has_keyboard_usage: bool = False
    has_vendor_page: bool = False
    input_bits_by_report_id: dict[str, int] = field(default_factory=dict)
    output_bits_by_report_id: dict[str, int] = field(default_factory=dict)
    feature_bits_by_report_id: dict[str, int] = field(default_factory=dict)
    max_input_bytes: int = 0
    parse_warnings: List[str] = field(default_factory=list)


def _read_signed(data: bytes) -> int:
    if not data:
        return 0
    return int.from_bytes(data, "little", signed=True)


def _read_unsigned(data: bytes) -> int:
    if not data:
        return 0
    return int.from_bytes(data, "little", signed=False)


def parse_hid_report_descriptor(desc: bytes) -> HidReportSummary:
    """按 USB HID 1.11 短项规则解析报告描述符。"""
    summary = HidReportSummary(raw_len=len(desc))
    i = 0
    report_size = 0
    report_count = 0
    current_report_id = 0
    current_usage_page = 0
    usage_pages_seen: set[int] = set()
    report_ids_seen: set[int] = set()
    in_bits: dict[int, int] = {}
    out_bits: dict[int, int] = {}
    feat_bits: dict[int, int] = {}

    while i < len(desc):
        prefix = desc[i]
        i += 1
        if prefix == 0xFE:
            # 长项（少见），按规范跳过
            if i + 2 > len(desc):
                summary.parse_warnings.append("长项头截断")
                break
            dlen = desc[i]
            i += 2 + dlen
            continue

        size_code = prefix & 0x03
        dlen = 4 if size_code == 3 else size_code
        item_type = (prefix >> 2) & 0x03
        item_tag = (prefix >> 4) & 0x0F
        if i + dlen > len(desc):
            summary.parse_warnings.append(f"描述符在偏移 {i - 1} 处截断")
            break
        data = desc[i : i + dlen]
        i += dlen

        if item_type == 1:  # Global
            if item_tag == 0x0:  # Usage Page
                current_usage_page = _read_unsigned(data)
                usage_pages_seen.add(current_usage_page)
                if current_usage_page >= 0xFF00:
                    summary.has_vendor_page = True
            elif item_tag == 0x7:  # Report Size
                report_size = _read_unsigned(data)
            elif item_tag == 0x8:  # Report ID
                current_report_id = _read_unsigned(data)
                report_ids_seen.add(current_report_id)
            elif item_tag == 0x9:  # Report Count
                report_count = _read_unsigned(data)
        elif item_type == 2:  # Local
            if item_tag == 0x0:  # Usage
                usage = _read_unsigned(data)
                if current_usage_page == 0x01 and usage == 0x02:
                    summary.has_mouse_usage = True
                if current_usage_page == 0x01 and usage == 0x06:
                    summary.has_keyboard_usage = True
        elif item_type == 0:  # Main
            bits = report_size * report_count
            if item_tag == 0xA:  # Collection
                summary.collections += 1
            elif item_tag == 0x8:  # Input
                in_bits[current_report_id] = in_bits.get(current_report_id, 0) + bits
            elif item_tag == 0x9:  # Output
                out_bits[current_report_id] = out_bits.get(current_report_id, 0) + bits
            elif item_tag == 0xB:  # Feature
                feat_bits[current_report_id] = feat_bits.get(current_report_id, 0) + bits

    summary.report_ids = sorted(report_ids_seen)
    summary.usage_pages = [f"0x{p:04X}" for p in sorted(usage_pages_seen)]
    has_rid = len(report_ids_seen) > 0
    max_bytes = 0
    for rid, bits in sorted(in_bits.items()):
        summary.input_bits_by_report_id[str(rid)] = bits
        total_bytes = (bits + 7) // 8 + (1 if has_rid else 0)
        if total_bytes > max_bytes:
            max_bytes = total_bytes
    for rid, bits in sorted(out_bits.items()):
        summary.output_bits_by_report_id[str(rid)] = bits
    for rid, bits in sorted(feat_bits.items()):
        summary.feature_bits_by_report_id[str(rid)] = bits
    summary.max_input_bytes = max_bytes
    return summary


def endpoint_interval_to_hz(speed: str, b_interval: int) -> float:
    """将 USB 中断端点 bInterval 换算为理论最大轮询频率（非物理实测回报率！）。"""
    if b_interval <= 0:
        return 0.0
    sp = speed.lower()
    if "high" in sp or "super" in sp:
        # USB 2.0 HS / 3.x: 2^(bInterval-1) * 125us
        exp = max(0, min(15, b_interval - 1))
        period_us = 125.0 * (2 ** exp)
        return round(1_000_000.0 / period_us, 2)
    # Full-Speed / Low-Speed: bInterval * 1ms
    return round(1000.0 / b_interval, 2)


def _redact_serial_compare(direct_serial: Optional[str], boxed_serial: Optional[str]) -> Tuple[bool, bool, Optional[bool]]:
    d_ok = bool(direct_serial)
    b_ok = bool(boxed_serial)
    if not d_ok and not b_ok:
        return False, False, None
    if d_ok != b_ok:
        return d_ok, b_ok, False
    h1 = hashlib.sha256(direct_serial.encode("utf-8")).hexdigest()  # type: ignore[union-attr]
    h2 = hashlib.sha256(boxed_serial.encode("utf-8")).hexdigest()  # type: ignore[union-attr]
    return True, True, h1 == h2


def audit_fhid_source(f_hid_c_path: str) -> List[str]:
    """可选：在具备内核源码时，检查 f_hid.c 的 GET_REPORT 与端点 bInterval 已知限制。"""
    findings: List[str] = []
    if not os.path.isfile(f_hid_c_path):
        return [f"未提供内核源码路径（{f_hid_c_path}），跳过静态源码核查。"]
    with open(f_hid_c_path, "r", encoding="utf-8", errors="replace") as f:
        src = f.read()
    # 检查 GET_REPORT 是否仍直接 zero-fill
    if re.search(r"HID_REQ_GET_REPORT[\s\S]{0,600}memset\([^)]*,\s*0\s*,", src):
        findings.append("检测到 f_hid.c 的 HID_REQ_GET_REPORT 分支存在 memset(..., 0, ...) 零填充风险，需实板验证原厂读回。")
    # 检查中断端点是否写死 bInterval
    intervals = re.findall(r"\.bInterval\s*=\s*([0-9]+)", src)
    if intervals:
        findings.append(f"检测到 f_hid.c 存在硬编码端点 .bInterval 值: {sorted(set(intervals))}，可能限制高回报率(4k/8kHz)或自定义轮询档位。")
    if not findings:
        findings.append("静态扫描未命中已知零填充或硬编码 bInterval 模式，仍需实板 USB 控制请求测试确认。")
    return findings


def compare_snapshots(direct: dict[str, Any], boxed: dict[str, Any], data_source: str = "simulated_fixture") -> dict[str, Any]:
    """对比同一台电脑、同一物理 USB 口的直插与过盒快照，输出脱敏报告。"""
    identity_diffs: List[str] = []
    for k in ("vid", "pid", "bcd_device", "manufacturer", "product", "speed"):
        dv = direct.get(k)
        bv = boxed.get(k)
        if dv != bv:
            identity_diffs.append(f"{k}: 直插={dv!r} 过盒={bv!r}")

    d_has_sn, b_has_sn, sn_match = _redact_serial_compare(direct.get("serial"), boxed.get("serial"))
    if sn_match is False:
        identity_diffs.append(f"serial_hash: 存在状态(直插={d_has_sn}, 过盒={b_has_sn}) 或哈希不一致（已脱敏，不输出原文）")

    # 接口与端点比对（重点关注 bInterval 和端点数量/方向/最大包长）
    d_eps = direct.get("endpoints", [])
    b_eps = boxed.get("endpoints", [])
    raw_diffs: List[str] = []
    if len(d_eps) != len(b_eps):
        raw_diffs.append(f"端点数量不一致: 直插={len(d_eps)} 过盒={len(b_eps)}")
    else:
        for idx, (de, be) in enumerate(zip(d_eps, b_eps)):
            for ek in ("address", "attributes", "max_packet_size", "b_interval"):
                if de.get(ek) != be.get(ek):
                    raw_diffs.append(f"端点[{idx}].{ek}: 直插={de.get(ek)} 过盒={be.get(ek)}")
            d_hz = endpoint_interval_to_hz(str(direct.get("speed", "")), int(de.get("b_interval", 0)))
            b_hz = endpoint_interval_to_hz(str(boxed.get("speed", "")), int(be.get("b_interval", 0)))
            if d_hz != b_hz:
                raw_diffs.append(f"端点[{idx}] 理论轮询间隔上限差异: 直插={d_hz}Hz 过盒={b_hz}Hz（非物理实测回报率）")

    # 报告描述符字节级对比
    d_desc_hex = str(direct.get("report_descriptor_hex", "")).replace(" ", "").lower()
    b_desc_hex = str(boxed.get("report_descriptor_hex", "")).replace(" ", "").lower()
    if d_desc_hex and b_desc_hex:
        if d_desc_hex != b_desc_hex:
            raw_diffs.append(f"HID 报告描述符字节不一致: 直插={len(d_desc_hex)//2}B 过盒={len(b_desc_hex)//2}B")
    elif not d_desc_hex or not b_desc_hex:
        raw_diffs.append("缺少直插或过盒 HID 报告描述符原文，暂未完成完整字节级对比")

    # 操作清单
    ops = boxed.get("operations", {})
    op_required = ("move", "left_click", "right_click", "middle_click", "side_buttons", "wheel", "drag", "chord", "hold_unplug")
    op_missing = [k for k in op_required if ops.get(k) is None]
    op_failed = [k for k in op_required if ops.get(k) is False]
    if op_failed:
        op_status, op_diffs = "有差异", [f"操作异常: {k}" for k in op_failed]
    elif op_missing:
        op_status, op_diffs = "未验证", [f"未记录操作项: {k}" for k in op_missing]
    else:
        op_status, op_diffs = "通过", []

    # 双向读写（GET_REPORT / SET_REPORT / 原厂软件读写回）
    bidir = boxed.get("bidir_rw", {})
    if bidir.get("not_applicable") is True:
        bidir_status, bidir_diffs, bidir_summary = "不适用", [], "设备无原厂配置软件或双向控制需求"
    elif not bidir:
        bidir_status, bidir_diffs, bidir_summary = "未验证", ["缺少 GET_REPORT / SET_REPORT 及原厂软件读写回记录"], "未验证"
    else:
        bd: List[str] = []
        if bidir.get("get_report_ok") is False:
            bd.append(f"GET_REPORT 失败/异常: {bidir.get('get_report_detail', '返回零填充或错误')}")
        if bidir.get("set_report_ok") is False:
            bd.append(f"SET_REPORT 失败/异常: {bidir.get('set_report_detail', '')}")
        if bidir.get("vendor_sw_detected") is False:
            bd.append("原厂软件未识别设备")
        if bidir.get("dpi_roundtrip_ok") is False:
            bd.append("原厂软件 DPI 读取→修改→读回→恢复 失败")
        if bd:
            bidir_status, bidir_diffs, bidir_summary = "有差异", bd, f"发现 {len(bd)} 项双向控制差异"
        elif all(bidir.get(k) is True for k in ("get_report_ok", "set_report_ok", "vendor_sw_detected", "dpi_roundtrip_ok")):
            bidir_status, bidir_diffs, bidir_summary = "通过", [], "GET/SET_REPORT 与原厂读写回通过"
        else:
            bidir_status, bidir_diffs, bidir_summary = "未验证", ["部分双向读写项尚未测试"], "部分未验证"

    # 时序（必须区分双端同步仪器测量与软件抓包间隔）
    timing = boxed.get("timing", {})
    if timing.get("hardware_sync_measured") is True:
        p95_ms = float(timing.get("added_latency_p95_ms", 999.0))
        if p95_ms <= 2.0:
            timing_status, timing_diffs, timing_summary = "通过", [], f"双端共同时基测得附加延迟 P95={p95_ms}ms"
        else:
            timing_status, timing_diffs, timing_summary = "有差异", [f"附加延迟 P95={p95_ms}ms 超过目标 2.0ms"], f"超限 {p95_ms}ms"
    else:
        timing_status = "未验证"
        timing_diffs = ["未使用双端共同时基测量硬件附加延迟（软件抓包间隔不可冒充物理回报率或延迟）"]
        timing_summary = "未验证"

    # 热插拔与恢复
    rec = boxed.get("recovery", {})
    if not rec:
        rec_status, rec_diffs, rec_summary = "未验证", ["缺少热插拔、换鼠标、主机休眠唤醒记录"], "未验证"
    else:
        rd: List[str] = []
        for k, label in (
            ("unplug_clears_buttons", "拔线未清空按键状态"),
            ("swap_re_enumerates", "换鼠标后仍残留旧身份"),
            ("sleep_wake_ok", "主机休眠唤醒后失联"),
        ):
            if rec.get(k) is False:
                rd.append(label)
        if rd:
            rec_status, rec_diffs, rec_summary = "有差异", rd, f"发现 {len(rd)} 项恢复异常"
        elif all(rec.get(k) is True for k in ("unplug_clears_buttons", "swap_re_enumerates", "sleep_wake_ok")):
            rec_status, rec_diffs, rec_summary = "通过", [], "热插拔、换设备与休眠唤醒均通过"
        else:
            rec_status, rec_diffs, rec_summary = "未验证", ["部分恢复场景未测"], "部分未验证"

    identity_status = "通过" if not identity_diffs else "有差异"
    raw_status = "通过" if not raw_diffs else ("未验证" if any("缺少" in d for d in raw_diffs) and len(raw_diffs) == 1 else "有差异")

    checks = {
        "identity": {"status": identity_status, "summary": "设备身份一致（序列号已脱敏）" if not identity_diffs else f"发现 {len(identity_diffs)} 项差异", "diffs": identity_diffs},
        "operations": {"status": op_status, "summary": "全部基础/复合操作通过" if op_status == "通过" else op_status, "diffs": op_diffs},
        "raw_report": {"status": raw_status, "summary": "描述符与端点一致" if raw_status == "通过" else f"发现 {len(raw_diffs)} 项差异或缺失", "diffs": raw_diffs},
        "bidir_rw": {"status": bidir_status, "summary": bidir_summary, "diffs": bidir_diffs},
        "timing": {"status": timing_status, "summary": timing_summary, "diffs": timing_diffs},
        "recovery": {"status": rec_status, "summary": rec_summary, "diffs": rec_diffs},
    }

    statuses = [c["status"] for c in checks.values()]
    if any(s == "有差异" for s in statuses):
        overall = "有差异"
    elif all(s in ("通过", "不适用") for s in statuses):
        overall = "该组合完整验证通过"
    elif checks["operations"]["status"] == "通过" and checks["identity"]["status"] == "通过":
        overall = "基础操作可用"
    else:
        overall = "未验证"

    return {
        "schema_version": "1.0",
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "data_source": data_source,
        "host_os": boxed.get("host_os", direct.get("host_os", "unknown")),
        "usb_port_label": boxed.get("usb_port_label", "未标注物理口"),
        "device_label": direct.get("device_label", "未知设备"),
        "firmware_version": direct.get("firmware_version", "未记录"),
        "connection_mode": direct.get("connection_mode", "wired"),
        "polling_tier_hz": int(direct.get("polling_tier_hz", 1000)),
        "serial_present_direct": d_has_sn,
        "serial_present_boxed": b_has_sn,
        "serial_sha256_match": sn_match,
        "checks": checks,
        "kernel_fhid_findings": boxed.get("kernel_fhid_findings", []),
        "overall_status": overall,
    }


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="AIyolo M0 USB HID 描述符解析与直插/过盒脱敏对照工具")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_parse = sub.add_parser("parse-desc", help="解析十六进制 HID Report Descriptor")
    p_parse.add_argument("--hex", required=True, help="HID 描述符 hex 字符串")

    p_cmp = sub.add_parser("compare", help="对照直插与过盒快照 JSON，输出脱敏报告")
    p_cmp.add_argument("--direct", required=True)
    p_cmp.add_argument("--boxed", required=True)
    p_cmp.add_argument("--source", choices=["board_live", "host_probe", "simulated_fixture"], default="host_probe")
    p_cmp.add_argument("--fhid-c", help="可选：Linux 内核 drivers/usb/gadget/function/f_hid.c 路径")
    p_cmp.add_argument("--output", help="输出报告 JSON 路径")

    args = parser.parse_args(argv)
    if args.cmd == "parse-desc":
        raw = bytes.fromhex(args.hex.replace(" ", "").replace(":", ""))
        print(json.dumps(asdict(parse_hid_report_descriptor(raw)), ensure_ascii=False, indent=2))
        return 0

    with open(args.direct, "r", encoding="utf-8") as f:
        direct = json.load(f)
    with open(args.boxed, "r", encoding="utf-8") as f:
        boxed = json.load(f)
    if args.fhid_c:
        boxed["kernel_fhid_findings"] = audit_fhid_source(args.fhid_c)
    report = compare_snapshots(direct, boxed, data_source=args.source)
    text = json.dumps(report, ensure_ascii=False, indent=2)
    if args.output:
        os.makedirs(os.path.dirname(os.path.abspath(args.output)), exist_ok=True)
        with open(args.output, "w", encoding="utf-8") as f:
            f.write(text + "\n")
    print(text)
    return 0


if __name__ == "__main__":
    sys.exit(main())

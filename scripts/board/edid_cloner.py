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

"""Mt血手算力盒子系统 HDMI OUT -> HDMI IN 1:1 真实显示器 EDID 绑定、版本管理与写后回读引擎。

严格设计契约（对应二审 E01–E05 / E08）：
1. 候选与已确认版本彻底隔离（E01）：
   - `candidates/candidate.bin` + `candidate_meta.json`：仅由只读采集（capture）、兼容裁剪或文件导入写入，绝不影响下次开机重载。
   - `revisions/<rev_id>/raw.bin` + `meta.json`：不可变已确认版本快照。
   - `active_binding.json`：仅在硬件写入 (`v4l2-ctl --set-edid=file=...,format=raw`) 与立即回读 (`v4l2-ctl --get-edid=pad=0,format=raw`) 逐字节 100% 一致后才原子替换。
   - 已绑定 A 后，只读预览 B 或写入 B 失败均保留 `active_binding.json` 指向 A；若写 B 失败导致硬件处于未知态，尝试恢复 A 并回读验证，无法证明硬件为 A 时明确返回 `hardware_verified_active=false` 以暂停采集。
2. 首次启动绑定资格严格受限（E02）：
   - 仅接受当前处于 `status == "connected"` 且连续两次读取字节完全一致的真实 HDMI OUT 连接器 + `exact` 模式（逐字节原样复制）。
   - 多台 HDMI OUT 同时可读且未显式指定 `--connector` 时明确报错并列出端口，不盲选。
   - 兼容裁剪（`safe_clamp`）、文件导入、模拟或测试不得授予 `first_boot_bound` 资格；无任何跳过硬件写入却写入生产已首绑状态的开关。
   - 首次绑定完成后重复调用 `provision-first-boot` 会被拒绝，换屏必须经显式 `apply --allow-write` 流程。
3. 完整格式校验与 RK3588 容量护栏（E04 / E08）：
   - 严格核对长度整除 128B、8 字节头、有效扩展块数（含首个 CTA 中的 HF-EEODB）及每一 128B 块校验和。
   - 按所选 HDMI RX 视频节点报告的块数限制写入。旧内核或能力未知时按两块保护，明确支持四块时允许 384/512 B 原样复刻。禁止试写探测、截断和静默裁剪。
4. 原厂备份与恢复回读（E05）：
   - 写入前备份原厂 HDMI IN EDID (`factory_backup.bin` + `factory_backup.json`) 必须通过完整 EDID 校验，拒绝保存空数据或垃圾字节，绝不覆盖已有有效原厂备份。
   - 恢复默认 (`restore`) 严禁以 `--clear-edid` 冒充恢复成功；必须从已校验的原厂备份写回并立即回读核对字节一致，同时置 `auto_rebind_paused=true` 防止主循环立刻自动重绑。

纯 Python 3 标准库实现（零外部依赖）。
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import re
import secrets
import shutil
import struct
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple


EDID_MAGIC = b"\x00\xff\xff\xff\xff\xff\xff\x00"
CONNECTOR_RE = re.compile(r"^card[0-9]+-HDMI-A-[0-9]+$")
CANDIDATE_ID_RE = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9._-]{3,79}$")
SHA256_RE = re.compile(r"^[0-9a-fA-F]{64}$")
VALID_MODES = ("exact", "safe_clamp")
VALID_PROFILES = ("1080p60", "1080p120")
DEFAULT_MAX_DRIVER_BLOCKS = 2  # RC9 stock rk_hdmirx, and fail-closed fallback.
MAX_EXACT_BLOCKS = 4
VIDEO_SYSFS = Path("/sys/class/video4linux")
LEGACY_V1_FILES = ("cloned_edid.bin", "captured_edid.bin", "state.json", "edid_state.json")


def encode_dtd(
    pixel_clock_khz: int,
    h_active: int,
    h_blank: int,
    h_sync_offset: int,
    h_sync_width: int,
    v_active: int,
    v_blank: int,
    v_sync_offset: int,
    v_sync_width: int,
    h_mm: int = 527,
    v_mm: int = 296,
    flags: int = 0x1E,
) -> bytes:
    """编码 18 字节标准 EDID Detailed Timing Descriptor (DTD)。"""
    pclk_10khz = max(1, pixel_clock_khz // 10)
    b = bytearray(18)
    struct.pack_into("<H", b, 0, pclk_10khz)
    b[2] = h_active & 0xFF
    b[3] = h_blank & 0xFF
    b[4] = (((h_active >> 8) & 0x0F) << 4) | ((h_blank >> 8) & 0x0F)
    b[5] = v_active & 0xFF
    b[6] = v_blank & 0xFF
    b[7] = (((v_active >> 8) & 0x0F) << 4) | ((v_blank >> 8) & 0x0F)
    b[8] = h_sync_offset & 0xFF
    b[9] = h_sync_width & 0xFF
    b[10] = ((v_sync_offset & 0x0F) << 4) | (v_sync_width & 0x0F)
    b[11] = (
        (((h_sync_offset >> 8) & 0x03) << 6)
        | (((h_sync_width >> 8) & 0x03) << 4)
        | (((v_sync_offset >> 4) & 0x03) << 2)
        | ((v_sync_width >> 4) & 0x03)
    )
    b[12] = h_mm & 0xFF
    b[13] = v_mm & 0xFF
    b[14] = (((h_mm >> 8) & 0x0F) << 4) | ((v_mm >> 8) & 0x0F)
    b[15] = 0
    b[16] = 0
    b[17] = flags & 0xFF
    return bytes(b)


DTD_1080P60 = encode_dtd(148500, 1920, 280, 88, 44, 1080, 45, 4, 5)
DTD_1080P120 = encode_dtd(297000, 1920, 280, 88, 44, 1080, 45, 4, 5)
DTD_720P60 = encode_dtd(74250, 1280, 370, 110, 40, 720, 30, 5, 5)


def compute_edid_checksum(block_127: bytes) -> int:
    if len(block_127) != 127:
        raise ValueError(f"EDID 块前缀必须为 127 字节，实际 {len(block_127)}")
    return (256 - (sum(block_127) % 256)) % 256


def finalize_edid_block(block: bytearray) -> bytes:
    if len(block) != 128:
        raise ValueError(f"EDID 块长度必须为 128 字节，实际 {len(block)}")
    block[127] = compute_edid_checksum(bytes(block[:127]))
    return bytes(block)


def _extension_count(raw: bytes) -> int:
    """Recognize the HDMI Forum extension count in the first CTA data block.

    An override can require more blocks, never excuse a missing base-declared
    block. In particular, do not accept just the first 256 B of a long EDID.
    """
    declared = raw[126]
    if (declared == 1 and len(raw) >= 256 and raw[128] == 0x02 and raw[129] >= 3
            and 7 <= raw[130] <= 127 and raw[132:134] == b"\xe2\x78"):
        return max(declared, raw[134])
    return declared


def verify_edid_checksums(raw: bytes) -> Tuple[bool, List[str]]:
    """严格核验长度、头、扩展块数量（含 HF-EEODB）及逐块校验和。"""
    errs: List[str] = []
    if len(raw) < 128 or len(raw) % 128 != 0:
        errs.append(f"EDID 字节长度必须为 128 的整数倍且 >= 128，当前为 {len(raw)}")
        return False, errs
    if raw[:8] != EDID_MAGIC:
        errs.append("EDID 基础块魔数头不匹配（期望 00 FF FF FF FF FF FF 00）")
    blocks = len(raw) // 128
    declared_ext = _extension_count(raw)
    expected_blocks = 1 + declared_ext
    if blocks != expected_blocks:
        errs.append(
            f"EDID 扩展块数量不完整：声明 {declared_ext} 个扩展块（期望 {expected_blocks} 块 / {expected_blocks * 128} B），实际 {blocks} 块 / {len(raw)} B"
        )
    for idx in range(blocks):
        blk = raw[idx * 128 : (idx + 1) * 128]
        if sum(blk) % 256 != 0:
            errs.append(f"第 {idx} 块 EDID 校验和错误（sum % 256 = {sum(blk) % 256}）")
    return len(errs) == 0, errs


def decode_pnp_id(raw2: bytes) -> str:
    val = (raw2[0] << 8) | raw2[1]
    c1 = chr(((val >> 10) & 0x1F) + ord("A") - 1) if ((val >> 10) & 0x1F) else "?"
    c2 = chr(((val >> 5) & 0x1F) + ord("A") - 1) if ((val >> 5) & 0x1F) else "?"
    c3 = chr((val & 0x1F) + ord("A") - 1) if (val & 0x1F) else "?"
    return f"{c1}{c2}{c3}"


def encode_pnp_id(code: str) -> bytes:
    s = re.sub(r"[^A-Z]", "", code.upper())[:3].ljust(3, "A")
    val = ((ord(s[0]) - ord("A") + 1) << 10) | ((ord(s[1]) - ord("A") + 1) << 5) | (ord(s[2]) - ord("A") + 1)
    return bytes([(val >> 8) & 0xFF, val & 0xFF])


def encode_display_text_descriptor(tag: int, text: str) -> bytes:
    clean = "".join(ch if 0x20 <= ord(ch) <= 0x7E else " " for ch in (text or "").strip())[:13]
    payload = clean.encode("ascii")
    if len(payload) < 13:
        payload = payload + b"\n" + b" " * (12 - len(payload))
    return bytes([0x00, 0x00, 0x00, tag & 0xFF, 0x00]) + payload


def encode_range_limits_descriptor(min_v_hz: int, max_v_hz: int, min_h_khz: int, max_h_khz: int, max_pclk_mhz: int) -> bytes:
    pclk_10mhz = max(1, min(255, (max_pclk_mhz + 9) // 10))
    return bytes([
        0x00, 0x00, 0x00, 0xFD, 0x00,
        min_v_hz & 0xFF, max_v_hz & 0xFF,
        min_h_khz & 0xFF, max_h_khz & 0xFF,
        pclk_10mhz & 0xFF,
        0x00,
        0x0A, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20,
    ])


def _decode_dtd(d: bytes) -> Optional[Dict[str, Any]]:
    pclk_10khz = struct.unpack_from("<H", d, 0)[0]
    if pclk_10khz == 0:
        return None
    h_active = d[2] | ((d[4] & 0xF0) << 4)
    h_blank = d[3] | ((d[4] & 0x0F) << 8)
    v_active = d[5] | ((d[7] & 0xF0) << 4)
    v_blank = d[6] | ((d[7] & 0x0F) << 8)
    h_total = h_active + h_blank
    v_total = v_active + v_blank
    pclk_hz = pclk_10khz * 10000
    fps = round(pclk_hz / float(h_total * v_total), 2) if (h_total > 0 and v_total > 0) else 0.0
    interlaced = bool(d[17] & 0x80)
    return {
        "width": h_active,
        "height": v_active,
        "refresh_hz": fps,
        "pixel_clock_mhz": round(pclk_10khz / 100.0, 2),
        "interlaced": interlaced,
    }


def _decode_text_desc(d: bytes) -> str:
    raw = d[5:18]
    nl = raw.find(b"\n")
    if nl >= 0:
        raw = raw[:nl]
    return raw.decode("ascii", errors="ignore").strip()


def parse_edid(raw: bytes) -> Dict[str, Any]:
    """解析 128B/256B+ EDID 原始二进制，返回结构化身份与能力摘要。"""
    ok, errs = verify_edid_checksums(raw)
    if len(raw) < 128:
        return {"valid": False, "errors": errs, "byte_length": len(raw)}

    mfg = decode_pnp_id(raw[8:10])
    product_code = struct.unpack_from("<H", raw, 10)[0]
    serial_u32 = struct.unpack_from("<I", raw, 12)[0]
    mfg_week = int(raw[16])
    mfg_year = 1990 + int(raw[17])
    edid_ver = f"{raw[18]}.{raw[19]}"
    video_in = raw[20]
    is_digital = bool(video_in & 0x80)
    bpc_code = (video_in >> 4) & 0x07
    bpc_map = {0: None, 1: 6, 2: 8, 3: 10, 4: 12, 5: 14, 6: 16}
    color_bpc = bpc_map.get(bpc_code) if is_digital else None
    h_cm = int(raw[21])
    v_cm = int(raw[22])
    ext_count = int(raw[126])

    monitor_name = ""
    serial_text = ""
    dtds: List[Dict[str, Any]] = []
    range_limits: Optional[Dict[str, int]] = None

    for slot in range(4):
        d = raw[54 + slot * 18 : 72 + slot * 18]
        if d[0] == 0 and d[1] == 0:
            tag = d[3]
            if tag == 0xFC:
                monitor_name = _decode_text_desc(d)
            elif tag == 0xFF:
                serial_text = _decode_text_desc(d)
            elif tag == 0xFD:
                range_limits = {
                    "min_v_hz": int(d[5]),
                    "max_v_hz": int(d[6]),
                    "min_h_khz": int(d[7]),
                    "max_h_khz": int(d[8]),
                    "max_pclk_mhz": int(d[9]) * 10,
                }
        else:
            parsed_dtd = _decode_dtd(d)
            if parsed_dtd:
                dtds.append(parsed_dtd)

    cea_features: List[str] = []
    has_hdmi21_hf_vsdb = False
    has_hdr_metadata = False
    has_ycbcr420 = False
    has_deep_color = bool(color_bpc and color_bpc > 8)

    total_blocks = len(raw) // 128
    for bidx in range(1, total_blocks):
        blk = raw[bidx * 128 : (bidx + 1) * 128]
        if blk[0] != 0x02:
            continue
        dtd_start = int(blk[2])
        if 4 <= dtd_start <= 127:
            pos = 4
            while pos < dtd_start:
                hdr = blk[pos]
                tag_code = (hdr >> 5) & 0x07
                length = hdr & 0x1F
                payload = blk[pos + 1 : min(dtd_start, pos + 1 + length)]
                if tag_code == 3 and len(payload) >= 3:
                    oui = (payload[2] << 16) | (payload[1] << 8) | payload[0]
                    if oui == 0x000C03:
                        cea_features.append("HDMI_1.4_VSDB")
                        if len(payload) >= 6 and (payload[5] & 0x70):
                            has_deep_color = True
                            cea_features.append("HDMI_DEEP_COLOR")
                    elif oui == 0xC45DD8:
                        has_hdmi21_hf_vsdb = True
                        cea_features.append("HDMI_2.1_HF_VSDB(FRL/DSC/VRR)")
                elif tag_code == 7 and len(payload) >= 1:
                    ext_tag = payload[0]
                    if ext_tag == 0x06:
                        has_hdr_metadata = True
                        cea_features.append("HDR_STATIC_METADATA")
                    elif ext_tag in (0x0E, 0x0F):
                        has_ycbcr420 = True
                        cea_features.append("YCBCR420_HIGH_BW")
                pos += 1 + length
            dpos = dtd_start
            while dpos + 18 <= 127:
                parsed_dtd = _decode_dtd(blk[dpos : dpos + 18])
                if parsed_dtd:
                    dtds.append(parsed_dtd)
                dpos += 18

    return {
        "valid": ok,
        "errors": errs,
        "byte_length": len(raw),
        "block_count": total_blocks,
        "declared_extensions": ext_count,
        "effective_extensions": _extension_count(raw),
        "sha256": hashlib.sha256(raw).hexdigest(),
        "manufacturer_id": mfg,
        "product_code_hex": f"0x{product_code:04X}",
        "pnp_windows_id": f"MONITOR\\{mfg}{product_code:04X}",
        "serial_number_u32": serial_u32,
        "manufacture_week": mfg_week,
        "manufacture_year": mfg_year,
        "edid_version": edid_ver,
        "digital_input": is_digital,
        "color_depth_bpc": color_bpc,
        "size_cm": [h_cm, v_cm],
        "monitor_name": monitor_name or f"{mfg}-{product_code:04X}",
        "serial_text": serial_text,
        "range_limits": range_limits,
        "timings": dtds,
        "cea_features": sorted(set(cea_features)),
        "flags": {
            "has_hdmi21_hf_vsdb": has_hdmi21_hf_vsdb,
            "has_hdr_metadata": has_hdr_metadata,
            "has_ycbcr420": has_ycbcr420,
            "has_deep_color": has_deep_color,
        },
    }


def _build_safe_cea_block(profile: str) -> bytes:
    blk = bytearray(128)
    blk[0] = 0x02
    blk[1] = 0x03
    blk[3] = 0xF1
    data_blocks = bytearray()
    vics = [0x90, 0x04]
    if profile == "1080p120":
        vics = [0xBF, 0x10, 0x04]
    data_blocks.append((2 << 5) | len(vics))
    data_blocks.extend(vics)
    audio = bytes([0x09, 0x07, 0x01])
    data_blocks.append((1 << 5) | len(audio))
    data_blocks.extend(audio)
    max_tmds_5mhz = 60 if profile == "1080p120" else 33
    vsdb = bytes([0x03, 0x0C, 0x00, 0x10, 0x00, 0x00, max_tmds_5mhz])
    data_blocks.append((3 << 5) | len(vsdb))
    data_blocks.extend(vsdb)
    dtd_offset = 4 + len(data_blocks)
    blk[2] = dtd_offset
    blk[4:dtd_offset] = data_blocks
    primary = DTD_1080P120 if profile == "1080p120" else DTD_1080P60
    secondary = DTD_1080P60 if profile == "1080p120" else DTD_720P60
    blk[dtd_offset : dtd_offset + 18] = primary
    blk[dtd_offset + 18 : dtd_offset + 36] = secondary
    return finalize_edid_block(blk)


def build_exact_cloned_edid(raw_source: bytes, max_driver_blocks: int = DEFAULT_MAX_DRIVER_BLOCKS) -> Tuple[bytes, Dict[str, Any]]:
    """1:1 逐字节原样复刻源 EDID（零字节修改；仅校验完整性，不篡改不截断）。"""
    src_info = parse_edid(raw_source)
    if not src_info.get("valid"):
        raise ValueError("源 EDID 校验失败: " + "; ".join(src_info.get("errors", [])))

    cloned_bytes = bytes(raw_source)
    cloned_info = parse_edid(cloned_bytes)
    advisories: List[str] = []
    exceeds_driver_cap = src_info["block_count"] > max_driver_blocks
    if exceeds_driver_cap:
        advisories.append(
            f"源 EDID 共 {src_info['block_count']} 块 ({len(raw_source)} B)，超出当前 RK3588 rk_hdmirx 驱动上限 {max_driver_blocks} 块 ({max_driver_blocks * 128} B)，无法 1:1 完整写入（不会自动截断）"
        )
    flags = src_info["flags"]
    if flags.get("has_hdmi21_hf_vsdb") or flags.get("has_hdr_metadata") or flags.get("has_deep_color"):
        advisories.append(
            "源 EDID 含高带宽/10-bit/HDR 声明；1:1 完整写入后请在源电脑显示设置中选择香橙派 HDMI IN 可锁定的 8-bit 刷新率模式（如 1080p 60/120Hz）"
        )

    report = {
        "mode": "exact",
        "byte_exact_match": cloned_bytes == raw_source and cloned_info["sha256"] == src_info["sha256"],
        "deviated_from_exact": False,
        "exceeds_driver_capacity": exceeds_driver_cap,
        "max_driver_blocks": max_driver_blocks,
        "profile": "exact_passthrough",
        "blocks": src_info["block_count"],
        "source": src_info,
        "cloned": cloned_info,
        "stripped_features": [],
        "advisories": advisories,
    }
    return cloned_bytes, report


def build_safe_cloned_edid(
    raw_source: bytes,
    profile: str = "1080p60",
    blocks: int = 2,
) -> Tuple[bytes, Dict[str, Any]]:
    """兼容裁剪兜底模式（显式偏离 1:1，不可授予真实首绑资格）。"""
    if profile not in VALID_PROFILES:
        raise ValueError(f"不支持的裁剪规格 {profile}，仅支持 {VALID_PROFILES}")
    if blocks not in (1, 2):
        raise ValueError("EDID 块数仅支持 1（128B）或 2（256B CEA-861）")

    src_info = parse_edid(raw_source)
    if not src_info.get("valid"):
        raise ValueError("源 EDID 校验失败: " + "; ".join(src_info.get("errors", [])))

    stripped: List[str] = []
    src_flags = src_info["flags"]
    if src_flags.get("has_hdmi21_hf_vsdb"):
        stripped.append("已剔除 HDMI 2.1 HF-VSDB（FRL / DSC / VRR）")
    if src_flags.get("has_hdr_metadata"):
        stripped.append("已剔除 HDR 静态元数据扩展块")
    if src_flags.get("has_ycbcr420"):
        stripped.append("已剔除 YCbCr 4:2:0 超高带宽模式")
    if src_flags.get("has_deep_color"):
        stripped.append(f"已将色深从 {src_info.get('color_depth_bpc') or 'DeepColor'} 钳位为 8-bit")

    max_allowed_hz = 120.5 if profile == "1080p120" else 60.5
    max_allowed_pclk = 300.0 if profile == "1080p120" else 170.0
    for t in src_info.get("timings", []):
        if t["width"] > 1920 or t["height"] > 1080 or t["refresh_hz"] > max_allowed_hz or t["pixel_clock_mhz"] > max_allowed_pclk:
            stripped.append(f"已钳位超限时序 {t['width']}x{t['height']}@{t['refresh_hz']}Hz ({t['pixel_clock_mhz']}MHz)")

    base = bytearray(128)
    base[0:8] = EDID_MAGIC
    base[8:18] = raw_source[8:18]
    base[18] = 0x01
    base[19] = 0x04
    base[20] = 0xA5
    base[21:35] = raw_source[21:35]
    base[24] = (raw_source[24] & 0xE7) | 0x0A
    base[35:38] = bytes([0x21, 0x08, 0x00])
    base[38:54] = bytes([0xD1, 0xC0, 0x81, 0xC0]) + bytes([0x01, 0x01]) * 6

    primary_dtd = DTD_1080P120 if profile == "1080p120" else DTD_1080P60
    secondary_dtd = DTD_1080P60 if profile == "1080p120" else DTD_720P60
    base[54:72] = primary_dtd
    base[72:90] = secondary_dtd
    base[90:108] = encode_display_text_descriptor(0xFC, src_info["monitor_name"])
    if src_info.get("serial_text"):
        base[108:126] = encode_display_text_descriptor(0xFF, src_info["serial_text"])
    else:
        base[108:126] = (
            encode_range_limits_descriptor(48, 120, 30, 140, 300)
            if profile == "1080p120"
            else encode_range_limits_descriptor(48, 60, 30, 85, 170)
        )

    base[126] = 1 if blocks == 2 else 0
    out = finalize_edid_block(base)
    if blocks == 2:
        out += _build_safe_cea_block(profile)

    cloned_info = parse_edid(out)
    if not cloned_info.get("valid"):
        raise RuntimeError("生成的兼容裁剪 EDID 自检未通过: " + "; ".join(cloned_info.get("errors", [])))

    report = {
        "mode": "safe_clamp",
        "byte_exact_match": False,
        "deviated_from_exact": True,
        "exceeds_driver_capacity": False,
        "max_driver_blocks": DEFAULT_MAX_DRIVER_BLOCKS,
        "profile": profile,
        "blocks": blocks,
        "source": src_info,
        "cloned": cloned_info,
        "stripped_features": stripped,
        "advisories": ["注意：兼容裁剪模式已修改原始 EDID 字节，偏离 1:1 复刻，不可作为首次真实显示器绑定"],
    }
    return out, report


def build_synthetic_sample_monitor_edid(
    mfg: str = "AOC",
    product_code: int = 0x2702,
    monitor_name: str = "AOC Q27G3XMN",
    serial_text: str = "DEMO2026001",
    extra_blocks: int = 1,
) -> bytes:
    """生成指定块数（1=128B / 2=256B / 3=384B / 4=512B）的合成显示器 EDID，仅用于离线单测与模拟演示。"""
    ext_cnt = max(0, min(3, int(extra_blocks)))
    base = bytearray(128)
    base[0:8] = EDID_MAGIC
    base[8:10] = encode_pnp_id(mfg)
    struct.pack_into("<H", base, 10, product_code)
    struct.pack_into("<I", base, 12, 0x12345678)
    base[16] = 12
    base[17] = 35
    base[18] = 1
    base[19] = 4
    base[20] = 0xB5 if ext_cnt >= 1 else 0xA5
    base[21] = 60
    base[22] = 34
    base[23] = 120
    base[24] = 0x0A
    base[35:38] = bytes([0x21, 0x08, 0x00])
    base[38:54] = bytes([0x01, 0x01]) * 8
    base[54:72] = encode_dtd(594000, 3840, 560, 176, 88, 2160, 90, 8, 10) if ext_cnt >= 1 else DTD_1080P60
    base[72:90] = DTD_1080P60
    base[90:108] = encode_display_text_descriptor(0xFC, monitor_name)
    base[108:126] = encode_display_text_descriptor(0xFF, serial_text)
    base[126] = ext_cnt
    out = finalize_edid_block(base)

    for idx in range(ext_cnt):
        ext = bytearray(128)
        ext[0] = 0x02
        ext[1] = 0x03
        ext[3] = 0xF1
        blocks_data = bytearray()
        if idx == 0:
            vsdb14 = bytes([0x03, 0x0C, 0x00, 0x10, 0x00, 0x38, 0x3C])
            blocks_data.append((3 << 5) | len(vsdb14))
            blocks_data.extend(vsdb14)
            hf_vsdb = bytes([0xD8, 0x5D, 0xC4, 0x01, 0x78, 0x80, 0x30])
            blocks_data.append((3 << 5) | len(hf_vsdb))
            blocks_data.extend(hf_vsdb)
            hdr_blk = bytes([0x06, 0x0E, 0x01, 0x6E, 0x5A, 0x10])
            blocks_data.append((7 << 5) | len(hdr_blk))
            blocks_data.extend(hdr_blk)
        else:
            # 额外扩展块用于 384B / 512B 容量上限测试
            vdb = bytes([0x10, 0x04])
            blocks_data.append((2 << 5) | len(vdb))
            blocks_data.extend(vdb)
        off = 4 + len(blocks_data)
        ext[2] = off
        ext[4:off] = blocks_data
        ext[off : off + 18] = DTD_1080P60
        out += finalize_edid_block(ext)
    return out


def _write_json_atomic(path: Path, data: Dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f"{path.name}.{os.getpid()}.{secrets.token_hex(4)}.tmp")
    payload = (json.dumps(data, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
    with open(tmp, "wb") as f:
        f.write(payload)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def _write_bytes_atomic(path: Path, raw: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f"{path.name}.{os.getpid()}.{secrets.token_hex(4)}.tmp")
    with open(tmp, "wb") as f:
        f.write(raw)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def _read_json_strict(path: Path) -> Tuple[str, Optional[Dict[str, Any]], str]:
    """严格区分文件缺失 (missing)、损坏 (corrupt) 与有效 JSON 对象 (ok)（T01/T04）。"""
    if not path.exists() and not path.is_symlink():
        return "missing", None, ""
    if path.is_symlink() or not path.is_file():
        return "corrupt", None, f"{path.name} 非普通文件或为符号链接"
    try:
        raw = path.read_text(encoding="utf-8")
    except OSError as exc:
        return "corrupt", None, f"读取 {path.name} 失败: {exc}"
    if not raw.strip():
        return "corrupt", None, f"{path.name} 内容为空"
    try:
        parsed = json.loads(raw)
    except Exception as exc:
        return "corrupt", None, f"解析 {path.name} JSON 失败: {exc}"
    if not isinstance(parsed, dict):
        return "corrupt", None, f"{path.name} 顶层必须为 JSON 对象"
    return "ok", parsed, ""


def _read_json_optional(path: Path) -> Optional[Dict[str, Any]]:
    st, data, _ = _read_json_strict(path)
    return data if st == "ok" else None


def scan_drm_hdmi_outputs(drm_root: Path = Path("/sys/class/drm")) -> List[Dict[str, Any]]:
    """只读扫描 Linux DRM HDMI OUT 连接器：严格区分 connected 与 disconnected（E02）。"""
    found: List[Dict[str, Any]] = []
    if not drm_root.is_dir():
        return found
    for entry in sorted(drm_root.iterdir()):
        name = entry.name
        if not CONNECTOR_RE.match(name):
            continue
        status_file = entry / "status"
        edid_file = entry / "edid"
        status_txt = "unknown"
        if status_file.is_file():
            try:
                status_txt = status_file.read_text(encoding="utf-8", errors="ignore").strip().lower()
            except OSError:
                pass
        connected = status_txt == "connected"
        raw = b""
        stable = False
        if edid_file.is_file():
            try:
                raw1 = edid_file.read_bytes()
                raw2 = edid_file.read_bytes()
                if raw1 == raw2 and len(raw1) >= 128:
                    raw = raw1
                    stable = True
                elif len(raw1) >= 128:
                    raw = raw1
            except OSError:
                pass
        parsed = parse_edid(raw) if len(raw) >= 128 else None
        valid_edid = bool(parsed and parsed.get("valid"))
        found.append({
            "connector": name,
            "status": status_txt,
            "connected": connected,
            "stable_read": stable,
            "edid_present": len(raw) >= 128,
            "edid_valid": valid_edid,
            "eligible_for_first_boot": bool(connected and stable and valid_edid),
            "edid_bytes": len(raw),
            "edid_blocks": len(raw) // 128 if len(raw) >= 128 and len(raw) % 128 == 0 else 0,
            "monitor_name": parsed["monitor_name"] if valid_edid else "",
            "manufacturer_id": parsed["manufacturer_id"] if valid_edid else "",
            "product_code_hex": parsed["product_code_hex"] if valid_edid else "",
            "sha256": parsed["sha256"] if valid_edid else "",
        })
    return found


def select_real_hdmi_out_source(
    drm_root: Path,
    connector: str,
) -> Tuple[Optional[Dict[str, Any]], bytes, Optional[str], int]:
    """严格挑选当前已连接且稳定可读的真实 HDMI OUT 显示器（E02：拒绝 disconnected 与多屏盲猜）。"""
    outputs = scan_drm_hdmi_outputs(drm_root)
    if connector:
        if not CONNECTOR_RE.match(connector):
            return None, b"", f"非法 HDMI OUT 连接器名称: {connector}", 2
        chosen = next((o for o in outputs if o["connector"] == connector), None)
        if chosen is None:
            return None, b"", f"未找到指定 HDMI OUT 连接器: {connector}", 10
        if not chosen["connected"]:
            return None, b"", f"连接器 {connector} 当前状态为 {chosen['status']}（非 connected），拒绝读取可能残留的旧 EDID", 10
        if not chosen["stable_read"] or not chosen["edid_valid"]:
            return None, b"", f"连接器 {connector} 未能稳定读出完整有效的 EDID（请检查显示器连线）", 4
    else:
        eligible = [o for o in outputs if o["eligible_for_first_boot"]]
        if len(eligible) == 0:
            disconnected_with_bytes = [o["connector"] for o in outputs if not o["connected"] and o["edid_present"]]
            hint = f"（已忽略非 connected 状态残留字节端口: {', '.join(disconnected_with_bytes)}）" if disconnected_with_bytes else ""
            return None, b"", f"未在任何已连接 (connected) 的 HDMI OUT 检测到完整有效的真实显示器 EDID{hint}", 10
        if len(eligible) > 1:
            names = ", ".join(f"{o['connector']}({o['monitor_name']})" for o in eligible)
            return None, b"", f"检测到多台 HDMI OUT 显示器同时连接 [{names}]，请显式指定 --connector 避免误选", 11
        chosen = eligible[0]

    edid_path = drm_root / chosen["connector"] / "edid"
    try:
        raw1 = edid_path.read_bytes()
        raw2 = edid_path.read_bytes()
    except OSError as exc:
        return None, b"", f"读取 {edid_path} 失败: {exc}", 4
    if raw1 != raw2:
        return None, b"", f"连接器 {chosen['connector']} 两次读取 EDID 字节不稳定，请检查连线后重试", 4
    valid, errs = verify_edid_checksums(raw1)
    if not valid:
        return None, b"", f"连接器 {chosen['connector']} EDID 完整性校验失败: {'; '.join(errs)}", 4
    return chosen, raw1, None, 0


def discover_hdmirx_node(sys_v4l: Optional[Path] = None) -> Optional[str]:
    if sys_v4l is None:
        sys_v4l = VIDEO_SYSFS
    if not sys_v4l.is_dir():
        return None
    for node in sorted(sys_v4l.glob("video*")):
        name_f = node / "name"
        if not name_f.is_file():
            continue
        try:
            low = name_f.read_text(encoding="utf-8", errors="ignore").lower()
        except OSError:
            continue
        if "hdmirx" in low or "hdmi_rx" in low:
            return f"/dev/{node.name}"
    return None


def driver_capacity(node: Optional[str], limit: Optional[int] = None) -> Tuple[int, bool]:
    """Use the selected kernel node only. G_EDID counts installed, not supported, blocks.

    Only the kernel can grant four blocks. A CLI limit may reduce the ceiling
    for diagnostics but may never override a missing or malformed attribute.
    """
    blocks, reported = DEFAULT_MAX_DRIVER_BLOCKS, False
    if node and re.fullmatch(r"/dev/video[0-9]+", node):
        entry = VIDEO_SYSFS / Path(node).name
        try:
            name = (entry / "name").read_text(encoding="ascii").strip().lower()
            attr = entry / "edid_max_blocks"
            if ("hdmirx" in name or "hdmi_rx" in name) and not attr.is_symlink():
                raw = attr.read_bytes().strip()
                if raw in (b"2", b"4"):
                    blocks, reported = int(raw), True
        except (OSError, UnicodeError):
            pass
    if limit is not None:
        blocks = min(blocks, int(limit))
    return blocks, reported


def _capacity_failure(raw: bytes, max_blocks: int) -> Dict[str, Any]:
    return {
        "ok": False, "device_touched": False, "exceeds_driver_capacity": True,
        "max_driver_blocks": max_blocks, "readback_verified": False,
        "hardware_verified_active": False, "readback_sha256": "", "readback_bytes": 0,
        "error": (f"待写 EDID 为 {len(raw)} B ({len(raw) // 128} 块)，当前 HDMI IN 驱动上限 "
                  f"{max_blocks * 128} B ({max_blocks} 块)。已拒绝写入，未截断、未触发 HPD。"
                  + ("请使用支持四块 EDID 的内核和配套应用。" if len(raw) <= 512 and max_blocks < 4
                     else "请使用能够完整容纳该 EDID 的接收端。")),
    }


def _resolve_v4l2_ctl(v4l2_ctl_bin: str = "") -> Optional[str]:
    if v4l2_ctl_bin:
        return v4l2_ctl_bin if Path(v4l2_ctl_bin).exists() or shutil.which(v4l2_ctl_bin) else None
    return shutil.which("v4l2-ctl")


def _v4l2_get_edid(v4l2_bin: str, node: str, timeout: float = 6.0) -> Tuple[bool, bytes, str]:
    """统一使用单参数形式 --get-edid=pad=0,format=raw 读取 HDMI IN 当前 EDID（E08）。"""
    try:
        proc = subprocess.run(
            [v4l2_bin, "-d", node, "--get-edid=pad=0,format=raw"],
            capture_output=True,
            check=False,
            timeout=timeout,
        )
    except subprocess.TimeoutExpired:
        return False, b"", "v4l2-ctl --get-edid 读取超时"
    except OSError as exc:
        return False, b"", f"执行 v4l2-ctl 失败: {exc}"
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="ignore").strip() or f"returncode={proc.returncode}"
        return False, b"", err
    return True, proc.stdout, ""


def _v4l2_set_edid(v4l2_bin: str, node: str, edid_file: Path, expected: bytes,
                   rollback_bytes: int = 0, timeout: float = 6.0) -> Tuple[Optional[bool], str, int]:
    """None means no command was issued. Only an attempted SET may need rollback.

    The third field is the limiting capacity in blocks for a local size refusal.
    Check both the intended EDID and the previous one at the last possible point.
    """
    try:
        if edid_file.is_symlink() or edid_file.read_bytes() != expected:
            return None, "待写文件与已核验 EDID 不一致，未发出写入命令", 0
    except OSError as exc:
        return None, f"无法核对写入文件: {exc}", 0
    capacity, _ = driver_capacity(node)
    if not expected or len(expected) % 128:
        return None, "EDID 长度无效，未发出写入命令", 0
    if max(len(expected), rollback_bytes) > capacity * 128:
        return None, "驱动容量已变化，当前驱动无法完整写入或恢复 EDID，未发出写入命令", capacity
    try:
        proc = subprocess.run(
            [v4l2_bin, "-d", node, f"--set-edid=file={edid_file},format=raw"],
            capture_output=True,
            check=False,
            timeout=timeout,
        )
    except subprocess.TimeoutExpired:
        return False, "v4l2-ctl --set-edid 写入超时", 0
    except OSError as exc:
        return None, f"无法启动 v4l2-ctl: {exc}", 0
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="ignore").strip() or f"returncode={proc.returncode}"
        return False, err, 0
    return True, "", 0


def _has_revisions_history(state_dir: Path) -> bool:
    rev_root = state_dir / "revisions"
    if not rev_root.is_dir():
        return False
    try:
        return any(rev_root.iterdir())
    except OSError:
        return True


def _has_factory_backup_traces(state_dir: Path) -> bool:
    return (
        (state_dir / "factory_backup.bin").exists()
        or (state_dir / "factory_backup.bin").is_symlink()
        or (state_dir / "factory_backup.json").exists()
        or (state_dir / "factory_backup.json").is_symlink()
    )


def _has_legacy_v1_files(state_dir: Path) -> bool:
    return any((state_dir / name).exists() or (state_dir / name).is_symlink() for name in LEGACY_V1_FILES)


def _verify_binding_meta(state_dir: Path, meta: Dict[str, Any]) -> Tuple[Optional[bytes], Optional[str]]:
    rev_id = str(meta.get("revision_id", "") or "")
    want_sha = str(meta.get("sha256", "") or "")
    if not rev_id or not SHA256_RE.match(want_sha):
        return None, "已确认绑定元数据缺少有效的 revision_id 或 sha256"
    if "/" in rev_id or "\\" in rev_id or ".." in rev_id:
        return None, f"非法 revision_id: {rev_id}"
    rev_dir = state_dir / "revisions" / rev_id
    raw_path = rev_dir / "raw.bin"
    if raw_path.is_symlink() or not raw_path.is_file():
        return None, f"缺少已确认版本文件: revisions/{rev_id}/raw.bin"
    try:
        raw = raw_path.read_bytes()
    except OSError as exc:
        return None, f"读取已确认版本文件失败: {exc}"
    got_sha = hashlib.sha256(raw).hexdigest()
    if got_sha != want_sha.lower():
        return None, f"已确认版本文件摘要不匹配（期望 {want_sha[:12]}，实际 {got_sha[:12]}）"
    valid, errs = verify_edid_checksums(raw)
    if not valid:
        return None, f"已确认版本 EDID 校验失败: {'; '.join(errs)}"
    # exact 模式同时复核 source_raw.bin（若存在）防止来源被篡改
    if str(meta.get("clone_mode", "")) == "exact":
        src_path = rev_dir / "source_raw.bin"
        if src_path.is_symlink() or not src_path.is_file():
            return None, f"缺少已确认版本源文件: revisions/{rev_id}/source_raw.bin"
        src_raw = src_path.read_bytes()
        src_sha = str(meta.get("source_sha256", "") or "").lower()
        if src_raw != raw or (src_sha and hashlib.sha256(src_raw).hexdigest() != src_sha):
            return None, f"已确认版本 revisions/{rev_id} 源文件与目标字节不一致"
    return raw, None


def classify_edid_store(state_dir: Path) -> Dict[str, Any]:
    """严格区分空白设备、有效绑定、恢复后暂停、绑定损坏与旧版待迁移（T01）。

    仅在明确无任何历史提交痕迹且状态文件完整干净时返回 store_state='blank'；
    绝不把截断/损坏/丢失指针或丢失暂停标记的状态误判为空白设备。
    """
    bs_st, bs_data, bs_err = _read_json_strict(state_dir / "binding_state.json")
    ab_st, ab_data, ab_err = _read_json_strict(state_dir / "active_binding.json")
    rf_st, rf_data, rf_err = _read_json_strict(state_dir / "runtime_flags.json")

    rev_traces = _has_revisions_history(state_dir)
    fac_traces = _has_factory_backup_traces(state_dir)
    legacy_traces = _has_legacy_v1_files(state_dir)

    base: Dict[str, Any] = {
        "store_state": "corrupt_binding",
        "commit_generation": 0,
        "auto_rebind_paused": False,
        "active_binding": None,
        "active_raw": None,
        "factory_backup_sha256": "",
        "recovered_from_journal": False,
        "error": "",
    }

    if bs_st == "corrupt":
        base["error"] = f"统一状态文件损坏（{bs_err}），已暂停采集并禁止自动首绑"
        return base

    if bs_st == "ok" and bs_data is not None:
        st_name = str(bs_data.get("state", "") or "")
        gen_raw = bs_data.get("commit_generation", None)
        if st_name not in ("blank", "bound", "restored_paused") or not isinstance(gen_raw, int) or gen_raw < 0:
            base["error"] = "binding_state.json 缺少有效的 state 或 commit_generation，已暂停采集"
            return base
        fb_sha = str(bs_data.get("factory_backup_sha256", "") or "").lower()
        if fb_sha and not SHA256_RE.match(fb_sha):
            base["error"] = "binding_state.json 中 factory_backup_sha256 非法，已暂停采集"
            return base
        base["commit_generation"] = gen_raw
        base["factory_backup_sha256"] = fb_sha

        if st_name == "restored_paused":
            # 统一状态文件已原子证明处于恢复默认后暂停态，即使 runtime_flags.json 损坏或 active_binding.json 未及删除仍维持暂停！
            base["store_state"] = "restored_paused"
            base["auto_rebind_paused"] = True
            base["recovered_from_journal"] = bool(ab_st != "missing" or rf_st != "ok" or not (rf_data or {}).get("auto_rebind_paused"))
            return base

        if st_name == "bound":
            bmeta = bs_data.get("active_binding")
            if not isinstance(bmeta, dict):
                base["error"] = "binding_state.json 声明为 bound 但缺少 active_binding 记录"
                return base
            raw, verr = _verify_binding_meta(state_dir, bmeta)
            if verr or raw is None:
                base["active_binding"] = bmeta
                base["error"] = verr or "已确认绑定校验失败"
                return base
            qualifies = bool(
                bmeta.get("first_boot_bound")
                and bmeta.get("clone_mode") == "exact"
                and bmeta.get("source_kind") == "real_hdmi_out"
            )
            base["store_state"] = "bound" if qualifies else "bound_non_first_boot"
            base["active_binding"] = bmeta
            base["active_raw"] = raw
            base["auto_rebind_paused"] = False
            base["recovered_from_journal"] = bool(
                ab_st != "ok" or (ab_data or {}).get("revision_id") != bmeta.get("revision_id") or rf_st == "corrupt"
            )
            return base

        # st_name == "blank"
        if gen_raw != 0 or ab_st != "missing" or rev_traces or fac_traces or legacy_traces or rf_st == "corrupt":
            base["error"] = "binding_state.json 声明为空白但磁盘存在历史绑定、原厂备份或损坏文件，拒绝自动首绑"
            return base
        if rf_st == "ok" and rf_data and rf_data.get("auto_rebind_paused"):
            base["store_state"] = "restored_paused"
            base["auto_rebind_paused"] = True
            return base
        base["store_state"] = "blank"
        return base

    # bs_st == "missing": 兼容旧版 v2.0、捕获损坏指针/损坏标记、识别旧版 v1 待迁移或真正空白设备
    if rf_st == "corrupt":
        base["error"] = f"runtime_flags.json 损坏（{rf_err}），无法确认暂停状态，已禁止自动首绑"
        return base
    if ab_st == "corrupt":
        base["error"] = f"active_binding.json 损坏（{ab_err}），禁止当作空白设备自动绑定新屏"
        return base
    if rf_st == "ok" and rf_data and rf_data.get("auto_rebind_paused"):
        base["store_state"] = "restored_paused"
        base["auto_rebind_paused"] = True
        return base
    if ab_st == "ok" and ab_data is not None:
        raw, verr = _verify_binding_meta(state_dir, ab_data)
        if verr or raw is None:
            base["active_binding"] = ab_data
            base["error"] = verr or "active_binding.json 校验失败"
            return base
        qualifies = bool(
            ab_data.get("first_boot_bound")
            and ab_data.get("clone_mode") == "exact"
            and ab_data.get("source_kind") == "real_hdmi_out"
        )
        base["store_state"] = "bound" if qualifies else "bound_non_first_boot"
        base["commit_generation"] = 1
        base["active_binding"] = ab_data
        base["active_raw"] = raw
        return base

    # binding_state.json 与 active_binding.json 均不存在
    if rev_traces or fac_traces:
        base["error"] = "检测到历史版本目录或原厂备份文件但缺少有效绑定状态记录，已暂停采集并禁止当作空白设备自动首绑"
        return base
    if legacy_traces:
        base["store_state"] = "legacy_needs_migration"
        base["error"] = "检测到旧版 EDID 状态文件但缺乏完整来源与版本证明，已暂停采集，请人工确认后重新绑定"
        return base

    base["store_state"] = "blank"
    return base


def validate_factory_backup(state_dir: Path, store_info: Dict[str, Any]) -> Tuple[str, Optional[Dict[str, Any]], Optional[bytes], str]:
    """写入与恢复共用的严格原厂备份校验（T04）：
    返回值 status ∈ {'valid', 'missing_can_create', 'missing_forbidden', 'corrupt'}。
    已有绑定历史时绝不允许把当前 HDMI IN 内容重新认作原厂默认 EDID。
    """
    bak_bin = state_dir / "factory_backup.bin"
    bak_meta_p = state_dir / "factory_backup.json"
    bin_exists = bak_bin.exists() or bak_bin.is_symlink()
    meta_exists = bak_meta_p.exists() or bak_meta_p.is_symlink()

    if bin_exists != meta_exists:
        missing_name = "factory_backup.json" if bin_exists else "factory_backup.bin"
        return "corrupt", None, None, f"原厂默认 EDID 备份不完整（缺少 {missing_name}），禁止重建或覆盖原厂备份，请检查现场"

    if not bin_exists and not meta_exists:
        is_truly_blank = (
            store_info.get("store_state") == "blank"
            and int(store_info.get("commit_generation", 0) or 0) == 0
            and not str(store_info.get("factory_backup_sha256", "") or "")
            and not _has_revisions_history(state_dir)
            and not _has_legacy_v1_files(state_dir)
        )
        if is_truly_blank:
            return "missing_can_create", None, None, ""
        return (
            "missing_forbidden",
            None,
            None,
            "已有绑定历史或旧版痕迹但原厂备份丢失，严禁将当前 HDMI IN 中的显示器 EDID 重新认作原厂默认备份",
        )

    if bak_bin.is_symlink() or not bak_bin.is_file():
        return "corrupt", None, None, "factory_backup.bin 非普通文件或为符号链接，已中止操作"
    m_st, meta, m_err = _read_json_strict(bak_meta_p)
    if m_st != "ok" or meta is None:
        return "corrupt", None, None, f"原厂备份元数据损坏（{m_err}），已中止操作保护现场"
    want_sha = str(meta.get("sha256", "") or "").lower()
    want_len = meta.get("byte_length")
    if not SHA256_RE.match(want_sha) or not isinstance(want_len, int) or want_len < 128 or want_len % 128 != 0:
        return "corrupt", None, None, "factory_backup.json 缺少有效的 sha256 或 byte_length"
    try:
        raw = bak_bin.read_bytes()
    except OSError as exc:
        return "corrupt", None, None, f"读取 factory_backup.bin 失败: {exc}"
    valid, errs = verify_edid_checksums(raw)
    if not valid:
        return "corrupt", None, None, f"原厂备份 EDID 校验失败（{'; '.join(errs)}），已中止操作保护现场"
    got_sha = hashlib.sha256(raw).hexdigest()
    if got_sha != want_sha or len(raw) != want_len:
        return (
            "corrupt",
            None,
            None,
            f"原厂备份文件与元数据摘要或长度不匹配（期望 {want_len}B/{want_sha[:12]}，实际 {len(raw)}B/{got_sha[:12]}）",
        )
    recorded_fb_sha = str(store_info.get("factory_backup_sha256", "") or "").lower()
    if recorded_fb_sha and got_sha != recorded_fb_sha:
        return (
            "corrupt",
            None,
            None,
            f"原厂备份摘要与首次提交记录不一致（记录 {recorded_fb_sha[:12]}，磁盘 {got_sha[:12]}），已中止操作",
        )
    return "valid", meta, raw, ""


def ensure_valid_factory_backup(
    state_dir: Path,
    v4l2_bin: str,
    node: str,
    store_info: Dict[str, Any],
) -> Tuple[bool, str, Optional[Dict[str, Any]]]:
    """写入前校验或首次创建有效的 HDMI IN 原厂默认 EDID 备份（E05/T04）。"""
    status, meta, raw, err = validate_factory_backup(state_dir, store_info)
    if status == "valid" and meta is not None and raw is not None:
        return True, f"原厂默认 EDID 有效备份已校验 ({len(raw)} B / {meta['sha256'][:12]})", meta
    if status != "missing_can_create":
        return False, err, None

    ok, cur_raw, get_err = _v4l2_get_edid(v4l2_bin, node)
    if not ok:
        return False, f"读取 HDMI IN 原厂 EDID 失败: {get_err}", None
    valid, errs = verify_edid_checksums(cur_raw)
    if not valid:
        return False, f"HDMI IN 当前读出的原厂 EDID 无效（拒绝保存无效备份）: {'; '.join(errs)}", None

    sha = hashlib.sha256(cur_raw).hexdigest()
    info = {
        "sha256": sha,
        "byte_length": len(cur_raw),
        "block_count": len(cur_raw) // 128,
        "captured_from_node": node,
        "captured_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "parsed": parse_edid(cur_raw),
    }
    _write_bytes_atomic(state_dir / "factory_backup.bin", cur_raw)
    _write_json_atomic(state_dir / "factory_backup.json", info)
    return True, f"已完整备份并校验 HDMI IN 原厂默认 EDID ({len(cur_raw)} B / {sha[:12]})", info


def _load_active_binding(state_dir: Path) -> Tuple[Optional[Dict[str, Any]], Optional[bytes], Optional[str]]:
    """兼容包装器：返回已验证绑定记录、原始字节及错误说明。"""
    info = classify_edid_store(state_dir)
    if info["store_state"] in ("bound", "bound_non_first_boot"):
        return info["active_binding"], info["active_raw"], None
    if info["store_state"] in ("corrupt_binding", "legacy_needs_migration"):
        return info["active_binding"], None, info["error"] or info["store_state"]
    return None, None, None


def _commit_binding_state(
    state_dir: Path,
    state_name: str,
    commit_generation: int,
    auto_rebind_paused: bool,
    active_binding: Optional[Dict[str, Any]],
    factory_backup_sha256: str,
    rflags_update: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """先单文件原子落盘统一状态 binding_state.json，再同步兼容视图 active_binding.json 与 runtime_flags.json（T01）。"""
    now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    unified = {
        "schema_version": "3.0",
        "state": state_name,
        "commit_generation": int(commit_generation),
        "auto_rebind_paused": bool(auto_rebind_paused),
        "active_binding": active_binding if state_name == "bound" else None,
        "last_committed_rev_id": str((active_binding or {}).get("revision_id", "")),
        "factory_backup_sha256": str(factory_backup_sha256 or "").lower(),
        "updated_at": now_iso,
    }
    # 关键提交点：单次 fsync + os.replace 同时持久化绑定版本、暂停状态、原厂摘要与提交代次
    _write_json_atomic(state_dir / "binding_state.json", unified)

    # 同步兼容视图（即便此处中断，重启后仍由 binding_state.json 原子恢复）
    act_path = state_dir / "active_binding.json"
    if state_name == "bound" and active_binding is not None:
        _write_json_atomic(act_path, active_binding)
    else:
        try:
            if act_path.exists() or act_path.is_symlink():
                act_path.unlink()
        except OSError:
            pass

    rflags = load_runtime_flags(state_dir)
    rflags["auto_rebind_paused"] = bool(auto_rebind_paused)
    rflags["commit_generation"] = int(commit_generation)
    if rflags_update:
        rflags.update(rflags_update)
    save_runtime_flags(state_dir, rflags)
    return unified


def _save_immutable_revision(
    state_dir: Path,
    raw_bytes: bytes,
    source_raw_bytes: bytes,
    mode: str,
    source_kind: str,
    source_origin: str,
    report: Dict[str, Any],
    node: str,
    readback_sha: str,
    first_boot_bound: bool,
    commit_generation: int,
    factory_backup_sha256: str,
    rflags_update: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    sha = hashlib.sha256(raw_bytes).hexdigest()
    src_sha = hashlib.sha256(source_raw_bytes).hexdigest()
    rev_id = f"rev_{time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())}_{secrets.token_hex(3)}_{sha[:12]}"
    rev_dir = state_dir / "revisions" / rev_id
    rev_dir.mkdir(parents=True, exist_ok=True)
    _write_bytes_atomic(rev_dir / "raw.bin", raw_bytes)
    _write_bytes_atomic(rev_dir / "source_raw.bin", source_raw_bytes)
    now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    binding = {
        "schema_version": "3.0",
        "revision_id": rev_id,
        "commit_generation": int(commit_generation),
        "sha256": sha,
        "source_sha256": src_sha,
        "byte_length": len(raw_bytes),
        "block_count": len(raw_bytes) // 128,
        "clone_mode": mode,
        "byte_exact_match": bool(mode == "exact" and raw_bytes == source_raw_bytes and sha == src_sha),
        "deviated_from_exact": bool(mode != "exact" or raw_bytes != source_raw_bytes),
        "first_boot_bound": bool(first_boot_bound),
        "source_kind": source_kind,
        "source_origin": source_origin,
        "applied_node": node,
        "readback_sha256": readback_sha,
        "readback_bytes": len(raw_bytes),
        "readback_verified_at": now_iso,
        "committed_at": now_iso,
        "report": report,
    }
    _write_json_atomic(rev_dir / "meta.json", binding)
    _commit_binding_state(
        state_dir=state_dir,
        state_name="bound",
        commit_generation=commit_generation,
        auto_rebind_paused=False,
        active_binding=binding,
        factory_backup_sha256=factory_backup_sha256,
        rflags_update=rflags_update,
    )
    return binding


def _write_and_verify_with_rollback(
    state_dir: Path,
    v4l2_bin: str,
    node: str,
    target_bytes: bytes,
    prev_binding: Optional[Dict[str, Any]],
    prev_bytes: Optional[bytes],
    max_driver_blocks: Optional[int],
    store_info: Dict[str, Any],
) -> Tuple[int, Dict[str, Any]]:
    """写前容量与原厂备份检查 -> 写临时文件 -> 立即回读核验；失败时尝试恢复旧绑定 A 并回读。
    T05: 任何写前未触碰设备的拒绝，严禁宣称 hardware_verified_active=True！
    """
    valid, errs = verify_edid_checksums(target_bytes)
    if not valid:
        return 4, {
            "ok": False,
            "device_touched": False,
            "readback_verified": False,
            "readback_sha256": "",
            "readback_bytes": 0,
            "previous_binding_preserved": prev_binding is not None,
            "hardware_verified_active": False,
            "error": "待写 EDID 校验失败: " + "; ".join(errs),
        }

    capacity, _ = driver_capacity(node, max_driver_blocks)
    if len(target_bytes) > capacity * 128:
        why = _capacity_failure(target_bytes, capacity)
        why["previous_binding_preserved"] = prev_binding is not None
        return 8, why
    if prev_bytes is not None and len(prev_bytes) > capacity * 128:
        # A downgraded kernel could not restore this previous binding on failure.
        why = _capacity_failure(prev_bytes, capacity)
        why["previous_binding_preserved"] = True
        why["error"] = "当前驱动无法在失败时恢复上一份长 EDID，已保留原绑定。请先恢复支持该长度的内核或显式恢复原厂备份。"
        return 8, why

    bak_ok, bak_msg, bak_info = ensure_valid_factory_backup(state_dir, v4l2_bin, node, store_info)
    if not bak_ok or bak_info is None:
        return 4, {
            "ok": False,
            "device_touched": False,
            "readback_verified": False,
            "readback_sha256": "",
            "readback_bytes": 0,
            "previous_binding_preserved": prev_binding is not None,
            "hardware_verified_active": False,
            "error": bak_msg,
        }

    staging = state_dir / "staging_write.bin"
    _write_bytes_atomic(staging, target_bytes)
    set_ok, set_err, limited = _v4l2_set_edid(
        v4l2_bin, node, staging, target_bytes, len(prev_bytes or b""))
    if set_ok is None:
        try:
            staging.unlink()
        except OSError:
            pass
        failed = {
            "ok": False, "device_touched": False,
            "previous_binding_preserved": prev_binding is not None,
            "hardware_verified_active": False, "readback_verified": False,
            "readback_sha256": "", "readback_bytes": 0, "error": set_err,
        }
        if limited:
            failed.update({"exceeds_driver_capacity": True, "max_driver_blocks": limited})
        return (8 if limited else 5), failed
    rb_ok, rb_bytes, rb_err = _v4l2_get_edid(v4l2_bin, node) if set_ok else (False, b"", set_err)

    if set_ok and rb_ok and rb_bytes == target_bytes:
        try:
            staging.unlink()
        except OSError:
            pass
        return 0, {
            "ok": True,
            "device_touched": True,
            "node": node,
            "backup_note": bak_msg,
            "factory_backup_sha256": str(bak_info.get("sha256", "")),
            "readback_verified": True,
            "readback_sha256": hashlib.sha256(rb_bytes).hexdigest(),
            "readback_bytes": len(rb_bytes),
            "hardware_verified_active": True,
        }

    # 写入或回读失败：严禁改动 binding_state.json / active_binding.json；若存在旧绑定 A，立即尝试写回 A 并回读验证（E01/E03）
    want_sha = hashlib.sha256(target_bytes).hexdigest()
    got_sha = hashlib.sha256(rb_bytes).hexdigest() if rb_bytes else ""
    if not set_ok:
        fail_rc = 5
        fail_msg = f"v4l2-ctl 写入 HDMI IN EDID 失败: {set_err}"
    elif not rb_ok:
        fail_rc = 7
        fail_msg = f"写入后回读 HDMI IN EDID 失败: {rb_err}"
    else:
        fail_rc = 7
        fail_msg = f"写入后回读 HDMI IN EDID 字节不一致（期望 {len(target_bytes)}B/{want_sha[:12]}，实际回读 {len(rb_bytes)}B/{got_sha[:12]}）"

    prev_restored = False
    restored_sha = ""
    restored_bytes = 0
    if prev_binding is not None and prev_bytes is not None:
        prev_file = state_dir / "revisions" / str(prev_binding["revision_id"]) / "raw.bin"
        if prev_file.is_file():
            r_set, _, _ = _v4l2_set_edid(v4l2_bin, node, prev_file, prev_bytes)
            r_rb, r_bytes, _ = _v4l2_get_edid(v4l2_bin, node) if r_set else (False, b"", "")
            if r_set and r_rb and r_bytes == prev_bytes:
                prev_restored = True
                restored_sha = hashlib.sha256(r_bytes).hexdigest()
                restored_bytes = len(r_bytes)

    try:
        staging.unlink()
    except OSError:
        pass
    return fail_rc, {
        "ok": False,
        "device_touched": True,
        "readback_verified": prev_restored,
        "readback_sha256": restored_sha if prev_restored else got_sha,
        "readback_bytes": restored_bytes if prev_restored else len(rb_bytes),
        "previous_binding_preserved": prev_binding is not None,
        "previous_binding_restored": prev_restored,
        "hardware_verified_active": prev_restored,
        "error": fail_msg + ("（已自动恢复并回读验证上一版绑定）" if prev_restored else "（无法证明硬件已恢复旧版，已暂停采集保护）"),
    }


def load_runtime_flags(state_dir: Path) -> Dict[str, Any]:
    return _read_json_optional(state_dir / "runtime_flags.json") or {
        "auto_rebind_paused": False,
        "commit_generation": 0,
        "last_runtime_readback_sha256": "",
        "last_runtime_readback_bytes": 0,
        "last_runtime_readback_node": "",
        "last_runtime_readback_rev_id": "",
        "last_runtime_readback_verified": False,
        "last_runtime_readback_at": "",
        "last_error": "",
    }


def save_runtime_flags(state_dir: Path, flags: Dict[str, Any]) -> None:
    _write_json_atomic(state_dir / "runtime_flags.json", flags)


def _prune_old_candidates(cand_root: Path, keep: int = 24) -> None:
    try:
        dirs = [p for p in cand_root.iterdir() if p.is_dir() and p.name.startswith("cand_")]
        dirs.sort(key=lambda p: p.stat().st_mtime, reverse=True)
        for old in dirs[keep:]:
            shutil.rmtree(old, ignore_errors=True)
    except OSError:
        pass


def _resolve_candidate_dir(state_dir: Path, candidate_id: str) -> Tuple[Optional[Path], Optional[str], Optional[str]]:
    """按唯一 candidate_id 定位候选目录；若未指定则读取 latest_candidate.json（兼容旧 CLI）。"""
    cand_root = state_dir / "candidates"
    cid = (candidate_id or "").strip()
    if cid:
        if not CANDIDATE_ID_RE.match(cid) or ".." in cid or "/" in cid or "\\" in cid:
            return None, None, f"非法候选版本号: {cid}"
        cdir = cand_root / cid
        if cdir.is_symlink() or not cdir.is_dir():
            return None, None, f"未找到指定候选版本 {cid}，请重新只读采集"
        return cdir, cid, None

    # 兼容未传 --candidate-id 的旧 CLI 调用：优先读取 latest_candidate.json
    st_lat, lat_data, _ = _read_json_strict(cand_root / "latest_candidate.json")
    if st_lat == "ok" and lat_data:
        lat_id = str(lat_data.get("candidate_id", "") or "")
        if lat_id and CANDIDATE_ID_RE.match(lat_id):
            cdir = cand_root / lat_id
            if cdir.is_dir() and not cdir.is_symlink():
                return cdir, lat_id, None

    # 回退兼容旧目录布局 candidates/candidate_meta.json
    if (cand_root / "candidate_meta.json").is_file() and (cand_root / "candidate.bin").is_file():
        return cand_root, "", None
    return None, None, "尚无已采集的候选 EDID，请先执行只读采集"


def _load_latest_candidate_meta(state_dir: Path) -> Optional[Dict[str, Any]]:
    cand_root = state_dir / "candidates"
    st_lat, lat_data, _ = _read_json_strict(cand_root / "latest_candidate.json")
    if st_lat == "ok" and lat_data:
        lat_id = str(lat_data.get("candidate_id", "") or "")
        if lat_id and CANDIDATE_ID_RE.match(lat_id):
            cdir = cand_root / lat_id
            mst, meta, _ = _read_json_strict(cdir / "meta.json")
            if mst == "ok" and meta and (cdir / "candidate.bin").is_file():
                return meta
    mst, meta, _ = _read_json_strict(cand_root / "candidate_meta.json")
    if mst == "ok" and meta and (cand_root / "candidate.bin").is_file():
        return meta
    return None


def build_status_snapshot(state_dir: Path, drm_root: Path = Path("/sys/class/drm"), v4l2_ctl_bin: str = "") -> Dict[str, Any]:
    """统一输出严格区分的候选 / 已确认绑定 / 原厂备份 / 历史回读与当前核验状态（E07/T01/T04/T05）。"""
    store_info = classify_edid_store(state_dir)
    store_state = str(store_info["store_state"])
    active_meta = store_info["active_binding"]
    active_raw = store_info["active_raw"]
    active_err = str(store_info["error"] or "")
    has_valid_binding = store_state in ("bound", "bound_non_first_boot") and active_meta is not None and active_raw is not None
    first_boot_bound = bool(store_state == "bound" and has_valid_binding and active_meta.get("first_boot_bound", False))

    cand_meta = _load_latest_candidate_meta(state_dir)
    bak_status, bak_meta, _, bak_err = validate_factory_backup(state_dir, store_info)
    has_valid_backup = bak_status == "valid" and bak_meta is not None
    rflags = load_runtime_flags(state_dir)
    v4l2_resolved = _resolve_v4l2_ctl(v4l2_ctl_bin)
    node = discover_hdmirx_node()
    max_blocks, reported = driver_capacity(node)

    # T05: 严格区分磁盘历史回读记录与有效一致状态（绝不在无有效绑定或摘要/长度/版本不符时报告已一致）
    hist_verified = bool(rflags.get("last_runtime_readback_verified", False))
    hist_sha = str(rflags.get("last_runtime_readback_sha256", "") or "")
    hist_bytes = int(rflags.get("last_runtime_readback_bytes", 0) or 0)
    hist_node = str(rflags.get("last_runtime_readback_node", "") or "")
    hist_rev = str(rflags.get("last_runtime_readback_rev_id", "") or "")
    hist_at = str(rflags.get("last_runtime_readback_at", "") or "")

    disk_readback_matches_active = bool(
        has_valid_binding
        and hist_verified
        and 0 < hist_bytes <= max_blocks * 128
        and (not hist_node or not node or hist_node == node)
        and hist_bytes == int(active_meta.get("byte_length", 0) or 0)
        and hist_sha.lower() == str(active_meta.get("sha256", "") or "").lower()
        and (not hist_rev or hist_rev == str(active_meta.get("revision_id", "") or ""))
    )

    auto_paused = bool(store_info["auto_rebind_paused"])

    return {
        "schema_version": "3.0",
        "store_state": store_state,
        "commit_generation": int(store_info["commit_generation"]),
        "recovered_from_journal": bool(store_info["recovered_from_journal"]),
        "edid_provisioned": first_boot_bound,
        "has_confirmed_binding": has_valid_binding,
        "has_candidate": cand_meta is not None,
        "has_captured_source": (cand_meta is not None) or has_valid_binding,
        "has_cloned_edid": cand_meta is not None,
        "has_default_backup": has_valid_backup,
        "factory_backup_valid": has_valid_backup,
        "factory_backup_status": bak_status,
        "factory_backup_error": bak_err,
        "recoverable_via_factory_restore": bool(has_valid_backup and not has_valid_binding and not auto_paused),
        "applied_to_hdmirx": disk_readback_matches_active,
        "readback_verified": disk_readback_matches_active,
        "auto_rebind_paused": auto_paused,
        "active_binding": active_meta if has_valid_binding else None,
        "active_binding_error": active_err,
        "candidate": cand_meta,
        "factory_backup": bak_meta if has_valid_backup else None,
        "historical_readback": {
            "verified": hist_verified,
            "sha256": hist_sha,
            "byte_length": hist_bytes,
            "node": hist_node,
            "revision_id": hist_rev,
            "verified_at": hist_at,
        },
        "runtime_readback": {
            "verified": disk_readback_matches_active,
            "disk_only": True,
            "sha256": hist_sha if disk_readback_matches_active else "",
            "byte_length": hist_bytes if disk_readback_matches_active else 0,
            "node": hist_node if disk_readback_matches_active else "",
            "revision_id": hist_rev if disk_readback_matches_active else "",
            "verified_at": hist_at if disk_readback_matches_active else "",
        },
        "source_pc_verified": False,
        "source_pc_note": "板端驱动回读仅证明 rk_hdmirx 寄存器/驱动副本已一致，仍需在被采集电脑端独立核对完整 EDID",
        "clone_mode": (active_meta.get("clone_mode") if has_valid_binding else (cand_meta.get("clone_mode") if cand_meta else "exact")),
        "byte_exact_match": bool(has_valid_binding and active_meta.get("byte_exact_match", False)),
        "report": (active_meta.get("report") if has_valid_binding else None),
        "hdmi_outputs": scan_drm_hdmi_outputs(drm_root),
        "hdmirx_node": node or "",
        "max_driver_blocks": max_blocks,
        "driver_capacity_reported": reported,
        "v4l2_ctl_available": v4l2_resolved is not None,
        "last_error": str(active_err or bak_err or rflags.get("last_error", "") or ""),
    }


def cmd_status(args: argparse.Namespace) -> int:
    st = build_status_snapshot(Path(args.state_dir), Path(args.drm_root), args.v4l2_ctl_bin)
    print(json.dumps(st, ensure_ascii=False, indent=2))
    return 0


def cmd_capture(args: argparse.Namespace) -> int:
    """只读采集候选 EDID：按唯一版本号写入 candidates/<candidate_id>/，严禁触碰已确认绑定与 revisions/（E01/T02）。"""
    state_dir = Path(args.state_dir)
    cand_root = state_dir / "candidates"
    cand_root.mkdir(parents=True, exist_ok=True)
    store_info = classify_edid_store(state_dir)
    source_kind = "real_hdmi_out"
    source_origin = ""
    connector = ""
    source_drm_root = ""

    if args.input_file:
        p = Path(args.input_file)
        if not p.is_file():
            print(json.dumps({"ok": False, "error": f"找不到输入 EDID 文件: {p}"}, ensure_ascii=False))
            return 2
        raw = p.read_bytes()
        source_kind = "file_import"
        source_origin = f"file:{p.name}"
    elif args.simulate_sample:
        raw = build_synthetic_sample_monitor_edid()
        source_kind = "simulated"
        source_origin = "simulated:card0-HDMI-A-1 (AOC Q27G3XMN)"
    else:
        chosen, raw, err, rc = select_real_hdmi_out_source(Path(args.drm_root), args.connector)
        if err or chosen is None:
            print(json.dumps({"ok": False, "error": err, "hdmi_outputs": scan_drm_hdmi_outputs(Path(args.drm_root))}, ensure_ascii=False))
            return rc
        source_kind = "real_hdmi_out"
        connector = str(chosen["connector"])
        source_origin = f"drm:{connector}"
        source_drm_root = str(Path(args.drm_root))

    try:
        if args.mode == "exact":
            maximum, _ = driver_capacity(discover_hdmirx_node(), args.max_driver_blocks)
            cand_bytes, report = build_exact_cloned_edid(raw, max_driver_blocks=maximum)
        else:
            cand_bytes, report = build_safe_cloned_edid(raw, profile=args.profile, blocks=args.blocks)
    except Exception as exc:
        print(json.dumps({"ok": False, "error": str(exc)}, ensure_ascii=False))
        return 4

    cand_sha = hashlib.sha256(cand_bytes).hexdigest()
    src_sha = hashlib.sha256(raw).hexdigest()
    cand_id = f"cand_{time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())}_{secrets.token_hex(3)}_{cand_sha[:8]}"
    ver_dir = cand_root / cand_id
    ver_dir.mkdir(parents=True, exist_ok=True)

    cand_meta: Dict[str, Any] = {
        "schema_version": "3.0",
        "candidate_id": cand_id,
        "created_commit_generation": int(store_info["commit_generation"]),
        "created_at_state": str(store_info["store_state"]),
        "source_kind": source_kind,
        "source_origin": source_origin,
        "connector": connector,
        "source_drm_root": source_drm_root,
        "clone_mode": args.mode,
        "profile": args.profile if args.mode == "safe_clamp" else "exact_passthrough",
        "blocks": int(args.blocks) if args.mode == "safe_clamp" else (len(cand_bytes) // 128),
        "byte_exact_match": bool(report.get("byte_exact_match", False)),
        "deviated_from_exact": bool(report.get("deviated_from_exact", False)),
        "exceeds_driver_capacity": bool(report.get("exceeds_driver_capacity", False)),
        "sha256": cand_sha,
        "source_sha256": src_sha,
        "byte_length": len(cand_bytes),
        "source_byte_length": len(raw),
        "block_count": len(cand_bytes) // 128,
        "captured_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "report": report,
    }
    _write_bytes_atomic(ver_dir / "source_raw.bin", raw)
    _write_bytes_atomic(ver_dir / "candidate.bin", cand_bytes)
    _write_json_atomic(ver_dir / "meta.json", cand_meta)
    _write_json_atomic(cand_root / "latest_candidate.json", {"candidate_id": cand_id, "sha256": cand_sha, "captured_at": cand_meta["captured_at"]})

    # 兼容视图（供既有单测只读核对 candidates/candidate.bin，写设备始终按版本目录读取）
    _write_bytes_atomic(cand_root / "source_raw.bin", raw)
    _write_bytes_atomic(cand_root / "candidate.bin", cand_bytes)
    _write_json_atomic(cand_root / "candidate_meta.json", cand_meta)
    _prune_old_candidates(cand_root, keep=24)

    st = build_status_snapshot(state_dir, Path(args.drm_root), args.v4l2_ctl_bin)
    print(json.dumps({"ok": True, "candidate_id": cand_id, "candidate": cand_meta, "state": st, "cloned_b64": base64.b64encode(cand_bytes).decode("ascii")}, ensure_ascii=False))
    return 0


def cmd_provision_first_boot(args: argparse.Namespace) -> int:
    """首次启动强制绑定：仅允许空白或已恢复暂停态，严禁覆盖损坏/已绑/旧版状态（T01/E02/T04）。"""
    state_dir = Path(args.state_dir)
    state_dir.mkdir(parents=True, exist_ok=True)
    store_info = classify_edid_store(state_dir)
    store_state = str(store_info["store_state"])
    rflags = load_runtime_flags(state_dir)

    if store_state == "bound":
        existing_meta = store_info["active_binding"] or {}
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "already_bound",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": f"已完成首次真实显示器 EDID 绑定（{existing_meta.get('source_origin')} / {str(existing_meta.get('sha256', ''))[:12]}）；若需换屏请先启用手动覆写护栏并经显式换屏确认",
        }, ensure_ascii=False))
        return 12

    if store_state == "corrupt_binding":
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "corrupt_binding",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": f"检测到损坏的 EDID 绑定记录，首次绑定按钮禁止覆盖现场：{store_info['error']}",
        }, ensure_ascii=False))
        return 4

    if store_state == "legacy_needs_migration":
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "legacy_migration_required",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": store_info["error"] or "检测到旧版 EDID 文件且缺乏来源证明，禁止自动覆盖",
        }, ensure_ascii=False))
        return 14

    if store_state == "bound_non_first_boot":
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "deviated_not_first_boot_bound",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": "当前存在非真实 1:1 首绑记录，请先恢复原厂或开启手动覆写后显式更换真实显示器 1:1 候选",
        }, ensure_ascii=False))
        return 12

    # 仅允许 blank 或 restored_paused（用户显式重新首绑）
    chosen, raw, err, rc = select_real_hdmi_out_source(Path(args.drm_root), args.connector)
    if err or chosen is None:
        if store_state != "blank":
            rflags["last_error"] = err or ""
            save_runtime_flags(state_dir, rflags)
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "waiting_hdmi_out_monitor" if rc == 10 else "connector_ambiguous",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": err,
            "hdmi_outputs": scan_drm_hdmi_outputs(Path(args.drm_root)),
        }, ensure_ascii=False))
        return rc

    try:
        node = args.v4l2_node or discover_hdmirx_node()
        maximum, _ = driver_capacity(node, args.max_driver_blocks)
        exact_bytes, report = build_exact_cloned_edid(raw, max_driver_blocks=maximum)
    except Exception as exc:
        rflags["last_error"] = str(exc)
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "error", "hardware_verified_active": False, "readback_verified": False, "error": str(exc)}, ensure_ascii=False))
        return 4

    v4l2_bin = _resolve_v4l2_ctl(args.v4l2_ctl_bin)
    if not v4l2_bin:
        msg = "系统未安装 v4l2-ctl（请先 sudo apt install v4l-utils），无法执行首次真实 EDID 硬件写入与回读"
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "tool_missing", "hardware_verified_active": False, "readback_verified": False, "error": msg}, ensure_ascii=False))
        return 3

    if not node:
        msg = "未发现 RK3588 hdmirx V4L2 采集节点，无法执行首次 EDID 写入"
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "driver_missing", "hardware_verified_active": False, "readback_verified": False, "error": msg}, ensure_ascii=False))
        return 3
    if not args.allow_virtual_node and not os.path.exists(node):
        msg = f"已发现 {node} 但当前进程无设备访问权限（可能受 PrivateDevices 隔离）"
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "permission_denied", "hardware_verified_active": False, "readback_verified": False, "error": msg}, ensure_ascii=False))
        return 6

    wrc, wr = _write_and_verify_with_rollback(
        state_dir, v4l2_bin, node, exact_bytes, None, None, args.max_driver_blocks, store_info
    )
    if wrc != 0:
        rflags["last_runtime_readback_verified"] = False
        rflags["last_runtime_readback_sha256"] = ""
        rflags["last_runtime_readback_bytes"] = 0
        rflags["last_runtime_readback_rev_id"] = ""
        rflags["last_error"] = wr.get("error", "")
        save_runtime_flags(state_dir, rflags)
        wr["store_state"] = store_state
        wr["gate_state"] = "capacity_exceeded" if wrc == 8 else "write_failed"
        print(json.dumps(wr, ensure_ascii=False))
        return wrc

    next_gen = int(store_info["commit_generation"]) + 1
    fb_sha = str(wr.get("factory_backup_sha256") or store_info.get("factory_backup_sha256") or "")
    now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    binding = _save_immutable_revision(
        state_dir=state_dir,
        raw_bytes=exact_bytes,
        source_raw_bytes=raw,
        mode="exact",
        source_kind="real_hdmi_out",
        source_origin=f"drm:{chosen['connector']}",
        report=report,
        node=node,
        readback_sha=wr["readback_sha256"],
        first_boot_bound=True,
        commit_generation=next_gen,
        factory_backup_sha256=fb_sha,
        rflags_update={
            "last_runtime_readback_verified": True,
            "last_runtime_readback_sha256": wr["readback_sha256"],
            "last_runtime_readback_bytes": wr["readback_bytes"],
            "last_runtime_readback_node": node,
            "last_runtime_readback_rev_id": "",
            "last_runtime_readback_at": now_iso,
            "last_error": "",
        },
    )
    # 回填已生成 revision_id 至 runtime_flags 供 T05 一致性校验
    rflags_post = load_runtime_flags(state_dir)
    rflags_post["last_runtime_readback_rev_id"] = binding["revision_id"]
    save_runtime_flags(state_dir, rflags_post)

    st = build_status_snapshot(state_dir, Path(args.drm_root), args.v4l2_ctl_bin)
    print(json.dumps({
        "ok": True,
        "store_state": "bound",
        "commit_generation": next_gen,
        "gate_state": "provisioned",
        "first_boot_bound": True,
        "hardware_verified_active": True,
        "readback_verified": True,
        "readback_sha256": wr["readback_sha256"],
        "readback_bytes": wr["readback_bytes"],
        "active_rev_id": binding["revision_id"],
        "node": node,
        "binding": binding,
        "state": st,
    }, ensure_ascii=False))
    return 0


def cmd_apply(args: argparse.Namespace) -> int:
    """手动将指定版本候选写入 HDMI IN（需要 --allow-write）：
    T02: 写前核对 candidate_id、预览摘要、来源文件与候选一致性、提交代次、强制首绑策略、以及真实 HDMI OUT 实时连接与字节一致性！
    """
    state_dir = Path(args.state_dir)
    if not args.allow_write:
        print(json.dumps({
            "ok": False,
            "device_touched": False,
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": "安全护栏已拦截：system.edid_write_enabled 当前为关闭状态（请显式开启手动覆写护栏后再执行换屏写入）",
        }, ensure_ascii=False))
        return 403 % 256

    cdir, resolved_cid, c_err = _resolve_candidate_dir(state_dir, getattr(args, "candidate_id", ""))
    if c_err or cdir is None:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": c_err or "未找到候选版本"}, ensure_ascii=False))
        return 2

    meta_file = (cdir / "meta.json") if (cdir / "meta.json").exists() else (cdir / "candidate_meta.json")
    mst, cand_meta, merr = _read_json_strict(meta_file)
    cand_bin = cdir / "candidate.bin"
    cand_src = cdir / "source_raw.bin"
    if mst != "ok" or cand_meta is None or cand_bin.is_symlink() or not cand_bin.is_file() or cand_src.is_symlink() or not cand_src.is_file():
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"候选版本文件不完整或损坏（{merr}），请重新只读采集"}, ensure_ascii=False))
        return 4

    cand_bytes = cand_bin.read_bytes()
    src_bytes = cand_src.read_bytes()
    got_cand_sha = hashlib.sha256(cand_bytes).hexdigest()
    got_src_sha = hashlib.sha256(src_bytes).hexdigest()
    meta_sha = str(cand_meta.get("sha256", "") or "").lower()
    meta_src_sha = str(cand_meta.get("source_sha256", "") or "").lower()
    meta_len = int(cand_meta.get("byte_length", 0) or 0)
    meta_src_len = int(cand_meta.get("source_byte_length", len(src_bytes)) or 0)

    if got_cand_sha != meta_sha or len(cand_bytes) != meta_len:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "候选 EDID 文件与元数据摘要或长度不匹配，写入前已拒绝"}, ensure_ascii=False))
        return 4
    if not SHA256_RE.match(meta_src_sha) or got_src_sha != meta_src_sha or len(src_bytes) != meta_src_len:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "候选来源文件 source_raw.bin 与元数据摘要或长度不一致，写入前已拒绝"}, ensure_ascii=False))
        return 4

    ok_src, errs_src = verify_edid_checksums(src_bytes)
    ok_cand, errs_cand = verify_edid_checksums(cand_bytes)
    if not ok_src or not ok_cand:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"候选或来源 EDID 结构校验失败: {'; '.join(errs_src + errs_cand)}"}, ensure_ascii=False))
        return 4

    mode = str(cand_meta.get("clone_mode", "") or "")
    src_kind = str(cand_meta.get("source_kind", "") or "")
    cand_conn = str(cand_meta.get("connector", "") or "")
    if not cand_conn and str(cand_meta.get("source_origin", "")).startswith("drm:"):
        cand_conn = str(cand_meta.get("source_origin", ""))[4:]

    # T02: 严格核实来源文件与候选内容一致（exact 必须完全相等；safe_clamp 必须与由 source_raw.bin 重建结果一致）
    if mode == "exact":
        if cand_bytes != src_bytes or got_cand_sha != got_src_sha:
            print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "exact 候选字节与来源文件 source_raw.bin 不一致，写入前已拒绝"}, ensure_ascii=False))
            return 4
    elif mode == "safe_clamp":
        prof = str(cand_meta.get("profile", "1080p60") or "1080p60")
        blks = int(cand_meta.get("blocks", len(cand_bytes) // 128) or 2)
        try:
            rebuilt, _ = build_safe_cloned_edid(src_bytes, profile=prof, blocks=blks)
        except Exception as exc:
            print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"由 source_raw.bin 重验兼容候选失败: {exc}"}, ensure_ascii=False))
            return 4
        if rebuilt != cand_bytes:
            print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "safe_clamp 候选与 source_raw.bin 推导结果不一致，写入前已拒绝"}, ensure_ascii=False))
            return 4
    else:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"未知候选模式: {mode}"}, ensure_ascii=False))
        return 4

    # T02: 核对调用方确认的候选编号、摘要、端口、模式与长度
    exp_cid = (getattr(args, "candidate_id", "") or "").strip()
    if exp_cid and str(cand_meta.get("candidate_id", "") or "") != exp_cid:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "候选元数据编号与请求的 candidate_id 不一致"}, ensure_ascii=False))
        return 9
    exp_sha = (getattr(args, "expected_sha256", "") or "").strip().lower()
    if exp_sha and exp_sha != got_cand_sha:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"候选摘要冲突（用户确认 {exp_sha[:12]}，磁盘版本为 {got_cand_sha[:12]}），写入前已拒绝"}, ensure_ascii=False))
        return 9
    exp_src_sha = (getattr(args, "expected_source_sha256", "") or "").strip().lower()
    if exp_src_sha and exp_src_sha != got_src_sha:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "候选来源摘要与用户确认值不一致，写入前已拒绝"}, ensure_ascii=False))
        return 9
    exp_conn = (getattr(args, "expected_connector", "") or "").strip()
    if exp_conn and exp_conn != cand_conn:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"候选端口冲突（用户确认 {exp_conn}，候选记录为 {cand_conn}），写入前已拒绝"}, ensure_ascii=False))
        return 9
    exp_mode = (getattr(args, "expected_mode", "") or "").strip()
    if exp_mode and exp_mode != mode:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"候选模式冲突（用户确认 {exp_mode}，候选记录为 {mode}），写入前已拒绝"}, ensure_ascii=False))
        return 9
    exp_bytes = int(getattr(args, "expected_bytes", 0) or 0)
    if exp_bytes > 0 and exp_bytes != len(cand_bytes):
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"候选长度冲突（用户确认 {exp_bytes}B，候选为 {len(cand_bytes)}B），写入前已拒绝"}, ensure_ascii=False))
        return 9

    store_info = classify_edid_store(state_dir)
    store_state = str(store_info["store_state"])
    if store_state in ("corrupt_binding", "legacy_needs_migration"):
        print(json.dumps({"ok": False, "device_touched": False, "store_state": store_state, "hardware_verified_active": False, "readback_verified": False, "error": store_info["error"] or "当前绑定状态异常，拒绝写入"}, ensure_ascii=False))
        return 4 if store_state == "corrupt_binding" else 14

    # T02: 拦截跨恢复原厂或跨已提交代次的过期旧候选
    if "created_commit_generation" in cand_meta:
        cand_gen = int(cand_meta.get("created_commit_generation", -1))
        if cand_gen != int(store_info["commit_generation"]) or str(cand_meta.get("created_at_state", "")) != store_state:
            print(json.dumps({
                "ok": False,
                "device_touched": False,
                "candidate_stale": True,
                "hardware_verified_active": False,
                "readback_verified": False,
                "error": "该候选采集于原厂恢复或绑定变更之前，已失效；请重新采集当前显示器后再提交写入",
            }, ensure_ascii=False))
            return 9

    # T02/E02: 强制首绑模式或已存在真实 1:1 绑定时，兼容裁剪/文件导入/模拟候选禁止替换准确版本！
    qualifies_first_boot = bool(mode == "exact" and src_kind == "real_hdmi_out" and cand_bytes == src_bytes)
    if (getattr(args, "require_first_boot", False) or store_state == "bound") and not qualifies_first_boot:
        print(json.dumps({
            "ok": False,
            "device_touched": False,
            "previous_binding_preserved": store_info["active_binding"] is not None,
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": "强制首次真实绑定模式或已确认准确绑定存在时，禁止使用 safe_clamp / 文件导入 / 模拟候选替换当前准确版本（已保持原绑定不变）",
        }, ensure_ascii=False))
        return 15

    # T02: 对真实 HDMI OUT 来源，写前必须实时复核所选 OUT 仍 connected、稳定且原始字节与预览候选完全一致！
    if src_kind == "real_hdmi_out":
        drm_arg = str(args.drm_root or "/sys/class/drm")
        src_drm = str(cand_meta.get("source_drm_root", "") or "")
        if drm_arg != "/sys/class/drm" or Path(drm_arg).is_dir() or not src_drm:
            drm_check = Path(drm_arg)
        else:
            drm_check = Path(src_drm)
        live_chosen, live_raw, live_err, live_rc = select_real_hdmi_out_source(drm_check, cand_conn)
        if live_err or live_chosen is None:
            print(json.dumps({
                "ok": False,
                "device_touched": False,
                "previous_binding_preserved": store_info["active_binding"] is not None,
                "hardware_verified_active": False,
                "readback_verified": False,
                "error": f"写入前实时复核所选 HDMI OUT ({cand_conn or 'auto'}) 失败（可能已拔线）：{live_err}",
            }, ensure_ascii=False))
            return live_rc
        if live_raw != src_bytes:
            live_sha = hashlib.sha256(live_raw).hexdigest()
            print(json.dumps({
                "ok": False,
                "device_touched": False,
                "source_changed": True,
                "previous_binding_preserved": store_info["active_binding"] is not None,
                "hardware_verified_active": False,
                "readback_verified": False,
                "error": f"写入前实时复核发现 {live_chosen['connector']} 当前显示器 ({live_sha[:12]}) 已与预览候选 ({got_src_sha[:12]}) 不一致，已拒绝写入并保留原绑定",
            }, ensure_ascii=False))
            return 9

    v4l2_bin = _resolve_v4l2_ctl(args.v4l2_ctl_bin)
    if not v4l2_bin:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "系统未安装 v4l2-ctl（请先 sudo apt install v4l-utils）"}, ensure_ascii=False))
        return 3
    node = args.v4l2_node or discover_hdmirx_node()
    if not node:
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": "未发现 RK3588 hdmirx V4L2 采集节点"}, ensure_ascii=False))
        return 3
    if not args.allow_virtual_node and not os.path.exists(node):
        print(json.dumps({"ok": False, "device_touched": False, "hardware_verified_active": False, "readback_verified": False, "error": f"已发现 {node} 但当前进程无设备访问权限"}, ensure_ascii=False))
        return 6

    prev_meta = store_info["active_binding"]
    prev_raw = store_info["active_raw"]
    if (mode == "exact" and cand_meta.get("exceeds_driver_capacity")
            and len(cand_bytes) <= driver_capacity(node, args.max_driver_blocks)[0] * 128):
        print(json.dumps({
            "ok": False, "device_touched": False, "candidate_stale": True,
            "hardware_verified_active": False, "readback_verified": False,
            "error": "此候选采集时驱动容量不足，请重新采集并确认完整 EDID",
        }, ensure_ascii=False))
        return 9
    wrc, wr = _write_and_verify_with_rollback(
        state_dir, v4l2_bin, node, cand_bytes, prev_meta, prev_raw, args.max_driver_blocks, store_info
    )
    rflags = load_runtime_flags(state_dir)
    if wrc != 0:
        if wr.get("device_touched"):
            if wr.get("previous_binding_restored") and prev_meta is not None:
                rflags["last_runtime_readback_verified"] = True
                rflags["last_runtime_readback_sha256"] = prev_meta["sha256"]
                rflags["last_runtime_readback_bytes"] = prev_meta["byte_length"]
                rflags["last_runtime_readback_node"] = node
                rflags["last_runtime_readback_rev_id"] = str(prev_meta.get("revision_id", ""))
                wr["first_boot_bound"] = bool(prev_meta.get("first_boot_bound", False))
                wr["active_rev_id"] = str(prev_meta.get("revision_id", ""))
                wr["readback_sha256"] = str(prev_meta["sha256"])
            else:
                rflags["last_runtime_readback_verified"] = False
                rflags["last_runtime_readback_sha256"] = ""
                rflags["last_runtime_readback_bytes"] = 0
                rflags["last_runtime_readback_rev_id"] = ""
        else:
            # T05: 写前拒绝未发起设备调用时，严禁把未验证状态写成 verified=True！
            rflags["last_runtime_readback_verified"] = False
            rflags["last_runtime_readback_sha256"] = ""
            rflags["last_runtime_readback_bytes"] = 0
            rflags["last_runtime_readback_rev_id"] = ""
        rflags["last_error"] = wr.get("error", "")
        save_runtime_flags(state_dir, rflags)
        if wrc == 8:
            wr.update({"store_state": store_state, "gate_state": "capacity_exceeded"})
        print(json.dumps(wr, ensure_ascii=False))
        return wrc

    next_gen = int(store_info["commit_generation"]) + 1
    fb_sha = str(wr.get("factory_backup_sha256") or store_info.get("factory_backup_sha256") or "")
    now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    binding = _save_immutable_revision(
        state_dir=state_dir,
        raw_bytes=cand_bytes,
        source_raw_bytes=src_bytes,
        mode=mode,
        source_kind=src_kind,
        source_origin=str(cand_meta.get("source_origin", "")),
        report=cand_meta.get("report") or {},
        node=node,
        readback_sha=wr["readback_sha256"],
        first_boot_bound=qualifies_first_boot,
        commit_generation=next_gen,
        factory_backup_sha256=fb_sha,
        rflags_update={
            "last_runtime_readback_verified": True,
            "last_runtime_readback_sha256": wr["readback_sha256"],
            "last_runtime_readback_bytes": wr["readback_bytes"],
            "last_runtime_readback_node": node,
            "last_runtime_readback_at": now_iso,
            "last_error": "",
        },
    )
    rflags_post = load_runtime_flags(state_dir)
    rflags_post["last_runtime_readback_rev_id"] = binding["revision_id"]
    save_runtime_flags(state_dir, rflags_post)

    st = build_status_snapshot(state_dir, Path(args.drm_root), args.v4l2_ctl_bin)
    print(json.dumps({
        "ok": True,
        "store_state": "bound" if qualifies_first_boot else "bound_non_first_boot",
        "commit_generation": next_gen,
        "candidate_id": resolved_cid or str(cand_meta.get("candidate_id", "")),
        "first_boot_bound": qualifies_first_boot,
        "hardware_verified_active": True,
        "readback_verified": True,
        "readback_sha256": wr["readback_sha256"],
        "readback_bytes": wr["readback_bytes"],
        "active_rev_id": binding["revision_id"],
        "node": node,
        "binding": binding,
        "state": st,
    }, ensure_ascii=False))
    return 0


def cmd_ensure_boot(args: argparse.Namespace) -> int:
    """开机重载（T01/E01/E02/E05）：严格按 store_state 决策，允许拔掉 OUT 冷启动恢复已确认的 A。"""
    state_dir = Path(args.state_dir)
    store_info = classify_edid_store(state_dir)
    store_state = str(store_info["store_state"])
    rflags = load_runtime_flags(state_dir)

    if store_state == "restored_paused":
        if store_info.get("recovered_from_journal"):
            _commit_binding_state(
                state_dir=state_dir,
                state_name="restored_paused",
                commit_generation=int(store_info["commit_generation"]),
                auto_rebind_paused=True,
                active_binding=None,
                factory_backup_sha256=str(store_info["factory_backup_sha256"]),
                rflags_update={"last_runtime_readback_verified": False},
            )
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "restored_waiting_manual_rebind",
            "auto_rebind_paused": True,
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": "已恢复原厂默认 EDID 并暂停自动绑定；请确认待绑定显示器后在控制台重新触发首次绑定",
        }, ensure_ascii=False))
        return 13

    if store_state == "corrupt_binding":
        rflags["last_runtime_readback_verified"] = False
        rflags["last_runtime_readback_sha256"] = ""
        rflags["last_runtime_readback_bytes"] = 0
        rflags["last_runtime_readback_rev_id"] = ""
        rflags["last_error"] = store_info["error"]
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "corrupt_binding",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": store_info["error"] or "已确认绑定状态损坏，已暂停采集并禁止自动换绑",
        }, ensure_ascii=False))
        return 4

    if store_state == "legacy_needs_migration":
        rflags["last_runtime_readback_verified"] = False
        rflags["last_error"] = store_info["error"]
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({
            "ok": False,
            "store_state": store_state,
            "gate_state": "legacy_migration_required",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": store_info["error"],
        }, ensure_ascii=False))
        return 14

    if store_state == "blank":
        print(json.dumps({
            "ok": False,
            "store_state": "blank",
            "gate_state": "waiting_hdmi_out_monitor",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": "尚未完成首次启动真实显示器 1:1 EDID 绑定（请将显示器插至 HDMI OUT）",
        }, ensure_ascii=False))
        return 10

    if store_state == "bound_non_first_boot":
        msg = "已保存绑定非真实 HDMI OUT 1:1 原字节首绑（如兼容裁剪/模拟/导入），不符合强制首绑要求（禁止自动覆写新屏）"
        rflags["last_runtime_readback_verified"] = False
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({
            "ok": False,
            "store_state": "bound_non_first_boot",
            "gate_state": "deviated_not_first_boot_bound",
            "hardware_verified_active": False,
            "readback_verified": False,
            "error": msg,
        }, ensure_ascii=False))
        return 10

    # store_state == "bound"：从已验证的不可变 revisions/<rev_id>/raw.bin 写回 HDMI IN（允许 OUT 留空！）
    active_meta = store_info["active_binding"]
    active_raw = store_info["active_raw"]
    assert active_meta is not None and active_raw is not None

    v4l2_bin = _resolve_v4l2_ctl(args.v4l2_ctl_bin)
    if not v4l2_bin:
        msg = "系统未安装 v4l2-ctl，无法在开机阶段重载并回读校验 HDMI IN EDID"
        rflags["last_runtime_readback_verified"] = False
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "tool_missing", "hardware_verified_active": False, "readback_verified": False, "error": msg}, ensure_ascii=False))
        return 3
    node = args.v4l2_node or discover_hdmirx_node()
    if not node:
        msg = "未发现 RK3588 hdmirx V4L2 采集节点"
        rflags["last_runtime_readback_verified"] = False
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "driver_missing", "hardware_verified_active": False, "readback_verified": False, "error": msg}, ensure_ascii=False))
        return 3
    if not args.allow_virtual_node and not os.path.exists(node):
        msg = f"已发现 {node} 但当前进程无设备访问权限"
        rflags["last_runtime_readback_verified"] = False
        rflags["last_error"] = msg
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "store_state": store_state, "gate_state": "permission_denied", "hardware_verified_active": False, "readback_verified": False, "error": msg}, ensure_ascii=False))
        return 6

    wrc, wr = _write_and_verify_with_rollback(
        state_dir, v4l2_bin, node, active_raw, None, None, args.max_driver_blocks, store_info
    )
    if wrc != 0:
        rflags["last_runtime_readback_verified"] = False
        rflags["last_runtime_readback_sha256"] = ""
        rflags["last_runtime_readback_bytes"] = 0
        rflags["last_runtime_readback_rev_id"] = ""
        rflags["last_error"] = wr.get("error", "")
        save_runtime_flags(state_dir, rflags)
        wr["store_state"] = store_state
        wr["gate_state"] = "capacity_exceeded" if wrc == 8 else "write_failed"
        wr["hardware_verified_active"] = False
        print(json.dumps(wr, ensure_ascii=False))
        return wrc

    now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    fb_sha = str(wr.get("factory_backup_sha256") or store_info.get("factory_backup_sha256") or "")
    # 若从统一日志恢复（例如 active_binding.json 被截断/删除），顺带自愈兼容视图
    if store_info.get("recovered_from_journal") or not (state_dir / "binding_state.json").is_file():
        _commit_binding_state(
            state_dir=state_dir,
            state_name="bound",
            commit_generation=max(1, int(store_info["commit_generation"])),
            auto_rebind_paused=False,
            active_binding=active_meta,
            factory_backup_sha256=fb_sha,
            rflags_update={
                "last_runtime_readback_verified": True,
                "last_runtime_readback_sha256": wr["readback_sha256"],
                "last_runtime_readback_bytes": wr["readback_bytes"],
                "last_runtime_readback_node": node,
                "last_runtime_readback_rev_id": active_meta["revision_id"],
                "last_runtime_readback_at": now_iso,
                "last_error": "",
            },
        )
    else:
        rflags.update({
            "last_runtime_readback_verified": True,
            "last_runtime_readback_sha256": wr["readback_sha256"],
            "last_runtime_readback_bytes": wr["readback_bytes"],
            "last_runtime_readback_node": node,
            "last_runtime_readback_rev_id": active_meta["revision_id"],
            "last_runtime_readback_at": now_iso,
            "last_error": "",
        })
        save_runtime_flags(state_dir, rflags)

    print(json.dumps({
        "ok": True,
        "store_state": "bound",
        "recovered_from_journal": bool(store_info.get("recovered_from_journal")),
        "gate_state": "provisioned",
        "first_boot_bound": True,
        "hardware_verified_active": True,
        "readback_verified": True,
        "readback_sha256": wr["readback_sha256"],
        "readback_bytes": wr["readback_bytes"],
        "active_rev_id": active_meta["revision_id"],
        "node": node,
        "revision_id": active_meta["revision_id"],
    }, ensure_ascii=False))
    return 0


def cmd_restore(args: argparse.Namespace) -> int:
    """恢复原厂默认 EDID（E05/T01/T04/T05）：共用严格原厂备份验证、写回必须回读一致、失败清除历史回读标志、成功单文件原子切入 paused。"""
    state_dir = Path(args.state_dir)
    store_info = classify_edid_store(state_dir)
    bak_status, bak_meta, bak_bytes, bak_err = validate_factory_backup(state_dir, store_info)
    if bak_status in ("missing_can_create", "missing_forbidden"):
        print(json.dumps({
            "ok": False,
            "restored_to_factory": False,
            "readback_verified": False,
            "hardware_verified_active": False,
            "error": bak_err or "未找到有效的 HDMI IN 原厂默认 EDID 备份（拒绝使用 --clear-edid 冒充恢复默认）；请确认首次写前备份文件或由板端重新上电恢复驱动出厂 EDID",
        }, ensure_ascii=False))
        return 2
    if bak_status != "valid" or bak_meta is None or bak_bytes is None:
        print(json.dumps({
            "ok": False,
            "restored_to_factory": False,
            "readback_verified": False,
            "hardware_verified_active": False,
            "error": bak_err or "原厂默认 EDID 备份校验未通过，已中止恢复",
        }, ensure_ascii=False))
        return 4

    got_sha = hashlib.sha256(bak_bytes).hexdigest()
    bak_bin = state_dir / "factory_backup.bin"

    v4l2_bin = _resolve_v4l2_ctl(args.v4l2_ctl_bin)
    if not v4l2_bin:
        print(json.dumps({"ok": False, "restored_to_factory": False, "readback_verified": False, "hardware_verified_active": False, "error": "系统未安装 v4l2-ctl"}, ensure_ascii=False))
        return 3
    node = args.v4l2_node or discover_hdmirx_node()
    if not node:
        print(json.dumps({"ok": False, "restored_to_factory": False, "readback_verified": False, "hardware_verified_active": False, "error": "未发现 RK3588 hdmirx V4L2 采集节点"}, ensure_ascii=False))
        return 3
    if not args.allow_virtual_node and not os.path.exists(node):
        print(json.dumps({"ok": False, "restored_to_factory": False, "readback_verified": False, "hardware_verified_active": False, "error": f"已发现 {node} 但当前进程无设备访问权限"}, ensure_ascii=False))
        return 6

    capacity, _ = driver_capacity(node)
    if len(bak_bytes) > capacity * 128:
        error = _capacity_failure(bak_bytes, capacity)
        error.update({"restored_to_factory": False, "store_state": store_info["store_state"],
                      "gate_state": "capacity_exceeded"})
        print(json.dumps(error, ensure_ascii=False))
        return 8
    set_ok, set_err, limited = _v4l2_set_edid(v4l2_bin, node, bak_bin, bak_bytes)
    if set_ok is None:
        error = {
            "ok": False, "device_touched": False, "restored_to_factory": False,
            "readback_verified": False, "hardware_verified_active": False,
            "store_state": store_info["store_state"], "error": set_err,
        }
        if limited:
            error.update({"gate_state": "capacity_exceeded", "exceeds_driver_capacity": True,
                          "max_driver_blocks": limited})
        print(json.dumps(error, ensure_ascii=False))
        return 8 if limited else 5
    if not set_ok:
        rflags = load_runtime_flags(state_dir)
        rflags.update({
            "last_runtime_readback_verified": False,
            "last_runtime_readback_sha256": "",
            "last_runtime_readback_bytes": 0,
            "last_runtime_readback_rev_id": "",
            "last_error": f"写回原厂默认 EDID 失败: {set_err}",
        })
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({"ok": False, "restored_to_factory": False, "readback_verified": False, "hardware_verified_active": False, "error": f"写回原厂默认 EDID 失败: {set_err}"}, ensure_ascii=False))
        return 5

    rb_ok, rb_bytes, rb_err = _v4l2_get_edid(v4l2_bin, node)
    if not rb_ok or rb_bytes != bak_bytes:
        # T05: 恢复写入已触碰硬件但回读失败/不一致 -> 立即失效历史回读标志，绝不让 status 继续报 readback_verified=True！
        msg = f"恢复原厂默认 EDID 后回读校验不通过: {rb_err or 'bytes mismatch'}"
        rflags = load_runtime_flags(state_dir)
        rflags.update({
            "last_runtime_readback_verified": False,
            "last_runtime_readback_sha256": "",
            "last_runtime_readback_bytes": 0,
            "last_runtime_readback_rev_id": "",
            "last_error": msg,
        })
        save_runtime_flags(state_dir, rflags)
        print(json.dumps({
            "ok": False,
            "restored_to_factory": False,
            "readback_verified": False,
            "hardware_verified_active": False,
            "error": msg,
        }, ensure_ascii=False))
        return 7

    # T01: 单文件原子提交 paused + 清除绑定 + 推进 commit_generation（令恢复前的所有旧候选自动失效！）
    next_gen = int(store_info["commit_generation"]) + 1
    now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    _commit_binding_state(
        state_dir=state_dir,
        state_name="restored_paused",
        commit_generation=next_gen,
        auto_rebind_paused=True,
        active_binding=None,
        factory_backup_sha256=got_sha,
        rflags_update={
            "last_runtime_readback_verified": False,
            "last_runtime_readback_sha256": got_sha,
            "last_runtime_readback_bytes": len(bak_bytes),
            "last_runtime_readback_node": node,
            "last_runtime_readback_rev_id": "",
            "last_runtime_readback_at": now_iso,
            "last_error": "",
        },
    )
    st = build_status_snapshot(state_dir, Path(args.drm_root), args.v4l2_ctl_bin)
    print(json.dumps({
        "ok": True,
        "store_state": "restored_paused",
        "commit_generation": next_gen,
        "restored_to_factory": True,
        "readback_verified": True,
        "readback_sha256": got_sha,
        "readback_bytes": len(bak_bytes),
        "auto_rebind_paused": True,
        "message": "已写回并回读校验 HDMI IN 原厂默认 EDID（已暂停自动重绑，待手动重新触发首次绑定）",
        "state": st,
    }, ensure_ascii=False))
    return 0


def main(argv: Optional[List[str]] = None) -> int:
    # F09 防御：在中文 Windows 默认 GBK 环境下也强制以 UTF-8 输出结构化 JSON，防止管道解码失败
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            try:
                stream.reconfigure(encoding="utf-8", errors="replace")
            except Exception:
                pass
    parser = argparse.ArgumentParser(description="Mt血手算力盒子系统 HDMI OUT -> HDMI IN 1:1 真实显示器 EDID 绑定工具")
    sub = parser.add_subparsers(dest="cmd", required=True)

    def add_common(p: argparse.ArgumentParser) -> None:
        p.add_argument("--state-dir", required=True)
        p.add_argument("--drm-root", default="/sys/class/drm")
        p.add_argument("--v4l2-ctl-bin", default="")

    p_st = sub.add_parser("status", help="查看候选、已确认绑定、原厂备份与驱动回读状态")
    add_common(p_st)

    p_cap = sub.add_parser("capture", help="只读采集候选 EDID（按唯一版本写入 candidates/<id>/，绝不污染下次启动绑定）")
    add_common(p_cap)
    p_cap.add_argument("--connector", default="")
    p_cap.add_argument("--input-file", default="")
    p_cap.add_argument("--mode", default="exact", choices=list(VALID_MODES))
    p_cap.add_argument("--profile", default="1080p60", choices=list(VALID_PROFILES))
    p_cap.add_argument("--blocks", type=int, default=2, choices=[1, 2], help="仅用于 safe_clamp，exact 自动保留所有块")
    p_cap.add_argument("--max-driver-blocks", type=int, choices=range(1, MAX_EXACT_BLOCKS + 1), help="仅可降低驱动声明的写入上限")
    p_cap.add_argument("--simulate-sample", action="store_true")

    p_prov = sub.add_parser("provision-first-boot", help="首次启动强制 1:1 真实显示器 EDID 绑定（写入 + 回读校验）")
    add_common(p_prov)
    p_prov.add_argument("--connector", default="")
    p_prov.add_argument("--v4l2-node", default="")
    p_prov.add_argument("--max-driver-blocks", type=int, choices=range(1, MAX_EXACT_BLOCKS + 1), help="仅可降低驱动声明的写入上限")
    p_prov.add_argument("--allow-virtual-node", action="store_true", help="仅测试用：允许对模拟 v4l2-ctl 传入虚拟设备节点名")

    p_app = sub.add_parser("apply", help="手动应用指定版本候选 EDID 至 HDMI IN（需 --allow-write，写前复核来源与端口）")
    add_common(p_app)
    p_app.add_argument("--v4l2-node", default="")
    p_app.add_argument("--allow-write", action="store_true")
    p_app.add_argument("--candidate-id", default="")
    p_app.add_argument("--expected-sha256", default="")
    p_app.add_argument("--expected-source-sha256", default="")
    p_app.add_argument("--expected-connector", default="")
    p_app.add_argument("--expected-mode", default="")
    p_app.add_argument("--expected-bytes", type=int, default=0)
    p_app.add_argument("--require-first-boot", action="store_true")
    p_app.add_argument("--max-driver-blocks", type=int, choices=range(1, MAX_EXACT_BLOCKS + 1), help="仅可降低驱动声明的写入上限")
    p_app.add_argument("--allow-virtual-node", action="store_true", help="仅测试用：允许对模拟 v4l2-ctl 传入虚拟设备节点名")

    p_boot = sub.add_parser("ensure-boot", help="开机从不可变已确认绑定重载 EDID 至 HDMI IN 并回读核验")
    add_common(p_boot)
    p_boot.add_argument("--v4l2-node", default="")
    p_boot.add_argument("--max-driver-blocks", type=int, choices=range(1, MAX_EXACT_BLOCKS + 1), help="仅可降低驱动声明的写入上限")
    p_boot.add_argument("--allow-virtual-node", action="store_true", help="仅测试用：允许对模拟 v4l2-ctl 传入虚拟设备节点名")

    p_rst = sub.add_parser("restore", help="从有效原厂备份恢复 HDMI IN 默认 EDID 并回读核验")
    add_common(p_rst)
    p_rst.add_argument("--v4l2-node", default="")
    p_rst.add_argument("--allow-virtual-node", action="store_true", help="仅测试用：允许对模拟 v4l2-ctl 传入虚拟设备节点名")

    args = parser.parse_args(argv)
    if args.cmd == "status":
        return cmd_status(args)
    if args.cmd == "capture":
        return cmd_capture(args)
    if args.cmd == "provision-first-boot":
        return cmd_provision_first_boot(args)
    if args.cmd == "apply":
        return cmd_apply(args)
    if args.cmd == "ensure-boot":
        return cmd_ensure_boot(args)
    return cmd_restore(args)


if __name__ == "__main__":
    sys.exit(main())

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

"""AIyolo M0 HDMI RX 能力发现、连续取帧统计与离线回放分析器。

设计原则：
- 严格按能力/驱动名发现视频节点，不写死 /dev/video0。
- 支持 `--mode board`（调用 Linux sysfs/v4l2-ctl 采集真实信号）与 `--mode replay`（离线回放 JSON 序列验证统计/丢帧/拔插恢复逻辑）。
- 报告显式标注 `data_source`，避免把离线模拟数据误报为板端实测。
"""

from __future__ import annotations

import argparse
import glob
import json
import os
import re
import subprocess
import sys
import time
from dataclasses import dataclass, asdict
from datetime import datetime, timezone
from typing import Any, List, Optional, Tuple


@dataclass
class FrameEvent:
    frame_id: int
    signal_generation: int
    monotonic_ts_ns: int
    width: int
    height: int
    pixel_format: str
    event: str = "frame"  # frame | signal_lost | signal_locked | res_changed | error
    driver_sequence: Optional[int] = None


@dataclass
class VideoNodeInfo:
    path: str
    name: str
    driver: str
    card: str = ""
    capabilities: List[str] = None  # type: ignore[assignment]

    def __post_init__(self) -> None:
        if self.capabilities is None:
            self.capabilities = []


def discover_hdmirx_nodes(sysfs_root: str = "/sys/class/video4linux",
                          driver_keywords: Tuple[str, ...] = ("hdmirx", "hdmi_rx", "rk_hdmirx")) -> List[VideoNodeInfo]:
    """按 sysfs 驱动名与设备名发现 HDMI RX 节点，不假设 /dev/video0。"""
    nodes: List[VideoNodeInfo] = []
    pattern = os.path.join(sysfs_root, "video*")
    for entry in sorted(glob.glob(pattern)):
        dev_name = os.path.basename(entry)
        name_path = os.path.join(entry, "name")
        name = ""
        if os.path.isfile(name_path):
            with open(name_path, "r", encoding="utf-8", errors="replace") as f:
                name = f.read().strip()
        drv_link = os.path.join(entry, "device", "driver")
        driver = os.path.basename(os.path.realpath(drv_link)) if os.path.exists(drv_link) else "unknown"
        haystack = f"{name} {driver}".lower()
        if any(k in haystack for k in driver_keywords):
            nodes.append(VideoNodeInfo(
                path=f"/dev/{dev_name}",
                name=name,
                driver=driver,
                card=name,
                capabilities=["driver_match"],
            ))
    return nodes


def parse_v4l2_dv_timings(text: str) -> dict[str, Any]:
    """解析 `v4l2-ctl --query-dv-timings` 输出。"""
    info: dict[str, Any] = {
        "locked": False,
        "width": 0,
        "height": 0,
        "pixel_clock_hz": 0,
        "fps": 0.0,
        "raw_excerpt": text.strip()[:600],
    }
    if not text or "no signal" in text.lower() or "failed" in text.lower():
        return info
    wh = re.search(r"Active width:\s*(\d+).*?Active height:\s*(\d+)", text, re.S)
    if wh:
        info["width"] = int(wh.group(1))
        info["height"] = int(wh.group(2))
        info["locked"] = True
    fps = re.search(r"([0-9]+(?:\.[0-9]+)?)\s*fps", text)
    if fps:
        info["fps"] = float(fps.group(1))
    clk = re.search(r"Pixelclock:\s*(\d+)", text)
    if clk:
        info["pixel_clock_hz"] = int(clk.group(1))
    return info


def analyze_frame_stream(events: List[FrameEvent], expected_fps: float = 60.0) -> dict[str, Any]:
    """分析连续采集事件流：实测帧率、驱动序列丢帧、断线次数、分辨率切换、恢复耗时。"""
    if not events:
        return {
            "total_events": 0,
            "captured_frames": 0,
            "dropped_driver_frames": 0,
            "signal_loss_count": 0,
            "resolution_changes": 0,
            "recovery_times_ms": [],
            "duration_sec": 0.0,
            "actual_fps": 0.0,
            "expected_fps": expected_fps,
            "capture_ratio_pct": 0.0,
            "max_interframe_ms": 0.0,
            "p95_interframe_ms": 0.0,
            "median_interframe_ms": 0.0,
            "generations_seen": [],
            "formats_seen": [],
            "meets_99pct_target": False,
        }

    captured = 0
    dropped = 0
    loss_count = 0
    res_changes = 0
    recovery_times_ms: List[float] = []
    interframe_ms: List[float] = []
    generations: set[int] = set()
    formats: set[str] = set()

    last_gen: Optional[int] = None
    last_seq: Optional[int] = None
    last_frame_ts: Optional[int] = None
    last_res: Optional[Tuple[int, int, str]] = None
    lost_ts: Optional[int] = None
    first_frame_ts: Optional[int] = None
    final_frame_ts: Optional[int] = None

    for ev in events:
        generations.add(ev.signal_generation)
        if ev.event == "signal_lost":
            loss_count += 1
            lost_ts = ev.monotonic_ts_ns
            last_seq = None
            last_frame_ts = None
            continue
        if ev.event == "res_changed":
            res_changes += 1
            last_seq = None
            last_frame_ts = None
            continue
        if ev.event == "signal_locked":
            if lost_ts is not None and ev.monotonic_ts_ns >= lost_ts:
                recovery_times_ms.append((ev.monotonic_ts_ns - lost_ts) / 1e6)
                lost_ts = None
            continue
        if ev.event != "frame":
            continue

        captured += 1
        res_key = (ev.width, ev.height, ev.pixel_format)
        formats.add(f"{ev.width}x{ev.height}:{ev.pixel_format}")
        if last_res is not None and res_key != last_res:
            res_changes += 1
            last_seq = None
            last_frame_ts = None
        last_res = res_key

        if first_frame_ts is None:
            first_frame_ts = ev.monotonic_ts_ns
        final_frame_ts = ev.monotonic_ts_ns

        if lost_ts is not None and ev.monotonic_ts_ns >= lost_ts:
            recovery_times_ms.append((ev.monotonic_ts_ns - lost_ts) / 1e6)
            lost_ts = None

        if last_gen == ev.signal_generation:
            if last_seq is not None and ev.driver_sequence is not None:
                gap = ev.driver_sequence - last_seq - 1
                if gap > 0:
                    dropped += gap
            if last_frame_ts is not None and ev.monotonic_ts_ns > last_frame_ts:
                interframe_ms.append((ev.monotonic_ts_ns - last_frame_ts) / 1e6)
        else:
            last_gen = ev.signal_generation

        last_seq = ev.driver_sequence
        last_frame_ts = ev.monotonic_ts_ns

    duration_sec = 0.0
    actual_fps = 0.0
    if first_frame_ts is not None and final_frame_ts is not None and final_frame_ts > first_frame_ts:
        duration_sec = (final_frame_ts - first_frame_ts) / 1e9
        if captured > 1:
            actual_fps = (captured - 1) / duration_sec

    expected_total = captured + dropped
    if expected_total > 0 and dropped > 0:
        capture_ratio_pct = (captured / expected_total) * 100.0
    elif expected_fps > 0 and duration_sec > 0:
        capture_ratio_pct = min(100.0, (actual_fps / expected_fps) * 100.0)
    else:
        capture_ratio_pct = 0.0

    sorted_dt = sorted(interframe_ms)
    def pct(arr: List[float], p: float) -> float:
        if not arr:
            return 0.0
        idx = min(len(arr) - 1, int(round((p / 100.0) * (len(arr) - 1))))
        return round(arr[idx], 3)

    return {
        "total_events": len(events),
        "captured_frames": captured,
        "dropped_driver_frames": dropped,
        "signal_loss_count": loss_count,
        "resolution_changes": res_changes,
        "recovery_times_ms": [round(x, 3) for x in recovery_times_ms],
        "duration_sec": round(duration_sec, 4),
        "actual_fps": round(actual_fps, 3),
        "expected_fps": expected_fps,
        "capture_ratio_pct": round(capture_ratio_pct, 3),
        "median_interframe_ms": pct(sorted_dt, 50.0),
        "p95_interframe_ms": pct(sorted_dt, 95.0),
        "max_interframe_ms": round(sorted_dt[-1], 3) if sorted_dt else 0.0,
        "generations_seen": sorted(generations),
        "formats_seen": sorted(formats),
        "meets_99pct_target": (capture_ratio_pct >= 99.0) and (captured > 0),
    }


def run_cmd(cmd: List[str], timeout: int = 30) -> Tuple[int, str, str]:
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
    return proc.returncode, proc.stdout, proc.stderr


def run_board_probe(frames: int, expected_fps: float, save_frame: Optional[str]) -> dict[str, Any]:
    nodes = discover_hdmirx_nodes()
    if not nodes:
        return {
            "schema_version": "1.0",
            "generated_at": datetime.now(timezone.utc).isoformat(),
            "data_source": "board_live",
            "status": "no_hdmirx_node",
            "message": "未按能力发现 HDMI RX 视频节点，请复核 DTB/overlay 和 dmesg。",
            "discovered_nodes": [],
        }

    node = nodes[0]
    rc_dv, out_dv, err_dv = run_cmd(["v4l2-ctl", "-d", node.path, "--query-dv-timings"])
    dv = parse_v4l2_dv_timings(out_dv if rc_dv == 0 else (out_dv + "\n" + err_dv))

    events: List[FrameEvent] = []
    if dv["locked"]:
        # 采集元数据：使用 v4l2-ctl --stream-mmap --verbose 输出时间戳或序列号
        cap_cmd = ["v4l2-ctl", "-d", node.path, "--stream-mmap=4", f"--stream-count={frames}", "--verbose"]
        if save_frame:
            cap_cmd.append(f"--stream-to={save_frame}")
        t0 = time.monotonic_ns()
        rc_cap, out_cap, err_cap = run_cmd(cap_cmd, timeout=max(30, int(frames / max(1.0, expected_fps) * 4)))
        log_txt = out_cap + "\n" + err_cap
        # 解析 cap / ts / sequence（不同 v4l-utils 版本格式可能略有差异）
        seq_pattern = re.compile(r"seq[:=]\s*(\d+)", re.I)
        ts_pattern = re.compile(r"ts[:=]\s*([0-9]+\.[0-9]+)", re.I)
        for idx, line in enumerate(log_txt.splitlines()):
            if "cap" not in line.lower() and "seq" not in line.lower():
                continue
            sm = seq_pattern.search(line)
            tm = ts_pattern.search(line)
            seq = int(sm.group(1)) if sm else idx
            ts_ns = int(float(tm.group(1)) * 1e9) if tm else (t0 + idx * int(1e9 / max(1.0, expected_fps)))
            events.append(FrameEvent(
                frame_id=idx,
                signal_generation=1,
                monotonic_ts_ns=ts_ns,
                width=dv["width"],
                height=dv["height"],
                pixel_format="unknown_from_v4l2_ctl",
                driver_sequence=seq,
            ))
        stream_rc = rc_cap
    else:
        stream_rc = -1

    analysis = analyze_frame_stream(events, expected_fps=dv["fps"] or expected_fps)
    return {
        "schema_version": "1.0",
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "data_source": "board_live",
        "status": "ok" if dv["locked"] and stream_rc == 0 else "signal_or_capture_issue",
        "selected_node": asdict(node),
        "discovered_nodes": [asdict(n) for n in nodes],
        "dv_timings": dv,
        "analysis": analysis,
        "note": "精确像素格式与 DMA-BUF 路径需使用 services/vision 中的 C++ V4L2 采集器实测。",
    }


def run_replay(replay_path: str, expected_fps: float) -> dict[str, Any]:
    with open(replay_path, "r", encoding="utf-8") as f:
        payload = json.load(f)
    events = [FrameEvent(**item) for item in payload.get("events", [])]
    analysis = analyze_frame_stream(events, expected_fps=expected_fps)
    return {
        "schema_version": "1.0",
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "data_source": "simulated_replay",
        "replay_file": os.path.basename(replay_path),
        "analysis": analysis,
        "note": "离线回放仅验证统计、丢帧与拔插恢复逻辑，不代表实板 HDMI RX 采集结果。",
    }


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="AIyolo M0 HDMI RX 发现与取帧统计工具")
    parser.add_argument("--mode", choices=["board", "replay"], required=True)
    parser.add_argument("--replay-file", help="离线回放 JSON 文件路径（--mode replay 必填）")
    parser.add_argument("--frames", type=int, default=300, help="板端连续取帧数")
    parser.add_argument("--expected-fps", type=float, default=60.0, help="期望信号帧率（如 60 或 59.94）")
    parser.add_argument("--save-frame", help="可选：保存原始帧文件路径（板端）")
    parser.add_argument("--output", help="输出 JSON 报告路径")
    args = parser.parse_args(argv)

    if args.mode == "replay":
        if not args.replay_file:
            parser.error("--mode replay 需要 --replay-file")
        result = run_replay(args.replay_file, args.expected_fps)
    else:
        result = run_board_probe(args.frames, args.expected_fps, args.save_frame)

    text = json.dumps(result, ensure_ascii=False, indent=2)
    if args.output:
        os.makedirs(os.path.dirname(os.path.abspath(args.output)), exist_ok=True)
        with open(args.output, "w", encoding="utf-8") as f:
            f.write(text + "\n")
    print(text)
    return 0


if __name__ == "__main__":
    sys.exit(main())

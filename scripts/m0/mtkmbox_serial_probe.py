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

"""Mt血手算力盒子系统 外接 mtkmbox（CH343 串口）探测、鼠标物理状态监控与板端动作触发引擎。

- 已核对 8K/1K 固件源码协议实现：
  - 默认波特率: 115200 8N1（范围 115200..4000000）。
  - 探测命令: `km.version()\\r\\n` → 返回 `km.MAKCU\\r\\n>>> ` 或 `kmbox: Ferrum\\r\\n>>> `。
  - 关闭回显: `km.echo(0)\\r\\n`（RAM 生效，断电恢复为 1；不影响流式遥测与无参查询）。
  - 事件驱动物理按键流（推荐，零轮询开销）: `km.buttons(1)\\r\\n` → 按键变化时推送 10 字节帧：
    `b'km.' + <mask_u8> + b'\\r\\n>>> '`（注意 mask 可含 `0x00`/`0x0A`/`0x0D`，必须按字节解析，禁止按行切分！）。
  - 可选鼠标流: `km.mouse(1, T)\\r\\n`（T∈[1,1000]）→ 推送 22 字节帧：
    `b'km.mouse' + <btn_u8> + <dx_i16_le> + <dy_i16_le> + <dw_i8> + <pan> + <tilt> + b'\\r\\n>>> '`。
  - 按键位掩码: `0x01`=left, `0x02`=right, `0x04`=middle, `0x08`=side1, `0x10`=side2。
  - 兼容无参只读查询: `km.left()` / `km.right()` / `km.middle()` / `km.side1()` / `km.side2()` → `0` 或 `1`。

安全与范围约束：
- 本工具仅监控鼠标物理按键状态并触发板端业务动作（启停检测、切预设、切预览、记日志、本地 Webhook），
  不包含鼠标位移注入、压枪、抖动、宏或任何游戏自动化功能。
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import time
import struct
from dataclasses import dataclass, field, asdict
from typing import Any, Dict, List, Optional, Tuple

CH343_USB_IDS = {(0x1A86, 0x55D3), (0x1A86, 0x55D4), (0x1A86, 0x7523)}
BUTTON_NAMES = ("left", "right", "middle", "side1", "side2")
BUTTON_QUERY_CMDS = {name: f"km.{name}()\r\n" for name in BUTTON_NAMES}
BTN_MASK_LEFT = 0x01
BTN_MASK_RIGHT = 0x02
BTN_MASK_MIDDLE = 0x04
BTN_MASK_SIDE1 = 0x08
BTN_MASK_SIDE2 = 0x10
STREAM_TRAILER = b"\r\n>>> "
BTN_FRAME_PREFIX = b"km."
BTN_FRAME_LEN = 10
MSE_FRAME_PREFIX = b"km.mouse"
MSE_FRAME_LEN = 22


def mask_to_button_state(mask: int, ts_ms: float = 0.0) -> "MouseButtonState":
    return MouseButtonState(
        left=bool(mask & BTN_MASK_LEFT),
        right=bool(mask & BTN_MASK_RIGHT),
        middle=bool(mask & BTN_MASK_MIDDLE),
        side1=bool(mask & BTN_MASK_SIDE1),
        side2=bool(mask & BTN_MASK_SIDE2),
        ts_ms=ts_ms,
    )


class BinaryStreamParser:
    """按字节解析 `km.buttons` (10B) 与 `km.mouse` (22B) 遥测帧。

    关键设计：mask_u8 取值可包含 0x00、0x0A (\\n = right|side1)、0x0D (\\r = left|middle|side1)，
    绝不能按文本行切分，必须严格匹配前缀与 6 字节尾缀 `\\r\\n>>> `。
    """

    def __init__(self) -> None:
        self._buf = bytearray()

    def feed(self, chunk: bytes, ts_ms: float = 0.0) -> List[Dict[str, Any]]:
        self._buf.extend(chunk)
        events: List[Dict[str, Any]] = []
        while True:
            idx_m = self._buf.find(MSE_FRAME_PREFIX)
            idx_b = self._buf.find(BTN_FRAME_PREFIX)
            candidates = [i for i in (idx_m, idx_b) if i >= 0]
            if not candidates:
                # 仅保留可能构成前缀的尾部字节
                if len(self._buf) > len(MSE_FRAME_PREFIX):
                    del self._buf[: len(self._buf) - len(MSE_FRAME_PREFIX)]
                break

            first = min(candidates)
            if first > 0:
                del self._buf[:first]

            if self._buf.startswith(MSE_FRAME_PREFIX):
                if len(self._buf) < MSE_FRAME_LEN:
                    break
                if self._buf[16:22] == STREAM_TRAILER:
                    btn = self._buf[8]
                    dx, dy, dw = struct.unpack_from("<hhb", self._buf, 9)
                    events.append({
                        "type": "mouse",
                        "mask": btn,
                        "buttons": mask_to_button_state(btn, ts_ms).as_dict(),
                        "dx": dx,
                        "dy": dy,
                        "wheel": dw,
                    })
                    del self._buf[:MSE_FRAME_LEN]
                    continue
                # 尾缀不匹配：跳过 1 字节继续重同步，防止卡死
                del self._buf[:1]
                continue

            if self._buf.startswith(BTN_FRAME_PREFIX):
                if len(self._buf) < BTN_FRAME_LEN:
                    break
                if self._buf[4:10] == STREAM_TRAILER:
                    mask = self._buf[3]
                    events.append({
                        "type": "buttons",
                        "mask": mask,
                        "buttons": mask_to_button_state(mask, ts_ms).as_dict(),
                    })
                    del self._buf[:BTN_FRAME_LEN]
                    continue
                # 若紧随其后可能是尚未收齐的 `km.mouse` 或确认文本 `km.buttons(...)`，检查长度
                if len(self._buf) < MSE_FRAME_LEN and b"km.mouse".startswith(bytes(self._buf)):
                    break
                del self._buf[:1]
                continue
        return events


@dataclass
class MouseButtonState:
    left: bool = False
    right: bool = False
    middle: bool = False
    side1: bool = False
    side2: bool = False
    ts_ms: float = 0.0

    def get(self, name: str) -> bool:
        return bool(getattr(self, name, False))

    def as_dict(self) -> Dict[str, Any]:
        return {
            "left": self.left,
            "right": self.right,
            "middle": self.middle,
            "side1": self.side1,
            "side2": self.side2,
            "ts_ms": round(self.ts_ms, 2),
        }


@dataclass
class TriggerRule:
    id: str
    name: str
    enabled: bool
    button: str  # left | right | middle | side1 | side2
    edge: str    # on_press | on_release | while_held
    action: str  # toggle_detection | start_detection | stop_detection | toggle_preview | switch_preset | log_event | local_webhook
    target: str = ""


@dataclass
class TriggerEvent:
    rule_id: str
    rule_name: str
    button: str
    edge: str
    action: str
    target: str
    ts_ms: float


def parse_version_reply(raw: str) -> Tuple[str, str]:
    """解析 `km.version()` 应答，兼容 1K 固件回显命令行与提示符 `>>>`。"""
    cleaned = raw.replace("\r", "\n")
    lines = [ln.strip() for ln in cleaned.split("\n") if ln.strip() and ln.strip() != ">>>"]
    lines = [ln for ln in lines if ln.lower() != "km.version()"]
    text = " ".join(lines)
    if "km.makcu" in text.lower():
        return "makcu_ascii", text
    if "ferrum" in text.lower():
        return "ferrum_ascii", text
    if text:
        return "unknown_ascii", text
    return "no_reply", ""


def parse_button_reply(raw: str, query_cmd: str = "") -> Optional[bool]:
    """解析无参按键查询返回值 `0` 或 `1`，兼容回显与提示符 `>>>`。"""
    cmd_clean = query_cmd.strip().lower()
    for line in raw.replace("\r", "\n").split("\n"):
        s = line.strip().replace(">>>", "").strip()
        if not s:
            continue
        if cmd_clean and s.lower() == cmd_clean:
            continue
        m = re.fullmatch(r"([01])", s)
        if m:
            return m.group(1) == "1"
    return None


class EdgeTriggerEngine:
    """带消抖的鼠标按键边沿触发引擎（仅触发板端业务动作）。"""

    def __init__(self, rules: List[TriggerRule], debounce_ms: float = 15.0) -> None:
        self.rules = rules
        self.debounce_ms = max(0.0, float(debounce_ms))
        self.last_state = MouseButtonState()
        self.last_edge_ts: Dict[str, float] = {}

    def update_rules(self, rules: List[TriggerRule], debounce_ms: float) -> None:
        self.rules = rules
        self.debounce_ms = max(0.0, float(debounce_ms))

    def process(self, cur: MouseButtonState) -> List[TriggerEvent]:
        events: List[TriggerEvent] = []
        now = cur.ts_ms
        for btn in BUTTON_NAMES:
            prev_v = self.last_state.get(btn)
            cur_v = cur.get(btn)
            edge: Optional[str] = None
            if not prev_v and cur_v:
                edge = "on_press"
            elif prev_v and not cur_v:
                edge = "on_release"
            elif prev_v and cur_v:
                edge = "while_held"

            if edge is None:
                continue
            # 始终同步真实物理状态，避免事件驱动流 km.buttons(1) 下快速点击 (<debounce_ms) 导致卡键；
            # 消抖窗口仅抑制短时间重复 on_press。
            setattr(self.last_state, btn, cur_v)
            if edge == "on_press":
                last_t = self.last_edge_ts.get(btn, -1e9)
                if now - last_t < self.debounce_ms:
                    continue
                self.last_edge_ts[btn] = now

            for r in self.rules:
                if r.enabled and r.button == btn and r.edge == edge:
                    events.append(TriggerEvent(
                        rule_id=r.id,
                        rule_name=r.name,
                        button=btn,
                        edge=edge,
                        action=r.action,
                        target=r.target,
                        ts_ms=now,
                    ))

        self.last_state.ts_ms = cur.ts_ms
        return events


def discover_ch343_ports() -> List[Dict[str, Any]]:
    """按 USB VID:PID 与描述发现 CH343 串口，不假设固定 COM 口或 /dev/ttyACM0。"""
    try:
        from serial.tools import list_ports  # type: ignore[import-untyped]
    except ImportError:
        return []
    found: List[Dict[str, Any]] = []
    for p in list_ports.comports():
        vid = p.vid or 0
        pid = p.pid or 0
        desc = f"{p.description or ''} {p.manufacturer or ''} {p.hwid or ''}".lower()
        is_ch343 = (vid, pid) in CH343_USB_IDS or "ch343" in desc
        found.append({
            "device": p.device,
            "description": p.description,
            "vid": f"0x{vid:04X}" if vid else None,
            "pid": f"0x{pid:04X}" if pid else None,
            "is_ch343_candidate": is_ch343,
        })
    found.sort(key=lambda x: (not x["is_ch343_candidate"], x["device"]))
    return found


def _send_and_read(ser: Any, cmd: str, wait_sec: float = 0.08) -> str:
    ser.reset_input_buffer()
    ser.write(cmd.encode("ascii"))
    ser.flush()
    deadline = time.monotonic() + wait_sec
    chunks: List[bytes] = []
    while time.monotonic() < deadline:
        waiting = ser.in_waiting
        if waiting:
            data = ser.read(waiting)
            chunks.append(data)
            if b">>>" in b"".join(chunks):
                break
        else:
            time.sleep(0.005)
    return b"".join(chunks).decode("ascii", errors="replace")


def probe_serial(port: str, baud: int) -> Dict[str, Any]:
    import serial  # type: ignore[import-untyped]

    with serial.Serial(port=port, baudrate=baud, bytesize=8, parity="N", stopbits=1, timeout=0.2) as ser:
        raw_ver = _send_and_read(ser, "km.version()\r\n", wait_sec=0.25)
        proto, ver_text = parse_version_reply(raw_ver)
        # 尝试关闭回显，失败不中断探测
        _ = _send_and_read(ser, "km.echo(0)\r\n", wait_sec=0.1)
        state = MouseButtonState(ts_ms=time.monotonic() * 1000.0)
        raw_buttons: Dict[str, Optional[bool]] = {}
        for btn in BUTTON_NAMES:
            cmd = BUTTON_QUERY_CMDS[btn]
            rep = _send_and_read(ser, cmd, wait_sec=0.06)
            val = parse_button_reply(rep, cmd)
            raw_buttons[btn] = val
            if val is not None:
                setattr(state, btn, val)
        return {
            "data_source": "mtkmbox_serial_live",
            "port": port,
            "baud": baud,
            "protocol_detected": proto,
            "version_text": ver_text,
            "raw_version_excerpt": raw_ver[:200],
            "buttons": state.as_dict(),
            "button_query_parsed": raw_buttons,
        }


def monitor_stream(port: str, baud: int, duration_sec: float = 0.0) -> int:
    """开启 km.echo(0) + km.buttons(1) 实时监听物理按键事件流（零轮询开销）。"""
    import serial  # type: ignore[import-untyped]

    parser = BinaryStreamParser()
    rules = [TriggerRule("t1", "侧键1启停检测", True, "side1", "on_press", "toggle_detection")]
    engine = EdgeTriggerEngine(rules, debounce_ms=15.0)

    with serial.Serial(port=port, baudrate=baud, bytesize=8, parity="N", stopbits=1, timeout=0.05) as ser:
        ver_raw = _send_and_read(ser, "km.version()\r\n", wait_sec=0.2)
        proto, ver_txt = parse_version_reply(ver_raw)
        _ = _send_and_read(ser, "km.echo(0)\r\n", wait_sec=0.1)
        _ = _send_and_read(ser, "km.buttons(1)\r\n", wait_sec=0.1)
        print(json.dumps({"event": "connected", "port": port, "baud": baud, "protocol": proto, "version": ver_txt}, ensure_ascii=False), flush=True)

        start = time.monotonic()
        try:
            while True:
                if duration_sec > 0 and (time.monotonic() - start) >= duration_sec:
                    break
                chunk = ser.read(ser.in_waiting or 1)
                if not chunk:
                    continue
                now_ms = time.monotonic() * 1000.0
                for ev in parser.feed(chunk, ts_ms=now_ms):
                    if ev["type"] == "buttons":
                        st = mask_to_button_state(ev["mask"], now_ms)
                        fired = [asdict(te) for te in engine.process(st)]
                        print(json.dumps({"event": "buttons", "mask": f"0x{ev['mask']:02X}", "buttons": st.as_dict(), "triggers": fired}, ensure_ascii=False), flush=True)
        except KeyboardInterrupt:
            pass
        finally:
            try:
                ser.write(b"km.buttons(0)\r\n")
                ser.flush()
            except Exception:
                pass
    return 0


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Mt血手算力盒子系统 外接 mtkmbox CH343 串口探测与事件流监听工具")
    parser.add_argument("--mode", choices=["list", "probe", "monitor", "sim"], default="list")
    parser.add_argument("--port", help="串口路径（Linux 如 /dev/ttyACM0，Windows 如 COM8）")
    parser.add_argument("--baud", type=int, default=115200)
    parser.add_argument("--duration", type=float, default=0.0, help="monitor 持续秒数（0 表示持续运行至 Ctrl+C）")
    args = parser.parse_args(argv)

    if args.mode == "list":
        ports = discover_ch343_ports()
        print(json.dumps({"data_source": "local_serial_scan", "ports": ports}, ensure_ascii=False, indent=2))
        return 0

    if args.mode == "sim":
        rules = [TriggerRule("t1", "侧键1启停检测", True, "side1", "on_press", "toggle_detection")]
        eng = EdgeTriggerEngine(rules, debounce_ms=15.0)
        out = []
        for s in (
            MouseButtonState(ts_ms=0.0),
            MouseButtonState(side1=True, ts_ms=50.0),
            MouseButtonState(side1=True, ts_ms=100.0),
            MouseButtonState(side1=False, ts_ms=150.0),
        ):
            out.extend([asdict(e) for e in eng.process(s)])
        print(json.dumps({"data_source": "simulated", "events": out}, ensure_ascii=False, indent=2))
        return 0

    if not args.port:
        ports = [p for p in discover_ch343_ports() if p["is_ch343_candidate"]]
        if not ports:
            print(json.dumps({"error": "未自动发现 CH343 串口设备，请使用 --port 指定"}, ensure_ascii=False))
            return 2
        args.port = ports[0]["device"]

    if args.mode == "monitor":
        return monitor_stream(args.port, args.baud, duration_sec=args.duration)

    report = probe_serial(args.port, args.baud)
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())

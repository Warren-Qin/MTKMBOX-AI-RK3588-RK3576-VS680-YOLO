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

"""Mt血手算力盒子系统 按需短时异常抓拍诊断会话引擎（双图：原图 + 诊断叠加图）。

特性与安全边界：
1. 仅支持用户手动触发的「单帧瞬抓」与「10 秒异常抓拍」（最多 16 组关键帧、压缩包 <= 2 MB），
   绝非 7x24 连续录像；滚动仅保留最近 3 次会话，适配 4GB 内存与 TF/eMMC 寿命。
2. 自动检测 7 类漏检/跟踪跑偏异常事件并优先保留异常瞬间双图：
   - NEAR_MISS_BELOW_CONF: 存在 0.10 ~ conf_threshold 的临界候选框被阈值过滤
   - SUDDEN_DROP_TO_ZERO: 连续检出突降为 0 框
   - ROI_EDGE_CLIP: 检测框紧贴自定义 ROI 裁剪边缘
   - TRACK_COASTING / TRACK_LOST: 锁定目标惯性外推或丢失
   - TRACK_ID_SWITCH_SUSPECT: 同类高重叠交叉或外观相似度骤降 (< 0.55)
   - INFER_LATENCY_SPIKE: 单帧耗时异常尖峰
   - HDMI_GEN_CHANGE: 信号失锁或时序代次变更
3. 安全隔离：
   - 仅本机管线生成干净 JPEG（剥离 EXIF/XMP/Comment，分辨率上限 960x540），禁止外部上传图片；
   - 导出给 AI 分析的摘要仅含纯结构化数值统计与脱敏日志，与图片像素物理隔离（防视觉提示词注入）。
"""

from __future__ import annotations

import io
import json
import os
import re
import secrets
import shutil
import time
import zipfile
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple

try:
    from PIL import Image, ImageDraw
    HAS_PILLOW = True
except ImportError:
    HAS_PILLOW = False


SAFE_SESSION_RE = re.compile(r"^cap-[a-f0-9]{12}$")
SAFE_FRAME_FILE_RE = re.compile(r"^(?:raw|overlay)_\d{3}\.jpg$")
MAX_KEYFRAME_PAIRS = 16
MAX_SESSIONS_RETAINED = 3
MAX_ZIP_BYTES = 2 * 1024 * 1024  # 2 MB 上限

ANOMALY_KEYS = (
    "NEAR_MISS_BELOW_CONF",
    "SUDDEN_DROP_TO_ZERO",
    "ROI_EDGE_CLIP",
    "TRACK_COASTING",
    "TRACK_LOST",
    "TRACK_ID_SWITCH_SUSPECT",
    "INFER_LATENCY_SPIKE",
    "HDMI_GEN_CHANGE",
)


def _box_iou_dict(a: Dict[str, Any], b: Dict[str, Any]) -> float:
    ix1 = max(float(a["x1"]), float(b["x1"]))
    iy1 = max(float(a["y1"]), float(b["y1"]))
    ix2 = min(float(a["x2"]), float(b["x2"]))
    iy2 = min(float(a["y2"]), float(b["y2"]))
    iw = max(0.0, ix2 - ix1)
    ih = max(0.0, iy2 - iy1)
    inter = iw * ih
    if inter <= 0.0:
        return 0.0
    aa = max(0.0, float(a["x2"]) - float(a["x1"])) * max(0.0, float(a["y2"]) - float(a["y1"]))
    ab = max(0.0, float(b["x2"]) - float(b["x1"])) * max(0.0, float(b["y2"]) - float(b["y1"]))
    union = aa + ab - inter
    return inter / union if union > 0.0 else 0.0


class AnomalyAnalyzer:
    """逐帧统计 7 类常见漏检与跟踪跑偏异常。"""

    def __init__(self) -> None:
        self.counts: Dict[str, int] = {k: 0 for k in ANOMALY_KEYS}
        self.prev_box_count = 0
        self.prev_signal_gen: Optional[int] = None
        self.prev_lock_state = "unlocked"
        self.latency_samples: List[float] = []
        self.frames_analyzed = 0
        self.total_boxes = 0
        self.total_near_miss = 0

    def analyze_frame(self, frame: Dict[str, Any], roi_mode: str = "full") -> List[str]:
        self.frames_analyzed += 1
        events: List[str] = []
        boxes = frame.get("boxes", []) or []
        near_miss = frame.get("near_miss_boxes", []) or []
        self.total_boxes += len(boxes)
        self.total_near_miss += len(near_miss)

        # 1. HDMI 失锁或代次变更
        sig_gen = int(frame.get("signal_generation", 0))
        hdmi_locked = bool(frame.get("hdmi_locked", True))
        if not hdmi_locked or (self.prev_signal_gen is not None and sig_gen != self.prev_signal_gen):
            events.append("HDMI_GEN_CHANGE")
        self.prev_signal_gen = sig_gen

        # 2. 临界阈值漏检 (0.10 ~ conf_threshold)
        if near_miss:
            events.append("NEAR_MISS_BELOW_CONF")

        # 3. 连续检出突降 0 框
        if hdmi_locked and self.prev_box_count >= 1 and len(boxes) == 0:
            events.append("SUDDEN_DROP_TO_ZERO")
        self.prev_box_count = len(boxes)

        # 4. ROI 边缘截断（仅自定义矩形 ROI 检查）
        roi_px = frame.get("roi_px", {})
        if roi_mode == "rect" and roi_px:
            rx1 = float(roi_px.get("x", 0))
            ry1 = float(roi_px.get("y", 0))
            rx2 = rx1 + float(roi_px.get("width", 0))
            ry2 = ry1 + float(roi_px.get("height", 0))
            margin = 5.0
            for b in boxes:
                if (
                    abs(float(b["x1"]) - rx1) <= margin
                    or abs(float(b["y1"]) - ry1) <= margin
                    or abs(float(b["x2"]) - rx2) <= margin
                    or abs(float(b["y2"]) - ry2) <= margin
                ):
                    events.append("ROI_EDGE_CLIP")
                    break

        # 5. 锁定目标外推 / 丢失
        lock_state = str(frame.get("lock_state", "unlocked"))
        has_predicted = any(bool(b.get("is_predicted")) for b in boxes)
        if lock_state == "coasting" or has_predicted:
            events.append("TRACK_COASTING")
        if lock_state == "lost" and self.prev_lock_state != "lost":
            events.append("TRACK_LOST")
        self.prev_lock_state = lock_state

        # 6. 疑似同类高重叠交叉或外观相似度骤降
        suspect_switch = False
        for i in range(len(boxes)):
            bi = boxes[i]
            if bi.get("is_locked_target") and bi.get("appearance_sim") is not None:
                if float(bi["appearance_sim"]) < 0.55:
                    suspect_switch = True
                    break
            for j in range(i + 1, len(boxes)):
                bj = boxes[j]
                if bi.get("class_id") == bj.get("class_id") and _box_iou_dict(bi, bj) >= 0.25:
                    suspect_switch = True
                    break
            if suspect_switch:
                break
        if suspect_switch:
            events.append("TRACK_ID_SWITCH_SUSPECT")

        # 7. 推理耗时尖峰
        lat_ms = float(frame.get("timings_ms", {}).get("board_total_ms", 0.0) or 0.0)
        if lat_ms > 0.0:
            avg_lat = (sum(self.latency_samples) / len(self.latency_samples)) if self.latency_samples else lat_ms
            if len(self.latency_samples) >= 3 and lat_ms > max(35.0, avg_lat * 1.8):
                events.append("INFER_LATENCY_SPIKE")
            self.latency_samples.append(lat_ms)

        uniq_events = list(dict.fromkeys(events))
        for ev in uniq_events:
            if ev in self.counts:
                self.counts[ev] += 1
        return uniq_events

    def generate_root_cause_hints(self, diagnostics: Optional[Dict[str, Any]] = None) -> List[str]:
        hints: List[str] = []
        c = self.counts
        if c["NEAR_MISS_BELOW_CONF"] > 0:
            hints.append(
                f"发现 {c['NEAR_MISS_BELOW_CONF']} 帧存在临界低分候选框（位于 0.10~当前阈值之间，已在叠加图中用灰虚线标出）："
                "建议先核对置信度是否偏高，或对比原图检查是否因暗光/INT8 量化掉点所致。"
            )
        if c["SUDDEN_DROP_TO_ZERO"] > 0:
            hints.append(
                f"出现 {c['SUDDEN_DROP_TO_ZERO']} 次连续检出突降 0 框：请重点查看对应原图是否存在高速运动模糊、目标出画或 RGB/BGR 色序错配。"
            )
        if c["ROI_EDGE_CLIP"] > 0:
            hints.append(
                f"有 {c['ROI_EDGE_CLIP']} 帧目标紧贴自定义 ROI 裁剪边缘：建议适当放宽 ROI 区域避免目标被截断导致漏检。"
            )
        if c["TRACK_COASTING"] > 0 or c["TRACK_LOST"] > 0:
            hints.append(
                f"锁定目标发生 {c['TRACK_COASTING']} 帧遮挡惯性外推 / {c['TRACK_LOST']} 次彻底丢失：已优先截取遮挡前后双图，可用于核对遮挡恢复速度。"
            )
        if c["TRACK_ID_SWITCH_SUSPECT"] > 0:
            hints.append(
                f"检测到 {c['TRACK_ID_SWITCH_SUSPECT']} 帧同类目标高重叠交叉或外观相似度偏低：请对照叠加图确认 Track ID 是否保持稳定。"
            )
        if c["INFER_LATENCY_SPIKE"] > 0:
            hints.append(
                f"记录到 {c['INFER_LATENCY_SPIKE']} 次单帧延迟尖峰：建议结合板载温度与模型架构（如 YOLO12/v10 耗时较高）排查是否过热降频。"
            )
        if c["HDMI_GEN_CHANGE"] > 0:
            hints.append(
                f"记录到 {c['HDMI_GEN_CHANGE']} 次 HDMI 信号失锁或时序变更：请检查 HDMI 线材、分辨率切换或前端信号源。"
            )
        if not hints:
            hints.append("本次抓拍窗口内未检测到显著异常事件；双图与轨迹已打包，可用于常规效果复盘。")
        if diagnostics and diagnostics.get("simulated"):
            hints.append("[说明] 当前为开发机离线模拟画面抓拍，仅验证诊断打包与异常归因流程，非香橙派实板画面。")
        return hints


def render_dual_diagnostic_jpegs(
    frame: Dict[str, Any],
    events: List[str],
    raw_source_jpeg: Optional[bytes] = None,
    width: int = 960,
    height: int = 540,
    quality: int = 76,
) -> Tuple[bytes, bytes]:
    """生成干净无 EXIF 的成对双图：(原图 raw_jpeg, 诊断叠加图 overlay_jpeg)。"""
    if not HAS_PILLOW:
        stub = b"PILLOW_NOT_INSTALLED"
        return stub, stub

    if raw_source_jpeg:
        base_img = Image.open(io.BytesIO(raw_source_jpeg)).convert("RGB")
        if base_img.width > width or base_img.height > height:
            base_img.thumbnail((width, height))
    else:
        # 合成无框“原图”（模拟模式下清晰绘制虚拟目标色块，方便对比叠加框对齐）
        base_img = Image.new("RGB", (width, height), (11, 13, 16))
        d_raw = ImageDraw.Draw(base_img)
        for gx in range(0, width, 64):
            d_raw.line((gx, 0, gx, height), fill=(22, 26, 32))
        for gy in range(0, height, 64):
            d_raw.line((0, gy, width, gy), fill=(22, 26, 32))
        sx = width / max(1, int(frame.get("source_width", 1920)))
        sy = height / max(1, int(frame.get("source_height", 1080)))
        # 在模拟原图里绘出代表目标的实体剪影（不画检测框，方便对照原图与叠加图）
        for b in frame.get("boxes", []) or []:
            x1, y1 = int(float(b["x1"]) * sx), int(float(b["y1"]) * sy)
            x2, y2 = int(float(b["x2"]) * sx), int(float(b["y2"]) * sy)
            cid = int(b.get("class_id", 0))
            fill_col = (56, 84, 128) if cid == 0 else (72, 108, 76)
            d_raw.rectangle((x1, y1, x2, y2), fill=fill_col)
        for nm in frame.get("near_miss_boxes", []) or []:
            x1, y1 = int(float(nm["x1"]) * sx), int(float(nm["y1"]) * sy)
            x2, y2 = int(float(nm["x2"]) * sx), int(float(nm["y2"]) * sy)
            d_raw.rectangle((x1, y1, x2, y2), fill=(54, 56, 62))
        if frame.get("simulated"):
            d_raw.rectangle((0, 0, width, 24), fill=(40, 44, 52))
            d_raw.text((10, 6), f"SIMULATED RAW FRAME #{frame.get('frame_id', 0)} (NO OVERLAY BOXES)", fill=(220, 224, 232))

    # 1. 保存干净原图 JPEG（不带 EXIF/Comment）
    raw_buf = io.BytesIO()
    base_img.save(raw_buf, format="JPEG", quality=quality, optimize=True)
    raw_bytes = raw_buf.getvalue()

    # 2. 在副本上绘制全量诊断叠加图层
    ov_img = base_img.copy()
    draw = ImageDraw.Draw(ov_img)
    pw, ph = ov_img.size
    sx = pw / max(1, int(frame.get("source_width", 1920)))
    sy = ph / max(1, int(frame.get("source_height", 1080)))

    # ROI 区域
    roi = frame.get("roi_px", {})
    if roi:
        rx1, ry1 = int(float(roi.get("x", 0)) * sx), int(float(roi.get("y", 0)) * sy)
        rx2 = int((float(roi.get("x", 0)) + float(roi.get("width", 0))) * sx)
        ry2 = int((float(roi.get("y", 0)) + float(roi.get("height", 0))) * sy)
        draw.rectangle((rx1, ry1, rx2, ry2), outline=(255, 96, 43), width=2)

    # 临界低分漏检框（浅灰框 + NEAR_MISS 标签）
    for nm in frame.get("near_miss_boxes", []) or []:
        x1, y1 = int(float(nm["x1"]) * sx), int(float(nm["y1"]) * sy)
        x2, y2 = int(float(nm["x2"]) * sx), int(float(nm["y2"]) * sy)
        draw.rectangle((x1, y1, x2, y2), outline=(170, 175, 186), width=2)
        lbl = f"NEAR_MISS {nm.get('class_name', 'obj')} {float(nm.get('score', 0)):.2f}"
        draw.rectangle((x1, max(26, y1 - 16), x1 + len(lbl) * 6 + 8, max(42, y1)), fill=(78, 82, 92))
        draw.text((x1 + 4, max(28, y1 - 14)), lbl, fill=(245, 246, 248))

    # 正式检出框 & 锁定/外推目标框
    for b in frame.get("boxes", []) or []:
        x1, y1 = int(float(b["x1"]) * sx), int(float(b["y1"]) * sy)
        x2, y2 = int(float(b["x2"]) * sx), int(float(b["y2"]) * sy)
        locked = bool(b.get("is_locked_target"))
        predicted = bool(b.get("is_predicted"))
        col = (45, 212, 143) if locked else (255, 96, 43)
        draw.rectangle((x1, y1, x2, y2), outline=col, width=3 if locked else 2)
        tid = f"#{b['track_id']} " if b.get("track_id") else ""
        st = " [COAST]" if predicted else (" [LOCK]" if locked else "")
        lbl = f"{tid}{b.get('class_name', 'obj')} {float(b.get('score', 0)):.2f}{st}"
        draw.rectangle((x1, max(26, y1 - 16), x1 + len(lbl) * 6 + 8, max(42, y1)), fill=col)
        draw.text((x1 + 4, max(28, y1 - 14)), lbl, fill=(16, 12, 8))

    # 顶部诊断栏
    ev_txt = ", ".join(events) if events else "NORMAL"
    bar_col = (196, 54, 42) if events else (255, 96, 43)
    draw.rectangle((0, 0, pw, 26), fill=bar_col)
    sim_tag = "SIM | " if frame.get("simulated") else ""
    draw.text(
        (10, 6),
        f"{sim_tag}DIAG OVERLAY F#{frame.get('frame_id', 0)} | BOX={len(frame.get('boxes', []))} NEAR={len(frame.get('near_miss_boxes', []))} | {ev_txt}",
        fill=(255, 255, 255),
    )

    ov_buf = io.BytesIO()
    ov_img.save(ov_buf, format="JPEG", quality=quality, optimize=True)
    return raw_bytes, ov_buf.getvalue()


def format_capture_copyable_summary(summary: Dict[str, Any]) -> str:
    """生成 AI 安全的纯文本统计摘要（不含图片字节，防视觉提示词注入）。"""
    c = summary.get("anomaly_counts", {})
    d = summary.get("diagnostics", {})
    lines = [
        f"=== Mt血手算力盒子系统 异常抓拍诊断统计 ({summary.get('session_id', '')}) ===",
        f"时间: {summary.get('created_at', '')} | 模式: {summary.get('mode', '')} | 时长: {summary.get('duration_sec', 0)}s",
        f"分析总帧数: {summary.get('frames_analyzed', 0)} | 保留双图关键帧: {summary.get('keyframe_pairs_saved', 0)} 组 | 诊断包体积: {summary.get('zip_size_bytes', 0)} B",
        f"异常计数: 临界漏检={c.get('NEAR_MISS_BELOW_CONF', 0)}, 突降0框={c.get('SUDDEN_DROP_TO_ZERO', 0)}, ROI截断={c.get('ROI_EDGE_CLIP', 0)}, 外推={c.get('TRACK_COASTING', 0)}, 丢失={c.get('TRACK_LOST', 0)}, 疑似串ID={c.get('TRACK_ID_SWITCH_SUSPECT', 0)}, 延迟尖峰={c.get('INFER_LATENCY_SPIKE', 0)}, HDMI变更={c.get('HDMI_GEN_CHANGE', 0)}",
    ]
    if d:
        lines.append(
            f"模型参数: id={d.get('active_model_id', '--')} arch={d.get('active_model_arch', '--')} "
            f"input={d.get('model_input', '--')} quant={d.get('model_quant', '--')} "
            f"conf={d.get('confidence_threshold', '--')} iou={d.get('nms_iou_threshold', '--')} roi={d.get('roi_summary', '--')}"
        )
    lines.append("--- 自动归因建议 ---")
    for h in summary.get("root_cause_hints", []):
        lines.append(f"- {h}")
    lines.append("（注：原图与叠加图已本地打包在对应 .zip 中，供开发者人工复核，未直传 AI 以防视觉注入）")
    lines.append("=== END OF CAPTURE SUMMARY ===")
    return "\n".join(lines)


class DebugCaptureSession:
    """管理单次短时异常抓拍会话并写出受控体积的 .zip 诊断包。"""

    def __init__(
        self,
        root_dir: Path,
        mode: str,
        diagnostics: Dict[str, Any],
        roi_mode: str = "full",
    ) -> None:
        self.root_dir = root_dir
        self.session_id = "cap-" + secrets.token_hex(6)
        self.mode = mode if mode in ("single", "window_10s") else "window_10s"
        self.session_dir = root_dir / self.session_id
        self.frames_dir = self.session_dir / "frames"
        self.frames_dir.mkdir(parents=True, exist_ok=True)
        self.diagnostics = diagnostics
        self.roi_mode = roi_mode
        self.analyzer = AnomalyAnalyzer()
        self.created_at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        self.start_mono = time.monotonic()
        self.last_saved_mono = 0.0
        self.frame_records: List[Dict[str, Any]] = []
        self.keyframes: List[Dict[str, Any]] = []
        self.total_img_bytes = 0

    def ingest_frame(self, frame: Dict[str, Any], raw_source_jpeg: Optional[bytes] = None, force_save: bool = False) -> List[str]:
        now = time.monotonic()
        elapsed = round(max(0.0, now - self.start_mono), 3)
        events = self.analyzer.analyze_frame(frame, roi_mode=self.roi_mode)
        self.frame_records.append({
            "frame_id": frame.get("frame_id", 0),
            "elapsed_sec": elapsed,
            "signal_generation": frame.get("signal_generation", 0),
            "lock_state": frame.get("lock_state", "unlocked"),
            "locked_track_id": frame.get("locked_track_id", -1),
            "box_count": len(frame.get("boxes", []) or []),
            "near_miss_count": len(frame.get("near_miss_boxes", []) or []),
            "boxes": frame.get("boxes", []) or [],
            "near_miss_boxes": frame.get("near_miss_boxes", []) or [],
            "timings_ms": frame.get("timings_ms", {}),
            "events": events,
        })

        # 关键帧保留策略：上限 16 组双图 & 总图片字节 <= 1.75 MB（给 JSON/日志留足 250KB，保证总 zip <= 2 MB）
        can_save_more = len(self.keyframes) < MAX_KEYFRAME_PAIRS and self.total_img_bytes < int(MAX_ZIP_BYTES * 0.85)
        periodic_due = (now - self.last_saved_mono) >= 0.7
        should_save = can_save_more and (force_save or len(self.keyframes) == 0 or bool(events) or periodic_due)
        if should_save:
            idx = len(self.keyframes) + 1
            raw_bytes, ov_bytes = render_dual_diagnostic_jpegs(frame, events, raw_source_jpeg=raw_source_jpeg)
            if self.total_img_bytes + len(raw_bytes) + len(ov_bytes) <= int(MAX_ZIP_BYTES * 0.90) or idx == 1:
                raw_name = f"raw_{idx:03d}.jpg"
                ov_name = f"overlay_{idx:03d}.jpg"
                (self.frames_dir / raw_name).write_bytes(raw_bytes)
                (self.frames_dir / ov_name).write_bytes(ov_bytes)
                self.total_img_bytes += len(raw_bytes) + len(ov_bytes)
                self.last_saved_mono = now
                self.keyframes.append({
                    "index": idx,
                    "frame_id": int(frame.get("frame_id", 0)),
                    "elapsed_sec": elapsed,
                    "box_count": len(frame.get("boxes", []) or []),
                    "near_miss_count": len(frame.get("near_miss_boxes", []) or []),
                    "raw_file": raw_name,
                    "overlay_file": ov_name,
                    "events": events,
                })
        return events

    def finalize(self, recent_logs: Optional[List[Dict[str, Any]]] = None) -> Dict[str, Any]:
        duration = round(max(0.0, time.monotonic() - self.start_mono), 2)
        hints = self.analyzer.generate_root_cause_hints(self.diagnostics)
        summary: Dict[str, Any] = {
            "schema_version": "1.0",
            "session_id": self.session_id,
            "mode": self.mode,
            "created_at": self.created_at,
            "duration_sec": duration,
            "frames_analyzed": self.analyzer.frames_analyzed,
            "keyframe_pairs_saved": len(self.keyframes),
            "image_mode": "raw_and_overlay",
            "simulated": bool(self.diagnostics.get("simulated", False)),
            "zip_size_bytes": 0,
            "anomaly_counts": dict(self.analyzer.counts),
            "root_cause_hints": hints,
            "diagnostics": self.diagnostics,
            "keyframes": self.keyframes,
        }

        frames_jsonl = "\n".join(json.dumps(r, ensure_ascii=False) for r in self.frame_records) + "\n"
        (self.session_dir / "frames.jsonl").write_text(frames_jsonl, encoding="utf-8")

        logs_lines = [
            f"[{e.get('timestamp', '')}][{e.get('level', '')}][{e.get('source', '')}] {e.get('message', '')}"
            for e in (recent_logs or [])[-30:]
        ]
        logs_text = "\n".join(logs_lines) + "\n"
        (self.session_dir / "logs.txt").write_text(logs_text, encoding="utf-8")

        # 打包压缩 zip
        zip_path = self.session_dir / f"aiyolo-debug-{self.session_id}.zip"
        with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as zf:
            zf.writestr("frames.jsonl", frames_jsonl.encode("utf-8"))
            zf.writestr("logs.txt", logs_text.encode("utf-8"))
            for kf in self.keyframes:
                for fname in (kf["raw_file"], kf["overlay_file"]):
                    fpath = self.frames_dir / fname
                    if fpath.is_file():
                        zf.write(fpath, arcname=f"frames/{fname}")
            # 暂写 summary 后统计 zip 大小，再补齐 summary.json + README_ZH.txt
            tmp_readme = format_capture_copyable_summary(summary)
            zf.writestr("README_ZH.txt", tmp_readme.encode("utf-8"))
            zf.writestr("summary.json", json.dumps(summary, ensure_ascii=False, indent=2).encode("utf-8"))

        summary["zip_size_bytes"] = zip_path.stat().st_size
        summary["copyable_summary"] = format_capture_copyable_summary(summary)
        (self.session_dir / "summary.json").write_text(
            json.dumps(summary, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
        )
        prune_old_sessions(self.root_dir, keep=MAX_SESSIONS_RETAINED)
        return summary


def prune_old_sessions(root_dir: Path, keep: int = MAX_SESSIONS_RETAINED) -> None:
    if not root_dir.is_dir():
        return
    dirs = sorted(
        [d for d in root_dir.iterdir() if d.is_dir() and SAFE_SESSION_RE.match(d.name)],
        key=lambda p: p.stat().st_mtime,
        reverse=True,
    )
    for old in dirs[keep:]:
        shutil.rmtree(old, ignore_errors=True)


def list_saved_sessions(root_dir: Path) -> List[Dict[str, Any]]:
    if not root_dir.is_dir():
        return []
    pairs: List[Tuple[int, Dict[str, Any]]] = []
    for d in root_dir.iterdir():
        if not d.is_dir() or not SAFE_SESSION_RE.match(d.name):
            continue
        sp = d / "summary.json"
        if sp.is_file():
            try:
                obj = json.loads(sp.read_text(encoding="utf-8"))
                if isinstance(obj, dict):
                    pairs.append((sp.stat().st_mtime_ns, obj))
            except Exception:
                pass
    pairs.sort(key=lambda x: (x[0], str(x[1].get("created_at", ""))), reverse=True)
    return [p[1] for p in pairs[:MAX_SESSIONS_RETAINED]]


def validate_session_and_frame_path(root_dir: Path, session_id: str, filename: str) -> Optional[Path]:
    if not SAFE_SESSION_RE.match(session_id) or not SAFE_FRAME_FILE_RE.match(filename):
        return None
    p = (root_dir / session_id / "frames" / filename).resolve()
    try:
        p.relative_to(root_dir.resolve())
    except ValueError:
        return None
    return p if p.is_file() else None


def validate_session_zip_path(root_dir: Path, session_id: str) -> Optional[Path]:
    if not SAFE_SESSION_RE.match(session_id):
        return None
    p = (root_dir / session_id / f"aiyolo-debug-{session_id}.zip").resolve()
    try:
        p.relative_to(root_dir.resolve())
    except ValueError:
        return None
    return p if p.is_file() else None

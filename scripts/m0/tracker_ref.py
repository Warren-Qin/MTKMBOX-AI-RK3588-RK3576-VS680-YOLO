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

"""AIyolo 动态高速多目标跟踪与抗同类干扰参考实现（与 C++20 services/vision/src/tracker.cpp 严格对齐）。

特性：
- 精确匈牙利算法（Kuhn-Munkres）二分图全局最优匹配，避免贪心匹配在同类交叉时误配
- 动态 dt 速度外推 + 遮挡速度阻尼 + 相机全局运动补偿 (GMC: gmc_dx, gmc_dy)
- 真实 OC-SORT 观测中心方向一致性 (OCM) 与跨遮挡真实时间差速度更新（防止遮挡后速度爆炸）
- ByteTrack 高低分两阶段关联（遮挡掉分救回）
- 遮挡期/同类重叠期禁止更新外观模板（防干扰物污染）
- 目标锁定滞回状态机: UNLOCKED / LOCKED / COASTING / REACQUIRE / LOST
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from typing import Dict, List, Optional, Sequence, Tuple


@dataclass
class TrackObs:
    x1: float
    y1: float
    x2: float
    y2: float
    score: float
    class_id: int
    class_name: str
    appearance_feat: List[float] = field(default_factory=list)


@dataclass
class TrackerConfig:
    high_thresh: float = 0.45
    low_thresh: float = 0.15
    max_coast_frames: int = 12
    max_reacquire_frames: int = 45
    weight_iou: float = 0.30
    weight_center: float = 0.25
    weight_scale: float = 0.10
    weight_momentum: float = 0.15
    weight_appearance: float = 0.20
    stage1_max_cost: float = 0.68
    stage2_max_cost: float = 0.62
    reacquire_min_app_sim: float = 0.72
    velocity_ema: float = 0.35
    coast_velocity_decay: float = 0.95
    appearance_ema: float = 0.15
    occlusion_overlap_iou: float = 0.25


def solve_hungarian_assignment(cost_matrix: Sequence[Sequence[float]], max_cost: float) -> List[Tuple[int, int]]:
    """精确匈牙利算法（Kuhn-Munkres）：仅返回代价 <= max_cost 的全局最小权二分图匹配。"""
    orig_rows = len(cost_matrix)
    if orig_rows == 0:
        return []
    orig_cols = len(cost_matrix[0])
    if orig_cols == 0:
        return []

    transposed = orig_rows > orig_cols
    n = orig_cols if transposed else orig_rows
    m = orig_rows if transposed else orig_cols
    infeasible = max_cost + 1.0

    def cell(r: int, c: int) -> float:
        v = cost_matrix[c][r] if transposed else cost_matrix[r][c]
        return v if v <= max_cost else infeasible

    u = [0.0] * (n + 1)
    v = [0.0] * (m + 1)
    p = [0] * (m + 1)
    way = [0] * (m + 1)

    for i in range(1, n + 1):
        p[0] = i
        j0 = 0
        minv = [float("inf")] * (m + 1)
        used = [False] * (m + 1)
        while True:
            used[j0] = True
            i0 = p[j0]
            delta = float("inf")
            j1 = 0
            for j in range(1, m + 1):
                if used[j]:
                    continue
                cur = cell(i0 - 1, j - 1) - u[i0] - v[j]
                if cur < minv[j]:
                    minv[j] = cur
                    way[j] = j0
                if minv[j] < delta:
                    delta = minv[j]
                    j1 = j
            for j in range(0, m + 1):
                if used[j]:
                    u[p[j]] += delta
                    v[j] -= delta
                else:
                    minv[j] -= delta
            j0 = j1
            if p[j0] == 0:
                break
        while True:
            j1 = way[j0]
            p[j0] = p[j1]
            j0 = j1
            if j0 == 0:
                break

    matches: List[Tuple[int, int]] = []
    for j in range(1, m + 1):
        if p[j] == 0:
            continue
        r = (j - 1) if transposed else (p[j] - 1)
        c = (p[j] - 1) if transposed else (j - 1)
        if cost_matrix[r][c] <= max_cost:
            matches.append((r, c))
    return matches


def _iou(a: Tuple[float, float, float, float], b: Tuple[float, float, float, float]) -> float:
    ix1, iy1 = max(a[0], b[0]), max(a[1], b[1])
    ix2, iy2 = min(a[2], b[2]), min(a[3], b[3])
    iw, ih = max(0.0, ix2 - ix1), max(0.0, iy2 - iy1)
    inter = iw * ih
    if inter <= 0.0:
        return 0.0
    aa = max(0.0, a[2] - a[0]) * max(0.0, a[3] - a[1])
    ab = max(0.0, b[2] - b[0]) * max(0.0, b[3] - b[1])
    uni = aa + ab - inter
    return inter / uni if uni > 0.0 else 0.0


def _l2_normalize(v: List[float]) -> List[float]:
    n = math.sqrt(sum(x * x for x in v))
    return [x / n for x in v] if n > 1e-6 else v


def cosine_similarity(a: Sequence[float], b: Sequence[float]) -> float:
    if not a or len(a) != len(b):
        return -1.0
    dot = sum(x * y for x, y in zip(a, b))
    na = math.sqrt(sum(x * x for x in a))
    nb = math.sqrt(sum(y * y for y in b))
    if na * nb <= 1e-6:
        return -1.0
    return max(-1.0, min(1.0, dot / (na * nb)))


def estimate_gmc_translation_sad(
    prev_grid: Sequence[Sequence[float]],
    curr_grid: Sequence[Sequence[float]],
    max_shift: int = 8,
) -> Tuple[float, float]:
    """轻量二维灰度网格平移估计（SAD 最小化 + 孔径并列最小位移择优），用于低算力背景运动补偿 GMC。"""
    h = len(prev_grid)
    if h == 0 or h != len(curr_grid):
        return (0.0, 0.0)
    w = len(prev_grid[0])
    if w == 0 or w != len(curr_grid[0]):
        return (0.0, 0.0)

    best_dx, best_dy = 0, 0
    best_sad = float("inf")
    best_norm = float("inf")
    margin = min(max_shift, max(1, (min(w, h) - 2) // 2))
    for dy in range(-margin, margin + 1):
        for dx in range(-margin, margin + 1):
            sad = 0.0
            cnt = 0
            for y in range(margin, h - margin):
                row_p = prev_grid[y]
                row_c = curr_grid[y + dy]
                for x in range(margin, w - margin):
                    sad += abs(row_c[x + dx] - row_p[x])
                    cnt += 1
            if cnt > 0:
                avg = sad / cnt
                norm = float(dx * dx + dy * dy)
                if avg < best_sad - 1e-6 or (abs(avg - best_sad) <= 1e-6 and norm < best_norm):
                    best_sad = avg
                    best_norm = norm
                    best_dx, best_dy = dx, dy
    return (float(best_dx), float(best_dy))


class _Track:
    def __init__(self, tid: int, obs: TrackObs) -> None:
        self.id = tid
        self.class_id = obs.class_id
        self.class_name = obs.class_name
        self.cx = (obs.x1 + obs.x2) * 0.5
        self.cy = (obs.y1 + obs.y2) * 0.5
        self.last_obs_cx = self.cx
        self.last_obs_cy = self.cy
        self.time_since_obs_sec = 0.0
        self.w = max(1.0, obs.x2 - obs.x1)
        self.h = max(1.0, obs.y2 - obs.y1)
        self.vx = 0.0
        self.vy = 0.0
        self.score = obs.score
        self.age = 1
        self.hits = 1
        self.missed_frames = 0
        self.last_app_sim = -1.0
        self.appearance_feat = _l2_normalize(list(obs.appearance_feat)) if obs.appearance_feat else []

    def bbox(self) -> Tuple[float, float, float, float]:
        return (self.cx - self.w * 0.5, self.cy - self.h * 0.5, self.cx + self.w * 0.5, self.cy + self.h * 0.5)


class DynamicTracker:
    def __init__(self, cfg: Optional[TrackerConfig] = None) -> None:
        self.cfg = cfg or TrackerConfig()
        self.tracks: List[_Track] = []
        self.next_id = 1
        self.locked_id = -1
        self.lock_state = "unlocked"
        self.last_locked_missed = 0
        self.last_locked_app_sim = -1.0

    def lock_target(self, track_id: int) -> None:
        self.locked_id = int(track_id)
        self.lock_state = "locked" if self.locked_id > 0 else "unlocked"
        self.last_locked_missed = 0

    def unlock(self) -> None:
        self.locked_id = -1
        self.lock_state = "unlocked"
        self.last_locked_missed = 0
        self.last_locked_app_sim = -1.0

    def reset(self) -> None:
        self.tracks.clear()
        self.next_id = 1
        self.unlock()

    def _has_same_class_overlap(self, obs_list: Sequence[TrackObs], idx: int) -> bool:
        cur = obs_list[idx]
        cur_b = (cur.x1, cur.y1, cur.x2, cur.y2)
        for j, other in enumerate(obs_list):
            if j == idx or other.class_id != cur.class_id:
                continue
            if _iou(cur_b, (other.x1, other.y1, other.x2, other.y2)) > self.cfg.occlusion_overlap_iou:
                return True
        return False

    def _cost(self, tr: _Track, obs: TrackObs) -> float:
        if tr.class_id != obs.class_id:
            return 10.0
        obs_b = (obs.x1, obs.y1, obs.x2, obs.y2)
        cost_iou = 1.0 - _iou(tr.bbox(), obs_b)
        ocx, ocy = (obs.x1 + obs.x2) * 0.5, (obs.y1 + obs.y2) * 0.5
        ow, oh = max(1.0, obs.x2 - obs.x1), max(1.0, obs.y2 - obs.y1)
        diag = max(16.0, math.hypot(tr.w, tr.h))
        dist = math.hypot(ocx - tr.cx, ocy - tr.cy)
        max_gate = diag * (1.8 + 0.35 * min(tr.missed_frames, 12))
        if dist > max_gate:
            return 10.0
        cost_center = min(1.0, dist / max_gate)
        ratio_w = min(tr.w, ow) / max(tr.w, ow)
        ratio_h = min(tr.h, oh) / max(tr.h, oh)
        cost_scale = 1.0 - (ratio_w * ratio_h)

        # 真实 OC-SORT OCM：基于最近真实观测点 last_obs_* 而非外推点
        cost_mom = 0.0
        speed = math.hypot(tr.vx, tr.vy)
        if speed > 20.0 and tr.time_since_obs_sec > 1e-4:
            dx_obs = ocx - tr.last_obs_cx
            dy_obs = ocy - tr.last_obs_cy
            d_obs = math.hypot(dx_obs, dy_obs)
            if d_obs > 3.0:
                cos_dir = (tr.vx * dx_obs + tr.vy * dy_obs) / (speed * d_obs)
                cost_mom = 0.5 * (1.0 - max(-1.0, min(1.0, cos_dir)))

        if tr.appearance_feat and obs.appearance_feat:
            sim = cosine_similarity(tr.appearance_feat, obs.appearance_feat)
            cost_app = max(0.0, min(1.0, 1.0 - max(0.0, sim)))
            if tr.id == self.locked_id and self.lock_state == "reacquire" and sim < self.cfg.reacquire_min_app_sim:
                return 10.0
            return (
                self.cfg.weight_iou * cost_iou
                + self.cfg.weight_center * cost_center
                + self.cfg.weight_scale * cost_scale
                + self.cfg.weight_momentum * cost_mom
                + self.cfg.weight_appearance * cost_app
            )

        denom = self.cfg.weight_iou + self.cfg.weight_center + self.cfg.weight_scale + self.cfg.weight_momentum
        return (
            self.cfg.weight_iou * cost_iou
            + self.cfg.weight_center * cost_center
            + self.cfg.weight_scale * cost_scale
            + self.cfg.weight_momentum * cost_mom
        ) / max(denom, 1e-6)

    def update(
        self,
        observations: Sequence[TrackObs],
        dt_sec: float,
        gmc_dx: float = 0.0,
        gmc_dy: float = 0.0,
    ) -> List[Dict[str, object]]:
        safe_dt = max(0.001, min(0.5, float(dt_sec)))
        for tr in self.tracks:
            if tr.missed_frames > 0:
                tr.vx *= self.cfg.coast_velocity_decay
                tr.vy *= self.cfg.coast_velocity_decay
            tr.cx += tr.vx * safe_dt + gmc_dx
            tr.cy += tr.vy * safe_dt + gmc_dy
            tr.last_obs_cx += gmc_dx
            tr.last_obs_cy += gmc_dy
            tr.time_since_obs_sec += safe_dt
            tr.age += 1
            tr.missed_frames += 1

        high_idx = [i for i, o in enumerate(observations) if o.score >= self.cfg.high_thresh]
        low_idx = [i for i, o in enumerate(observations) if self.cfg.low_thresh <= o.score < self.cfg.high_thresh]
        t_matched = [False] * len(self.tracks)
        o_matched = [False] * len(observations)

        def match_pass(cand_obs: List[int], max_cost: float, allow_app_update: bool) -> None:
            active_t = [ti for ti in range(len(self.tracks)) if not t_matched[ti]]
            active_o = [oi for oi in cand_obs if not o_matched[oi]]
            if not active_t or not active_o:
                return
            cost_mat = [[self._cost(self.tracks[ti], observations[oi]) for oi in active_o] for ti in active_t]
            for r, c in solve_hungarian_assignment(cost_mat, max_cost):
                ti = active_t[r]
                oi = active_o[c]
                t_matched[ti] = True
                o_matched[oi] = True
                tr = self.tracks[ti]
                ob = observations[oi]
                ocx, ocy = (ob.x1 + ob.x2) * 0.5, (ob.y1 + ob.y2) * 0.5
                ow, oh = max(1.0, ob.x2 - ob.x1), max(1.0, ob.y2 - ob.y1)
                span_dt = max(safe_dt, tr.time_since_obs_sec)
                inst_vx = (ocx - tr.last_obs_cx) / span_dt
                inst_vy = (ocy - tr.last_obs_cy) / span_dt
                alpha = self.cfg.velocity_ema * 0.5 if tr.missed_frames > 1 else self.cfg.velocity_ema
                tr.vx = (1.0 - alpha) * tr.vx + alpha * inst_vx
                tr.vy = (1.0 - alpha) * tr.vy + alpha * inst_vy
                tr.cx, tr.cy = ocx, ocy
                tr.last_obs_cx, tr.last_obs_cy = ocx, ocy
                tr.time_since_obs_sec = 0.0
                tr.w, tr.h = ow, oh
                tr.score = ob.score
                tr.hits += 1
                tr.missed_frames = 0
                if tr.appearance_feat and ob.appearance_feat:
                    tr.last_app_sim = cosine_similarity(tr.appearance_feat, ob.appearance_feat)
                if allow_app_update and ob.appearance_feat and not self._has_same_class_overlap(observations, oi):
                    if not tr.appearance_feat or len(tr.appearance_feat) != len(ob.appearance_feat):
                        tr.appearance_feat = _l2_normalize(list(ob.appearance_feat))
                    else:
                        tr.appearance_feat = _l2_normalize([
                            (1.0 - self.cfg.appearance_ema) * a + self.cfg.appearance_ema * b
                            for a, b in zip(tr.appearance_feat, ob.appearance_feat)
                        ])

        match_pass(high_idx, self.cfg.stage1_max_cost, True)
        match_pass(low_idx, self.cfg.stage2_max_cost, False)

        for oi in high_idx:
            if not o_matched[oi]:
                self.tracks.append(_Track(self.next_id, observations[oi]))
                self.next_id += 1

        locked_found = False
        for tr in self.tracks:
            if tr.id != self.locked_id:
                continue
            locked_found = True
            self.last_locked_missed = tr.missed_frames
            self.last_locked_app_sim = tr.last_app_sim
            if tr.missed_frames == 0:
                self.lock_state = "locked"
            elif tr.missed_frames <= self.cfg.max_coast_frames:
                self.lock_state = "coasting"
            elif tr.missed_frames <= self.cfg.max_reacquire_frames:
                self.lock_state = "reacquire"
            else:
                self.lock_state = "lost"
        if self.locked_id > 0 and not locked_found:
            self.lock_state = "lost"

        self.tracks = [
            tr for tr in self.tracks
            if tr.missed_frames <= (self.cfg.max_reacquire_frames if tr.id == self.locked_id else self.cfg.max_coast_frames)
        ]

        out: List[Dict[str, object]] = []
        for tr in self.tracks:
            if tr.missed_frames == 0 or (tr.id == self.locked_id and self.lock_state == "coasting"):
                x1, y1, x2, y2 = tr.bbox()
                out.append({
                    "x1": round(x1, 1),
                    "y1": round(y1, 1),
                    "x2": round(x2, 1),
                    "y2": round(y2, 1),
                    "score": round(tr.score, 3),
                    "class_id": tr.class_id,
                    "class_name": tr.class_name,
                    "track_id": tr.id,
                    "appearance_sim": round(tr.last_app_sim, 3),
                    "is_locked_target": tr.id == self.locked_id,
                    "is_predicted": tr.missed_frames > 0,
                })
        return out

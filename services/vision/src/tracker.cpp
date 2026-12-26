// SPDX-License-Identifier: CPAL-1.0
// The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
// “License”); you may not use this file except in compliance with the License. You may obtain a copy
// of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
// Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
// computer network and provide for limited attribution for the Original Developer. In addition,
// Exhibit A has been modified to be consistent with Exhibit B.
// Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
// KIND, either express or implied. See the License for the specific language governing rights and
// limitations under the License.
// The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
// The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
// Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

#include "aiyolo/vision/tracker.hpp"

#include <algorithm>
#include <cmath>
#include <limits>
#include <numeric>

#include "aiyolo/vision/preprocess.hpp"
#include "aiyolo/vision/yolov8_decoder.hpp"

namespace aiyolo::vision {
namespace {

constexpr float kEps = 1e-6F;

void l2_normalize(std::vector<float>& v) {
    float norm_sq = 0.0F;
    for (float x : v) norm_sq += x * x;
    if (norm_sq <= kEps) return;
    const float inv = 1.0F / std::sqrt(norm_sq);
    for (float& x : v) x *= inv;
}

std::pair<float, float> box_center(const DetectionBox& b) {
    return {(b.x1 + b.x2) * 0.5F, (b.y1 + b.y2) * 0.5F};
}

}  // namespace

std::vector<std::pair<std::size_t, std::size_t>> solve_hungarian_assignment(
    const std::vector<std::vector<float>>& cost_matrix,
    float max_cost) {
    const std::size_t orig_rows = cost_matrix.size();
    if (orig_rows == 0) return {};
    const std::size_t orig_cols = cost_matrix[0].size();
    if (orig_cols == 0) return {};

    const bool transposed = orig_rows > orig_cols;
    const std::size_t n = transposed ? orig_cols : orig_rows;
    const std::size_t m = transposed ? orig_rows : orig_cols;
    const float infeasible = max_cost + 1.0F;

    // 统一将所有超门限边钳位到相同常量 infeasible，确保求解器最大化合法匹配数并最小化总代价
    auto cell = [&](std::size_t r, std::size_t c) -> float {
        const float v = transposed ? cost_matrix[c][r] : cost_matrix[r][c];
        return (v <= max_cost) ? v : infeasible;
    };

    std::vector<float> u(n + 1, 0.0F);
    std::vector<float> v(m + 1, 0.0F);
    std::vector<std::size_t> p(m + 1, 0);
    std::vector<std::size_t> way(m + 1, 0);
    std::vector<float> minv(m + 1, 0.0F);
    std::vector<bool> used(m + 1, false);

    for (std::size_t i = 1; i <= n; ++i) {
        p[0] = i;
        std::size_t j0 = 0;
        std::fill(minv.begin(), minv.end(), std::numeric_limits<float>::infinity());
        std::fill(used.begin(), used.end(), false);
        do {
            used[j0] = true;
            const std::size_t i0 = p[j0];
            float delta = std::numeric_limits<float>::infinity();
            std::size_t j1 = 0;
            for (std::size_t j = 1; j <= m; ++j) {
                if (used[j]) continue;
                const float cur = cell(i0 - 1, j - 1) - u[i0] - v[j];
                if (cur < minv[j]) {
                    minv[j] = cur;
                    way[j] = j0;
                }
                if (minv[j] < delta) {
                    delta = minv[j];
                    j1 = j;
                }
            }
            for (std::size_t j = 0; j <= m; ++j) {
                if (used[j]) {
                    u[p[j]] += delta;
                    v[j] -= delta;
                } else {
                    minv[j] -= delta;
                }
            }
            j0 = j1;
        } while (p[j0] != 0);

        do {
            const std::size_t j1 = way[j0];
            p[j0] = p[j1];
            j0 = j1;
        } while (j0 != 0);
    }

    std::vector<std::pair<std::size_t, std::size_t>> matches;
    matches.reserve(n);
    for (std::size_t j = 1; j <= m; ++j) {
        if (p[j] == 0) continue;
        const std::size_t r = transposed ? (j - 1) : (p[j] - 1);
        const std::size_t c = transposed ? (p[j] - 1) : (j - 1);
        if (cost_matrix[r][c] <= max_cost) {
            matches.emplace_back(r, c);
        }
    }
    return matches;
}

float cosine_similarity(const std::vector<float>& a, const std::vector<float>& b) {
    if (a.empty() || a.size() != b.size()) return -1.0F;
    float dot = 0.0F, na = 0.0F, nb = 0.0F;
    for (std::size_t i = 0; i < a.size(); ++i) {
        dot += a[i] * b[i];
        na += a[i] * a[i];
        nb += b[i] * b[i];
    }
    const float denom = std::sqrt(na * nb);
    if (denom <= kEps) return -1.0F;
    return std::clamp(dot / denom, -1.0F, 1.0F);
}

std::vector<float> extract_hsv_appearance_feat(const VideoFrame& frame, const DetectionBox& box) {
    // 32 维：16 色度（按 sat*val 彩度加权，消除黑白灰像素色相噪声）+ 8 饱和度 + 8 亮度
    std::vector<float> feat(32, 0.0F);
    if (frame.width <= 0 || frame.height <= 0 || frame.cpu_pixels().empty()) {
        return {};
    }
    const float bw = std::max(1.0F, box.x2 - box.x1);
    const float bh = std::max(1.0F, box.y2 - box.y1);
    const int x0 = std::clamp(static_cast<int>(box.x1 + bw * 0.15F), 0, frame.width - 1);
    const int y0 = std::clamp(static_cast<int>(box.y1 + bh * 0.15F), 0, frame.height - 1);
    const int x1 = std::clamp(static_cast<int>(box.x2 - bw * 0.15F), x0 + 1, frame.width);
    const int y1 = std::clamp(static_cast<int>(box.y2 - bh * 0.15F), y0 + 1, frame.height);

    const int step_x = std::max(1, (x1 - x0) / 12);
    const int step_y = std::max(1, (y1 - y0) / 12);
    int samples = 0;
    for (int y = y0; y < y1; y += step_y) {
        for (int x = x0; x < x1; x += step_x) {
            std::uint8_t r8 = 0, g8 = 0, b8 = 0;
            if (!sample_pixel_rgb(frame, x, y, r8, g8, b8)) continue;
            const float r = static_cast<float>(r8) / 255.0F;
            const float g = static_cast<float>(g8) / 255.0F;
            const float b = static_cast<float>(b8) / 255.0F;
            const float maxc = std::max({r, g, b});
            const float minc = std::min({r, g, b});
            const float delta = maxc - minc;
            const float val = maxc;
            const float sat = (maxc > kEps) ? (delta / maxc) : 0.0F;
            float hue = 0.0F;
            if (delta > kEps) {
                if (maxc == r) {
                    hue = std::fmod(((g - b) / delta), 6.0F);
                } else if (maxc == g) {
                    hue = ((b - r) / delta) + 2.0F;
                } else {
                    hue = ((r - g) / delta) + 4.0F;
                }
                hue /= 6.0F;
                if (hue < 0.0F) hue += 1.0F;
            }
            const int h_bin = std::clamp(static_cast<int>(hue * 16.0F), 0, 15);
            const int s_bin = std::clamp(static_cast<int>(sat * 8.0F), 0, 7);
            const int v_bin = std::clamp(static_cast<int>(val * 8.0F), 0, 7);
            const float chroma_w = sat * val;
            feat[static_cast<std::size_t>(h_bin)] += chroma_w;
            feat[static_cast<std::size_t>(16 + s_bin)] += 0.65F;
            feat[static_cast<std::size_t>(24 + v_bin)] += 0.65F;
            ++samples;
        }
    }
    if (samples == 0) return {};
    l2_normalize(feat);
    return feat;
}

bool build_gmc_luma_grid(const VideoFrame& frame, GmcLumaGrid& out, int grid_w, int grid_h) {
    if (frame.width <= 0 || frame.height <= 0 || frame.cpu_pixels().empty() || grid_w < 8 || grid_h < 8) {
        return false;
    }
    out.width = grid_w;
    out.height = grid_h;
    out.src_width = frame.width;
    out.src_height = frame.height;
    out.luma.resize(static_cast<std::size_t>(grid_w) * static_cast<std::size_t>(grid_h));
    for (int gy = 0; gy < grid_h; ++gy) {
        const int sy = std::clamp((gy * frame.height) / grid_h, 0, frame.height - 1);
        for (int gx = 0; gx < grid_w; ++gx) {
            const int sx = std::clamp((gx * frame.width) / grid_w, 0, frame.width - 1);
            std::uint8_t r = 0, g = 0, b = 0;
            if (!sample_pixel_rgb(frame, sx, sy, r, g, b)) {
                return false;
            }
            const int luma = (77 * static_cast<int>(r) + 150 * static_cast<int>(g) + 29 * static_cast<int>(b)) >> 8;
            out.luma[static_cast<std::size_t>(gy) * static_cast<std::size_t>(grid_w) + static_cast<std::size_t>(gx)] =
                static_cast<std::uint8_t>(std::clamp(luma, 0, 255));
        }
    }
    return true;
}

bool estimate_gmc_translation(const GmcLumaGrid& prev, const GmcLumaGrid& cur, float& out_dx, float& out_dy, int max_shift) {
    out_dx = 0.0F;
    out_dy = 0.0F;
    if (prev.width <= 0 || prev.width != cur.width || prev.height != cur.height ||
        prev.luma.size() != cur.luma.size() || prev.src_width <= 0 || prev.src_height <= 0) {
        return false;
    }
    const int gw = prev.width;
    const int gh = prev.height;
    const int margin = std::clamp(max_shift, 1, std::min(gw, gh) / 4);

    std::uint64_t best_sad = std::numeric_limits<std::uint64_t>::max();
    int best_sx = 0;
    int best_sy = 0;
    for (int sy = -margin; sy <= margin; ++sy) {
        for (int sx = -margin; sx <= margin; ++sx) {
            std::uint64_t sad = 0;
            for (int y = margin; y < gh - margin; ++y) {
                const std::size_t p_row = static_cast<std::size_t>(y) * static_cast<std::size_t>(gw);
                const std::size_t c_row = static_cast<std::size_t>(y + sy) * static_cast<std::size_t>(gw);
                for (int x = margin; x < gw - margin; ++x) {
                    const int d = static_cast<int>(prev.luma[p_row + static_cast<std::size_t>(x)]) -
                                  static_cast<int>(cur.luma[c_row + static_cast<std::size_t>(x + sx)]);
                    sad += static_cast<std::uint64_t>(d < 0 ? -d : d);
                }
            }
            if (sad < best_sad || (sad == best_sad && (std::abs(sx) + std::abs(sy) < std::abs(best_sx) + std::abs(best_sy)))) {
                best_sad = sad;
                best_sx = sx;
                best_sy = sy;
            }
        }
    }
    out_dx = static_cast<float>(best_sx) * (static_cast<float>(cur.src_width) / static_cast<float>(gw));
    out_dy = static_cast<float>(best_sy) * (static_cast<float>(cur.src_height) / static_cast<float>(gh));
    return true;
}

DynamicTracker::DynamicTracker(TrackerConfig cfg) : cfg_(cfg) {}

void DynamicTracker::set_config(const TrackerConfig& cfg) { cfg_ = cfg; }

void DynamicTracker::lock_target(std::int64_t track_id) {
    locked_id_ = track_id;
    lock_state_ = (track_id > 0) ? TargetLockState::Locked : TargetLockState::Unlocked;
    last_locked_missed_ = 0;
}

void DynamicTracker::unlock() {
    locked_id_ = -1;
    lock_state_ = TargetLockState::Unlocked;
    last_locked_missed_ = 0;
    last_locked_app_sim_ = -1.0F;
}

void DynamicTracker::reset() {
    tracks_.clear();
    next_id_ = 1;
    unlock();
}

TrackStateView DynamicTracker::lock_status() const {
    return TrackStateView{locked_id_, lock_state_, last_locked_missed_, last_locked_app_sim_};
}

DetectionBox DynamicTracker::track_to_box(const Track& tr, bool is_predicted) const {
    DetectionBox b;
    b.x1 = tr.cx - tr.w * 0.5F;
    b.y1 = tr.cy - tr.h * 0.5F;
    b.x2 = tr.cx + tr.w * 0.5F;
    b.y2 = tr.cy + tr.h * 0.5F;
    b.score = tr.score;
    b.class_id = tr.class_id;
    b.class_name = tr.class_name;
    b.track_id = tr.id;
    b.appearance_sim = tr.last_app_sim;
    b.is_locked_target = (tr.id == locked_id_);
    b.is_predicted = is_predicted;
    return b;
}

bool DynamicTracker::has_same_class_overlap(const std::vector<TrackObservation>& all_obs, std::size_t idx) const {
    const auto& cur = all_obs[idx].box;
    for (std::size_t j = 0; j < all_obs.size(); ++j) {
        if (j == idx || all_obs[j].box.class_id != cur.class_id) continue;
        if (compute_box_iou(cur, all_obs[j].box) > cfg_.occlusion_overlap_iou) {
            return true;
        }
    }
    return false;
}

float DynamicTracker::compute_match_cost(const Track& tr, const TrackObservation& obs, float dt_sec) const {
    (void)dt_sec;
    if (tr.class_id != obs.box.class_id) {
        return 10.0F;  // 严禁跨类别串 ID
    }
    const auto pred_box = track_to_box(tr, true);
    const float iou = compute_box_iou(pred_box, obs.box);
    const float cost_iou = 1.0F - iou;

    // R13: 对丢失/滑行中的轨迹强制执行 reacquire_iou_min（除非同时具备极高外观匹配度）
    const bool has_app = (!tr.appearance_feat.empty() && !obs.appearance_feat.empty());
    const float app_sim = has_app ? cosine_similarity(tr.appearance_feat, obs.appearance_feat) : -1.0F;
    if (tr.missed_frames > 1 && iou < cfg_.reacquire_iou_min) {
        if (!has_app || app_sim < cfg_.reacquire_min_app_sim) {
            return 10.0F;
        }
    }

    const auto [ocx, ocy] = box_center(obs.box);
    const float ow = std::max(1.0F, obs.box.x2 - obs.box.x1);
    const float oh = std::max(1.0F, obs.box.y2 - obs.box.y1);
    const float diag = std::max(16.0F, std::sqrt(tr.w * tr.w + tr.h * tr.h));

    const float dist = std::sqrt((ocx - tr.cx) * (ocx - tr.cx) + (ocy - tr.cy) * (ocy - tr.cy));
    const float max_gate = diag * (1.8F + 0.35F * static_cast<float>(std::min(tr.missed_frames, 12)));
    if (dist > max_gate) {
        return 10.0F;
    }
    const float cost_center = std::clamp(dist / max_gate, 0.0F, 1.0F);

    const float ratio_w = std::min(tr.w, ow) / std::max(tr.w, ow);
    const float ratio_h = std::min(tr.h, oh) / std::max(tr.h, oh);
    const float cost_scale = 1.0F - (ratio_w * ratio_h);

    // 真实 OC-SORT 观测中心方向一致性代价 (OCM)：使用最近真实观测点 last_obs_* 而非外推点
    float cost_mom = 0.0F;
    const float speed = std::sqrt(tr.vx * tr.vx + tr.vy * tr.vy);
    if (speed > 20.0F && tr.time_since_obs_sec > 1e-4F) {
        const float dx_obs = ocx - tr.last_obs_cx;
        const float dy_obs = ocy - tr.last_obs_cy;
        const float d_obs = std::sqrt(dx_obs * dx_obs + dy_obs * dy_obs);
        if (d_obs > 3.0F) {
            const float cos_dir = (tr.vx * dx_obs + tr.vy * dy_obs) / (speed * d_obs);
            cost_mom = 0.5F * (1.0F - std::clamp(cos_dir, -1.0F, 1.0F));
        }
    }

    if (has_app) {
        const float sim = app_sim;
        const float cost_app = std::clamp(1.0F - std::max(0.0F, sim), 0.0F, 1.0F);
        if (tr.id == locked_id_ && lock_state_ == TargetLockState::Reacquire && sim < cfg_.reacquire_min_app_sim) {
            return 10.0F;
        }
        return cfg_.weight_iou * cost_iou +
               cfg_.weight_center * cost_center +
               cfg_.weight_scale * cost_scale +
               cfg_.weight_momentum * cost_mom +
               cfg_.weight_appearance * cost_app;
    }

    const float denom = cfg_.weight_iou + cfg_.weight_center + cfg_.weight_scale + cfg_.weight_momentum;
    return (cfg_.weight_iou * cost_iou +
            cfg_.weight_center * cost_center +
            cfg_.weight_scale * cost_scale +
            cfg_.weight_momentum * cost_mom) / std::max(denom, kEps);
}

std::vector<DetectionBox> DynamicTracker::update(
    const std::vector<TrackObservation>& observations,
    float dt_sec,
    float gmc_dx,
    float gmc_dy) {
    const float safe_dt = std::clamp(dt_sec, 0.001F, 0.5F);

    // 1. 预测步：动态 dt 外推 + 遮挡速度阻尼 + 同步平移最近真实观测点 (GMC)
    for (auto& tr : tracks_) {
        if (tr.missed_frames > 0) {
            tr.vx *= cfg_.coast_velocity_decay;
            tr.vy *= cfg_.coast_velocity_decay;
        }
        tr.cx += tr.vx * safe_dt + gmc_dx;
        tr.cy += tr.vy * safe_dt + gmc_dy;
        tr.last_obs_cx += gmc_dx;
        tr.last_obs_cy += gmc_dy;
        tr.time_since_obs_sec += safe_dt;
        tr.age += 1;
        tr.missed_frames += 1;
    }

    // 2. 分离高低置信度检测（ByteTrack 两阶段关联）
    std::vector<std::size_t> high_idx;
    std::vector<std::size_t> low_idx;
    for (std::size_t i = 0; i < observations.size(); ++i) {
        if (observations[i].box.score >= cfg_.high_thresh) {
            high_idx.push_back(i);
        } else if (observations[i].box.score >= cfg_.low_thresh) {
            low_idx.push_back(i);
        }
    }

    std::vector<bool> track_matched(tracks_.size(), false);
    std::vector<bool> obs_matched(observations.size(), false);

    auto run_hungarian_match = [&](const std::vector<std::size_t>& cand_obs, float max_cost, bool allow_app_update) {
        std::vector<std::size_t> active_tracks;
        std::vector<std::size_t> active_obs;
        for (std::size_t ti = 0; ti < tracks_.size(); ++ti) {
            if (!track_matched[ti]) active_tracks.push_back(ti);
        }
        for (std::size_t oi : cand_obs) {
            if (!obs_matched[oi]) active_obs.push_back(oi);
        }
        if (active_tracks.empty() || active_obs.empty()) return;

        std::vector<std::vector<float>> cost_mat(
            active_tracks.size(), std::vector<float>(active_obs.size(), 10.0F));
        for (std::size_t r = 0; r < active_tracks.size(); ++r) {
            for (std::size_t c = 0; c < active_obs.size(); ++c) {
                cost_mat[r][c] = compute_match_cost(tracks_[active_tracks[r]], observations[active_obs[c]], safe_dt);
            }
        }

        const auto assignment = solve_hungarian_assignment(cost_mat, max_cost);
        for (const auto& [r, c] : assignment) {
            const std::size_t ti = active_tracks[r];
            const std::size_t oi = active_obs[c];
            track_matched[ti] = true;
            obs_matched[oi] = true;

            auto& tr = tracks_[ti];
            const auto& ob = observations[oi];
            const auto [ocx, ocy] = box_center(ob.box);
            const float ow = std::max(1.0F, ob.box.x2 - ob.box.x1);
            const float oh = std::max(1.0F, ob.box.y2 - ob.box.y1);

            // 使用真实跨帧时间差 time_since_obs_sec 和 GMC 校准后的 last_obs_* 计算真实速度（消除遮挡后速度爆炸）
            const float span_dt = std::max(safe_dt, tr.time_since_obs_sec);
            const float inst_vx = (ocx - tr.last_obs_cx) / span_dt;
            const float inst_vy = (ocy - tr.last_obs_cy) / span_dt;
            const float alpha = (tr.missed_frames > 1) ? (cfg_.velocity_ema * 0.5F) : cfg_.velocity_ema;
            tr.vx = (1.0F - alpha) * tr.vx + alpha * inst_vx;
            tr.vy = (1.0F - alpha) * tr.vy + alpha * inst_vy;

            tr.cx = ocx;
            tr.cy = ocy;
            tr.last_obs_cx = ocx;
            tr.last_obs_cy = ocy;
            tr.time_since_obs_sec = 0.0F;
            tr.w = ow;
            tr.h = oh;
            tr.score = ob.box.score;
            tr.hits += 1;
            tr.missed_frames = 0;

            if (!tr.appearance_feat.empty() && !ob.appearance_feat.empty()) {
                tr.last_app_sim = cosine_similarity(tr.appearance_feat, ob.appearance_feat);
            }
            if (allow_app_update && !ob.appearance_feat.empty() && !has_same_class_overlap(observations, oi)) {
                if (tr.appearance_feat.empty() || tr.appearance_feat.size() != ob.appearance_feat.size()) {
                    tr.appearance_feat = ob.appearance_feat;
                } else {
                    for (std::size_t k = 0; k < tr.appearance_feat.size(); ++k) {
                        tr.appearance_feat[k] =
                            (1.0F - cfg_.appearance_ema) * tr.appearance_feat[k] +
                            cfg_.appearance_ema * ob.appearance_feat[k];
                    }
                    l2_normalize(tr.appearance_feat);
                }
            }
        }
    };

    run_hungarian_match(high_idx, cfg_.stage1_max_cost, true);
    run_hungarian_match(low_idx, cfg_.stage2_max_cost, false);

    // 3. 未匹配高置信度框建新轨迹
    for (std::size_t oi : high_idx) {
        if (obs_matched[oi]) continue;
        const auto& ob = observations[oi];
        const auto [ocx, ocy] = box_center(ob.box);
        Track tr;
        tr.id = next_id_++;
        tr.class_id = ob.box.class_id;
        tr.class_name = ob.box.class_name;
        tr.cx = ocx;
        tr.cy = ocy;
        tr.last_obs_cx = ocx;
        tr.last_obs_cy = ocy;
        tr.time_since_obs_sec = 0.0F;
        tr.w = std::max(1.0F, ob.box.x2 - ob.box.x1);
        tr.h = std::max(1.0F, ob.box.y2 - ob.box.y1);
        tr.score = ob.box.score;
        tr.appearance_feat = ob.appearance_feat;
        tracks_.push_back(std::move(tr));
    }

    // 4. 更新锁定目标滞回状态机 & 清理超期轨迹
    bool locked_found = false;
    for (const auto& tr : tracks_) {
        if (tr.id != locked_id_) continue;
        locked_found = true;
        last_locked_missed_ = tr.missed_frames;
        last_locked_app_sim_ = tr.last_app_sim;
        if (tr.missed_frames == 0) {
            lock_state_ = TargetLockState::Locked;
        } else if (tr.missed_frames <= cfg_.max_coast_frames) {
            lock_state_ = TargetLockState::Coasting;
        } else if (tr.missed_frames <= cfg_.max_reacquire_frames) {
            lock_state_ = TargetLockState::Reacquire;
        } else {
            lock_state_ = TargetLockState::Lost;
        }
    }
    if (locked_id_ > 0 && !locked_found) {
        lock_state_ = TargetLockState::Lost;
    }

    tracks_.erase(
        std::remove_if(tracks_.begin(), tracks_.end(), [this](const Track& tr) {
            const int limit = (tr.id == locked_id_) ? cfg_.max_reacquire_frames : cfg_.max_coast_frames;
            return tr.missed_frames > limit;
        }),
        tracks_.end());

    // 5. 输出结果（含正在遮挡外推 COASTING 的锁定目标框）
    std::vector<DetectionBox> outputs;
    outputs.reserve(tracks_.size());
    for (const auto& tr : tracks_) {
        if (tr.missed_frames == 0) {
            outputs.push_back(track_to_box(tr, false));
        } else if (tr.id == locked_id_ && lock_state_ == TargetLockState::Coasting) {
            outputs.push_back(track_to_box(tr, true));
        }
    }
    return outputs;
}

std::vector<DetectionBox> filter_tracked_boxes_for_display(
    const std::vector<DetectionBox>& tracked_boxes,
    float display_conf_threshold) {
    std::vector<DetectionBox> filtered;
    filtered.reserve(tracked_boxes.size());
    for (const auto& b : tracked_boxes) {
        if (b.score >= display_conf_threshold) {
            filtered.push_back(b);
        }
    }
    return filtered;
}

}  // namespace aiyolo::vision

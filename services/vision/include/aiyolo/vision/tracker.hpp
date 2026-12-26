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

#pragma once

#include <cstdint>
#include <optional>
#include <vector>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

enum class TargetLockState {
    Unlocked,
    Locked,
    Coasting,
    Reacquire,
    Lost,
};

struct TrackObservation {
    DetectionBox box;
    // 可选 L2 归一化外观特征（轻量 HSV 直方图或未来 OSNet-x0.25 INT8 ReID 向量）
    std::vector<float> appearance_feat;
};

struct TrackerConfig {
    float high_thresh = 0.45F;
    float low_thresh = 0.15F;
    int max_coast_frames = 12;      // 短期遮挡外推保持锁定
    int max_reacquire_frames = 45;  // 重现搜索窗口（需严格外观匹配）

    // 融合代价权重（专为高速动态 + 同类目标交叉抗串 ID 设计）
    float weight_iou = 0.30F;
    float weight_center = 0.25F;
    float weight_scale = 0.10F;
    float weight_momentum = 0.15F;    // OC-SORT 观测中心方向一致性
    float weight_appearance = 0.20F;  // 外观余弦相似度代价

    float stage1_max_cost = 0.68F;
    float stage2_max_cost = 0.62F;
    float reacquire_min_app_sim = 0.72F;  // 重锁时最低外观相似度门限

    float velocity_ema = 0.35F;
    float coast_velocity_decay = 0.95F;   // 遮挡外推每帧速度衰减，防止长遮挡预测框飞出画面
    float appearance_ema = 0.15F;
    float occlusion_overlap_iou = 0.25F;  // 同类框重叠超过此值时冻结外观模板，防污染
    bool gmc_enabled = true;              // R13: 相机全局运动补偿开关
    float reacquire_iou_min = 0.15F;      // R13: 遮挡滑行/重捕阶段最低 IoU 门槛
};

struct TrackStateView {
    std::int64_t track_id = -1;
    TargetLockState lock_state = TargetLockState::Unlocked;
    int missed_frames = 0;
    float last_app_sim = -1.0F;
};

// 精确匈牙利算法（Kuhn-Munkres）二分图最小权匹配：输入 cost[row][col]，仅返回 <= max_cost 的全局最优配对。
std::vector<std::pair<std::size_t, std::size_t>> solve_hungarian_assignment(
    const std::vector<std::vector<float>>& cost_matrix,
    float max_cost);

float cosine_similarity(const std::vector<float>& a, const std::vector<float>& b);

// 极低开销 32 维归一化 HSV（16 色度按 sat*val 加权 + 8 饱和度 + 8 亮度）外观指纹。
std::vector<float> extract_hsv_appearance_feat(const VideoFrame& frame, const DetectionBox& box);

// R13: 极轻量降采样亮度块匹配全局运动估计（64x36 网格，单帧耗时 <0.15ms），返回源图像素平移量 (dx, dy)。
struct GmcLumaGrid {
    int width = 0;
    int height = 0;
    int src_width = 0;
    int src_height = 0;
    std::vector<std::uint8_t> luma;
};

bool build_gmc_luma_grid(const VideoFrame& frame, GmcLumaGrid& out, int grid_w = 64, int grid_h = 36);
bool estimate_gmc_translation(const GmcLumaGrid& prev, const GmcLumaGrid& cur, float& out_dx, float& out_dy, int max_shift = 6);

// R13: 跟踪内部保留低分候选续轨，但最终展示结果仍严格执行用户配置的展示置信度阈值。
std::vector<DetectionBox> filter_tracked_boxes_for_display(
    const std::vector<DetectionBox>& tracked_boxes,
    float display_conf_threshold);

// 动态高速场景多目标跟踪器：
// - 动态 dt 速度外推 + 可选相机全局运动补偿 (gmc_dx, gmc_dy)
// - ByteTrack 高低分两阶段关联
// - OC-SORT 运动方向一致性代价 (OCM)
// - 遮挡防污染外观 EMA 模板
// - 目标锁定滞回状态机 (UNLOCKED / LOCKED / COASTING / REACQUIRE / LOST)
class DynamicTracker {
public:
    explicit DynamicTracker(TrackerConfig cfg = {});

    void set_config(const TrackerConfig& cfg);
    void lock_target(std::int64_t track_id);
    void unlock();
    void reset();

    std::vector<DetectionBox> update(
        const std::vector<TrackObservation>& observations,
        float dt_sec,
        float gmc_dx = 0.0F,
        float gmc_dy = 0.0F);

    TrackStateView lock_status() const;

private:
    struct Track {
        std::int64_t id = 0;
        int class_id = 0;
        std::string class_name;
        float cx = 0.0F;
        float cy = 0.0F;
        float w = 0.0F;
        float h = 0.0F;
        float vx = 0.0F;  // px/s
        float vy = 0.0F;  // px/s
        float last_obs_cx = 0.0F;  // 最近一次真实观测中心（随 GMC 同步平移，用于精确 OCM 与跨遮挡速度估计）
        float last_obs_cy = 0.0F;
        float time_since_obs_sec = 0.0F;
        float score = 0.0F;
        int age = 1;
        int hits = 1;
        int missed_frames = 0;
        float last_app_sim = -1.0F;
        std::vector<float> appearance_feat;
    };

    DetectionBox track_to_box(const Track& tr, bool is_predicted) const;
    float compute_match_cost(const Track& tr, const TrackObservation& obs, float dt_sec) const;
    bool has_same_class_overlap(const std::vector<TrackObservation>& all_obs, std::size_t idx) const;

    TrackerConfig cfg_;
    std::vector<Track> tracks_;
    std::int64_t next_id_ = 1;
    std::int64_t locked_id_ = -1;
    TargetLockState lock_state_ = TargetLockState::Unlocked;
    int last_locked_missed_ = 0;
    float last_locked_app_sim_ = -1.0F;
};

}  // namespace aiyolo::vision

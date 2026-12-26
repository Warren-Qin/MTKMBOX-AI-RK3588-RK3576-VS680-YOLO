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

#include "aiyolo/vision/yolov8_decoder.hpp"

#include <algorithm>
#include <array>
#include <cmath>
#include <stdexcept>

#include "aiyolo/vision/coord_mapper.hpp"

namespace aiyolo::vision {
namespace {

// 预构建紧凑的启用类别索引数组，避免在 8400×80 内层循环里做 unordered_set 哈希查找。
std::vector<std::size_t> build_active_classes(
    std::size_t num_cls,
    const std::vector<int>& enabled_class_ids) {
    std::vector<std::size_t> active;
    if (enabled_class_ids.empty()) {
        active.resize(num_cls);
        for (std::size_t c = 0; c < num_cls; ++c) active[c] = c;
        return active;
    }
    std::vector<bool> seen(num_cls, false);
    active.reserve(enabled_class_ids.size());
    for (int cid : enabled_class_ids) {
        if (cid >= 0 && static_cast<std::size_t>(cid) < num_cls && !seen[static_cast<std::size_t>(cid)]) {
            seen[static_cast<std::size_t>(cid)] = true;
            active.push_back(static_cast<std::size_t>(cid));
        }
    }
    return active;
}

}  // namespace

float compute_box_iou(const DetectionBox& a, const DetectionBox& b) {
    const float ix1 = std::max(a.x1, b.x1);
    const float iy1 = std::max(a.y1, b.y1);
    const float ix2 = std::min(a.x2, b.x2);
    const float iy2 = std::min(a.y2, b.y2);
    const float iw = std::max(0.0F, ix2 - ix1);
    const float ih = std::max(0.0F, iy2 - iy1);
    const float inter = iw * ih;
    if (inter <= 0.0F) {
        return 0.0F;
    }
    const float area_a = std::max(0.0F, a.x2 - a.x1) * std::max(0.0F, a.y2 - a.y1);
    const float area_b = std::max(0.0F, b.x2 - b.x1) * std::max(0.0F, b.y2 - b.y1);
    const float uni = area_a + area_b - inter;
    return uni > 0.0F ? (inter / uni) : 0.0F;
}

std::vector<DetectionBox> nms_class_aware(
    std::vector<DetectionBox> boxes,
    float iou_threshold,
    std::size_t max_detections) {
    std::sort(boxes.begin(), boxes.end(), [](const DetectionBox& a, const DetectionBox& b) {
        return a.score > b.score;
    });
    std::vector<DetectionBox> kept;
    kept.reserve(std::min(boxes.size(), max_detections));
    for (const auto& cand : boxes) {
        bool suppressed = false;
        for (const auto& prev : kept) {
            if (prev.class_id == cand.class_id && compute_box_iou(prev, cand) > iou_threshold) {
                suppressed = true;
                break;
            }
        }
        if (!suppressed) {
            kept.push_back(cand);
            if (kept.size() >= max_detections) {
                break;
            }
        }
    }
    return kept;
}

std::tuple<float, float, float, float> decode_yolov8_dfl_cell(
    const float* dfl_logits,
    int grid_x,
    int grid_y,
    int stride,
    int reg_max) {
    float dists[4] = {0.0F, 0.0F, 0.0F, 0.0F};
    // 栈上小数组消除每框堆分配；reg_max=16 为标准值，>32 时回退堆缓冲
    float stack_exps[32];
    std::vector<float> heap_exps;
    float* exps = stack_exps;
    if (reg_max > 32) {
        heap_exps.resize(static_cast<std::size_t>(reg_max));
        exps = heap_exps.data();
    }

    for (int side = 0; side < 4; ++side) {
        const float* chunk = dfl_logits + static_cast<std::size_t>(side * reg_max);
        float max_v = chunk[0];
        for (int k = 1; k < reg_max; ++k) {
            if (chunk[k] > max_v) max_v = chunk[k];
        }
        float sum = 0.0F;
        for (int k = 0; k < reg_max; ++k) {
            const float e = std::exp(chunk[k] - max_v);
            exps[k] = e;
            sum += e;
        }
        const float inv_sum = 1.0F / sum;
        float acc = 0.0F;
        for (int k = 1; k < reg_max; ++k) {
            acc += static_cast<float>(k) * (exps[k] * inv_sum);
        }
        dists[side] = acc;
    }
    const float cx = static_cast<float>(grid_x) + 0.5F;
    const float cy = static_cast<float>(grid_y) + 0.5F;
    const float s = static_cast<float>(stride);
    return {(cx - dists[0]) * s, (cy - dists[1]) * s, (cx + dists[2]) * s, (cy + dists[3]) * s};
}

std::vector<DetectionBox> decode_yolov8_dfl_3branch(
    const std::vector<DflBranchTensor>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const auto active_cls = build_active_classes(classes.size(), enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    float stack_dfl[128];
    std::vector<float> heap_dfl;

    for (const auto& br : branches) {
        if (br.box_nchw == nullptr || br.cls_nchw == nullptr || br.grid_h <= 0 || br.grid_w <= 0) {
            continue;
        }
        const std::size_t hw = static_cast<std::size_t>(br.grid_h) * static_cast<std::size_t>(br.grid_w);
        const int dfl_ch = 4 * br.reg_max;
        float* dfl_buf = stack_dfl;
        if (dfl_ch > 128) {
            heap_dfl.resize(static_cast<std::size_t>(dfl_ch));
            dfl_buf = heap_dfl.data();
        }

        for (int gy = 0; gy < br.grid_h; ++gy) {
            const std::size_t row_base = static_cast<std::size_t>(gy) * static_cast<std::size_t>(br.grid_w);
            for (int gx = 0; gx < br.grid_w; ++gx) {
                const std::size_t idx = row_base + static_cast<std::size_t>(gx);
                if (br.score_sum_nchw != nullptr && br.score_sum_nchw[idx] < conf_threshold) {
                    continue;
                }
                int best_cid = -1;
                float best_score = conf_threshold;
                for (std::size_t c : active_cls) {
                    const float sc = br.cls_nchw[c * hw + idx];
                    if (sc >= best_score && (best_cid < 0 || sc > best_score)) {
                        best_score = sc;
                        best_cid = static_cast<int>(c);
                    }
                }
                if (best_cid < 0) {
                    continue;
                }
                for (int ch = 0; ch < dfl_ch; ++ch) {
                    dfl_buf[ch] = br.box_nchw[static_cast<std::size_t>(ch) * hw + idx];
                }
                const auto [bx1, by1, bx2, by2] = decode_yolov8_dfl_cell(dfl_buf, gx, gy, br.stride, br.reg_max);
                const auto mapped = map_box_model_to_source(bx1, by1, bx2, by2, roi, lb, src_w, src_h);
                if (!mapped.has_value()) {
                    continue;
                }
                const auto [x1, y1, x2, y2] = *mapped;
                candidates.push_back(DetectionBox{x1, y1, x2, y2, best_score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
            }
        }
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolov8_dfl_3branch_i8(
    const std::vector<DflBranchTensorI8>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const auto active_cls = build_active_classes(classes.size(), enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    float stack_dfl[128];
    std::vector<float> heap_dfl;
    std::array<float, 256> box_lut{};

    for (const auto& br : branches) {
        if (br.box_nchw == nullptr || br.cls_nchw == nullptr || br.grid_h <= 0 || br.grid_w <= 0) {
            continue;
        }
        if (br.cls_scale <= 0.0F || br.box_scale <= 0.0F) {
            continue;
        }
        const std::size_t hw = static_cast<std::size_t>(br.grid_h) * static_cast<std::size_t>(br.grid_w);
        const int dfl_ch = 4 * br.reg_max;
        float* dfl_buf = stack_dfl;
        if (dfl_ch > 128) {
            heap_dfl.resize(static_cast<std::size_t>(dfl_ch));
            dfl_buf = heap_dfl.data();
        }

        // 256 项 L1 查找表消除反量化乘法开销
        for (int q = -128; q <= 127; ++q) {
            box_lut[static_cast<std::size_t>(q + 128)] =
                dequant_affine_i8(static_cast<std::int8_t>(q), br.box_zp, br.box_scale);
        }

        const int cls_q_th = std::clamp(
            static_cast<int>(std::floor(conf_threshold / br.cls_scale + static_cast<float>(br.cls_zp))),
            -128,
            127);
        const bool use_sum = (br.score_sum_nchw != nullptr && br.sum_scale > 0.0F);
        const int sum_q_th = use_sum
            ? std::clamp(
                static_cast<int>(std::floor(conf_threshold / br.sum_scale + static_cast<float>(br.sum_zp))),
                -128,
                127)
            : -128;

        for (int gy = 0; gy < br.grid_h; ++gy) {
            const std::size_t row_base = static_cast<std::size_t>(gy) * static_cast<std::size_t>(br.grid_w);
            for (int gx = 0; gx < br.grid_w; ++gx) {
                const std::size_t idx = row_base + static_cast<std::size_t>(gx);
                if (use_sum && static_cast<int>(br.score_sum_nchw[idx]) < sum_q_th) {
                    continue;
                }
                int best_cid = -1;
                int best_q = cls_q_th - 1;
                for (std::size_t c : active_cls) {
                    const int q = static_cast<int>(br.cls_nchw[c * hw + idx]);
                    if (q > best_q) {
                        best_q = q;
                        best_cid = static_cast<int>(c);
                    }
                }
                if (best_cid < 0 || best_q < cls_q_th) {
                    continue;
                }
                const float best_score = dequant_affine_i8(static_cast<std::int8_t>(best_q), br.cls_zp, br.cls_scale);
                if (best_score < conf_threshold) {
                    continue;
                }
                for (int ch = 0; ch < dfl_ch; ++ch) {
                    const int bq = static_cast<int>(br.box_nchw[static_cast<std::size_t>(ch) * hw + idx]);
                    dfl_buf[ch] = box_lut[static_cast<std::size_t>(bq + 128)];
                }
                const auto [bx1, by1, bx2, by2] = decode_yolov8_dfl_cell(dfl_buf, gx, gy, br.stride, br.reg_max);
                const auto mapped = map_box_model_to_source(bx1, by1, bx2, by2, roi, lb, src_w, src_h);
                if (!mapped.has_value()) {
                    continue;
                }
                const auto [x1, y1, x2, y2] = *mapped;
                candidates.push_back(DetectionBox{x1, y1, x2, y2, best_score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
            }
        }
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolo26_direct_3branch(
    const std::vector<DflBranchTensor>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const auto active_cls = build_active_classes(classes.size(), enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    for (const auto& br : branches) {
        if (br.box_nchw == nullptr || br.cls_nchw == nullptr || br.grid_h <= 0 || br.grid_w <= 0) {
            continue;
        }
        const std::size_t hw = static_cast<std::size_t>(br.grid_h) * static_cast<std::size_t>(br.grid_w);
        const float s = static_cast<float>(br.stride);

        for (int gy = 0; gy < br.grid_h; ++gy) {
            const std::size_t row_base = static_cast<std::size_t>(gy) * static_cast<std::size_t>(br.grid_w);
            for (int gx = 0; gx < br.grid_w; ++gx) {
                const std::size_t idx = row_base + static_cast<std::size_t>(gx);
                if (br.score_sum_nchw != nullptr && br.score_sum_nchw[idx] < conf_threshold) {
                    continue;
                }
                int best_cid = -1;
                float best_score = conf_threshold;
                for (std::size_t c : active_cls) {
                    const float sc = br.cls_nchw[c * hw + idx];
                    if (sc >= best_score && (best_cid < 0 || sc > best_score)) {
                        best_score = sc;
                        best_cid = static_cast<int>(c);
                    }
                }
                if (best_cid < 0) continue;

                // YOLO26 去 DFL 直接读取 4 通道 (l, t, r, b)，无 Softmax / exp 开销
                const float dl = std::max(0.0F, br.box_nchw[0 * hw + idx]);
                const float dt = std::max(0.0F, br.box_nchw[1 * hw + idx]);
                const float dr = std::max(0.0F, br.box_nchw[2 * hw + idx]);
                const float db = std::max(0.0F, br.box_nchw[3 * hw + idx]);
                const float cx = static_cast<float>(gx) + 0.5F;
                const float cy = static_cast<float>(gy) + 0.5F;
                const auto mapped = map_box_model_to_source(
                    (cx - dl) * s, (cy - dt) * s, (cx + dr) * s, (cy + db) * s, roi, lb, src_w, src_h);
                if (!mapped.has_value()) continue;
                const auto [x1, y1, x2, y2] = *mapped;
                candidates.push_back(DetectionBox{x1, y1, x2, y2, best_score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
            }
        }
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolo26_direct_3branch_i8(
    const std::vector<DflBranchTensorI8>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const auto active_cls = build_active_classes(classes.size(), enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    std::array<float, 256> box_lut{};

    for (const auto& br : branches) {
        if (br.box_nchw == nullptr || br.cls_nchw == nullptr || br.grid_h <= 0 || br.grid_w <= 0) {
            continue;
        }
        if (br.cls_scale <= 0.0F || br.box_scale <= 0.0F) {
            continue;
        }
        const std::size_t hw = static_cast<std::size_t>(br.grid_h) * static_cast<std::size_t>(br.grid_w);
        const float s = static_cast<float>(br.stride);

        for (int q = -128; q <= 127; ++q) {
            box_lut[static_cast<std::size_t>(q + 128)] =
                std::max(0.0F, dequant_affine_i8(static_cast<std::int8_t>(q), br.box_zp, br.box_scale));
        }

        const int cls_q_th = std::clamp(
            static_cast<int>(std::floor(conf_threshold / br.cls_scale + static_cast<float>(br.cls_zp))),
            -128,
            127);
        const bool use_sum = (br.score_sum_nchw != nullptr && br.sum_scale > 0.0F);
        const int sum_q_th = use_sum
            ? std::clamp(
                static_cast<int>(std::floor(conf_threshold / br.sum_scale + static_cast<float>(br.sum_zp))),
                -128,
                127)
            : -128;

        for (int gy = 0; gy < br.grid_h; ++gy) {
            const std::size_t row_base = static_cast<std::size_t>(gy) * static_cast<std::size_t>(br.grid_w);
            for (int gx = 0; gx < br.grid_w; ++gx) {
                const std::size_t idx = row_base + static_cast<std::size_t>(gx);
                if (use_sum && static_cast<int>(br.score_sum_nchw[idx]) < sum_q_th) {
                    continue;
                }
                int best_cid = -1;
                int best_q = cls_q_th - 1;
                for (std::size_t c : active_cls) {
                    const int q = static_cast<int>(br.cls_nchw[c * hw + idx]);
                    if (q > best_q) {
                        best_q = q;
                        best_cid = static_cast<int>(c);
                    }
                }
                if (best_cid < 0 || best_q < cls_q_th) continue;
                const float best_score = dequant_affine_i8(static_cast<std::int8_t>(best_q), br.cls_zp, br.cls_scale);
                if (best_score < conf_threshold) continue;

                // 仅 4 次 L1 查表，彻底跳过 64 通道 DFL + Softmax
                const float dl = box_lut[static_cast<std::size_t>(static_cast<int>(br.box_nchw[0 * hw + idx]) + 128)];
                const float dt = box_lut[static_cast<std::size_t>(static_cast<int>(br.box_nchw[1 * hw + idx]) + 128)];
                const float dr = box_lut[static_cast<std::size_t>(static_cast<int>(br.box_nchw[2 * hw + idx]) + 128)];
                const float db = box_lut[static_cast<std::size_t>(static_cast<int>(br.box_nchw[3 * hw + idx]) + 128)];
                const float cx = static_cast<float>(gx) + 0.5F;
                const float cy = static_cast<float>(gy) + 0.5F;
                const auto mapped = map_box_model_to_source(
                    (cx - dl) * s, (cy - dt) * s, (cx + dr) * s, (cy + db) * s, roi, lb, src_w, src_h);
                if (!mapped.has_value()) continue;
                const auto [x1, y1, x2, y2] = *mapped;
                candidates.push_back(DetectionBox{x1, y1, x2, y2, best_score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
            }
        }
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolo26_end2end_xyxy(
    const float* data,
    std::size_t num_rows,
    const std::vector<std::string>& classes,
    float conf_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const auto active_cls = build_active_classes(classes.size(), enabled_class_ids);
    if (active_cls.empty() || data == nullptr) return {};
    std::vector<bool> allowed(classes.size(), false);
    for (std::size_t c : active_cls) allowed[c] = true;

    std::vector<DetectionBox> out;
    out.reserve(std::min(num_rows, max_detections));
    for (std::size_t r = 0; r < num_rows; ++r) {
        const float* row = data + r * 6U;
        const float score = row[4];
        if (score < conf_threshold) continue;
        const int cid = static_cast<int>(std::llround(row[5]));
        if (cid < 0 || static_cast<std::size_t>(cid) >= classes.size() || !allowed[static_cast<std::size_t>(cid)]) {
            continue;
        }
        const auto mapped = map_box_model_to_source(row[0], row[1], row[2], row[3], roi, lb, src_w, src_h);
        if (!mapped.has_value()) continue;
        const auto [x1, y1, x2, y2] = *mapped;
        out.push_back(DetectionBox{x1, y1, x2, y2, score, cid, classes[static_cast<std::size_t>(cid)]});
        if (out.size() >= max_detections) break;
    }
    std::sort(out.begin(), out.end(), [](const DetectionBox& a, const DetectionBox& b) {
        return a.score > b.score;
    });
    return out;
}

std::vector<DetectionBox> decode_yolov8_flat(
    const float* data,
    std::size_t num_rows,
    std::size_t row_stride,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const std::size_t num_cls = classes.size();
    if (row_stride != 4 + num_cls) {
        throw std::invalid_argument("YOLOv8 flat row_stride must equal 4 + classes.size()");
    }
    const auto active_cls = build_active_classes(num_cls, enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    for (std::size_t r = 0; r < num_rows; ++r) {
        const float* row = data + r * row_stride;
        int best_cid = -1;
        float best_score = conf_threshold;
        for (std::size_t c : active_cls) {
            const float sc = row[4 + c];
            if (sc >= best_score && (best_cid < 0 || sc > best_score)) {
                best_score = sc;
                best_cid = static_cast<int>(c);
            }
        }
        if (best_cid < 0) {
            continue;
        }
        const double cx = row[0];
        const double cy = row[1];
        const double w = row[2];
        const double h = row[3];
        const auto mapped = map_box_model_to_source(
            cx - w * 0.5, cy - h * 0.5, cx + w * 0.5, cy + h * 0.5, roi, lb, src_w, src_h);
        if (!mapped.has_value()) {
            continue;
        }
        const auto [x1, y1, x2, y2] = *mapped;
        candidates.push_back(DetectionBox{x1, y1, x2, y2, best_score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolov8_flat_chw(
    const float* data,
    std::size_t num_channels,
    std::size_t num_preds,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const std::size_t num_cls = classes.size();
    if (data == nullptr || num_channels != 4 + num_cls) {
        throw std::invalid_argument("YOLOv8 CHW flat num_channels must equal 4 + classes.size()");
    }
    const auto active_cls = build_active_classes(num_cls, enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    for (std::size_t i = 0; i < num_preds; ++i) {
        int best_cid = -1;
        float best_score = conf_threshold;
        for (std::size_t c : active_cls) {
            const float sc = data[(4 + c) * num_preds + i];
            if (sc >= best_score && (best_cid < 0 || sc > best_score)) {
                best_score = sc;
                best_cid = static_cast<int>(c);
            }
        }
        if (best_cid < 0) continue;
        const double cx = data[0 * num_preds + i];
        const double cy = data[1 * num_preds + i];
        const double w = data[2 * num_preds + i];
        const double h = data[3 * num_preds + i];
        const auto mapped = map_box_model_to_source(
            cx - w * 0.5, cy - h * 0.5, cx + w * 0.5, cy + h * 0.5, roi, lb, src_w, src_h);
        if (!mapped.has_value()) continue;
        const auto [x1, y1, x2, y2] = *mapped;
        candidates.push_back(DetectionBox{x1, y1, x2, y2, best_score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolov5_flat(
    const float* data,
    std::size_t num_rows,
    std::size_t row_stride,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const std::size_t num_cls = classes.size();
    if (data == nullptr || row_stride != 5 + num_cls) {
        throw std::invalid_argument("YOLOv5/v7/YOLOX flat row_stride must equal 5 + classes.size()");
    }
    const auto active_cls = build_active_classes(num_cls, enabled_class_ids);
    if (active_cls.empty()) return {};

    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    for (std::size_t r = 0; r < num_rows; ++r) {
        const float* row = data + r * row_stride;
        const float obj = row[4];
        if (obj < conf_threshold) continue;
        int best_cid = -1;
        float best_cls = -1.0F;
        for (std::size_t c : active_cls) {
            const float sc = row[5 + c];
            if (sc > best_cls) {
                best_cls = sc;
                best_cid = static_cast<int>(c);
            }
        }
        if (best_cid < 0) continue;
        const float score = obj * best_cls;
        if (score < conf_threshold) continue;
        const double cx = row[0];
        const double cy = row[1];
        const double w = row[2];
        const double h = row[3];
        const auto mapped = map_box_model_to_source(
            cx - w * 0.5, cy - h * 0.5, cx + w * 0.5, cy + h * 0.5, roi, lb, src_w, src_h);
        if (!mapped.has_value()) continue;
        const auto [x1, y1, x2, y2] = *mapped;
        candidates.push_back(DetectionBox{x1, y1, x2, y2, score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

std::vector<DetectionBox> decode_yolov5_anchor_3branch(
    const std::vector<YoloV5AnchorBranch>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids,
    std::size_t max_detections) {
    const std::size_t num_cls = classes.size();
    const auto active_cls = build_active_classes(num_cls, enabled_class_ids);
    if (active_cls.empty()) return {};

    auto sigmoid_if = [](float x, bool apply) -> float {
        if (!apply) return x;
        return 1.0F / (1.0F + std::exp(-x));
    };

    const std::size_t prop_box_size = 5U + num_cls;
    std::vector<DetectionBox> candidates;
    candidates.reserve(64);
    for (const auto& br : branches) {
        if (br.tensor_nchw == nullptr || br.grid_h <= 0 || br.grid_w <= 0 || br.anchors.size() < 2 || (br.anchors.size() % 2) != 0) {
            continue;
        }
        const std::size_t num_anchors = br.anchors.size() / 2U;
        const std::size_t hw = static_cast<std::size_t>(br.grid_h) * static_cast<std::size_t>(br.grid_w);
        const float s = static_cast<float>(br.stride);
        for (std::size_t a = 0; a < num_anchors; ++a) {
            const std::size_t ch_base = a * prop_box_size;
            const float aw = br.anchors[a * 2U];
            const float ah = br.anchors[a * 2U + 1U];
            for (int gy = 0; gy < br.grid_h; ++gy) {
                const std::size_t row_base = static_cast<std::size_t>(gy) * static_cast<std::size_t>(br.grid_w);
                for (int gx = 0; gx < br.grid_w; ++gx) {
                    const std::size_t idx = row_base + static_cast<std::size_t>(gx);
                    const float obj = sigmoid_if(br.tensor_nchw[(ch_base + 4U) * hw + idx], br.apply_sigmoid);
                    if (obj < conf_threshold) continue;
                    int best_cid = -1;
                    float best_cls = -1.0F;
                    for (std::size_t c : active_cls) {
                        const float sc = sigmoid_if(br.tensor_nchw[(ch_base + 5U + c) * hw + idx], br.apply_sigmoid);
                        if (sc > best_cls) {
                            best_cls = sc;
                            best_cid = static_cast<int>(c);
                        }
                    }
                    if (best_cid < 0) continue;
                    const float score = obj * best_cls;
                    if (score < conf_threshold) continue;

                    const float tx = sigmoid_if(br.tensor_nchw[(ch_base + 0U) * hw + idx], br.apply_sigmoid);
                    const float ty = sigmoid_if(br.tensor_nchw[(ch_base + 1U) * hw + idx], br.apply_sigmoid);
                    const float tw = sigmoid_if(br.tensor_nchw[(ch_base + 2U) * hw + idx], br.apply_sigmoid);
                    const float th = sigmoid_if(br.tensor_nchw[(ch_base + 3U) * hw + idx], br.apply_sigmoid);
                    const double cx = (static_cast<double>(tx) * 2.0 - 0.5 + static_cast<double>(gx)) * static_cast<double>(s);
                    const double cy = (static_cast<double>(ty) * 2.0 - 0.5 + static_cast<double>(gy)) * static_cast<double>(s);
                    const double bw = (static_cast<double>(tw) * 2.0) * (static_cast<double>(tw) * 2.0) * static_cast<double>(aw);
                    const double bh = (static_cast<double>(th) * 2.0) * (static_cast<double>(th) * 2.0) * static_cast<double>(ah);
                    const auto mapped = map_box_model_to_source(
                        cx - bw * 0.5, cy - bh * 0.5, cx + bw * 0.5, cy + bh * 0.5, roi, lb, src_w, src_h);
                    if (!mapped.has_value()) continue;
                    const auto [x1, y1, x2, y2] = *mapped;
                    candidates.push_back(DetectionBox{x1, y1, x2, y2, score, best_cid, classes[static_cast<std::size_t>(best_cid)]});
                }
            }
        }
    }
    return nms_class_aware(std::move(candidates), iou_threshold, max_detections);
}

}  // namespace aiyolo::vision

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

#include <cstddef>
#include <cstdint>
#include <string>
#include <tuple>
#include <vector>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

float compute_box_iou(const DetectionBox& a, const DetectionBox& b);

std::vector<DetectionBox> nms_class_aware(
    std::vector<DetectionBox> boxes,
    float iou_threshold,
    std::size_t max_detections = 100);

std::tuple<float, float, float, float> decode_yolov8_dfl_cell(
    const float* dfl_logits,
    int grid_x,
    int grid_y,
    int stride,
    int reg_max = 16);

struct DflBranchTensor {
    const float* box_nchw = nullptr;      // [1, 4*reg_max, grid_h, grid_w]
    const float* cls_nchw = nullptr;      // [1, num_classes, grid_h, grid_w]
    const float* score_sum_nchw = nullptr;  // 可选 [1, 1, grid_h, grid_w] 加速过滤
    int grid_h = 0;
    int grid_w = 0;
    int stride = 8;
    int reg_max = 16;
};

// 解码 rknn_model_zoo 风格的 YOLOv8 3 分支 DFL 输出（浮点反量化后张量）。
std::vector<DetectionBox> decode_yolov8_dfl_3branch(
    const std::vector<DflBranchTensor>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// 仿射量化参数（用于 want_float=0 原生 INT8 阈值剪枝解码）。
struct DflBranchTensorI8 {
    const std::int8_t* box_nchw = nullptr;
    std::int32_t box_zp = 0;
    float box_scale = 1.0F;

    const std::int8_t* cls_nchw = nullptr;
    std::int32_t cls_zp = 0;
    float cls_scale = 1.0F;

    const std::int8_t* score_sum_nchw = nullptr;  // 可选：提前跳过绝大多数背景网格
    std::int32_t sum_zp = 0;
    float sum_scale = 1.0F;

    int grid_h = 0;
    int grid_w = 0;
    int stride = 8;
    int reg_max = 16;
};

// 原生 INT8 阈值剪枝解码：仅对过阈值候选网格执行反量化与 DFL softmax，避免全量转 float32。
std::vector<DetectionBox> decode_yolov8_dfl_3branch_i8(
    const std::vector<DflBranchTensorI8>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// YOLO26 去 DFL 直接 4 通道 (l, t, r, b) 回归分支（浮点与原生 INT8 版，零 Softmax / 零 exp 运算）。
std::vector<DetectionBox> decode_yolo26_direct_3branch(
    const std::vector<DflBranchTensor>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

std::vector<DetectionBox> decode_yolo26_direct_3branch_i8(
    const std::vector<DflBranchTensorI8>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// YOLO26 NMS-Free 端到端 [N, 6] = [x1, y1, x2, y2, score, class_id] 解码器（跳过 NMS）。
std::vector<DetectionBox> decode_yolo26_end2end_xyxy(
    const float* data,
    std::size_t num_rows,
    const std::vector<std::string>& classes,
    float conf_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// 仿射量化反量化辅助（支持 int8/uint8）。
inline float dequant_affine_i8(std::int8_t q, std::int32_t zp, float scale) {
    return (static_cast<float>(q) - static_cast<float>(zp)) * scale;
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
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// YOLOv8/v9/v10/v11/v12/v26 标准 Ultralytics 导出转置格式 [4 + C, N] 通道优先扁平解码。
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
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// YOLOv5 / YOLOv7 / YOLOX 扁平输出 [N, 5 + C] = [cx, cy, w, h, obj, cls0...]（score = obj * cls）。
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
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

// YOLOv5 / YOLOv7 3 分支 Anchor 张量（rknn_model_zoo 规范：[1, num_anchors*(5+C), grid_h, grid_w]）。
struct YoloV5AnchorBranch {
    const float* tensor_nchw = nullptr;
    int grid_h = 0;
    int grid_w = 0;
    int stride = 8;
    std::vector<float> anchors;  // [aw0, ah0, aw1, ah1, aw2, ah2]
    bool apply_sigmoid = false;  // airockchip/yolov5 导出已包含 Sigmoid，原生 logits 时设为 true
};

std::vector<DetectionBox> decode_yolov5_anchor_3branch(
    const std::vector<YoloV5AnchorBranch>& branches,
    const std::vector<std::string>& classes,
    float conf_threshold,
    float iou_threshold,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h,
    const std::vector<int>& enabled_class_ids = {},
    std::size_t max_detections = 100);

}  // namespace aiyolo::vision

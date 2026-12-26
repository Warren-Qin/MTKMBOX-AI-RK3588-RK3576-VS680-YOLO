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
#include <string>
#include <vector>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

// 参考 CPU 预处理输出（HWC, uint8, 3 通道），用于和 RK3588 RGA 硬件路径做像素与坐标对照。
struct PreprocessedImage {
    int width = 640;
    int height = 640;
    std::string color_order = "RGB";  // "RGB" or "BGR"
    std::vector<std::uint8_t> hwc_u8;  // size = width * height * 3
    RoiRect roi_px;
    LetterboxTransform letterbox;
};

// 将源帧（NV12 / NV16 / YUYV / RGB3 / BGR3）按 ROI 裁剪 + 等比补边 Letterbox 转换为 RGB/BGR HWC uint8。
// pad_value 默认 114（YOLOv8 官方补边灰）。
bool preprocess_cpu_reference(
    const VideoFrame& frame,
    const RoiConfig& roi_cfg,
    int dst_w,
    int dst_h,
    const std::string& dst_color_order,
    PreprocessedImage& out,
    std::string& err,
    std::uint8_t pad_value = 114);

// RK3588 RGA DMA-BUF 零拷贝源帧布局规划（与 librga 解耦，便于无板单测像素 stride 与偶数对齐约束）。
struct RgaSourceLayout {
    int wstride_px = 0;  // 单位为像素（BGR3/RGB3 为 bytes_per_line / 3，绝非字节数）
    int hstride_px = 0;
    bool supported = false;
};

// 判断像素格式是否允许在单平面 V4L2 采集下申请 DMA-BUF 零拷贝租约（NV12 / BGR3 / RGB3 / NV16）。
bool is_rga_dmabuf_pixel_format(PixelFormat fmt);

// 校验源帧格式、像素 stride 与 ROI 对齐要求，生成 RGA wrapbuffer_fd 所需像素步长；不满足时安全回落 CPU 预处理。
bool compute_rga_source_layout(
    PixelFormat fmt,
    int width,
    int height,
    int bytes_per_line,
    const RoiRect& roi_px,
    RgaSourceLayout& out);

// 将单帧像素（NV12 / NV16 / NV24 / YUYV / RGB3 / BGR3）采样为 RGB8，供对照与单测使用。
bool sample_pixel_rgb(
    const VideoFrame& frame,
    int x,
    int y,
    std::uint8_t& r,
    std::uint8_t& g,
    std::uint8_t& b);

// R03: 将源帧快速等比缩放为 RGB24 预览图，供控制面实时编码 MJPEG（仅在存在观看端时按需调用）。
bool render_preview_rgb24(
    const VideoFrame& frame,
    int max_w,
    int max_h,
    int& out_w,
    int& out_h,
    std::vector<std::uint8_t>& out_rgb24);

// 仅裁剪并渲染客户指定的 ROI 中心区域（如默认 640x640 或 320x320），避免整帧全屏预览浪费 CPU 与带宽。
bool render_preview_roi_rgb24(
    const VideoFrame& frame,
    const RoiRect& roi_px,
    int max_w,
    int max_h,
    int& out_w,
    int& out_h,
    std::vector<std::uint8_t>& out_rgb24);

}  // namespace aiyolo::vision

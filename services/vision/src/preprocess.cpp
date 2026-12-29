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

#include "aiyolo/vision/preprocess.hpp"

#include <algorithm>
#include <cmath>
#include <cstring>

#include "aiyolo/vision/coord_mapper.hpp"

namespace aiyolo::vision {
namespace {

inline std::uint8_t clamp_u8(int v) {
    return static_cast<std::uint8_t>(std::clamp(v, 0, 255));
}

inline void yuv_to_rgb_bt601(int y, int u, int v, std::uint8_t& r, std::uint8_t& g, std::uint8_t& b) {
    const int c = y - 16;
    const int d = u - 128;
    const int e = v - 128;
    r = clamp_u8((298 * c + 409 * e + 128) >> 8);
    g = clamp_u8((298 * c - 100 * d - 208 * e + 128) >> 8);
    b = clamp_u8((298 * c + 516 * d + 128) >> 8);
}

void fill_letterbox_borders(
    std::vector<std::uint8_t>& buf,
    int dst_w,
    int dst_h,
    int pad_x,
    int pad_y,
    int new_w,
    int new_h,
    std::uint8_t pad_value) {
    const std::size_t row_bytes = static_cast<std::size_t>(dst_w) * 3U;
    const int top_rows = std::clamp(pad_y, 0, dst_h);
    const int bot_start = std::clamp(pad_y + new_h, 0, dst_h);
    if (top_rows > 0) {
        std::memset(buf.data(), pad_value, static_cast<std::size_t>(top_rows) * row_bytes);
    }
    if (bot_start < dst_h) {
        std::memset(
            buf.data() + static_cast<std::size_t>(bot_start) * row_bytes,
            pad_value,
            static_cast<std::size_t>(dst_h - bot_start) * row_bytes);
    }
    const int left_cols = std::clamp(pad_x, 0, dst_w);
    const int right_start = std::clamp(pad_x + new_w, 0, dst_w);
    if (left_cols > 0 || right_start < dst_w) {
        for (int y = top_rows; y < bot_start; ++y) {
            std::uint8_t* row = buf.data() + static_cast<std::size_t>(y) * row_bytes;
            if (left_cols > 0) {
                std::memset(row, pad_value, static_cast<std::size_t>(left_cols) * 3U);
            }
            if (right_start < dst_w) {
                std::memset(
                    row + static_cast<std::size_t>(right_start) * 3U,
                    pad_value,
                    static_cast<std::size_t>(dst_w - right_start) * 3U);
            }
        }
    }
}

}  // namespace

bool is_rga_dmabuf_pixel_format(PixelFormat fmt) {
    switch (fmt) {
        case PixelFormat::NV12:
        case PixelFormat::BGR3:
        case PixelFormat::RGB3:
        case PixelFormat::NV16:
            return true;
        default:
            return false;
    }
}

bool compute_rga_source_layout(
    PixelFormat fmt,
    int width,
    int height,
    int bytes_per_line,
    const RoiRect& roi_px,
    RgaSourceLayout& out) {
    out = {};
    if (width <= 0 || height <= 0 || roi_px.width <= 0 || roi_px.height <= 0) {
        return false;
    }
    if (roi_px.x < 0 || roi_px.y < 0 || roi_px.x > width - roi_px.width || roi_px.y > height - roi_px.height) {
        return false;
    }
    switch (fmt) {
        case PixelFormat::NV12:
        case PixelFormat::NV16:
            if (bytes_per_line < width ||
                ((width | height | bytes_per_line | roi_px.x | roi_px.y | roi_px.width | roi_px.height) & 1)) {
                return false;
            }
            out.wstride_px = bytes_per_line;
            break;
        case PixelFormat::BGR3:
        case PixelFormat::RGB3:
            if (bytes_per_line % 3 != 0 || bytes_per_line / 3 < width) return false;
            out.wstride_px = bytes_per_line / 3;
            break;
        default:
            return false;
    }
    out.hstride_px = height;
    out.supported = true;
    return true;
}

bool sample_pixel_rgb(
    const VideoFrame& frame,
    int x,
    int y,
    std::uint8_t& r,
    std::uint8_t& g,
    std::uint8_t& b) {
    if (frame.width <= 0 || frame.height <= 0 || x < 0 || y < 0 || x >= frame.width || y >= frame.height) {
        return false;
    }
    const auto pixels = frame.cpu_pixels();
    const int stride = frame.bytes_per_line > 0 ? frame.bytes_per_line : (
        (frame.format == PixelFormat::RGB3 || frame.format == PixelFormat::BGR3) ? frame.width * 3 :
        (frame.format == PixelFormat::YUYV) ? frame.width * 2 : frame.width
    );

    const std::size_t need_y = static_cast<std::size_t>(y) * static_cast<std::size_t>(stride) + static_cast<std::size_t>(x);
    switch (frame.format) {
        case PixelFormat::RGB3: {
            const std::size_t off = static_cast<std::size_t>(y * stride + x * 3);
            if (off + 2 >= pixels.size()) return false;
            r = pixels[off];
            g = pixels[off + 1];
            b = pixels[off + 2];
            return true;
        }
        case PixelFormat::BGR3: {
            const std::size_t off = static_cast<std::size_t>(y * stride + x * 3);
            if (off + 2 >= pixels.size()) return false;
            b = pixels[off];
            g = pixels[off + 1];
            r = pixels[off + 2];
            return true;
        }
        case PixelFormat::NV12: {
            const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
            const std::size_t uv_off = y_plane + static_cast<std::size_t>(y / 2) * static_cast<std::size_t>(stride) +
                                       static_cast<std::size_t>((x / 2) * 2);
            if (need_y >= pixels.size() || uv_off + 1 >= pixels.size()) return false;
            yuv_to_rgb_bt601(pixels[need_y], pixels[uv_off], pixels[uv_off + 1], r, g, b);
            return true;
        }
        case PixelFormat::NV16: {
            const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
            const std::size_t uv_off = y_plane + static_cast<std::size_t>(y) * static_cast<std::size_t>(stride) +
                                       static_cast<std::size_t>((x / 2) * 2);
            if (need_y >= pixels.size() || uv_off + 1 >= pixels.size()) return false;
            yuv_to_rgb_bt601(pixels[need_y], pixels[uv_off], pixels[uv_off + 1], r, g, b);
            return true;
        }
        case PixelFormat::NV24: {
            // YUV444 semi-planar: Y 平面 stride*H，紧随交错 UV 平面 (2*stride)*H
            const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
            const std::size_t uv_off = y_plane + static_cast<std::size_t>(y) * static_cast<std::size_t>(stride) * 2U +
                                       static_cast<std::size_t>(x) * 2U;
            if (need_y >= pixels.size() || uv_off + 1 >= pixels.size()) return false;
            yuv_to_rgb_bt601(pixels[need_y], pixels[uv_off], pixels[uv_off + 1], r, g, b);
            return true;
        }
        case PixelFormat::YUYV: {
            const std::size_t base = static_cast<std::size_t>(y * stride + (x / 2) * 4);
            if (base + 3 >= pixels.size()) return false;
            const int luma = (x % 2 == 0) ? pixels[base] : pixels[base + 2];
            yuv_to_rgb_bt601(luma, pixels[base + 1], pixels[base + 3], r, g, b);
            return true;
        }
        default:
            return false;
    }
}

bool preprocess_cpu_reference(
    const VideoFrame& frame,
    const RoiConfig& roi_cfg,
    int dst_w,
    int dst_h,
    const std::string& dst_color_order,
    PreprocessedImage& out,
    std::string& err,
    std::uint8_t pad_value) {
    const auto pixels = frame.cpu_pixels();
    if (frame.width <= 0 || frame.height <= 0 || pixels.empty()) {
        err = "Empty or invalid source video frame";
        return false;
    }
    if (dst_w <= 0 || dst_h <= 0) {
        err = "Invalid target tensor dimensions";
        return false;
    }
    if (dst_color_order != "RGB" && dst_color_order != "BGR") {
        err = "Unsupported color order: " + dst_color_order;
        return false;
    }

    const RoiRect roi = compute_roi_px(frame.width, frame.height, roi_cfg);
    const LetterboxTransform lb = compute_letterbox(roi.width, roi.height, dst_w, dst_h);

    out.width = dst_w;
    out.height = dst_h;
    out.color_order = dst_color_order;
    out.roi_px = roi;
    out.letterbox = lb;
    const std::size_t total_bytes = static_cast<std::size_t>(dst_w) * static_cast<std::size_t>(dst_h) * 3U;
    if (out.hwc_u8.size() != total_bytes) {
        out.hwc_u8.resize(total_bytes);
    }

    const int new_w = std::max(1, static_cast<int>(std::llround(static_cast<double>(roi.width) * lb.scale)));
    const int new_h = std::max(1, static_cast<int>(std::llround(static_cast<double>(roi.height) * lb.scale)));
    const int pad_x = static_cast<int>(std::floor(lb.pad_x));
    const int pad_y = static_cast<int>(std::floor(lb.pad_y));
    const bool want_bgr = (dst_color_order == "BGR");

    // 仅填充补边区域，避免整帧 1.2MB 冗余 memset
    fill_letterbox_borders(out.hwc_u8, dst_w, dst_h, pad_x, pad_y, new_w, new_h, pad_value);

    // 预计算水平映射表 sx_lut，消除内层循环 40 万次浮点除法与分支
    const int stride = frame.bytes_per_line > 0 ? frame.bytes_per_line : (
        (frame.format == PixelFormat::RGB3 || frame.format == PixelFormat::BGR3) ? frame.width * 3 :
        (frame.format == PixelFormat::YUYV) ? frame.width * 2 : frame.width
    );
    std::vector<int> sx_lut(static_cast<std::size_t>(new_w));
    const double inv_scale = 1.0 / lb.scale;
    for (int dx = 0; dx < new_w; ++dx) {
        sx_lut[static_cast<std::size_t>(dx)] = std::clamp(
            roi.x + static_cast<int>(std::floor((static_cast<double>(dx) + 0.5) * inv_scale)),
            0,
            frame.width - 1);
    }

    const std::uint8_t* src_base = pixels.data();
    const std::size_t src_size = pixels.size();

    // NV12 / RGB3 / BGR3 专用快路径（避免内层每像素 switch 与边界重算）
    if (frame.format == PixelFormat::NV12) {
        const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
        if (y_plane + static_cast<std::size_t>((frame.height + 1) / 2) * static_cast<std::size_t>(stride) > src_size) {
            err = "NV12 frame buffer too small";
            return false;
        }
        const std::uint8_t* uv_plane = src_base + y_plane;
        for (int dy = 0; dy < new_h; ++dy) {
            const int ty = pad_y + dy;
            if (ty < 0 || ty >= dst_h) continue;
            const int sy = std::clamp(roi.y + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * inv_scale)), 0, frame.height - 1);
            const std::uint8_t* y_row = src_base + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride);
            const std::uint8_t* uv_row = uv_plane + static_cast<std::size_t>(sy >> 1) * static_cast<std::size_t>(stride);
            std::uint8_t* dst_row = out.hwc_u8.data() + (static_cast<std::size_t>(ty) * static_cast<std::size_t>(dst_w) + static_cast<std::size_t>(pad_x)) * 3U;
            for (int dx = 0; dx < new_w; ++dx) {
                const int tx = pad_x + dx;
                if (tx < 0 || tx >= dst_w) continue;
                const int sx = sx_lut[static_cast<std::size_t>(dx)];
                const int uv_i = (sx & ~1);
                std::uint8_t r, g, b;
                yuv_to_rgb_bt601(y_row[sx], uv_row[uv_i], uv_row[uv_i + 1], r, g, b);
                std::uint8_t* dp = dst_row + static_cast<std::size_t>(dx) * 3U;
                if (want_bgr) { dp[0] = b; dp[1] = g; dp[2] = r; }
                else { dp[0] = r; dp[1] = g; dp[2] = b; }
            }
        }
        return true;
    }

    if (frame.format == PixelFormat::RGB3 || frame.format == PixelFormat::BGR3) {
        if (static_cast<std::size_t>(frame.height - 1) * static_cast<std::size_t>(stride) +
                static_cast<std::size_t>(frame.width) * 3U > src_size) {
            err = "RGB3/BGR3 frame buffer too small";
            return false;
        }
        const bool swap_rb = (frame.format == PixelFormat::RGB3) == want_bgr;
        for (int dy = 0; dy < new_h; ++dy) {
            const int ty = pad_y + dy;
            if (ty < 0 || ty >= dst_h) continue;
            const int sy = std::clamp(roi.y + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * inv_scale)), 0, frame.height - 1);
            const std::uint8_t* s_row = src_base + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride);
            std::uint8_t* d_row = out.hwc_u8.data() + (static_cast<std::size_t>(ty) * static_cast<std::size_t>(dst_w) + static_cast<std::size_t>(pad_x)) * 3U;
            for (int dx = 0; dx < new_w; ++dx) {
                const int tx = pad_x + dx;
                if (tx < 0 || tx >= dst_w) continue;
                const std::uint8_t* sp = s_row + static_cast<std::size_t>(sx_lut[static_cast<std::size_t>(dx)]) * 3U;
                std::uint8_t* dp = d_row + static_cast<std::size_t>(dx) * 3U;
                if (swap_rb) { dp[0] = sp[2]; dp[1] = sp[1]; dp[2] = sp[0]; }
                else { dp[0] = sp[0]; dp[1] = sp[1]; dp[2] = sp[2]; }
            }
        }
        return true;
    }

    if (frame.format == PixelFormat::NV24) {
        const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
        if (y_plane + static_cast<std::size_t>(frame.height) * static_cast<std::size_t>(stride) * 2U > src_size) {
            err = "NV24 frame buffer too small";
            return false;
        }
        const std::uint8_t* uv_plane = src_base + y_plane;
        const bool exact_1to1 = (new_w == roi.width && new_h == roi.height && pad_x == 0 && pad_y == 0 &&
                                 roi.x >= 0 && roi.y >= 0 && roi.x + new_w <= frame.width && roi.y + new_h <= frame.height);
        for (int dy = 0; dy < new_h; ++dy) {
            const int ty = pad_y + dy;
            if (ty < 0 || ty >= dst_h) continue;
            const int sy = exact_1to1
                               ? (roi.y + dy)
                               : std::clamp(roi.y + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * inv_scale)), 0, frame.height - 1);
            const std::uint8_t* y_row = src_base + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride);
            const std::uint8_t* uv_row = uv_plane + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride) * 2U;
            std::uint8_t* dst_row = out.hwc_u8.data() + (static_cast<std::size_t>(ty) * static_cast<std::size_t>(dst_w) + static_cast<std::size_t>(pad_x)) * 3U;
            if (exact_1to1) {
                const std::uint8_t* yp = y_row + roi.x;
                const std::uint8_t* uvp = uv_row + static_cast<std::size_t>(roi.x) * 2U;
                std::uint8_t* dp = dst_row;
                for (int dx = 0; dx < new_w; ++dx) {
                    std::uint8_t r, g, b;
                    yuv_to_rgb_bt601(yp[dx], uvp[dx * 2], uvp[dx * 2 + 1], r, g, b);
                    if (want_bgr) { dp[0] = b; dp[1] = g; dp[2] = r; }
                    else { dp[0] = r; dp[1] = g; dp[2] = b; }
                    dp += 3;
                }
            } else {
                for (int dx = 0; dx < new_w; ++dx) {
                    const int tx = pad_x + dx;
                    if (tx < 0 || tx >= dst_w) continue;
                    const int sx = sx_lut[static_cast<std::size_t>(dx)];
                    std::uint8_t r, g, b;
                    yuv_to_rgb_bt601(y_row[sx], uv_row[sx * 2], uv_row[sx * 2 + 1], r, g, b);
                    std::uint8_t* dp = dst_row + static_cast<std::size_t>(dx) * 3U;
                    if (want_bgr) { dp[0] = b; dp[1] = g; dp[2] = r; }
                    else { dp[0] = r; dp[1] = g; dp[2] = b; }
                }
            }
        }
        return true;
    }

    // 其他格式通用路径（NV16 / YUYV）
    for (int dy = 0; dy < new_h; ++dy) {
        const int ty = pad_y + dy;
        if (ty < 0 || ty >= dst_h) continue;
        const int sy = std::clamp(roi.y + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * inv_scale)), 0, frame.height - 1);
        for (int dx = 0; dx < new_w; ++dx) {
            const int tx = pad_x + dx;
            if (tx < 0 || tx >= dst_w) continue;
            std::uint8_t r = pad_value, g = pad_value, b = pad_value;
            if (!sample_pixel_rgb(frame, sx_lut[static_cast<std::size_t>(dx)], sy, r, g, b)) {
                err = "Pixel sampling out of range for source format";
                return false;
            }
            const std::size_t dst_off = (static_cast<std::size_t>(ty) * static_cast<std::size_t>(dst_w) + static_cast<std::size_t>(tx)) * 3U;
            if (want_bgr) { out.hwc_u8[dst_off] = b; out.hwc_u8[dst_off + 1] = g; out.hwc_u8[dst_off + 2] = r; }
            else { out.hwc_u8[dst_off] = r; out.hwc_u8[dst_off + 1] = g; out.hwc_u8[dst_off + 2] = b; }
        }
    }
    return true;
}

bool render_preview_roi_rgb24(
    const VideoFrame& frame,
    const RoiRect& roi_px,
    int max_w,
    int max_h,
    int& out_w,
    int& out_h,
    std::vector<std::uint8_t>& out_rgb24) {
    const auto pixels = frame.cpu_pixels();
    if (frame.width <= 0 || frame.height <= 0 || pixels.empty() || max_w <= 0 || max_h <= 0) {
        return false;
    }
    const int rx = std::clamp(roi_px.x, 0, frame.width - 1);
    const int ry = std::clamp(roi_px.y, 0, frame.height - 1);
    const int rw = std::clamp(roi_px.width > 0 ? roi_px.width : frame.width, 1, frame.width - rx);
    const int rh = std::clamp(roi_px.height > 0 ? roi_px.height : frame.height, 1, frame.height - ry);

    const double scale = std::min(
        1.0,
        std::min(static_cast<double>(max_w) / static_cast<double>(rw),
                 static_cast<double>(max_h) / static_cast<double>(rh)));
    out_w = std::max(2, static_cast<int>(std::llround(static_cast<double>(rw) * scale)) & ~1);
    out_h = std::max(2, static_cast<int>(std::llround(static_cast<double>(rh) * scale)) & ~1);
    out_rgb24.resize(static_cast<std::size_t>(out_w) * static_cast<std::size_t>(out_h) * 3U);

    const double sx_step = static_cast<double>(rw) / static_cast<double>(out_w);
    const double sy_step = static_cast<double>(rh) / static_cast<double>(out_h);
    std::vector<int> x_lut(static_cast<std::size_t>(out_w));
    for (int dx = 0; dx < out_w; ++dx) {
        x_lut[static_cast<std::size_t>(dx)] = std::clamp(
            rx + static_cast<int>(std::floor((static_cast<double>(dx) + 0.5) * sx_step)), 0, frame.width - 1);
    }

    const int stride = frame.bytes_per_line > 0 ? frame.bytes_per_line : (
        (frame.format == PixelFormat::RGB3 || frame.format == PixelFormat::BGR3) ? frame.width * 3 :
        (frame.format == PixelFormat::YUYV) ? frame.width * 2 : frame.width
    );
    const std::uint8_t* src_base = pixels.data();
    const std::size_t src_size = pixels.size();
    const bool exact_1to1 = (out_w == rw && out_h == rh);

    if (frame.format == PixelFormat::NV24) {
        const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
        if (y_plane + static_cast<std::size_t>(frame.height) * static_cast<std::size_t>(stride) * 2U > src_size) {
            return false;
        }
        const std::uint8_t* uv_plane = src_base + y_plane;
        for (int dy = 0; dy < out_h; ++dy) {
            const int sy = exact_1to1
                               ? (ry + dy)
                               : std::clamp(ry + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * sy_step)), 0, frame.height - 1);
            const std::uint8_t* y_row = src_base + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride);
            const std::uint8_t* uv_row = uv_plane + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride) * 2U;
            std::uint8_t* dp = out_rgb24.data() + static_cast<std::size_t>(dy) * static_cast<std::size_t>(out_w) * 3U;
            if (exact_1to1) {
                const std::uint8_t* yp = y_row + rx;
                const std::uint8_t* uvp = uv_row + static_cast<std::size_t>(rx) * 2U;
                for (int dx = 0; dx < out_w; ++dx) {
                    yuv_to_rgb_bt601(yp[dx], uvp[dx * 2], uvp[dx * 2 + 1], dp[0], dp[1], dp[2]);
                    dp += 3;
                }
            } else {
                for (int dx = 0; dx < out_w; ++dx) {
                    const int sx = x_lut[static_cast<std::size_t>(dx)];
                    yuv_to_rgb_bt601(y_row[sx], uv_row[sx * 2], uv_row[sx * 2 + 1], dp[0], dp[1], dp[2]);
                    dp += 3;
                }
            }
        }
        return true;
    }

    if (frame.format == PixelFormat::NV12) {
        const std::size_t y_plane = static_cast<std::size_t>(stride) * static_cast<std::size_t>(frame.height);
        if (y_plane + static_cast<std::size_t>((frame.height + 1) / 2) * static_cast<std::size_t>(stride) > src_size) {
            return false;
        }
        const std::uint8_t* uv_plane = src_base + y_plane;
        // DMA memory may be uncached. Read contiguous ROI rows in bulk, then
        // reuse the cached chroma row instead of fetching it per pixel.
        if (frame.data.empty() && exact_1to1 && !((rx | ry | rw | rh) & 1) && stride >= frame.width) {
            std::vector<std::uint8_t> rows(static_cast<std::size_t>(rw) * 2);
            auto* y = rows.data();
            auto* uv = y + rw;
            for (int dy = 0; dy < rh; ++dy) {
                const int sy = ry + dy;
                std::memcpy(y, src_base + static_cast<std::size_t>(sy) * stride + rx, rw);
                if ((dy & 1) == 0) {
                    std::memcpy(uv, uv_plane + static_cast<std::size_t>(sy / 2) * stride + rx, rw);
                }
                auto* dst = out_rgb24.data() + static_cast<std::size_t>(dy) * rw * 3;
                for (int dx = 0; dx < rw; ++dx, dst += 3) {
                    yuv_to_rgb_bt601(y[dx], uv[dx & ~1], uv[dx | 1], dst[0], dst[1], dst[2]);
                }
            }
            return true;
        }
        for (int dy = 0; dy < out_h; ++dy) {
            const int sy = exact_1to1
                               ? (ry + dy)
                               : std::clamp(ry + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * sy_step)), 0, frame.height - 1);
            const std::uint8_t* y_row = src_base + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride);
            const std::uint8_t* uv_row = uv_plane + static_cast<std::size_t>(sy >> 1) * static_cast<std::size_t>(stride);
            std::uint8_t* dp = out_rgb24.data() + static_cast<std::size_t>(dy) * static_cast<std::size_t>(out_w) * 3U;
            for (int dx = 0; dx < out_w; ++dx) {
                const int sx = exact_1to1 ? (rx + dx) : x_lut[static_cast<std::size_t>(dx)];
                const int uv_i = (sx & ~1);
                yuv_to_rgb_bt601(y_row[sx], uv_row[uv_i], uv_row[uv_i + 1], dp[0], dp[1], dp[2]);
                dp += 3;
            }
        }
        return true;
    }

    if (frame.format == PixelFormat::RGB3 || frame.format == PixelFormat::BGR3) {
        if (stride / 3 < frame.width || static_cast<std::size_t>(frame.height - 1) * static_cast<std::size_t>(stride) +
                static_cast<std::size_t>(frame.width) * 3U > src_size) {
            return false;
        }
        const bool is_bgr = (frame.format == PixelFormat::BGR3);
        // Batch reads from uncached HDMI DMA memory. Only copy the crop, then
        // reorder BGR in cached memory. Keep nearest-neighbor scaling identical.
        const bool cache_row = frame.data.empty() && !exact_1to1;
        std::vector<std::uint8_t> row(cache_row ? static_cast<std::size_t>(rw) * 3 : 0);
        for (int dy = 0; dy < out_h; ++dy) {
            const int sy = exact_1to1
                               ? (ry + dy)
                               : std::clamp(ry + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * sy_step)), 0, frame.height - 1);
            const std::uint8_t* s_row = src_base + static_cast<std::size_t>(sy) * static_cast<std::size_t>(stride);
            std::uint8_t* dp = out_rgb24.data() + static_cast<std::size_t>(dy) * static_cast<std::size_t>(out_w) * 3U;
            const auto* cropped = s_row + static_cast<std::size_t>(rx) * 3U;
            if (exact_1to1) {
                std::memcpy(dp, cropped, static_cast<std::size_t>(out_w) * 3U);
                if (is_bgr) {
                    for (int dx = 0; dx < out_w; ++dx, dp += 3) std::swap(dp[0], dp[2]);
                }
            } else {
                if (cache_row) {
                    std::memcpy(row.data(), cropped, row.size());
                    cropped = row.data();
                }
                for (int dx = 0; dx < out_w; ++dx) {
                    const int sx = x_lut[static_cast<std::size_t>(dx)] - rx;
                    const std::uint8_t* sp = cropped + static_cast<std::size_t>(sx) * 3U;
                    if (is_bgr) { dp[0] = sp[2]; dp[1] = sp[1]; dp[2] = sp[0]; }
                    else { dp[0] = sp[0]; dp[1] = sp[1]; dp[2] = sp[2]; }
                    dp += 3;
                }
            }
        }
        return true;
    }

    for (int dy = 0; dy < out_h; ++dy) {
        const int sy = std::clamp(
            ry + static_cast<int>(std::floor((static_cast<double>(dy) + 0.5) * sy_step)), 0, frame.height - 1);
        std::uint8_t* row = out_rgb24.data() + static_cast<std::size_t>(dy) * static_cast<std::size_t>(out_w) * 3U;
        for (int dx = 0; dx < out_w; ++dx) {
            std::uint8_t r = 0, g = 0, b = 0;
            if (!sample_pixel_rgb(frame, x_lut[static_cast<std::size_t>(dx)], sy, r, g, b)) {
                return false;
            }
            row[static_cast<std::size_t>(dx) * 3U] = r;
            row[static_cast<std::size_t>(dx) * 3U + 1U] = g;
            row[static_cast<std::size_t>(dx) * 3U + 2U] = b;
        }
    }
    return true;
}

bool render_preview_rgb24(
    const VideoFrame& frame,
    int max_w,
    int max_h,
    int& out_w,
    int& out_h,
    std::vector<std::uint8_t>& out_rgb24) {
    return render_preview_roi_rgb24(frame, RoiRect{0, 0, frame.width, frame.height}, max_w, max_h, out_w, out_h, out_rgb24);
}

}  // namespace aiyolo::vision

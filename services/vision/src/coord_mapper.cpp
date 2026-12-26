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

#include "aiyolo/vision/coord_mapper.hpp"

#include <algorithm>
#include <cmath>
#include <stdexcept>

namespace aiyolo::vision {

RoiRect compute_roi_px(int src_w, int src_h, const RoiConfig& cfg) {
    if (src_w < 1 || src_h < 1) {
        throw std::invalid_argument("source resolution must be >= 1x1");
    }
    if (cfg.center_px) {
        const int rw = std::clamp(cfg.pixel_width, 1, src_w);
        const int rh = std::clamp(cfg.pixel_height, 1, src_h);
        const int rx = (src_w - rw) / 2;
        const int ry = (src_h - rh) / 2;
        return RoiRect{rx, ry, rw, rh};
    }
    if (cfg.full_frame) {
        return RoiRect{0, 0, src_w, src_h};
    }
    const int rx = std::clamp(static_cast<int>(std::llround(cfg.x * src_w)), 0, src_w - 1);
    const int ry = std::clamp(static_cast<int>(std::llround(cfg.y * src_h)), 0, src_h - 1);
    const int rw = std::clamp(static_cast<int>(std::llround(cfg.width * src_w)), 1, src_w - rx);
    const int rh = std::clamp(static_cast<int>(std::llround(cfg.height * src_h)), 1, src_h - ry);
    return RoiRect{rx, ry, rw, rh};
}

LetterboxTransform compute_letterbox(int roi_w, int roi_h, int dst_w, int dst_h) {
    if (roi_w < 1 || roi_h < 1 || dst_w < 1 || dst_h < 1) {
        throw std::invalid_argument("roi and destination dimensions must be >= 1");
    }
    const double scale = std::min(static_cast<double>(dst_w) / static_cast<double>(roi_w),
                                  static_cast<double>(dst_h) / static_cast<double>(roi_h));
    const double new_w = static_cast<double>(roi_w) * scale;
    const double new_h = static_cast<double>(roi_h) * scale;
    const double pad_x = (static_cast<double>(dst_w) - new_w) * 0.5;
    const double pad_y = (static_cast<double>(dst_h) - new_h) * 0.5;
    return LetterboxTransform{dst_w, dst_h, scale, pad_x, pad_y};
}

std::pair<double, double> map_source_to_model(
    double px,
    double py,
    const RoiRect& roi,
    const LetterboxTransform& lb) {
    const double mx = (px - static_cast<double>(roi.x)) * lb.scale + lb.pad_x;
    const double my = (py - static_cast<double>(roi.y)) * lb.scale + lb.pad_y;
    return {mx, my};
}

std::optional<std::tuple<float, float, float, float>> map_box_model_to_source(
    double x1,
    double y1,
    double x2,
    double y2,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h) {
    double sx1 = (x1 - lb.pad_x) / lb.scale + static_cast<double>(roi.x);
    double sy1 = (y1 - lb.pad_y) / lb.scale + static_cast<double>(roi.y);
    double sx2 = (x2 - lb.pad_x) / lb.scale + static_cast<double>(roi.x);
    double sy2 = (y2 - lb.pad_y) / lb.scale + static_cast<double>(roi.y);

    if (sx1 > sx2) std::swap(sx1, sx2);
    if (sy1 > sy2) std::swap(sy1, sy2);

    const double min_x = static_cast<double>(std::max(0, roi.x));
    const double min_y = static_cast<double>(std::max(0, roi.y));
    const double max_x = static_cast<double>(std::min(src_w, roi.x + roi.width));
    const double max_y = static_cast<double>(std::min(src_h, roi.y + roi.height));

    const double cx1 = std::clamp(sx1, min_x, max_x);
    const double cy1 = std::clamp(sy1, min_y, max_y);
    const double cx2 = std::clamp(sx2, min_x, max_x);
    const double cy2 = std::clamp(sy2, min_y, max_y);

    if (cx2 <= cx1 || cy2 <= cy1) {
        return std::nullopt;
    }
    return std::make_tuple(static_cast<float>(cx1),
                           static_cast<float>(cy1),
                           static_cast<float>(cx2),
                           static_cast<float>(cy2));
}

}  // namespace aiyolo::vision

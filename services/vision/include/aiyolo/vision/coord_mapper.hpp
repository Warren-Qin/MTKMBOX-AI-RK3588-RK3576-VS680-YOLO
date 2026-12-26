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

#include <optional>
#include <tuple>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

RoiRect compute_roi_px(int src_w, int src_h, const RoiConfig& cfg);

LetterboxTransform compute_letterbox(int roi_w, int roi_h, int dst_w, int dst_h);

std::pair<double, double> map_source_to_model(
    double px,
    double py,
    const RoiRect& roi,
    const LetterboxTransform& lb);

std::optional<std::tuple<float, float, float, float>> map_box_model_to_source(
    double x1,
    double y1,
    double x2,
    double y2,
    const RoiRect& roi,
    const LetterboxTransform& lb,
    int src_w,
    int src_h);

}  // namespace aiyolo::vision

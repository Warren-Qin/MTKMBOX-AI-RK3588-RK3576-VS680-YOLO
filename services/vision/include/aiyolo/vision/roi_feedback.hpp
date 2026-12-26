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

#include <array>
#include <cmath>

#include "aiyolo/vision/preprocess.hpp"

namespace aiyolo::vision {

// Compare sparse samples in capture order, independently of the tracker's smoothed
// coordinates. Keep only one reference in RAM. IPC exposes just the change time.
class RoiFeedback {
public:
    std::uint64_t update(const VideoFrame& frame, const RoiRect& roi) {
        if (!frame.monotonic_ts_ns || frame.cpu_pixels().empty() ||
            roi.x < 0 || roi.y < 0 || roi.width <= 0 || roi.height <= 0 ||
            roi.width > frame.width - roi.x || roi.height > frame.height - roi.y) {
            reset();
            return 0;
        }
        if (roi.x != roi_.x || roi.y != roi_.y || roi.width != roi_.width ||
            roi.height != roi_.height || frame.monotonic_ts_ns <= last_ts_) reset();
        roi_ = roi;
        Samples current{};
        int changes = 0;
        for (int y = 0; y < side; ++y) {
            for (int x = 0; x < side; ++x) {
                const int px = roi.x + (2 * x + 1) * roi.width / (2 * side);
                const int py = roi.y + (2 * y + 1) * roi.height / (2 * side);
                std::uint8_t r, g, b;
                if (!sample_pixel_rgb(frame, px, py, r, g, b)) {
                    reset();
                    return 0;
                }
                const int i = y * side + x;
                current[i] = (77 * r + 150 * g + 29 * b) >> 8;
                if (std::abs(current[i] - reference_[i]) >= 8) ++changes;
            }
        }
        if (!last_ts_ || changes >= 3) {
            if (last_ts_) changed_ts_ = frame.monotonic_ts_ns;
            reference_ = current;
        }
        last_ts_ = frame.monotonic_ts_ns;
        return changed_ts_;
    }

    void reset() { *this = {}; }

private:
    static constexpr int side = 32;
    using Samples = std::array<std::uint8_t, side * side>;
    Samples reference_{};
    RoiRect roi_{};
    std::uint64_t last_ts_ = 0, changed_ts_ = 0;
};

}  // namespace aiyolo::vision

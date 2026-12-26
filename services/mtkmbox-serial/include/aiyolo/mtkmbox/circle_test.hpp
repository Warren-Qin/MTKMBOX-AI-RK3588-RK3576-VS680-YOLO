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

#include "aiyolo/mtkmbox/protocol.hpp"
#include <cmath>
#include <cstdint>
#include <string>
#include <vector>

namespace aiyolo::mtkmbox {

// Owned by the serial thread. Unlike WhileHeld events, this keeps ticking
// between button reports. Never queue a trajectory in the box.
class CircleTest {
    unsigned selected_ = 0, previous_ = 0, active_ = 0;
    std::uint64_t next_ = 0, deadline_ = 0;
    int step_ = 0, x_ = 0, y_ = 0;
public:
    void configure(const std::vector<TriggerRule>& rules, unsigned held) {
        selected_ = active_ = 0;
        previous_ = held;
        for (const auto& rule : rules) {
            if (rule.enabled && rule.action == "circle_test" &&
                rule.edge == TriggerEdge::WhileHeld && rule.target.empty())
                selected_ |= 1u << static_cast<unsigned>(rule.button);
        }
    }

    void update(unsigned mask, std::uint64_t now) {
        active_ &= mask;
        const unsigned pressed = selected_ & mask & ~previous_;
        previous_ = mask;
        if (pressed && !active_) {
            active_ = pressed;
            x_ = y_ = step_ = 0;
            next_ = now;
            // Lost release frames must not leave the pointer moving indefinitely.
            deadline_ = now + 30000000;
        }
    }

    bool running() const { return active_ != 0; }

    std::string tick(std::uint64_t now) {
        if (now >= deadline_) active_ = 0;
        if (!active_ || now < next_) return {};
        next_ = now + 10000;
        // Approach the circumference from the press position. Differencing
        // rounded absolute points prevents accumulated integer drift.
        ++step_;
        const double angle = (step_ - 20) * (2.0 * 3.141592653589793 / 200.0);
        const int x = step_ <= 20 ? step_ * 8 : std::lround(160 * std::cos(angle));
        const int y = step_ <= 20 ? 0 : std::lround(160 * std::sin(angle));
        const auto command = "km.move(" + std::to_string(x - x_) + "," +
                             std::to_string(y - y_) + ")\r\n";
        x_ = x;
        y_ = y;
        return command;
    }
};
} // namespace aiyolo::mtkmbox

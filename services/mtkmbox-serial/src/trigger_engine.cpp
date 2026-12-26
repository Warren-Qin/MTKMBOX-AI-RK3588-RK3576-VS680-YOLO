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

#include "aiyolo/mtkmbox/protocol.hpp"

#include <utility>

namespace aiyolo::mtkmbox {

EdgeTriggerEngine::EdgeTriggerEngine(std::uint64_t debounce_ms) : debounce_ms_(debounce_ms) {}

void EdgeTriggerEngine::set_rules(std::vector<TriggerRule> rules, std::uint64_t debounce_ms) {
    rules_ = std::move(rules);
    debounce_ms_ = debounce_ms;
}

void EdgeTriggerEngine::reset() {
    last_state_ = {};
    for (int i = 0; i < 5; ++i) {
        last_edge_ts_[i] = 0;
        has_edge_[i] = false;
    }
}

std::vector<TriggerEvent> EdgeTriggerEngine::process(const MouseButtonState& current) {
    constexpr MouseButton kButtons[5] = {
        MouseButton::Left,
        MouseButton::Right,
        MouseButton::Middle,
        MouseButton::Side1,
        MouseButton::Side2,
    };

    std::vector<TriggerEvent> events;
    for (int i = 0; i < 5; ++i) {
        const MouseButton btn = kButtons[i];
        const bool prev_v = last_state_.get(btn);
        const bool cur_v = current.get(btn);

        TriggerEdge edge = TriggerEdge::WhileHeld;
        bool emit = false;
        if (!prev_v && cur_v) {
            edge = TriggerEdge::OnPress;
            emit = true;
        } else if (prev_v && !cur_v) {
            edge = TriggerEdge::OnRelease;
            emit = true;
        } else if (prev_v && cur_v) {
            edge = TriggerEdge::WhileHeld;
            emit = true;
        }
        if (!emit) continue;

        // 关键修复：在事件驱动流（km.buttons(1)）下必须始终同步真实物理按键状态，
        // 避免快速短按 (< debounce_ms) 的释放帧被丢弃导致按键永久卡在“按下”状态。
        // 消抖窗口仅用于抑制短时间内的重复 OnPress 误触发。
        last_state_.set(btn, cur_v);
        if (edge == TriggerEdge::OnPress) {
            if (has_edge_[i] && current.monotonic_ts_ms >= last_edge_ts_[i] &&
                (current.monotonic_ts_ms - last_edge_ts_[i]) < debounce_ms_) {
                continue;
            }
            has_edge_[i] = true;
            last_edge_ts_[i] = current.monotonic_ts_ms;
        }

        for (const auto& r : rules_) {
            if (r.enabled && r.button == btn && r.edge == edge) {
                events.push_back(TriggerEvent{
                    r.id, r.name, btn, edge, r.action, r.target, current.monotonic_ts_ms});
            }
        }
    }

    last_state_.monotonic_ts_ms = current.monotonic_ts_ms;
    return events;
}

}  // namespace aiyolo::mtkmbox

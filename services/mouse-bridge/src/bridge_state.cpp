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

#include "aiyolo/mouse/bridge_backend.hpp"

#include <utility>

namespace aiyolo::mouse {

void HotplugSession::on_device_attached(DeviceIdentity identity) {
    // 严格清除旧设备按键状态和旧身份信息，递增会话代次。
    pressed_buttons_ = 0;
    current_identity_.emplace(std::move(identity));
    ++session_epoch_;
    state_ = BridgeState::Active;
}

std::optional<HidReportPacket> HotplugSession::on_device_detached(
    std::uint64_t now_ns,
    std::uint8_t default_buttons_report_id) {
    std::optional<HidReportPacket> release_pkt;
    if (pressed_buttons_ != 0) {
        HidReportPacket pkt;
        pkt.report_id = default_buttons_report_id;
        pkt.monotonic_ts_ns = now_ns;
        pkt.synthetic_release = true;
        // 通用全零释放负载；实际位宽按当前活跃设备 Report ID 构造
        pkt.payload = {0, 0, 0, 0};
        release_pkt.emplace(std::move(pkt));
    }
    pressed_buttons_ = 0;
    current_identity_.reset();
    ++session_epoch_;
    state_ = BridgeState::Idle;
    return release_pkt;
}

void HotplugSession::on_wireless_sleep_changed(bool sleeping) {
    if (!current_identity_.has_value()) {
        return;
    }
    state_ = sleeping ? BridgeState::WirelessSleeping : BridgeState::Active;
}

void HotplugSession::update_pressed_buttons(std::uint16_t button_mask) {
    pressed_buttons_ = button_mask;
}

}  // namespace aiyolo::mouse

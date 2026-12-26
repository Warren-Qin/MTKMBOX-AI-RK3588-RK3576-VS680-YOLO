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
#include <optional>
#include <string>
#include <vector>

namespace aiyolo::mouse {

enum class BridgeMode {
    PassthroughAuto,
    FfsExperimental,
    BasicFiveButtonCompat,
};

enum class BridgeState {
    Idle,
    Enumerating,
    Active,
    WirelessSleeping,
    Unplugging,
    ErrorFallbackPrompt,
};

struct DeviceIdentity {
    std::uint16_t vid = 0;
    std::uint16_t pid = 0;
    std::uint16_t bcd_device = 0;
    std::string manufacturer;
    std::string product;
    std::string speed;
    std::string serial_sha256;  // 仅保存哈希摘要，不保存明文序列号
    std::vector<std::uint8_t> report_descriptor;
};

struct HidReportPacket {
    std::uint8_t interface_num = 0;
    std::uint8_t report_id = 0;
    std::uint64_t monotonic_ts_ns = 0;
    std::vector<std::uint8_t> payload;
    bool synthetic_release = false;
};

struct UdcInfo {
    std::string name;
    std::string state;
    std::string current_speed;
    std::string maximum_speed;
    std::string bound_function;
};

struct HidrawInfo {
    std::string path;
    std::string hid_name;
    std::string hid_id;
};

// 状态机确保：
// 1. 拔出或进程退出时清空按键位图并生成释放报告。
// 2. 换鼠标时丢弃上一设备的身份信息，严禁残留。
// 3. 接收器在位但无线鼠标休眠时单独标记 WirelessSleeping。
class HotplugSession {
public:
    void on_device_attached(DeviceIdentity identity);
    std::optional<HidReportPacket> on_device_detached(std::uint64_t now_ns, std::uint8_t default_buttons_report_id = 0);
    void on_wireless_sleep_changed(bool sleeping);
    void update_pressed_buttons(std::uint16_t button_mask);

    BridgeState state() const { return state_; }
    std::uint16_t pressed_buttons() const { return pressed_buttons_; }
    std::uint64_t session_epoch() const { return session_epoch_; }
    const std::optional<DeviceIdentity>& current_identity() const { return current_identity_; }

private:
    BridgeState state_ = BridgeState::Idle;
    std::optional<DeviceIdentity> current_identity_;
    std::uint16_t pressed_buttons_ = 0;
    std::uint64_t session_epoch_ = 0;
};

std::vector<UdcInfo> discover_udc_devices(const std::string& sysfs_root = "/sys/class/udc");
std::vector<HidrawInfo> discover_hidraw_devices(const std::string& sysfs_root = "/sys/class/hidraw");

}  // namespace aiyolo::mouse

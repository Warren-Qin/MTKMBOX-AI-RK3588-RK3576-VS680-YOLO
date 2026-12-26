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

namespace aiyolo::mouse {

// 标准 USB SETUP 8 字节控制请求（适用于 FunctionFS EP0 转发与单元测试）。
struct UsbSetupPacket {
    std::uint8_t bm_request_type = 0;
    std::uint8_t b_request = 0;
    std::uint16_t w_value = 0;
    std::uint16_t w_index = 0;
    std::uint16_t w_length = 0;

    bool is_device_to_host() const { return (bm_request_type & 0x80U) != 0U; }
    std::uint8_t request_type() const { return static_cast<std::uint8_t>((bm_request_type >> 5U) & 0x03U); }
    std::uint8_t recipient() const { return static_cast<std::uint8_t>(bm_request_type & 0x1FU); }
};

enum class ControlAction {
    ForwardGetReport,
    ForwardSetReport,
    ForwardGetDescriptorHidReport,
    ForwardVendorOrClass,
    HandleGetIdle,
    HandleSetIdle,
    HandleGetProtocol,
    HandleSetProtocol,
    StallUnsupported,
};

struct ControlDecision {
    ControlAction action = ControlAction::StallUnsupported;
    std::uint8_t report_type = 0;  // 1=Input, 2=Output, 3=Feature
    std::uint8_t report_id = 0;
    std::uint8_t interface_num = 0;
    std::string reason;
};

// 将 8 字节小端 USB SETUP 包分类为标准 HID 透传 / 本地状态应答 / 厂商请求 / STALL 错误响应。
// 设计目标：明确覆盖 f_hid 零填充 GET_REPORT 的缺口，在 FunctionFS EP0 上准确转发或返回 STALL。
ControlDecision classify_ep0_setup(const UsbSetupPacket& setup);

// 生成最小安全 ConfigFS 脚本检查项（纯文本预览，不在未获板端授权时直接写 /sys/kernel/config）。
std::string render_configfs_plan_summary(
    std::uint16_t vid,
    std::uint16_t pid,
    const std::string& manufacturer,
    const std::string& product,
    std::size_t report_desc_len,
    std::uint8_t endpoint_b_interval,
    const std::string& mode);

}  // namespace aiyolo::mouse

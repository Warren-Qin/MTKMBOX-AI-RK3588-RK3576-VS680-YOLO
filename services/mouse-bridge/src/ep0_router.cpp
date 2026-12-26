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

#include "aiyolo/mouse/ep0_router.hpp"

#include <iomanip>
#include <sstream>

namespace aiyolo::mouse {
namespace {
constexpr std::uint8_t kReqTypeStandard = 0;
constexpr std::uint8_t kReqTypeClass = 1;
constexpr std::uint8_t kReqTypeVendor = 2;

constexpr std::uint8_t kStdGetDescriptor = 0x06;
constexpr std::uint8_t kDescTypeReport = 0x22;

constexpr std::uint8_t kHidGetReport = 0x01;
constexpr std::uint8_t kHidGetIdle = 0x02;
constexpr std::uint8_t kHidGetProtocol = 0x03;
constexpr std::uint8_t kHidSetReport = 0x09;
constexpr std::uint8_t kHidSetIdle = 0x0A;
constexpr std::uint8_t kHidSetProtocol = 0x0B;
}  // namespace

ControlDecision classify_ep0_setup(const UsbSetupPacket& setup) {
    ControlDecision d;
    d.interface_num = static_cast<std::uint8_t>(setup.w_index & 0xFFU);
    d.report_type = static_cast<std::uint8_t>((setup.w_value >> 8U) & 0xFFU);
    d.report_id = static_cast<std::uint8_t>(setup.w_value & 0xFFU);

    const std::uint8_t rtype = setup.request_type();
    if (rtype == kReqTypeStandard && setup.b_request == kStdGetDescriptor && setup.is_device_to_host()) {
        const std::uint8_t desc_type = static_cast<std::uint8_t>((setup.w_value >> 8U) & 0xFFU);
        if (desc_type == kDescTypeReport) {
            d.action = ControlAction::ForwardGetDescriptorHidReport;
            d.reason = "HID Report Descriptor request";
            return d;
        }
    }

    if (rtype == kReqTypeClass) {
        switch (setup.b_request) {
            case kHidGetReport:
                d.action = ControlAction::ForwardGetReport;
                d.reason = "GET_REPORT must forward real device reply (never zero-fill)";
                return d;
            case kHidSetReport:
                d.action = ControlAction::ForwardSetReport;
                d.reason = "SET_REPORT forwarded strictly in order to physical interface";
                return d;
            case kHidGetIdle:
                d.action = ControlAction::HandleGetIdle;
                d.reason = "GET_IDLE";
                return d;
            case kHidSetIdle:
                d.action = ControlAction::HandleSetIdle;
                d.reason = "SET_IDLE";
                return d;
            case kHidGetProtocol:
                d.action = ControlAction::HandleGetProtocol;
                d.reason = "GET_PROTOCOL";
                return d;
            case kHidSetProtocol:
                d.action = ControlAction::HandleSetProtocol;
                d.reason = "SET_PROTOCOL";
                return d;
            default:
                d.action = ControlAction::ForwardVendorOrClass;
                d.reason = "Unknown HID class request forwarded to owner interface";
                return d;
        }
    }

    if (rtype == kReqTypeVendor) {
        d.action = ControlAction::ForwardVendorOrClass;
        d.reason = "Vendor-specific request forwarded to physical device";
        return d;
    }

    d.action = ControlAction::StallUnsupported;
    d.reason = "Unsupported EP0 request; respond STALL instead of fake ACK";
    return d;
}

std::string render_configfs_plan_summary(
    std::uint16_t vid,
    std::uint16_t pid,
    const std::string& manufacturer,
    const std::string& product,
    std::size_t report_desc_len,
    std::uint8_t endpoint_b_interval,
    const std::string& mode) {
    std::ostringstream oss;
    oss << std::hex << std::setfill('0')
        << "mode=" << mode
        << " idVendor=0x" << std::setw(4) << vid
        << " idProduct=0x" << std::setw(4) << pid
        << std::dec
        << " mfg=\"" << manufacturer << "\""
        << " product=\"" << product << "\""
        << " report_desc_len=" << report_desc_len
        << " bInterval=" << static_cast<int>(endpoint_b_interval);
    return oss.str();
}

}  // namespace aiyolo::mouse

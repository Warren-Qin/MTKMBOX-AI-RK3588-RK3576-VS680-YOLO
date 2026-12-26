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

#include <cassert>
#include <cmath>
#include <iostream>
#include <vector>

#include "aiyolo/mouse/bridge_backend.hpp"
#include "aiyolo/mouse/ep0_router.hpp"
#include "aiyolo/mouse/hid_descriptor.hpp"
#include "aiyolo/mouse/ordered_report_queue.hpp"

int main() {
    using namespace aiyolo::mouse;

    // 1. OrderedReportQueue 严格保持 FIFO 顺序，不覆盖丢帧
    OrderedReportQueue<int> q(3);
    assert(q.push(10));
    assert(q.push(20));
    assert(q.push(30));
    assert(!q.push(40));
    assert(q.overflow_reject_count() == 1);
    assert(*q.pop() == 10);
    assert(*q.pop() == 20);
    assert(*q.pop() == 30);

    // 2. 标准 3 键 Boot 鼠标 HID 描述符解析
    const std::vector<std::uint8_t> boot_mouse = {
        0x05, 0x01, 0x09, 0x02, 0xA1, 0x01, 0x09, 0x01,
        0xA1, 0x00, 0x05, 0x09, 0x19, 0x01, 0x29, 0x03,
        0x15, 0x00, 0x25, 0x01, 0x95, 0x03, 0x75, 0x01,
        0x81, 0x02, 0x95, 0x01, 0x75, 0x05, 0x81, 0x01,
        0x05, 0x01, 0x09, 0x30, 0x09, 0x31, 0x09, 0x38,
        0x15, 0x81, 0x25, 0x7F, 0x75, 0x08, 0x95, 0x03,
        0x81, 0x06, 0xC0, 0xC0,
    };
    const auto summary = parse_hid_report_descriptor(boot_mouse);
    assert(summary.has_mouse_usage);
    assert(!summary.has_keyboard_usage);
    assert(summary.max_input_bytes == 4);

    // 3. 理论轮询间隔换算
    assert(std::fabs(endpoint_interval_to_hz("high-speed", 1) - 8000.0) < 0.01);
    assert(std::fabs(endpoint_interval_to_hz("high-speed", 4) - 1000.0) < 0.01);
    assert(std::fabs(endpoint_interval_to_hz("full-speed", 1) - 1000.0) < 0.01);

    // 4. 热插拔状态机：拔线清空按下状态，换设备不残留旧身份
    HotplugSession session;
    DeviceIdentity dev1{0x046D, 0xC08B, 0x0100, "Logi", "MouseA", "full-speed", "hashA", {}};
    session.on_device_attached(dev1);
    session.update_pressed_buttons(0x01);
    const auto release_pkt = session.on_device_detached(1000);
    assert(release_pkt.has_value() && release_pkt->synthetic_release);
    assert(session.pressed_buttons() == 0);
    assert(!session.current_identity().has_value());

    DeviceIdentity dev2{0x1532, 0x0099, 0x0200, "Razer", "MouseB", "high-speed", "hashB", {}};
    session.on_device_attached(dev2);
    assert(session.current_identity()->vid == 0x1532);
    assert(session.session_epoch() == 3);

    // 5. EP0 SETUP 控制请求分类（GET_REPORT / SET_REPORT / 厂商请求 / Report Desc / STALL）
    UsbSetupPacket get_feat{0xA1, 0x01, 0x0302, 0x0001, 16};
    const auto d1 = classify_ep0_setup(get_feat);
    assert(d1.action == ControlAction::ForwardGetReport && d1.report_type == 3 && d1.report_id == 2 && d1.interface_num == 1);

    UsbSetupPacket set_out{0x21, 0x09, 0x0201, 0x0000, 8};
    assert(classify_ep0_setup(set_out).action == ControlAction::ForwardSetReport);

    UsbSetupPacket get_rdesc{0x81, 0x06, 0x2200, 0x0000, 64};
    assert(classify_ep0_setup(get_rdesc).action == ControlAction::ForwardGetDescriptorHidReport);

    UsbSetupPacket vendor_req{0xC0, 0x55, 0x0000, 0x0000, 4};
    assert(classify_ep0_setup(vendor_req).action == ControlAction::ForwardVendorOrClass);

    UsbSetupPacket bad_std{0x80, 0xEE, 0x0000, 0x0000, 0};
    assert(classify_ep0_setup(bad_std).action == ControlAction::StallUnsupported);

    std::cout << "[mouse_bridge_test] all assertions passed\n";
    return 0;
}

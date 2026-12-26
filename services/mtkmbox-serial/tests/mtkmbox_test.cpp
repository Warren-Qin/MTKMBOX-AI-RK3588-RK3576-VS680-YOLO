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
#include <filesystem>
#include <fstream>
#include <iostream>

#include "aiyolo/mtkmbox/protocol.hpp"

int main() {
    using namespace aiyolo::mtkmbox;

    // 1. 解析 MAKCU（含 1K 固件回显）与 Ferrum 版本应答
    const auto v1 = parse_version_reply("km.version()\r\nkm.MAKCU\r\n>>>");
    assert(v1.protocol == "makcu_ascii");
    const auto v2 = parse_version_reply("kmbox: Ferrum\r\n>>>");
    assert(v2.protocol == "ferrum_ascii");

    // 2. 解析无参物理按键状态查询
    const auto b1 = parse_button_reply("km.left()\r\n1\r\n>>>", "km.left()");
    assert(b1.has_value() && *b1);
    const auto b0 = parse_button_reply("0\r\n>>>", "km.side1()");
    assert(b0.has_value() && !*b0);

    // 3. 边沿触发 + 消抖测试
    EdgeTriggerEngine eng(20);
    eng.set_rules({
        TriggerRule{"r1", "侧键1启停检测", true, MouseButton::Side1, TriggerEdge::OnPress, "toggle_detection", ""},
        TriggerRule{"r2", "侧键1释放日志", true, MouseButton::Side1, TriggerEdge::OnRelease, "log_event", ""},
    }, 20);

    MouseButtonState s0{}; s0.monotonic_ts_ms = 0;
    assert(eng.process(s0).empty());

    MouseButtonState s1{}; s1.side1 = true; s1.monotonic_ts_ms = 50;
    const auto ev1 = eng.process(s1);
    assert(ev1.size() == 1 && ev1[0].action == "toggle_detection");

    // 10ms 快速点击释放：事件驱动流必须立刻释放不卡键，触发 OnRelease
    MouseButtonState s2{}; s2.side1 = false; s2.monotonic_ts_ms = 60;
    const auto ev2 = eng.process(s2);
    assert(ev2.size() == 1 && ev2[0].edge == TriggerEdge::OnRelease);

    // 消抖窗口内抖动重按应被抑制（t=65 距 t=50 仅 15ms < 20ms）
    MouseButtonState s2b{}; s2b.side1 = true; s2b.monotonic_ts_ms = 65;
    assert(eng.process(s2b).empty());

    // 释放后超过消抖窗口再按 -> 正常触发 OnPress
    MouseButtonState s3a{}; s3a.side1 = false; s3a.monotonic_ts_ms = 80;
    assert(eng.process(s3a).size() == 1);
    MouseButtonState s3{}; s3.side1 = true; s3.monotonic_ts_ms = 100;
    const auto ev3 = eng.process(s3);
    assert(ev3.size() == 1 && ev3[0].edge == TriggerEdge::OnPress);

    // 4. BinaryStreamParser：确认文本 + 0x0A('\n')/0x0D('\r') 按键帧 + 22B km.mouse 帧
    BinaryStreamParser parser;
    const std::vector<std::uint8_t> chunk = {
        'k','m','.','b','u','t','t','o','n','s','(','1',',','0',')','\r','\n','>','>','>',' ',
        'k','m','.',0x0A,'\r','\n','>','>','>',' ',
        'k','m','.',0x0D,'\r','\n','>','>','>',' ',
        'k','m','.','m','o','u','s','e',0x11,0x88,0xFF,0x2D,0x00,0xFE,0x00,0x00,'\r','\n','>','>','>',' ',
    };
    const auto parsed = parser.feed(chunk, 200);
    assert(parsed.size() == 3);
    assert(parsed[0].kind == StreamEvent::Kind::Buttons && parsed[0].button_mask == 0x0A && parsed[0].buttons.right && parsed[0].buttons.side1);
    assert(parsed[1].kind == StreamEvent::Kind::Buttons && parsed[1].button_mask == 0x0D && parsed[1].buttons.left && parsed[1].buttons.middle && parsed[1].buttons.side1);
    assert(parsed[2].kind == StreamEvent::Kind::Mouse && parsed[2].dx == -120 && parsed[2].dy == 45 && parsed[2].wheel == -2);

    // 5. R15: 握手解析必须拒绝未知设备应答，断线后 parser/trigger reset 清空残帧与粘连按键
    const auto v_bad = parse_version_reply("OK\r\nAT+GMR\r\n");
    assert(v_bad.protocol == "unknown_ascii");
    const auto v_empty = parse_version_reply("");
    assert(v_empty.protocol == "no_reply");

    // 半截二进制帧残留在缓冲区 -> reset() 后不应污染重连后的首个合法帧
    const std::vector<std::uint8_t> truncated = {'k', 'm', '.', 'm', 'o', 'u', 's', 'e', 0x01, 0x02};
    assert(parser.feed(truncated, 300).empty());
    parser.reset();
    const std::vector<std::uint8_t> clean_after_reset = {'k', 'm', '.', 0x01, '\r', '\n', '>', '>', '>', ' '};
    const auto parsed2 = parser.feed(clean_after_reset, 350);
    assert(parsed2.size() == 1 && parsed2[0].kind == StreamEvent::Kind::Buttons && parsed2[0].buttons.left);

    // 断线前侧键仍处于按下状态 -> reset() 后重连再次按下应正常触发 OnPress，不会卡死在已按下态
    MouseButtonState held{}; held.side1 = true; held.monotonic_ts_ms = 500;
    (void)eng.process(held);
    eng.reset();
    MouseButtonState after_reconn{}; after_reconn.side1 = true; after_reconn.monotonic_ts_ms = 510;
    const auto ev_reconn = eng.process(after_reconn);
    assert(ev_reconn.size() == 1 && ev_reconn[0].edge == TriggerEdge::OnPress && ev_reconn[0].action == "toggle_detection");

    // 6. R15: 严格限制 CH343 自动候选为 1a86:55d3 / 1a86:55d4，排除通用 CH340/CH341 (1a86:7523) 与无关 USB 串口
    {
        namespace fs = std::filesystem;
        const fs::path tmp_tty = fs::temp_directory_path() / "aiyolo_mtk_r15_tty_test";
        std::error_code ec;
        fs::remove_all(tmp_tty, ec);

        auto make_usb_tty = [&](const std::string& tty_name, const std::string& vid, const std::string& pid) {
            const fs::path dev_dir = tmp_tty / tty_name / "device";
            fs::create_directories(dev_dir);
            std::ofstream(dev_dir / "idVendor") << vid << "\n";
            std::ofstream(dev_dir / "idProduct") << pid << "\n";
        };
        make_usb_tty("ttyACM0", "1a86", "55d3");       // CH343 (cdc_acm) -> 自动候选
        make_usb_tty("ttyACM1", "1a86", "55d4");       // CH343 (cdc_acm) -> 自动候选
        make_usb_tty("ttyCH343USB0", "1a86", "55d3");  // CH343 (WCH ch343.ko 驱动) -> 自动候选
        make_usb_tty("ttyCH343USB1", "1a86", "7523");
        make_usb_tty("ttyCH343USBbad", "1a86", "55d3");
        make_usb_tty("ttyCH343", "1a86", "55d3");
        make_usb_tty("ttyUSB0", "1a86", "7523");       // 通用 CH340/CH341 -> 绝非自动候选！
        make_usb_tty("ttyUSB1", "0403", "6001");       // FTDI -> 非候选

        const auto ports = discover_ch343_serial_ports(tmp_tty.string());
        assert(ports.size() == 6);
        int ch343_candidates = 0;
        for (const auto& p : ports) {
            if (p.path == "/dev/ttyACM0" || p.path == "/dev/ttyACM1" || p.path == "/dev/ttyCH343USB0") {
                assert(p.is_ch343_candidate == true);
                ++ch343_candidates;
            } else if (p.path == "/dev/ttyUSB0") {
                assert(p.vid == "1a86" && p.pid == "7523");
                assert(p.is_ch343_candidate == false);
            } else if (p.path == "/dev/ttyUSB1" || p.path == "/dev/ttyCH343USB1") {
                assert(p.is_ch343_candidate == false);
            }
        }
        assert(ch343_candidates == 3);
        fs::remove_all(tmp_tty, ec);
    }

    std::cout << "[mtkmbox_test] all assertions passed\n";
    return 0;
}

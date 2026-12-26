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

namespace aiyolo::mtkmbox {

enum class MouseButton {
    Left,
    Right,
    Middle,
    Side1,
    Side2,
};

enum class TriggerEdge {
    OnPress,
    OnRelease,
    WhileHeld,
};

struct MouseButtonState {
    bool left = false;
    bool right = false;
    bool middle = false;
    bool side1 = false;
    bool side2 = false;
    std::uint64_t monotonic_ts_ms = 0;

    bool get(MouseButton b) const;
    void set(MouseButton b, bool v);
};

struct VersionProbeResult {
    std::string protocol;  // makcu_ascii | ferrum_ascii | unknown_ascii | no_reply
    std::string version_text;
};

struct TriggerRule {
    std::string id;
    std::string name;
    bool enabled = true;
    MouseButton button = MouseButton::Side1;
    TriggerEdge edge = TriggerEdge::OnPress;
    std::string action;  // toggle_detection | start_detection | stop_detection | toggle_preview | switch_preset | log_event | local_webhook
    std::string target;
};

struct TriggerEvent {
    std::string rule_id;
    std::string rule_name;
    MouseButton button = MouseButton::Side1;
    TriggerEdge edge = TriggerEdge::OnPress;
    std::string action;
    std::string target;
    std::uint64_t monotonic_ts_ms = 0;
};

struct SerialPortCandidate {
    std::string path;
    std::string vid;
    std::string pid;
    bool is_ch343_candidate = false;
};

struct StreamEvent {
    enum class Kind { Buttons, Mouse };
    Kind kind = Kind::Buttons;
    std::uint8_t button_mask = 0;
    MouseButtonState buttons;
    std::int16_t dx = 0;
    std::int16_t dy = 0;
    std::int8_t wheel = 0;
};

MouseButtonState mask_to_button_state(std::uint8_t mask, std::uint64_t ts_ms = 0);

// 字节级遥测帧解析器：兼容 10B `km.<mask>\r\n>>> ` 与 22B `km.mouse<btn><dx><dy><dw><pan><tilt>\r\n>>> `。
// mask 可能等于 0x00 / 0x0A(right|side1) / 0x0D(left|middle|side1)，禁止按文本行切分。
class BinaryStreamParser {
public:
    std::vector<StreamEvent> feed(const std::uint8_t* data, std::size_t len, std::uint64_t ts_ms = 0);
    std::vector<StreamEvent> feed(const std::vector<std::uint8_t>& chunk, std::uint64_t ts_ms = 0) {
        return feed(chunk.data(), chunk.size(), ts_ms);
    }
    void reset() { buf_.clear(); }

private:
    std::vector<std::uint8_t> buf_;
};

std::string button_name(MouseButton b);
std::string button_query_command(MouseButton b);

VersionProbeResult parse_version_reply(const std::string& raw);
std::optional<bool> parse_button_reply(const std::string& raw, const std::string& query_cmd = "");

class EdgeTriggerEngine {
public:
    explicit EdgeTriggerEngine(std::uint64_t debounce_ms = 15);
    void set_rules(std::vector<TriggerRule> rules, std::uint64_t debounce_ms);
    void reset();
    std::vector<TriggerEvent> process(const MouseButtonState& current);

private:
    std::vector<TriggerRule> rules_;
    std::uint64_t debounce_ms_ = 15;
    MouseButtonState last_state_;
    std::uint64_t last_edge_ts_[5] = {0, 0, 0, 0, 0};
    bool has_edge_[5] = {false, false, false, false, false};
};

// 按 Linux /sys/class/tty 与 USB VID:PID (1a86:55d3/55d4/7523) 自动发现 CH343 串口。
std::vector<SerialPortCandidate> discover_ch343_serial_ports(const std::string& sysfs_tty = "/sys/class/tty");

// Linux termios 非阻塞 8N1 CH343 串口封装（自动处理掉线/拔线检测）。
class LinuxSerialPort {
public:
    LinuxSerialPort() = default;
    ~LinuxSerialPort();

    LinuxSerialPort(const LinuxSerialPort&) = delete;
    LinuxSerialPort& operator=(const LinuxSerialPort&) = delete;

    bool open(const std::string& path, int baud_rate, std::string& err);
    void close();
    bool is_open() const { return fd_ >= 0; }
    bool write_all(const std::string& data, std::string& err);
    enum class PointResult { Written, Busy, Failed };
    PointResult try_point(const std::string& data, std::string& err);
    // 返回读取字节数；0 表示超时或被 eventfd 唤醒；若 disconnected=true 表示设备拔出或 I/O 异常。
    std::size_t read_poll(std::uint8_t* dst, std::size_t cap, int timeout_ms, bool& disconnected, std::string& err, int wake_fd = -1);

private:
    int fd_ = -1;
};

}  // namespace aiyolo::mtkmbox

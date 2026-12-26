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

#include <algorithm>
#include <cctype>
#include <cstring>
#include <sstream>

namespace aiyolo::mtkmbox {
namespace {

std::string trim(std::string s) {
    auto not_space = [](unsigned char c) { return !std::isspace(c); };
    s.erase(s.begin(), std::find_if(s.begin(), s.end(), not_space));
    s.erase(std::find_if(s.rbegin(), s.rend(), not_space).base(), s.end());
    return s;
}

std::string to_lower(std::string s) {
    std::transform(s.begin(), s.end(), s.begin(), [](unsigned char c) {
        return static_cast<char>(std::tolower(c));
    });
    return s;
}

}  // namespace

bool MouseButtonState::get(MouseButton b) const {
    switch (b) {
        case MouseButton::Left: return left;
        case MouseButton::Right: return right;
        case MouseButton::Middle: return middle;
        case MouseButton::Side1: return side1;
        case MouseButton::Side2: return side2;
    }
    return false;
}

void MouseButtonState::set(MouseButton b, bool v) {
    switch (b) {
        case MouseButton::Left: left = v; break;
        case MouseButton::Right: right = v; break;
        case MouseButton::Middle: middle = v; break;
        case MouseButton::Side1: side1 = v; break;
        case MouseButton::Side2: side2 = v; break;
    }
}

MouseButtonState mask_to_button_state(std::uint8_t mask, std::uint64_t ts_ms) {
    MouseButtonState st;
    st.left = (mask & 0x01U) != 0U;
    st.right = (mask & 0x02U) != 0U;
    st.middle = (mask & 0x04U) != 0U;
    st.side1 = (mask & 0x08U) != 0U;
    st.side2 = (mask & 0x10U) != 0U;
    st.monotonic_ts_ms = ts_ms;
    return st;
}

namespace {
bool starts_with_bytes(const std::vector<std::uint8_t>& buf, const char* lit, std::size_t n) {
    return buf.size() >= n && std::memcmp(buf.data(), lit, n) == 0;
}

std::size_t find_bytes(const std::vector<std::uint8_t>& buf, const char* lit, std::size_t n) {
    if (buf.size() < n) return std::string::npos;
    for (std::size_t i = 0; i + n <= buf.size(); ++i) {
        if (std::memcmp(buf.data() + i, lit, n) == 0) return i;
    }
    return std::string::npos;
}
}  // namespace

std::vector<StreamEvent> BinaryStreamParser::feed(const std::uint8_t* data, std::size_t len, std::uint64_t ts_ms) {
    static constexpr const char* kBtnPrefix = "km.";
    static constexpr std::size_t kBtnPrefixLen = 3;
    static constexpr std::size_t kBtnFrameLen = 10;
    static constexpr const char* kMsePrefix = "km.mouse";
    static constexpr std::size_t kMsePrefixLen = 8;
    static constexpr std::size_t kMseFrameLen = 22;
    static constexpr const char* kTrailer = "\r\n>>> ";
    static constexpr std::size_t kTrailerLen = 6;

    if (data != nullptr && len > 0) {
        buf_.insert(buf_.end(), data, data + len);
    }

    std::vector<StreamEvent> out;
    while (true) {
        const std::size_t idx_m = find_bytes(buf_, kMsePrefix, kMsePrefixLen);
        const std::size_t idx_b = find_bytes(buf_, kBtnPrefix, kBtnPrefixLen);
        if (idx_m == std::string::npos && idx_b == std::string::npos) {
            if (buf_.size() > kMsePrefixLen) {
                buf_.erase(buf_.begin(), buf_.end() - static_cast<std::ptrdiff_t>(kMsePrefixLen));
            }
            break;
        }
        const std::size_t first = std::min(idx_m, idx_b);
        if (first > 0) {
            buf_.erase(buf_.begin(), buf_.begin() + static_cast<std::ptrdiff_t>(first));
        }

        if (starts_with_bytes(buf_, kMsePrefix, kMsePrefixLen)) {
            if (buf_.size() < kMseFrameLen) break;
            if (std::memcmp(buf_.data() + 16, kTrailer, kTrailerLen) == 0) {
                StreamEvent ev;
                ev.kind = StreamEvent::Kind::Mouse;
                ev.button_mask = buf_[8];
                ev.buttons = mask_to_button_state(ev.button_mask, ts_ms);
                ev.dx = static_cast<std::int16_t>(
                    static_cast<std::uint16_t>(buf_[9]) | (static_cast<std::uint16_t>(buf_[10]) << 8U));
                ev.dy = static_cast<std::int16_t>(
                    static_cast<std::uint16_t>(buf_[11]) | (static_cast<std::uint16_t>(buf_[12]) << 8U));
                ev.wheel = static_cast<std::int8_t>(buf_[13]);
                out.push_back(ev);
                buf_.erase(buf_.begin(), buf_.begin() + static_cast<std::ptrdiff_t>(kMseFrameLen));
                continue;
            }
            buf_.erase(buf_.begin());
            continue;
        }

        if (starts_with_bytes(buf_, kBtnPrefix, kBtnPrefixLen)) {
            if (buf_.size() < kBtnFrameLen) break;
            if (std::memcmp(buf_.data() + 4, kTrailer, kTrailerLen) == 0) {
                StreamEvent ev;
                ev.kind = StreamEvent::Kind::Buttons;
                ev.button_mask = buf_[3];
                ev.buttons = mask_to_button_state(ev.button_mask, ts_ms);
                out.push_back(ev);
                buf_.erase(buf_.begin(), buf_.begin() + static_cast<std::ptrdiff_t>(kBtnFrameLen));
                continue;
            }
            if (buf_.size() < kMseFrameLen &&
                std::memcmp(buf_.data(), kMsePrefix, std::min(buf_.size(), kMsePrefixLen)) == 0) {
                break;
            }
            buf_.erase(buf_.begin());
            continue;
        }
    }
    return out;
}

std::string button_name(MouseButton b) {
    switch (b) {
        case MouseButton::Left: return "left";
        case MouseButton::Right: return "right";
        case MouseButton::Middle: return "middle";
        case MouseButton::Side1: return "side1";
        case MouseButton::Side2: return "side2";
    }
    return "unknown";
}

std::string button_query_command(MouseButton b) {
    return "km." + button_name(b) + "()\r\n";
}

VersionProbeResult parse_version_reply(const std::string& raw) {
    std::string normalized = raw;
    std::replace(normalized.begin(), normalized.end(), '\r', '\n');
    std::istringstream iss(normalized);
    std::string line;
    std::string text;
    while (std::getline(iss, line)) {
        std::string s = trim(line);
        if (s.empty() || s == ">>>") continue;
        if (to_lower(s) == "km.version()") continue;
        if (!text.empty()) text.push_back(' ');
        text += s;
    }
    const std::string low = to_lower(text);
    if (low.find("km.makcu") != std::string::npos) {
        return {"makcu_ascii", text};
    }
    if (low.find("ferrum") != std::string::npos) {
        return {"ferrum_ascii", text};
    }
    if (!text.empty()) {
        return {"unknown_ascii", text};
    }
    return {"no_reply", ""};
}

std::optional<bool> parse_button_reply(const std::string& raw, const std::string& query_cmd) {
    const std::string cmd_low = to_lower(trim(query_cmd));
    std::string normalized = raw;
    std::replace(normalized.begin(), normalized.end(), '\r', '\n');
    std::istringstream iss(normalized);
    std::string line;
    while (std::getline(iss, line)) {
        std::string s = trim(line);
        // 去掉可选提示符 >>>
        std::size_t pos = 0;
        while ((pos = s.find(">>>", pos)) != std::string::npos) {
            s.erase(pos, 3);
        }
        s = trim(s);
        if (s.empty()) continue;
        if (!cmd_low.empty() && to_lower(s) == cmd_low) continue;
        if (s == "1") return true;
        if (s == "0") return false;
    }
    return std::nullopt;
}

}  // namespace aiyolo::mtkmbox

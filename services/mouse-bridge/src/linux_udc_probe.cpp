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

#include <algorithm>
#include <filesystem>
#include <fstream>
#include <string>

namespace aiyolo::mouse {
namespace {

std::string read_line(const std::filesystem::path& p) {
    std::ifstream ifs(p);
    if (!ifs.is_open()) {
        return {};
    }
    std::string line;
    std::getline(ifs, line);
    return line;
}

}  // namespace

std::vector<UdcInfo> discover_udc_devices(const std::string& sysfs_root) {
    namespace fs = std::filesystem;
    std::vector<UdcInfo> out;
    std::error_code ec;
    if (!fs::exists(sysfs_root, ec) || !fs::is_directory(sysfs_root, ec)) {
        return out;
    }
    for (const auto& entry : fs::directory_iterator(sysfs_root, ec)) {
        if (ec) break;
        UdcInfo info;
        info.name = entry.path().filename().string();
        info.state = read_line(entry.path() / "state");
        info.current_speed = read_line(entry.path() / "current_speed");
        info.maximum_speed = read_line(entry.path() / "maximum_speed");
        info.bound_function = read_line(entry.path() / "function");
        out.push_back(std::move(info));
    }
    std::sort(out.begin(), out.end(), [](const auto& a, const auto& b) {
        return a.name < b.name;
    });
    return out;
}

std::vector<HidrawInfo> discover_hidraw_devices(const std::string& sysfs_root) {
    namespace fs = std::filesystem;
    std::vector<HidrawInfo> out;
    std::error_code ec;
    if (!fs::exists(sysfs_root, ec) || !fs::is_directory(sysfs_root, ec)) {
        return out;
    }
    for (const auto& entry : fs::directory_iterator(sysfs_root, ec)) {
        if (ec) break;
        const std::string name = entry.path().filename().string();
        if (name.rfind("hidraw", 0) != 0) {
            continue;
        }
        HidrawInfo info;
        info.path = "/dev/" + name;
        std::ifstream ifs(entry.path() / "device" / "uevent");
        std::string line;
        while (std::getline(ifs, line)) {
            if (line.rfind("HID_NAME=", 0) == 0) {
                info.hid_name = line.substr(9);
            } else if (line.rfind("HID_ID=", 0) == 0) {
                info.hid_id = line.substr(7);
            }
        }
        out.push_back(std::move(info));
    }
    std::sort(out.begin(), out.end(), [](const auto& a, const auto& b) {
        return a.path < b.path;
    });
    return out;
}

}  // namespace aiyolo::mouse

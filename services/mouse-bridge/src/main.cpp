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

#include <atomic>
#include <csignal>
#include <iostream>
#include <string>

#include "aiyolo/mouse/bridge_backend.hpp"

namespace {
std::atomic<bool> g_running{true};

void handle_signal(int) {
    g_running.store(false);
}
}  // namespace

int main(int argc, char** argv) {
    std::signal(SIGINT, handle_signal);
    std::signal(SIGTERM, handle_signal);

    std::string mode = "probe";
    for (int i = 1; i < argc; ++i) {
        const std::string arg = argv[i];
        if (arg == "--mode" && i + 1 < argc) {
            mode = argv[++i];
        } else if (arg == "--help" || arg == "-h") {
            std::cout << "Usage: aiyolo-mouse-bridge [--mode probe|run]\n";
            return 0;
        }
    }

    // 独立进程：不连接视觉、管理、Web 或外网。
    const auto udcs = aiyolo::mouse::discover_udc_devices();
    const auto hidraws = aiyolo::mouse::discover_hidraw_devices();
    std::cout << "[aiyolo-mouse-bridge] mode=" << mode
              << " udcs=" << udcs.size()
              << " hidraw=" << hidraws.size() << "\n";
    for (const auto& u : udcs) {
        std::cout << "  UDC " << u.name << " state=" << u.state
                  << " speed=" << u.current_speed
                  << " max=" << u.maximum_speed
                  << " func=" << u.bound_function << "\n";
    }
    for (const auto& h : hidraws) {
        std::cout << "  HIDRAW " << h.path << " name=\"" << h.hid_name
                  << "\" id=" << h.hid_id << "\n";
    }

    if (mode == "probe") {
        return 0;
    }

    std::cerr << "[aiyolo-mouse-bridge] live FunctionFS / Gadget bridge requires M0 on-board f_hid & EP0 GET_REPORT verification before enabling production forwarding.\n";
    return 3;
}

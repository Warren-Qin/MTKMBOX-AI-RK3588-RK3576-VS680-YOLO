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

#include "aiyolo/vision/hdmi_loopout.hpp"
#include <filesystem>

namespace aiyolo::vision::kms {

// Narrow Linux syscall boundary for exercising the real routing, FB and
// page-flip lifetimes without opening a display on the test machine.
class Device {
public:
    virtual ~Device() = default;
    virtual bool open_card(const std::string& card) = 0;
    virtual bool request(unsigned long op, void* data) = 0;
    virtual std::uint8_t* map_buffer(std::size_t size, std::uint64_t offset) = 0;
    virtual void unmap_buffer(std::uint8_t*, std::size_t) noexcept = 0;
    virtual bool wait_flip(std::uint64_t cookie) = 0;
    virtual void close_card() noexcept = 0;
};

std::unique_ptr<LoopoutSink> make_sink(std::unique_ptr<Device> device,
                                       std::filesystem::path sysfs_root);
}  // namespace aiyolo::vision::kms

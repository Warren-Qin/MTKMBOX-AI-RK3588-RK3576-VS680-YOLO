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
#include <map>
#include <string>
#include <vector>

namespace aiyolo::mouse {

struct HidReportSummary {
    std::size_t raw_len = 0;
    std::vector<std::uint8_t> report_ids;
    std::vector<std::uint16_t> usage_pages;
    int collections = 0;
    bool has_mouse_usage = false;
    bool has_keyboard_usage = false;
    bool has_vendor_page = false;
    std::map<std::uint8_t, std::uint32_t> input_bits_by_id;
    std::map<std::uint8_t, std::uint32_t> output_bits_by_id;
    std::map<std::uint8_t, std::uint32_t> feature_bits_by_id;
    std::size_t max_input_bytes = 0;
    std::vector<std::string> warnings;
};

HidReportSummary parse_hid_report_descriptor(const std::vector<std::uint8_t>& desc);

double endpoint_interval_to_hz(const std::string& speed, std::uint8_t b_interval);

}  // namespace aiyolo::mouse

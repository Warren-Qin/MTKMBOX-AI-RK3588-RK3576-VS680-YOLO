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

#include "aiyolo/mouse/hid_descriptor.hpp"

#include <algorithm>
#include <cctype>
#include <cmath>
#include <set>

namespace aiyolo::mouse {
namespace {

std::uint32_t read_unsigned_le(const std::uint8_t* data, std::size_t len) {
    std::uint32_t val = 0;
    for (std::size_t i = 0; i < len && i < 4; ++i) {
        val |= static_cast<std::uint32_t>(data[i]) << (8U * i);
    }
    return val;
}

std::string to_lower(std::string s) {
    std::transform(s.begin(), s.end(), s.begin(), [](unsigned char c) {
        return static_cast<char>(std::tolower(c));
    });
    return s;
}

}  // namespace

HidReportSummary parse_hid_report_descriptor(const std::vector<std::uint8_t>& desc) {
    HidReportSummary out;
    out.raw_len = desc.size();

    std::size_t i = 0;
    std::uint32_t report_size = 0;
    std::uint32_t report_count = 0;
    std::uint8_t current_report_id = 0;
    std::uint16_t current_usage_page = 0;
    std::set<std::uint16_t> usage_pages;
    std::set<std::uint8_t> report_ids;

    while (i < desc.size()) {
        const std::uint8_t prefix = desc[i++];
        if (prefix == 0xFE) {
            if (i + 2 > desc.size()) {
                out.warnings.emplace_back("truncated long item header");
                break;
            }
            const std::size_t dlen = desc[i];
            i += 2 + dlen;
            continue;
        }
        const std::uint8_t size_code = prefix & 0x03U;
        const std::size_t dlen = (size_code == 3U) ? 4U : static_cast<std::size_t>(size_code);
        const std::uint8_t item_type = (prefix >> 2U) & 0x03U;
        const std::uint8_t item_tag = (prefix >> 4U) & 0x0FU;
        if (i + dlen > desc.size()) {
            out.warnings.emplace_back("truncated short item payload");
            break;
        }
        const std::uint32_t val = read_unsigned_le(desc.data() + i, dlen);
        i += dlen;

        if (item_type == 1U) {  // Global
            if (item_tag == 0x0U) {
                current_usage_page = static_cast<std::uint16_t>(val);
                usage_pages.insert(current_usage_page);
                if (current_usage_page >= 0xFF00U) {
                    out.has_vendor_page = true;
                }
            } else if (item_tag == 0x7U) {
                report_size = val;
            } else if (item_tag == 0x8U) {
                current_report_id = static_cast<std::uint8_t>(val);
                report_ids.insert(current_report_id);
            } else if (item_tag == 0x9U) {
                report_count = val;
            }
        } else if (item_type == 2U) {  // Local
            if (item_tag == 0x0U) {
                if (current_usage_page == 0x01U && val == 0x02U) {
                    out.has_mouse_usage = true;
                }
                if (current_usage_page == 0x01U && val == 0x06U) {
                    out.has_keyboard_usage = true;
                }
            }
        } else if (item_type == 0U) {  // Main
            const std::uint32_t bits = report_size * report_count;
            if (item_tag == 0xAU) {
                ++out.collections;
            } else if (item_tag == 0x8U) {
                out.input_bits_by_id[current_report_id] += bits;
            } else if (item_tag == 0x9U) {
                out.output_bits_by_id[current_report_id] += bits;
            } else if (item_tag == 0xBU) {
                out.feature_bits_by_id[current_report_id] += bits;
            }
        }
    }

    out.usage_pages.assign(usage_pages.begin(), usage_pages.end());
    out.report_ids.assign(report_ids.begin(), report_ids.end());
    const bool has_rid = !out.report_ids.empty();
    for (const auto& [rid, bits] : out.input_bits_by_id) {
        (void)rid;
        const std::size_t bytes = (static_cast<std::size_t>(bits) + 7U) / 8U + (has_rid ? 1U : 0U);
        out.max_input_bytes = std::max(out.max_input_bytes, bytes);
    }
    return out;
}

double endpoint_interval_to_hz(const std::string& speed, std::uint8_t b_interval) {
    if (b_interval == 0) {
        return 0.0;
    }
    const std::string sp = to_lower(speed);
    if (sp.find("high") != std::string::npos || sp.find("super") != std::string::npos) {
        const int exp = std::clamp(static_cast<int>(b_interval) - 1, 0, 15);
        const double period_us = 125.0 * std::pow(2.0, static_cast<double>(exp));
        return 1000000.0 / period_us;
    }
    return 1000.0 / static_cast<double>(b_interval);
}

}  // namespace aiyolo::mouse

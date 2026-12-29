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

#include "aiyolo/vision/edid_helper.hpp"
#include "aiyolo/vision/json_lite.hpp"
#include "aiyolo/vision/model_loader.hpp"

#include <cmath>
#include <cstdint>
#include <string>

namespace aiyolo::vision {

struct EdidRuntimeState {
    bool bound_on_disk = false;
    bool verified_this_boot = false;
    bool auto_rebind_paused = false;
    bool capture_allowed = false;
    bool subprocess_stuck = false;
    std::int64_t stuck_pgid = 0;
    std::string gate_state = "waiting_hdmi_out_monitor";
    std::string active_rev_id;
    std::string readback_sha256;
    std::uint64_t readback_bytes = 0;
    std::string readback_node;
    std::string last_error;
};

// 任务执行前捕获的已验证旧版 A 快照，仅用于严格独立核验“失败后旧版 A 是否确实已写回并回读一致”
struct EdidPrevVerifiedSnapshot {
    bool valid = false;
    bool first_boot_bound = false;
    std::string rev_id;
    std::string sha256;
    std::uint64_t bytes = 0;
    std::string node;
};

struct EdidRequestSpec {
    std::string op;  // EDID_PROVISION | EDID_APPLY | EDID_RESTORE | ENSURE_BOOT
    std::string expected_sha256;
    int expected_bytes = 0;
    bool require_first_boot_edid = true;
};

struct EdidUnifiedDecision {
    bool job_ok = false;
    EdidRuntimeState next_state;
    std::string effective_error;
    std::string sanitized_reply_json;
};

inline bool is_valid_edid_byte_length(std::uint64_t n) {
    return n >= 128ULL && n <= 512ULL && (n % 128ULL == 0ULL);
}

inline bool parse_strict_edid_byte_length_field(const JsonValue& jv, const std::string& key, std::uint64_t& out) {
    out = 0;
    const auto* v = jv.get(key);
    if (!v || !v->is_number()) return false;
    if (!std::isfinite(v->num_val) || v->num_val < 128.0 || v->num_val > 512.0) return false;
    const double floored = std::floor(v->num_val);
    if (std::fabs(v->num_val - floored) > 1e-9) return false;
    const auto iv = static_cast<std::uint64_t>(floored);
    if (!is_valid_edid_byte_length(iv)) return false;
    out = iv;
    return true;
}

inline void clear_edid_live_readback(EdidRuntimeState& st) {
    st.readback_sha256.clear();
    st.readback_bytes = 0;
    st.readback_node.clear();
}

// F01 + T11 极端残存统一裁决器：
// 单一函数同时产生「任务终态 job_ok」与「下一门控/活动版本/采集许可状态 next_state」，
// 彻底杜绝先改门控后验摘要导致的“job=failed 但 capture_allowed=true”或发布冲突版本（wrong_hash/wrong_length）的问题。
inline EdidUnifiedDecision evaluate_edid_outcome(
    const EdidRequestSpec& req,
    int rc,
    const std::string& out_json,
    const EdidRuntimeState& cur_state,
    const EdidPrevVerifiedSnapshot& prev_a,
    bool subprocess_still_alive = false,
    std::int64_t stuck_pgid = 0) {
    EdidUnifiedDecision out;
    out.next_state = cur_state;
    out.sanitized_reply_json = out_json;

    // T11 极端场景：子进程强杀后仍滞留 -> 持续锁定写入与采集，严禁放行
    if (subprocess_still_alive || rc == -3) {
        out.job_ok = false;
        out.next_state.subprocess_stuck = true;
        out.next_state.stuck_pgid = stuck_pgid;
        out.next_state.verified_this_boot = false;
        out.next_state.capture_allowed = false;
        clear_edid_live_readback(out.next_state);
        out.next_state.gate_state = "subprocess_stuck_busy";
        out.effective_error = "EDID 子进程强杀后仍未确认退出（可能卡在内核设备调用），已锁定写入并暂停采集";
        out.next_state.last_error = out.effective_error;
        out.sanitized_reply_json =
            std::string("{\"ok\":false,\"timed_out\":true,\"subprocess_still_alive\":true,\"error\":\"") +
            edid_json_esc(out.effective_error) + "\"}";
        return out;
    }

    JsonValue jv;
    std::string jerr;
    const bool json_ok = parse_json(out_json, jv, jerr) && jv.is_object();
    const bool ok_flag = json_ok && jv.get_bool("ok", false);
    const bool readback_ok = json_ok && jv.get_bool("readback_verified", false);
    const bool hw_verified_active = json_ok && jv.get_bool("hardware_verified_active", false);
    const bool first_boot_bound = json_ok && jv.get_bool("first_boot_bound", false);
    const bool restored_to_factory = json_ok && jv.get_bool("restored_to_factory", false);
    const bool prev_restored = json_ok && jv.get_bool("previous_binding_restored", false);
    const bool paused_flag = json_ok && jv.get_bool("auto_rebind_paused", false);
    const std::string rev_id = json_ok ? jv.get_string("active_rev_id", "") : "";
    const std::string rb_sha = json_ok ? to_lower_ascii_str(jv.get_string("readback_sha256", "")) : "";
    std::uint64_t rb_bytes = 0;
    const bool rb_bytes_ok = json_ok && parse_strict_edid_byte_length_field(jv, "readback_bytes", rb_bytes);
    const std::string rb_node = json_ok ? jv.get_string("node", "") : "";
    const std::string store_state = json_ok ? jv.get_string("store_state", "") : "";
    const std::string helper_gate = json_ok ? jv.get_string("gate_state", "") : "";
    const std::string msg_err = json_ok ? jv.get_string("error", "") : out_json;

    // A driver downgrade must not look like a blank device or a live readback.
    if (rc == 8 || helper_gate == "capacity_exceeded") {
        out.job_ok = false;
        out.next_state.bound_on_disk = store_state == "bound" || (store_state.empty() && prev_a.valid);
        out.next_state.verified_this_boot = false;
        out.next_state.capture_allowed = false;
        clear_edid_live_readback(out.next_state);
        if (prev_a.valid) out.next_state.active_rev_id = prev_a.rev_id;
        out.next_state.gate_state = "capacity_exceeded";
        out.effective_error = msg_err.empty() ? "当前 HDMI IN 驱动无法完整写入或恢复 EDID" : msg_err;
        out.next_state.last_error = out.effective_error;
        return out;
    }

    // 若结果内附带 binding 子对象，额外核对 binding.byte_length 与 readback_bytes 一致，防止冲突元数据混入
    bool binding_consistent = true;
    if (json_ok) {
        if (const auto* bobj = jv.get("binding"); bobj && bobj->is_object()) {
            std::uint64_t blen = 0;
            if (parse_strict_edid_byte_length_field(*bobj, "byte_length", blen) && rb_bytes_ok && blen != rb_bytes) {
                binding_consistent = false;
            }
            const std::string bsha = to_lower_ascii_str(bobj->get_string("sha256", ""));
            if (!bsha.empty() && bsha != rb_sha) {
                binding_consistent = false;
            }
        }
    }

    // 独立验证“旧版 A 已确实恢复并回读一致”：必须与本次任务前捕获的 prev_a 快照的 rev_id、sha256、bytes 三项全匹配
    const bool verified_prev_a_restored =
        prev_restored && hw_verified_active && readback_ok && prev_a.valid &&
        (!req.require_first_boot_edid || (first_boot_bound && prev_a.first_boot_bound)) &&
        !rev_id.empty() && rev_id == prev_a.rev_id &&
        is_valid_sha256_hex_str(rb_sha) && rb_sha == prev_a.sha256 &&
        rb_bytes_ok && rb_bytes == prev_a.bytes;

    auto restore_prev_a_state = [&](const std::string& reason) {
        out.job_ok = false;
        out.next_state.bound_on_disk = prev_a.first_boot_bound;
        out.next_state.verified_this_boot = true;
        out.next_state.auto_rebind_paused = false;
        out.next_state.capture_allowed = true;
        out.next_state.active_rev_id = prev_a.rev_id;
        out.next_state.readback_sha256 = prev_a.sha256;
        out.next_state.readback_bytes = prev_a.bytes;
        out.next_state.readback_node = rb_node.empty() ? prev_a.node : rb_node;
        out.next_state.gate_state = "provisioned";
        out.effective_error = reason;
        out.next_state.last_error = reason;
    };

    // 1. EDID_RESTORE：保留独立原厂恢复凭证（restored_to_factory + readback_verified + auto_rebind_paused + 完整摘要与长度）
    if (req.op == "EDID_RESTORE") {
        clear_edid_live_readback(out.next_state);
        out.next_state.verified_this_boot = false;
        const bool restore_ok =
            (rc == 0 && ok_flag && restored_to_factory && readback_ok && paused_flag &&
             is_valid_sha256_hex_str(rb_sha) && rb_bytes_ok);
        out.job_ok = restore_ok;
        if (restore_ok) {
            out.next_state.bound_on_disk = false;
            out.next_state.auto_rebind_paused = true;
            out.next_state.capture_allowed = !req.require_first_boot_edid;
            out.next_state.active_rev_id.clear();
            out.next_state.gate_state = req.require_first_boot_edid ? "restored_waiting_manual_rebind" : "disabled";
            out.next_state.last_error.clear();
        } else {
            out.next_state.capture_allowed = false;
            out.next_state.gate_state = "write_failed";
            out.effective_error = !msg_err.empty() ? msg_err : "恢复原厂默认 EDID 未满足完整回读与暂停凭证";
            out.next_state.last_error = out.effective_error;
            if (rc == 0 && ok_flag) {
                out.sanitized_reply_json =
                    std::string("{\"ok\":false,\"restored_to_factory\":false,\"readback_verified\":false,\"error\":\"") +
                    edid_json_esc(out.effective_error) + "\"}";
            }
        }
        return out;
    }

    // 2. EDID_APPLY：严格对照请求的 expected_sha256 与 expected_bytes，任一项不符立即判失败且绝不发布冲突版本！
    if (req.op == "EDID_APPLY") {
        const std::string want_sha = to_lower_ascii_str(req.expected_sha256);
        const bool sha_match = is_valid_sha256_hex_str(want_sha) && (rb_sha == want_sha);
        const bool bytes_match =
            rb_bytes_ok && (req.expected_bytes <= 0 || rb_bytes == static_cast<std::uint64_t>(req.expected_bytes));
        const bool apply_ok =
            (rc == 0 && ok_flag && readback_ok && hw_verified_active && binding_consistent &&
             !rev_id.empty() && is_valid_sha256_hex_str(rb_sha) && sha_match && bytes_match &&
             (!req.require_first_boot_edid || first_boot_bound));

        if (apply_ok) {
            out.job_ok = true;
            out.next_state.active_rev_id = rev_id;
            out.next_state.auto_rebind_paused = false;
            out.next_state.bound_on_disk = first_boot_bound;
            out.next_state.verified_this_boot = true;
            out.next_state.capture_allowed = (first_boot_bound || !req.require_first_boot_edid);
            out.next_state.readback_sha256 = rb_sha;
            out.next_state.readback_bytes = rb_bytes;
            out.next_state.readback_node = rb_node;
            out.next_state.gate_state = first_boot_bound ? "provisioned" : "disabled";
            out.next_state.last_error.clear();
            return out;
        }

        std::string reason = msg_err;
        if (rc == 0 && ok_flag) {
            if (!is_valid_sha256_hex_str(rb_sha) || !sha_match) {
                reason = "EDID_APPLY 回读摘要 (" + rb_sha + ") 与请求目标摘要 (" + want_sha + ") 不一致，已拒绝发布并暂停采集";
            } else if (!rb_bytes_ok || !bytes_match) {
                reason = "EDID_APPLY 回读字节长度 (" + std::to_string(rb_bytes) + " B) 与请求目标长度 (" +
                         std::to_string(req.expected_bytes) + " B) 不一致，已拒绝发布并暂停采集";
            } else if (!binding_consistent) {
                reason = "EDID_APPLY 返回的绑定元数据与回读摘要/长度冲突，已拒绝发布并暂停采集";
            } else if (req.require_first_boot_edid && !first_boot_bound) {
                reason = "强制首绑模式下拒绝非真实显示器 1:1 原始字节绑定";
            } else {
                reason = "EDID_APPLY 缺少完整硬件生效与回读凭证，已拒绝发布并暂停采集";
            }
            out.sanitized_reply_json =
                std::string("{\"ok\":false,\"readback_verified\":false,\"hardware_verified_active\":false,\"error\":\"") +
                edid_json_esc(reason) + "\"}";
        }
        if (reason.empty()) {
            reason = "EDID_APPLY 写入或回读校验失败";
        }

        if (verified_prev_a_restored) {
            restore_prev_a_state(reason);
            return out;
        }

        // 未通过目标核验且无法独立证明旧版 A 已恢复：绝不覆盖 active_rev_id 为冲突版本，强制暂停采集！
        out.job_ok = false;
        out.next_state.verified_this_boot = false;
        out.next_state.capture_allowed = false;
        clear_edid_live_readback(out.next_state);
        if (prev_a.valid) {
            out.next_state.active_rev_id = prev_a.rev_id;
        }
        if (rc == 4 || store_state == "corrupt_binding" || helper_gate == "corrupt_binding") {
            out.next_state.gate_state = "corrupt_binding";
        } else if (rc == 14 || store_state == "legacy_needs_migration" || helper_gate == "legacy_migration_required") {
            out.next_state.gate_state = "legacy_migration_required";
        } else {
            out.next_state.gate_state = "write_failed";
        }
        out.effective_error = reason;
        out.next_state.last_error = reason;
        return out;
    }

    // 3. EDID_PROVISION / ENSURE_BOOT：必须满足完整首绑 + 回读摘要 + 有效整型长度
    const bool prov_ok =
        (rc == 0 && ok_flag && readback_ok && hw_verified_active && first_boot_bound && binding_consistent &&
         !rev_id.empty() && is_valid_sha256_hex_str(rb_sha) && rb_bytes_ok);
    if (prov_ok) {
        out.job_ok = true;
        out.next_state.bound_on_disk = true;
        out.next_state.verified_this_boot = true;
        out.next_state.auto_rebind_paused = false;
        out.next_state.capture_allowed = true;
        out.next_state.active_rev_id = rev_id;
        out.next_state.readback_sha256 = rb_sha;
        out.next_state.readback_bytes = rb_bytes;
        out.next_state.readback_node = rb_node;
        out.next_state.gate_state = "provisioned";
        out.next_state.last_error.clear();
        return out;
    }

    out.job_ok = false;
    if (rc == 13 || paused_flag) {
        out.next_state.bound_on_disk = false;
        out.next_state.verified_this_boot = false;
        out.next_state.auto_rebind_paused = true;
        out.next_state.capture_allowed = !req.require_first_boot_edid;
        clear_edid_live_readback(out.next_state);
        out.next_state.gate_state = req.require_first_boot_edid ? "restored_waiting_manual_rebind" : "disabled";
        out.effective_error = msg_err;
        out.next_state.last_error = msg_err;
        return out;
    }
    if (rc == 4 || store_state == "corrupt_binding" || helper_gate == "corrupt_binding") {
        out.next_state.bound_on_disk = false;
        out.next_state.verified_this_boot = false;
        out.next_state.capture_allowed = false;
        clear_edid_live_readback(out.next_state);
        out.next_state.gate_state = "corrupt_binding";
        out.effective_error = msg_err.empty() ? "已确认绑定状态损坏，已暂停采集" : msg_err;
        out.next_state.last_error = out.effective_error;
        return out;
    }
    if (rc == 14 || store_state == "legacy_needs_migration" || helper_gate == "legacy_migration_required") {
        out.next_state.bound_on_disk = false;
        out.next_state.verified_this_boot = false;
        out.next_state.capture_allowed = false;
        clear_edid_live_readback(out.next_state);
        out.next_state.gate_state = "legacy_migration_required";
        out.effective_error = msg_err.empty() ? "检测到旧版 EDID 痕迹，请核对后显式绑定" : msg_err;
        out.next_state.last_error = out.effective_error;
        return out;
    }
    if (store_state == "bound_non_first_boot" || helper_gate == "deviated_not_first_boot_bound") {
        out.next_state.bound_on_disk = false;
        out.next_state.verified_this_boot = false;
        out.next_state.capture_allowed = !req.require_first_boot_edid;
        clear_edid_live_readback(out.next_state);
        out.next_state.gate_state = req.require_first_boot_edid ? "deviated_not_first_boot_bound" : "disabled";
        out.effective_error = msg_err.empty() ? "当前绑定非真实显示器 1:1 首绑" : msg_err;
        out.next_state.last_error = out.effective_error;
        return out;
    }
    if (verified_prev_a_restored) {
        restore_prev_a_state(msg_err.empty() ? "新操作失败，已独立验证恢复原绑定" : msg_err);
        return out;
    }

    out.next_state.verified_this_boot = false;
    out.next_state.capture_allowed = !req.require_first_boot_edid;
    clear_edid_live_readback(out.next_state);
    if (prev_a.valid) {
        out.next_state.active_rev_id = prev_a.rev_id;
    }
    out.next_state.gate_state = (rc == 10 && store_state == "blank") ? "waiting_hdmi_out_monitor" : "write_failed";
    if (rc == 0 && ok_flag) {
        out.effective_error = "首绑或开机校验返回缺少有效摘要/长度/回读凭证，已拒绝放行";
        out.sanitized_reply_json =
            std::string("{\"ok\":false,\"readback_verified\":false,\"hardware_verified_active\":false,\"error\":\"") +
            edid_json_esc(out.effective_error) + "\"}";
    } else {
        out.effective_error = msg_err.empty() ? out_json : msg_err;
    }
    out.next_state.last_error = out.effective_error;
    return out;
}

}  // namespace aiyolo::vision

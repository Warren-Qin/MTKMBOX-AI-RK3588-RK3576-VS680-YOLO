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

#include "aiyolo/vision/inference_backend.hpp"
#include "aiyolo/vision/json_lite.hpp"

#include <algorithm>
#include <array>
#include <cctype>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iomanip>
#include <sstream>
#include <string>
#include <vector>

namespace aiyolo::vision {

inline std::string to_lower_ascii_str(std::string s) {
    std::transform(s.begin(), s.end(), s.begin(), [](unsigned char c) {
        return static_cast<char>(std::tolower(c));
    });
    return s;
}

inline bool is_valid_sha256_hex_str(const std::string& s) {
    if (s.size() != 64U) return false;
    for (unsigned char c : s) {
        if (!std::isxdigit(c)) return false;
    }
    return true;
}

inline std::string sha256_bytes_hex_str(const std::uint8_t* data, std::size_t len) {
    static constexpr std::array<std::uint32_t, 64> kK = {
        0x428a2f98U, 0x71374491U, 0xb5c0fbcfU, 0xe9b5dba5U, 0x3956c25bU, 0x59f111f1U, 0x923f82a4U, 0xab1c5ed5U,
        0xd807aa98U, 0x12835b01U, 0x243185beU, 0x550c7dc3U, 0x72be5d74U, 0x80deb1feU, 0x9bdc06a7U, 0xc19bf174U,
        0xe49b69c1U, 0xefbe4786U, 0x0fc19dc6U, 0x240ca1ccU, 0x2de92c6fU, 0x4a7484aaU, 0x5cb0a9dcU, 0x76f988daU,
        0x983e5152U, 0xa831c66dU, 0xb00327c8U, 0xbf597fc7U, 0xc6e00bf3U, 0xd5a79147U, 0x06ca6351U, 0x14292967U,
        0x27b70a85U, 0x2e1b2138U, 0x4d2c6dfcU, 0x53380d13U, 0x650a7354U, 0x766a0abbU, 0x81c2c92eU, 0x92722c85U,
        0xa2bfe8a1U, 0xa81a664bU, 0xc24b8b70U, 0xc76c51a3U, 0xd192e819U, 0xd6990624U, 0xf40e3585U, 0x106aa070U,
        0x19a4c116U, 0x1e376c08U, 0x2748774cU, 0x34b0bcb5U, 0x391c0cb3U, 0x4ed8aa4aU, 0x5b9cca4fU, 0x682e6ff3U,
        0x748f82eeU, 0x78a5636fU, 0x84c87814U, 0x8cc70208U, 0x90befffaU, 0xa4506cebU, 0xbef9a3f7U, 0xc67178f2U};
    auto rotr = [](std::uint32_t x, unsigned n) { return (x >> n) | (x << (32U - n)); };
    std::array<std::uint32_t, 8> h = {
        0x6a09e667U, 0xbb67ae85U, 0x3c6ef372U, 0xa54ff53aU,
        0x510e527fU, 0x9b05688cU, 0x1f83d9abU, 0x5be0cd19U};
    auto compress = [&](const std::uint8_t block[64]) {
        std::array<std::uint32_t, 64> w{};
        for (std::size_t i = 0; i < 16; ++i) {
            w[i] = (static_cast<std::uint32_t>(block[i * 4]) << 24) |
                   (static_cast<std::uint32_t>(block[i * 4 + 1]) << 16) |
                   (static_cast<std::uint32_t>(block[i * 4 + 2]) << 8) |
                   static_cast<std::uint32_t>(block[i * 4 + 3]);
        }
        for (std::size_t i = 16; i < 64; ++i) {
            const std::uint32_t s0 = rotr(w[i - 15], 7) ^ rotr(w[i - 15], 18) ^ (w[i - 15] >> 3);
            const std::uint32_t s1 = rotr(w[i - 2], 17) ^ rotr(w[i - 2], 19) ^ (w[i - 2] >> 10);
            w[i] = w[i - 16] + s0 + w[i - 7] + s1;
        }
        std::uint32_t a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], hh = h[7];
        for (std::size_t i = 0; i < 64; ++i) {
            const std::uint32_t S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
            const std::uint32_t ch = (e & f) ^ ((~e) & g);
            const std::uint32_t temp1 = hh + S1 + ch + kK[i] + w[i];
            const std::uint32_t S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
            const std::uint32_t maj = (a & b) ^ (a & c) ^ (b & c);
            const std::uint32_t temp2 = S0 + maj;
            hh = g;
            g = f;
            f = e;
            e = d + temp1;
            d = c;
            c = b;
            b = a;
            a = temp1 + temp2;
        }
        h[0] += a; h[1] += b; h[2] += c; h[3] += d;
        h[4] += e; h[5] += f; h[6] += g; h[7] += hh;
    };
    std::array<std::uint8_t, 64> rem{};
    std::size_t rem_len = 0;
    const std::uint64_t total_bits = static_cast<std::uint64_t>(len) * 8ULL;
    std::size_t off = 0;
    while (off < len) {
        const std::size_t take = std::min<std::size_t>(64U - rem_len, len - off);
        std::memcpy(rem.data() + rem_len, data + off, take);
        rem_len += take;
        off += take;
        if (rem_len == 64U) {
            compress(rem.data());
            rem_len = 0;
        }
    }
    rem[rem_len++] = 0x80U;
    if (rem_len > 56U) {
        std::memset(rem.data() + rem_len, 0, 64U - rem_len);
        compress(rem.data());
        rem_len = 0;
    }
    std::memset(rem.data() + rem_len, 0, 56U - rem_len);
    for (int i = 0; i < 8; ++i) {
        rem[56U + static_cast<std::size_t>(i)] = static_cast<std::uint8_t>((total_bits >> ((7 - i) * 8)) & 0xFFU);
    }
    compress(rem.data());
    std::ostringstream hex;
    hex << std::hex << std::setfill('0');
    for (std::uint32_t v : h) {
        hex << std::setw(8) << v;
    }
    return hex.str();
}

inline std::string sha256_file_hex_str(const std::string& path, std::string& err) {
    static constexpr std::array<std::uint32_t, 64> kK = {
        0x428a2f98U, 0x71374491U, 0xb5c0fbcfU, 0xe9b5dba5U, 0x3956c25bU, 0x59f111f1U, 0x923f82a4U, 0xab1c5ed5U,
        0xd807aa98U, 0x12835b01U, 0x243185beU, 0x550c7dc3U, 0x72be5d74U, 0x80deb1feU, 0x9bdc06a7U, 0xc19bf174U,
        0xe49b69c1U, 0xefbe4786U, 0x0fc19dc6U, 0x240ca1ccU, 0x2de92c6fU, 0x4a7484aaU, 0x5cb0a9dcU, 0x76f988daU,
        0x983e5152U, 0xa831c66dU, 0xb00327c8U, 0xbf597fc7U, 0xc6e00bf3U, 0xd5a79147U, 0x06ca6351U, 0x14292967U,
        0x27b70a85U, 0x2e1b2138U, 0x4d2c6dfcU, 0x53380d13U, 0x650a7354U, 0x766a0abbU, 0x81c2c92eU, 0x92722c85U,
        0xa2bfe8a1U, 0xa81a664bU, 0xc24b8b70U, 0xc76c51a3U, 0xd192e819U, 0xd6990624U, 0xf40e3585U, 0x106aa070U,
        0x19a4c116U, 0x1e376c08U, 0x2748774cU, 0x34b0bcb5U, 0x391c0cb3U, 0x4ed8aa4aU, 0x5b9cca4fU, 0x682e6ff3U,
        0x748f82eeU, 0x78a5636fU, 0x84c87814U, 0x8cc70208U, 0x90befffaU, 0xa4506cebU, 0xbef9a3f7U, 0xc67178f2U};
    auto rotr = [](std::uint32_t x, unsigned n) { return (x >> n) | (x << (32U - n)); };
    std::ifstream ifs(path, std::ios::binary);
    if (!ifs.is_open()) {
        err = "cannot open file for sha256: " + path;
        return {};
    }
    std::array<std::uint32_t, 8> h = {
        0x6a09e667U, 0xbb67ae85U, 0x3c6ef372U, 0xa54ff53aU,
        0x510e527fU, 0x9b05688cU, 0x1f83d9abU, 0x5be0cd19U};
    auto compress = [&](const std::uint8_t block[64]) {
        std::array<std::uint32_t, 64> w{};
        for (std::size_t i = 0; i < 16; ++i) {
            w[i] = (static_cast<std::uint32_t>(block[i * 4]) << 24) |
                   (static_cast<std::uint32_t>(block[i * 4 + 1]) << 16) |
                   (static_cast<std::uint32_t>(block[i * 4 + 2]) << 8) |
                   static_cast<std::uint32_t>(block[i * 4 + 3]);
        }
        for (std::size_t i = 16; i < 64; ++i) {
            const std::uint32_t s0 = rotr(w[i - 15], 7) ^ rotr(w[i - 15], 18) ^ (w[i - 15] >> 3);
            const std::uint32_t s1 = rotr(w[i - 2], 17) ^ rotr(w[i - 2], 19) ^ (w[i - 2] >> 10);
            w[i] = w[i - 16] + s0 + w[i - 7] + s1;
        }
        std::uint32_t a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], hh = h[7];
        for (std::size_t i = 0; i < 64; ++i) {
            const std::uint32_t S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
            const std::uint32_t ch = (e & f) ^ ((~e) & g);
            const std::uint32_t temp1 = hh + S1 + ch + kK[i] + w[i];
            const std::uint32_t S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
            const std::uint32_t maj = (a & b) ^ (a & c) ^ (b & c);
            const std::uint32_t temp2 = S0 + maj;
            hh = g;
            g = f;
            f = e;
            e = d + temp1;
            d = c;
            c = b;
            b = a;
            a = temp1 + temp2;
        }
        h[0] += a; h[1] += b; h[2] += c; h[3] += d;
        h[4] += e; h[5] += f; h[6] += g; h[7] += hh;
    };
    std::array<std::uint8_t, 64> rem{};
    std::size_t rem_len = 0;
    std::uint64_t total_bits = 0;
    std::array<char, 8192> buf{};
    while (ifs.good()) {
        ifs.read(buf.data(), static_cast<std::streamsize>(buf.size()));
        const std::size_t got = static_cast<std::size_t>(ifs.gcount());
        if (got == 0) break;
        total_bits += static_cast<std::uint64_t>(got) * 8ULL;
        std::size_t off = 0;
        while (off < got) {
            const std::size_t take = std::min<std::size_t>(64U - rem_len, got - off);
            std::memcpy(rem.data() + rem_len, buf.data() + off, take);
            rem_len += take;
            off += take;
            if (rem_len == 64U) {
                compress(rem.data());
                rem_len = 0;
            }
        }
    }
    rem[rem_len++] = 0x80U;
    if (rem_len > 56U) {
        std::memset(rem.data() + rem_len, 0, 64U - rem_len);
        compress(rem.data());
        rem_len = 0;
    }
    std::memset(rem.data() + rem_len, 0, 56U - rem_len);
    for (int i = 0; i < 8; ++i) {
        rem[56U + static_cast<std::size_t>(i)] = static_cast<std::uint8_t>((total_bits >> ((7 - i) * 8)) & 0xFFU);
    }
    compress(rem.data());
    std::ostringstream hex;
    hex << std::hex << std::setfill('0');
    for (std::uint32_t v : h) {
        hex << std::setw(8) << v;
    }
    return hex.str();
}

// F06: 与 Go (CanonicalManifestSHA256) / Python 严格一致的规范推理清单摘要：
// 同时覆盖 ID、权重 SHA256、目标平台、架构、输入宽高/通道/色序/数据类型、输出布局、解码器、类别表与锚框，
// 确保同一权重改类别、色序或解码参数必定产生独立版本，试跑、提交、热重载、重启与回退永远指向同一份不可变清单！
inline std::string compute_canonical_manifest_sha256(const JsonValue& root) {
    const std::string id = root.get_string("id", "");
    const std::string sha = to_lower_ascii_str(root.get_string("sha256", ""));
    const std::string plat = root.get_string("target_platform", "rk3588");
    const std::string arch = root.get_string("arch", "yolov8");
    int in_w = 640;
    int in_h = 640;
    int in_c = 3;
    std::string color_order = "RGB";
    std::string dtype = "uint8";
    if (const auto* inp = root.get("input"); inp && inp->is_object()) {
        in_w = inp->get_int("width", 640);
        in_h = inp->get_int("height", 640);
        in_c = inp->get_int("channels", 3);
        color_order = inp->get_string("color_order", "RGB");
        dtype = inp->get_string("dtype", "uint8");
    }
    const std::string layout = root.get_string("output_layout", "yolov8_dfl_3branch");
    const std::string decoder = root.get_string("decoder_version", "yolov8_dfl_v1");

    std::ostringstream oss;
    oss << "id=" << id << "\n"
        << "sha256=" << sha << "\n"
        << "target_platform=" << plat << "\n"
        << "arch=" << arch << "\n"
        << "input=" << in_w << "x" << in_h << "x" << in_c << ":" << color_order << ":" << dtype << "\n"
        << "output_layout=" << layout << "\n"
        << "decoder_version=" << decoder << "\n"
        << "classes=";
    if (const auto* cls = root.get("classes"); cls && cls->is_array()) {
        bool first = true;
        for (const auto& item : cls->arr_val) {
            if (!item.is_string()) continue;
            if (!first) oss.put('\x1f');
            oss << item.str_val;
            first = false;
        }
    }
    oss << "\nanchors=";
    if (const auto* ancs = root.get("anchors"); ancs && ancs->is_array()) {
        bool first_grp = true;
        for (const auto& grp : ancs->arr_val) {
            if (!grp.is_array()) continue;
            if (!first_grp) oss.put(';');
            bool first_v = true;
            for (const auto& v : grp.arr_val) {
                if (!v.is_number()) continue;
                if (!first_v) oss.put(',');
                oss << std::llround(v.num_val * 1000.0);
                first_v = false;
            }
            first_grp = false;
        }
    }
    oss << "\n";
    const std::string payload = oss.str();
    return sha256_bytes_hex_str(reinterpret_cast<const std::uint8_t*>(payload.data()), payload.size());
}

// T03/F05/F06/R05:
// 1. 启动/热重载 (for_switch_candidate=false)：按配置中的完整版本 (expected_manifest_sha256 / expected_sha256)
//    优先精确定位不可变 revisions/<manifest_sha256>/manifest.json，确保即使提交在写清单/索引/配置之间中断，
//    重启永远恢复最后一次完整提交的版本，绝不读入未切换候选！
// 2. SWITCH_MODEL (for_switch_candidate=true)：按 (expected_sha256, expected_manifest_sha256) 精确定位
//    不可变 candidates/<manifest_sha256>/manifest.json（或 revisions/<manifest_sha256>/manifest.json），
//    确保同权重改类别/色序/解码参数时 Go 与 C++ 永远读取同一份清单。
inline bool load_verified_model_spec(
    const std::string& models_dir,
    const std::string& model_id,
    const std::string& expected_sha256,
    const std::string& expected_manifest_sha256,
    bool for_switch_candidate,
    NpuCoreMode core_mode,
    bool native_int8_postprocess,
    ModelSpec& spec,
    std::string& err) {
    namespace fs = std::filesystem;
    if (model_id.empty()) {
        err = "active_model_id is empty";
        return false;
    }
    if (model_id.find('/') != std::string::npos || model_id.find('\\') != std::string::npos ||
        model_id.find("..") != std::string::npos) {
        err = "invalid model_id path token";
        return false;
    }

    const std::string want_sha = to_lower_ascii_str(expected_sha256);
    if (!want_sha.empty() && !is_valid_sha256_hex_str(want_sha)) {
        err = "invalid expected sha256 format";
        return false;
    }
    const std::string want_msha = to_lower_ascii_str(expected_manifest_sha256);
    if (!want_msha.empty() && !is_valid_sha256_hex_str(want_msha)) {
        err = "invalid expected manifest_sha256 format";
        return false;
    }

    const fs::path mdir = fs::path(models_dir) / model_id;
    std::error_code ec;

    auto file_matches = [&](const fs::path& p) -> bool {
        if (!fs::is_regular_file(p, ec)) return false;
        JsonValue probe;
        std::string perr;
        if (!parse_json_file(p.string(), probe, perr) || !probe.is_object()) return false;
        if (probe.get_string("id", "") != model_id) return false;
        const std::string psha = to_lower_ascii_str(probe.get_string("sha256", ""));
        if (!want_sha.empty() && psha != want_sha) return false;
        if (!want_msha.empty() && compute_canonical_manifest_sha256(probe) != want_msha) return false;
        return true;
    };

    auto scan_subdir_for_match = [&](const fs::path& base_dir) -> fs::path {
        if (!fs::is_directory(base_dir, ec)) return {};
        std::vector<fs::path> entries;
        for (const auto& ent : fs::directory_iterator(base_dir, ec)) {
            if (ent.is_directory(ec)) {
                entries.push_back(ent.path() / "manifest.json");
            }
        }
        std::sort(entries.begin(), entries.end());
        fs::path found;
        int match_cnt = 0;
        for (const auto& mf : entries) {
            if (file_matches(mf)) {
                found = mf;
                ++match_cnt;
            }
        }
        // 若未指定 manifest_sha256 但同一权重下存在多份不同元数据的清单，必须拒绝歧义！
        if (want_msha.empty() && match_cnt > 1) {
            return {};
        }
        return found;
    };

    fs::path chosen_manifest;
    if (for_switch_candidate) {
        if (!want_msha.empty()) {
            const fs::path by_cand_m = mdir / "candidates" / want_msha / "manifest.json";
            const fs::path by_rev_m = mdir / "revisions" / want_msha / "manifest.json";
            if (file_matches(by_cand_m)) {
                chosen_manifest = by_cand_m;
            } else if (file_matches(by_rev_m)) {
                chosen_manifest = by_rev_m;
            } else if (file_matches(mdir / "candidate_manifest.json")) {
                chosen_manifest = mdir / "candidate_manifest.json";
            } else if (file_matches(mdir / "confirmed_manifest.json")) {
                chosen_manifest = mdir / "confirmed_manifest.json";
            } else if (file_matches(mdir / "manifest.json")) {
                chosen_manifest = mdir / "manifest.json";
            } else {
                err = "no model manifest found matching requested manifest_sha256 (" + want_msha + ")";
                return false;
            }
        } else {
            if (want_sha.size() >= 12U) {
                const fs::path ver_cand = mdir / "candidates" / want_sha.substr(0, 12) / "manifest.json";
                if (file_matches(ver_cand)) {
                    chosen_manifest = ver_cand;
                }
            }
            if (chosen_manifest.empty()) {
                chosen_manifest = scan_subdir_for_match(mdir / "candidates");
            }
            if (chosen_manifest.empty() && file_matches(mdir / "candidate_manifest.json")) {
                chosen_manifest = mdir / "candidate_manifest.json";
            }
            if (chosen_manifest.empty()) {
                chosen_manifest = scan_subdir_for_match(mdir / "revisions");
            }
            if (chosen_manifest.empty() && file_matches(mdir / "confirmed_manifest.json")) {
                chosen_manifest = mdir / "confirmed_manifest.json";
            }
            if (chosen_manifest.empty()) {
                chosen_manifest = mdir / "manifest.json";
            }
        }
    } else {
        // F05: 启动与 RELOAD_CONFIG 永远以配置中最后一次完整提交的版本为准，严禁误读未切换候选！
        if (!want_msha.empty()) {
            const fs::path by_rev_m = mdir / "revisions" / want_msha / "manifest.json";
            if (file_matches(by_rev_m)) {
                chosen_manifest = by_rev_m;
            } else if (file_matches(mdir / "confirmed_manifest.json")) {
                chosen_manifest = mdir / "confirmed_manifest.json";
            } else if (file_matches(mdir / "manifest.json")) {
                chosen_manifest = mdir / "manifest.json";
            } else {
                err = "no confirmed model revision found matching config manifest_sha256 (" + want_msha + ")";
                return false;
            }
        } else if (!want_sha.empty()) {
            if (file_matches(mdir / "confirmed_manifest.json")) {
                chosen_manifest = mdir / "confirmed_manifest.json";
            } else {
                chosen_manifest = scan_subdir_for_match(mdir / "revisions");
                if (chosen_manifest.empty() && file_matches(mdir / "manifest.json")) {
                    chosen_manifest = mdir / "manifest.json";
                }
            }
            if (chosen_manifest.empty()) {
                // 走回退报错路径让调用方得到明确摘要不匹配信息
                const fs::path conf = mdir / "confirmed_manifest.json";
                chosen_manifest = fs::is_regular_file(conf, ec) ? conf : (mdir / "manifest.json");
            }
        } else {
            const fs::path conf = mdir / "confirmed_manifest.json";
            if (fs::is_regular_file(conf, ec)) {
                chosen_manifest = conf;
            } else {
                chosen_manifest = mdir / "manifest.json";
            }
        }
    }

    JsonValue root;
    if (!parse_json_file(chosen_manifest.string(), root, err) || !root.is_object()) {
        if (err.empty()) err = "failed to parse model manifest: " + chosen_manifest.string();
        return false;
    }

    spec.id = root.get_string("id", "");
    if (spec.id != model_id) {
        err = "manifest id (" + spec.id + ") does not match requested id (" + model_id + ")";
        return false;
    }
    const std::string rel_model = root.get_string("model_file", "");
    if (rel_model.empty()) {
        err = "manifest missing model_file";
        return false;
    }
    spec.model_path = (mdir / fs::path(rel_model).filename()).string();
    if (!fs::is_regular_file(spec.model_path, ec)) {
        err = "RKNN weights file missing on disk: " + spec.model_path;
        return false;
    }
    const std::string manifest_sha = to_lower_ascii_str(root.get_string("sha256", ""));
    if (!is_valid_sha256_hex_str(manifest_sha)) {
        err = "manifest missing valid 64-char sha256";
        return false;
    }
    if (!want_sha.empty() && manifest_sha != want_sha) {
        err = "manifest sha256 (" + manifest_sha + ") mismatch with expected sha256 (" + want_sha + ")";
        return false;
    }
    const std::string computed_msha = compute_canonical_manifest_sha256(root);
    if (!want_msha.empty() && computed_msha != want_msha) {
        err = "canonical manifest_sha256 (" + computed_msha + ") mismatch with expected (" + want_msha + ")";
        return false;
    }

    std::string hash_err;
    const std::string disk_sha = sha256_file_hex_str(spec.model_path, hash_err);
    if (disk_sha.empty()) {
        err = hash_err;
        return false;
    }
    if (disk_sha != manifest_sha) {
        err = "RKNN weights file sha256 (" + disk_sha + ") mismatch with manifest (" + manifest_sha + ")";
        return false;
    }
    if (!want_sha.empty() && disk_sha != want_sha) {
        err = "RKNN weights file sha256 (" + disk_sha + ") mismatch with expected (" + want_sha + ")";
        return false;
    }

    spec.sha256 = disk_sha;
    spec.manifest_sha256 = computed_msha;
    spec.output_layout = root.get_string("output_layout", "yolov8_dfl_3branch");
    spec.decoder_version = root.get_string("decoder_version", "yolov8_dfl_v1");
    spec.npu_core_mode = core_mode;
    spec.native_int8_postprocess = native_int8_postprocess;
    if (const auto* inp = root.get("input"); inp && inp->is_object()) {
        spec.input_width = inp->get_int("width", 640);
        spec.input_height = inp->get_int("height", 640);
        spec.color_order = inp->get_string("color_order", "RGB");
    }
    spec.classes.clear();
    if (const auto* cls = root.get("classes"); cls && cls->is_array()) {
        for (const auto& item : cls->arr_val) {
            if (item.is_string()) spec.classes.push_back(item.str_val);
        }
    }
    spec.anchors.clear();
    if (const auto* ancs = root.get("anchors"); ancs && ancs->is_array()) {
        for (const auto& grp : ancs->arr_val) {
            if (!grp.is_array()) continue;
            std::vector<float> row;
            for (const auto& v : grp.arr_val) {
                if (v.is_number()) row.push_back(static_cast<float>(v.num_val));
            }
            if (!row.empty()) spec.anchors.push_back(std::move(row));
        }
    }
    return true;
}

// 兼容旧 8 参重载（不指定 manifest_sha256 时委托至主实现）
inline bool load_verified_model_spec(
    const std::string& models_dir,
    const std::string& model_id,
    const std::string& expected_sha256,
    bool for_switch_candidate,
    NpuCoreMode core_mode,
    bool native_int8_postprocess,
    ModelSpec& spec,
    std::string& err) {
    return load_verified_model_spec(
        models_dir,
        model_id,
        expected_sha256,
        "",
        for_switch_candidate,
        core_mode,
        native_int8_postprocess,
        spec,
        err);
}

}  // namespace aiyolo::vision

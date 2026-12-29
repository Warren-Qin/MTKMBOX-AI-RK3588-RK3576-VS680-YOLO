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

#include "aiyolo/vision/hdmi_loopout.hpp"
#include "aiyolo/vision/inference_pool.hpp"

#include <algorithm>
#include <chrono>
#include <cmath>
#include <limits>

namespace aiyolo::vision {

std::optional<std::size_t> choose_loopout_mode(const DvTimingsInfo& input,
                                               std::span<const LoopoutMode> modes) {
    if (!input.locked || input.interlaced || input.width <= 0 || input.height <= 0 ||
        !std::isfinite(input.fps) || input.fps <= 0) return {};
    std::optional<std::size_t> best;
    double delta = std::numeric_limits<double>::infinity();
    for (std::size_t i = 0; i < modes.size(); ++i) {
        const auto& m = modes[i];
        if (!m.progressive || m.width != input.width || m.height != input.height ||
            !std::isfinite(m.hz) || m.hz <= 0) continue;
        const double gap = std::abs(m.hz - input.fps);
        if (!best || gap < delta || (gap == delta && m.preferred && !modes[*best].preferred)) {
            best = i;
            delta = gap;
        }
    }
    return best;
}

std::optional<LoopoutLayout> loopout_layout(PixelFormat format, int width, int height, int stride) {
    if (width <= 0 || height <= 0 || stride < width) return {};
    const std::uint64_t pitch = stride;
    const std::uint64_t y = pitch * height;
    std::uint64_t uv_pitch = 0, uv_rows = 0;
    switch (format) {
        case PixelFormat::BGR3:
        case PixelFormat::RGB3:
            if (stride / 3 < width) return {};
            break;
        case PixelFormat::YUYV:
            if ((width & 1) || stride / 2 < width) return {};
            break;
        case PixelFormat::NV12:
            if ((width | height) & 1) return {};
            uv_pitch = pitch;
            uv_rows = height / 2;
            break;
        case PixelFormat::NV16:
            if (width & 1) return {};
            uv_pitch = pitch;
            uv_rows = height;
            break;
        case PixelFormat::NV24:
            uv_pitch = 2 * pitch;
            uv_rows = height;
            break;
        default: return {};
    }
    const auto bytes = y + uv_rows * uv_pitch;
    // bytesused, plane offsets and pitches in V4L2/DRM are 32-bit.
    if (bytes > UINT32_MAX) return {};
    return LoopoutLayout{static_cast<std::uint32_t>(pitch), static_cast<std::uint32_t>(uv_pitch),
                         static_cast<std::uint32_t>(uv_pitch ? y : 0), static_cast<std::size_t>(bytes)};
}

namespace {
struct Matrix { int y, y_offset, rv, gu, gv, bu; };
Matrix display_coefficients(const VideoFrame& f) {
    // 8-bit SDR Y'CbCr -> RGB, coefficients scaled by 256.
    if (f.display_full_range) {
        if (f.display_matrix == YuvMatrix::Bt709) return {256, 0, 403, 48, 120, 475};
        if (f.display_matrix == YuvMatrix::Bt2020) return {256, 0, 377, 42, 146, 482};
        return {256, 0, 359, 88, 183, 454};
    }
    if (f.display_matrix == YuvMatrix::Bt709) return {298, 16, 459, 55, 136, 541};
    if (f.display_matrix == YuvMatrix::Bt2020) return {298, 16, 430, 48, 167, 548};
    return {298, 16, 409, 100, 208, 516};
}
}  // namespace

bool loopout_copy_xrgb(const VideoFrame& frame, std::span<std::uint8_t> dst, std::size_t pitch) {
    const auto layout = loopout_layout(frame.format, frame.width, frame.height, frame.bytes_per_line);
    const auto src = frame.cpu_pixels();
    if (!frame.contiguous || !layout || src.size() < layout->bytes ||
        pitch / 4 < static_cast<std::size_t>(frame.width) ||
        dst.size() / pitch < static_cast<std::size_t>(frame.height)) return false;
    const auto k = display_coefficients(frame);
    for (int y = 0; y < frame.height; ++y) {
        auto* d = dst.data() + pitch * y;
        const auto* s = src.data() + static_cast<std::size_t>(frame.bytes_per_line) * y;
        if (frame.format == PixelFormat::BGR3 || frame.format == PixelFormat::RGB3) {
            const bool bgr = frame.format == PixelFormat::BGR3;
            for (int x = 0; x < frame.width; ++x, d += 4, s += 3) {
                d[0] = s[bgr ? 0 : 2];
                d[1] = s[1];
                d[2] = s[bgr ? 2 : 0];
                d[3] = 255;
            }
        } else {
            const std::size_t cy = frame.format == PixelFormat::NV12 ? y / 2 : y;
            const auto* uv = src.data() + layout->uv_offset + cy * layout->uv_pitch;
            const auto sat = [](int n) { return static_cast<std::uint8_t>(std::clamp(n >> 8, 0, 255)); };
            for (std::size_t x = 0; x < static_cast<std::size_t>(frame.width); ++x, d += 4) {
                int luma, u, v;
                if (frame.format == PixelFormat::YUYV) {
                    const auto* pair = s + (x / 2) * 4;
                    luma = s[x * 2]; u = pair[1] - 128; v = pair[3] - 128;
                } else {
                    const auto pos = frame.format == PixelFormat::NV24 ? x * 2 : (x / 2) * 2;
                    luma = s[x]; u = uv[pos] - 128; v = uv[pos + 1] - 128;
                }
                const int base = k.y * (luma - k.y_offset) + 128;
                d[0] = sat(base + k.bu * u);
                d[1] = sat(base - k.gu * u - k.gv * v);
                d[2] = sat(base + k.rv * v);
                d[3] = 255;
            }
        }
    }
    return true;
}

std::uint32_t loopout_buffer_count(int workers, bool strict_reorder) {
    // Strict delivery can retain the entire result window behind one late
    // worker. Count it separately so the next capture never needs that worker.
    const auto reorder = strict_reorder && workers > 1 ? InferencePoolConfig{}.max_reorder_buffer : 0;
    return static_cast<std::uint32_t>(std::clamp(workers, 1, 3) + 6 + reorder);
}

#ifndef AIYOLO_WITH_HDMI_LOOPOUT
std::unique_ptr<LoopoutSink> make_kms_loopout_sink() { return nullptr; }
#endif

HdmiLoopout::HdmiLoopout(std::unique_ptr<LoopoutSink> sink) : sink_(std::move(sink)) {
    status_.supported = supported();
}

HdmiLoopout::~HdmiLoopout() { stop_stream(); }

void HdmiLoopout::configure(bool enabled) {
    if (enabled == status().enabled) return;
    stop_stream();
    std::lock_guard lk(mu_);
    status_ = {};
    status_.enabled = enabled;
    status_.supported = supported();
    if (enabled) {
        status_.state = supported() ? "waiting_input" : "unsupported";
        if (!supported()) status_.last_error = "视觉服务未编入 Linux DRM/KMS 环出支持";
    }
}

void HdmiLoopout::start_stream(const LoopoutStream& stream, bool buffers_ready) {
    stop_stream();
    std::lock_guard lk(mu_);
    if (!status_.enabled || !supported()) return;
    status_.displayed_frames = status_.dropped_frames = 0;
    if (!buffers_ready || stream.input.interlaced || stream.verified_edid_sha256.empty()) {
        status_.state = "error";
        status_.last_error = !buffers_ready ? "驱动缓冲不足，已保留原采集"
            : (stream.input.interlaced ? "环出仅支持逐行输入" : "请先完成显示器 EDID 绑定与回读核验");
        return;
    }
    status_.state = "starting";
    stopping_ = false;
    try {
        worker_ = std::thread(&HdmiLoopout::run, this, stream);
    } catch (const std::exception&) {
        stopping_ = true;
        status_.state = "error";
        status_.last_error = "无法创建环出线程，采集继续运行";
    }
}

void HdmiLoopout::submit(VideoFrame& frame) {
    if (!worker_.joinable()) return;
    // Move any CPU-only payload once. In particular, never deep-copy an entire
    // 4K frame into the mailbox, nor copy the materialize_cpu closure.
    if (!frame.data.empty()) {
        frame.shared_pixels = std::make_shared<const std::vector<std::uint8_t>>(std::move(frame.data));
    }
    VideoFrame next;
    next.width = frame.width;
    next.height = frame.height;
    next.format = frame.format;
    next.bytes_per_line = frame.bytes_per_line;
    next.frame_id = frame.frame_id;
    next.signal_generation = frame.signal_generation;
    next.contiguous = frame.contiguous;
    next.display_matrix = frame.display_matrix;
    next.display_full_range = frame.display_full_range;
    next.simulated = frame.simulated;
    next.shared_pixels = frame.shared_pixels;
    next.mapped_plane = frame.mapped_plane;
    next.mapped_bytes = frame.mapped_bytes;
    next.has_dmabuf_lease = frame.has_dmabuf_lease;
    next.buffer_lease = frame.buffer_lease;
    next.dmabuf_fd = frame.dmabuf_fd;
    std::optional<VideoFrame> retired;
    {
        std::lock_guard lk(mu_);
        if (stopping_) return;
        if (newest_) ++status_.dropped_frames;
        retired.swap(newest_);
        newest_.emplace(std::move(next));
    }
    cv_.notify_one();
}

void HdmiLoopout::stop_stream() {
    std::optional<VideoFrame> retired;
    {
        std::lock_guard lk(mu_);
        stopping_ = true;
        retired.swap(newest_);
    }
    cv_.notify_one();
    if (worker_.joinable()) worker_.join();
    std::lock_guard lk(mu_);
    if (status_.enabled && supported()) {
        static_cast<LoopoutResult&>(status_) = {};
        status_.state = "waiting_input";
        status_.fps = 0;
    }
}

LoopoutStatus HdmiLoopout::status() const {
    std::lock_guard lk(mu_);
    return status_;
}

void HdmiLoopout::run(const LoopoutStream& stream) {
    using namespace std::chrono_literals;
    using Clock = std::chrono::steady_clock;
    auto next_try = Clock::time_point{};
    auto window_start = Clock::now();
    unsigned samples = 0;
    for (;;) {
        std::optional<VideoFrame> input;
        {
            std::unique_lock lk(mu_);
            cv_.wait_for(lk, 500ms, [this] { return stopping_ || newest_.has_value(); });
            if (stopping_) break;
            input.swap(newest_);
            if (input && Clock::now() < next_try) {
                ++status_.dropped_frames;
                continue;
            }
        }
        LoopoutResult result;
        if (!input) {
            result.state = "waiting_input";
        } else if (input->signal_generation != stream.generation || input->simulated ||
                   input->width != stream.input.width || input->height != stream.input.height) {
            result.state = "error";
            result.last_error = "等待当前输入时序的真实采集帧";
        } else {
            try {
                result = sink_->present(*input, stream);
            } catch (const std::exception&) {
                result.state = "error";
                result.last_error = "显示设备初始化或输出失败，正在重试";
            }
        }
        const bool displayed = result.state == "active";
        // Includes timeout: disable/restore the CRTC BEFORE releasing the frame
        // whose flip may still be outstanding. Never reuse the previous session.
        if (!displayed) sink_->close();
        const auto now = Clock::now();
        std::lock_guard lk(mu_);
        static_cast<LoopoutResult&>(status_) = std::move(result);
        if (!displayed) {
            if (input) ++status_.dropped_frames;
            status_.fps = 0;
            samples = 0;
            next_try = input ? now + 750ms : Clock::time_point{};
        } else {
            ++status_.displayed_frames;
            if (!samples++) window_start = now;
            if (now - window_start >= 500ms) {
                status_.fps = (samples - 1) / std::chrono::duration<double>(now - window_start).count();
                samples = 1;
                window_start = now;
            }
        }
    }
    sink_->close();
}

}  // namespace aiyolo::vision

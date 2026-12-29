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

#include "aiyolo/vision/capture_backend.hpp"

#include <condition_variable>
#include <span>
#include <thread>

namespace aiyolo::vision {

struct LoopoutMode {
    int width = 0, height = 0;
    double hz = 0;
    bool preferred = false;
    bool progressive = true;
};

// Only transmit modes advertised by the connected sink. Never infer a mode
// from ROI, model dimensions, preview FPS or integer-rounded refresh rates.
std::optional<std::size_t> choose_loopout_mode(const DvTimingsInfo& input,
                                               std::span<const LoopoutMode> modes);

struct LoopoutLayout {
    std::uint32_t pitch = 0;
    std::uint32_t uv_pitch = 0;
    std::uint32_t uv_offset = 0;
    std::size_t bytes = 0;
};
std::optional<LoopoutLayout> loopout_layout(PixelFormat format, int width, int height, int stride);
bool loopout_copy_xrgb(const VideoFrame& frame, std::span<std::uint8_t> dst, std::size_t pitch);

// In addition to the inference workers and the pending inference frame, reserve
// scanout + pending flip + newest input, leaving two buffers for HDMI RX.
std::uint32_t loopout_buffer_count(int workers, bool strict_reorder = false);

struct LoopoutStream {
    DvTimingsInfo input;
    std::uint64_t generation = 0;
    std::string verified_edid_sha256;
    bool use_rga = true;
};

struct LoopoutResult {
    std::string state = "off";
    std::string connector;
    std::string mode;
    std::string path;
    std::string last_error;
};

struct LoopoutStatus : LoopoutResult {
    bool enabled = false;
    bool supported = false;
    double fps = 0;
    std::uint64_t displayed_frames = 0;
    std::uint64_t dropped_frames = 0;
};

class LoopoutSink {
public:
    virtual ~LoopoutSink() = default;
    // Called only on the display worker. Success means a completed modeset or
    // page-flip event. Keep the scanned-out lease until replacement or close().
    virtual LoopoutResult present(const VideoFrame&, const LoopoutStream&) = 0;
    virtual void close() noexcept = 0;
};
std::unique_ptr<LoopoutSink> make_kms_loopout_sink();

// One producer (capture thread), one consumer (KMS), any number of status
// readers. No ioctl, wait for vblank, or pixel conversion under the queue lock.
class HdmiLoopout {
public:
    explicit HdmiLoopout(std::unique_ptr<LoopoutSink> sink = make_kms_loopout_sink());
    ~HdmiLoopout();
    bool supported() const { return sink_ != nullptr; }
    void configure(bool enabled);
    void start_stream(const LoopoutStream& stream, bool buffers_ready);
    void submit(VideoFrame& frame);
    void stop_stream();
    LoopoutStatus status() const;
private:
    void run(const LoopoutStream& stream);
    std::unique_ptr<LoopoutSink> sink_;
    std::thread worker_;
    mutable std::mutex mu_;
    std::condition_variable cv_;
    std::optional<VideoFrame> newest_;
    bool stopping_ = true;
    LoopoutStatus status_;
};

}  // namespace aiyolo::vision

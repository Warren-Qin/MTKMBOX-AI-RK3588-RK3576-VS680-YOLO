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
#include "aiyolo/vision/preprocess.hpp"

#include <array>
#include <cassert>
#include <chrono>
#include <cmath>
#include <iostream>
#include <limits>

using namespace aiyolo::vision;
using namespace std::chrono_literals;
namespace {

VideoFrame frame(std::uint64_t id, PixelFormat format = PixelFormat::BGR3) {
    VideoFrame f;
    f.width = 4; f.height = 2;
    f.frame_id = id;
    f.signal_generation = 7;
    f.format = format;
    f.bytes_per_line = format == PixelFormat::BGR3 || format == PixelFormat::RGB3 ? 16 : 8;
    const auto layout = loopout_layout(f.format, f.width, f.height, f.bytes_per_line);
    assert(layout);
    f.data.resize(layout->bytes);
    for (std::size_t n = 0; n < f.data.size(); ++n) f.data[n] = static_cast<std::uint8_t>(7 * n + id);
    return f;
}

void test_modes_and_pixels() {
    DvTimingsInfo timing{true, 1920, 1080, 120.0};
    std::array<LoopoutMode, 6> modes{{
        {1920, 1080, 60, true}, {1920, 1080, 59.94}, {3840, 2160, 120},
        {1920, 1080, 120, false, false}, {1920, 1080, 119.88}, {1920, 1080, 165}}};
    assert(choose_loopout_mode(timing, modes) == 4);
    timing.fps = 59.94;
    assert(choose_loopout_mode(timing, modes) == 1);
    timing.fps = 165;
    assert(choose_loopout_mode(timing, modes) == 5);
    timing.fps = std::numeric_limits<double>::quiet_NaN();
    assert(!choose_loopout_mode(timing, modes));
    timing.fps = 60;
    timing.interlaced = true;
    assert(!choose_loopout_mode(timing, modes));
    timing.interlaced = false;
    timing.width = 320;
    assert(!choose_loopout_mode(timing, modes));
    assert(loopout_buffer_count(1) == 7 && loopout_buffer_count(3) == 9);
    assert(loopout_buffer_count(1, true) == 7 && loopout_buffer_count(2, true) == 14);
    assert(loopout_buffer_count(3, true) == 15);
    assert(!loopout_layout(PixelFormat::NV12, 3, 8, 16));
    assert(!loopout_layout(PixelFormat::NV12, 8, 3, 16));
    assert(!loopout_layout(PixelFormat::BGR3, 3840, 2160, 11519));
    assert(!loopout_layout(PixelFormat::NV24, 1920, 1080, INT32_MAX));
    assert(!loopout_layout(PixelFormat::Unknown, 4, 2, 16));
    const auto yuv = loopout_layout(PixelFormat::NV24, 1920, 1080, 2048);
    assert(yuv && yuv->bytes == 2048U * 1080U * 3U && yuv->uv_pitch == 4096 && yuv->uv_offset == 2048 * 1080);
    auto nv = frame(1, PixelFormat::NV24);
    std::fill(nv.data.begin(), nv.data.end(), 128);
    std::array<std::uint8_t, 32> rgb{};
    nv.data[0] = 16;
    assert(loopout_copy_xrgb(nv, rgb, 16) && rgb[0] == 0);
    nv.display_full_range = true;
    assert(loopout_copy_xrgb(nv, rgb, 16) && rgb[0] == 16 && rgb[1] == 16 && rgb[2] == 16);
    nv.data[0] = 128;
    nv.data[17] = 192;
    assert(loopout_copy_xrgb(nv, rgb, 16) && rgb[2] == 218);
    nv.display_matrix = YuvMatrix::Bt709;
    assert(loopout_copy_xrgb(nv, rgb, 16) && rgb[2] == 229);
    for (auto fmt : {PixelFormat::RGB3, PixelFormat::BGR3, PixelFormat::YUYV, PixelFormat::NV12,
                     PixelFormat::NV16, PixelFormat::NV24}) {
        auto f = frame(17, fmt);
        std::vector<std::uint8_t> out(40, 42);
        assert(loopout_copy_xrgb(f, out, 20));
        for (int y = 0; y < 2; ++y) {
            for (int x = 0; x < 4; ++x) {
                std::uint8_t r, g, b;
                assert(sample_pixel_rgb(f, x, y, r, g, b));
                auto* v = &out[20*y + 4*x];
                assert(v[0] == b && v[1] == g && v[2] == r && v[3] == 255);
            }
            assert(out[20*y + 16] == 42);
        }
        assert(!loopout_copy_xrgb(f, out, 0));
        assert(!loopout_copy_xrgb(f, out, 15));
        assert(!loopout_copy_xrgb(f, out, 21));
        f.contiguous = false;
        assert(!loopout_copy_xrgb(f, out, 20));
        f.contiguous = true;
        f.data.pop_back();
        assert(!loopout_copy_xrgb(f, out, 20));
    }
}

class SlowDisplay final : public LoopoutSink {
public:
    std::mutex mu;
    std::condition_variable cv;
    bool allow = false;
    int closes = 0;
    std::vector<std::uint64_t> seen;
    std::shared_ptr<void> front;
    LoopoutResult present(const VideoFrame& f, const LoopoutStream&) override {
        std::unique_lock lk(mu);
        seen.push_back(f.frame_id);
        assert(!f.cpu_pixels().empty());
        cv.notify_all();
        const bool passed = cv.wait_for(lk, 3s, [this] { return allow; });
        assert(passed);
        front = f.buffer_lease;
        return {"active", "test", "4x2@120", "dmabuf", {}};
    }
    void close() noexcept override {
        std::lock_guard lk(mu);
        ++closes;
        front.reset();
    }
    void wait_seen(std::size_t n) {
        std::unique_lock lk(mu);
        const bool done = cv.wait_for(lk, 2s, [&] { return seen.size() >= n; });
        assert(done);
    }
};

template<class F>
void wait_for(F condition) {
    auto until = std::chrono::steady_clock::now() + 2s;
    while (!condition()) {
        assert(std::chrono::steady_clock::now() < until);
        std::this_thread::sleep_for(1ms);
    }
}

void test_mailbox() {
    HdmiLoopout unavailable(nullptr);
    assert(!unavailable.supported() && unavailable.status().state == "off");
    unavailable.configure(true);
    assert(unavailable.status().state == "unsupported");

    auto fake = std::make_unique<SlowDisplay>();
    auto* sink = fake.get();
    HdmiLoopout out(std::move(fake));
    LoopoutStream stream{{true, 4, 2, 120}, 7, std::string(64, 'a'), true};
    auto f = frame(1);
    out.submit(f);
    assert(!f.data.empty());
    out.configure(true);
    out.start_stream(stream, false);
    assert(out.status().state == "error");
    auto bad = stream;
    bad.verified_edid_sha256.clear();
    out.start_stream(bad, true);
    assert(out.status().state == "error");
    out.start_stream(stream, true);
    auto pixels = f.data.data();
    out.submit(f);
    assert(f.cpu_pixels().data() == pixels && !f.cpu_pixels().empty());
    PreprocessedImage prep;
    std::string err;
    assert(preprocess_cpu_reference(f, {}, 4, 2, "RGB", prep, err));
    sink->wait_seen(1);
    // The consumer is blocked on a flip. Only the newest candidate may stay
    // queued, and a dropped buffer returns to V4L2 immediately.
    std::vector<std::weak_ptr<void>> weak;
    for (unsigned id = 2; id <= 32; ++id) {
        auto in = frame(id);
        in.buffer_lease = std::make_shared<int>(id);
        weak.emplace_back(in.buffer_lease);
        out.submit(in);
    }
    for (std::size_t i = 0; i + 1 < weak.size(); ++i) assert(weak[i].expired());
    assert(!weak.back().expired() && out.status().dropped_frames == 30);
    {
        std::lock_guard lk(sink->mu);
        sink->allow = true;
        sink->cv.notify_all();
    }
    wait_for([&] { return out.status().displayed_frames == 2; });
    {
        std::lock_guard lk(sink->mu);
        assert((sink->seen == std::vector<std::uint64_t>{1, 32}));
    }
    assert(out.status().state == "active" && !weak.back().expired());
    // No frames arriving must stop scanout, not leave a stale success badge.
    wait_for([&] { return out.status().state == "waiting_input"; });
    assert(weak.back().expired() && !out.status().fps);
    auto old = frame(33);
    old.signal_generation = 6;
    out.submit(old);
    wait_for([&] { return out.status().state == "error"; });
    out.stop_stream();
    assert(sink->seen.size() == 2);
    stream.generation = 8;
    out.start_stream(stream, true);
    auto next = frame(34);
    next.signal_generation = 8;
    out.submit(next);
    wait_for([&] { return out.status().displayed_frames == 1; });
    assert(out.status().dropped_frames == 0);
    out.configure(false);
    assert(sink->seen.back() == 34 && sink->closes > 0);
    assert(!out.status().enabled && out.status().state == "off");
}

}  // namespace

int main() {
    test_modes_and_pixels();
    test_mailbox();
    std::cout << "Loop-out timing, frame layout, copy fallback, leases and backpressure passed\n";
}

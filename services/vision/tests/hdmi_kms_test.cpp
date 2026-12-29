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

#include "hdmi_kms_io.hpp"
#include "aiyolo/vision/model_loader.hpp"

#include <algorithm>
#include <array>
#include <cassert>
#include <cerrno>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <unistd.h>
#include <drm.h>
#include <drm_fourcc.h>

using namespace aiyolo::vision;
namespace fs = std::filesystem;
namespace {

class ScriptedDevice final : public kms::Device {
public:
    bool timeout = false, busy = false, shared_crtc = false, open = false;
    int imports = 0, releases = 0, flips = 0, restores = 0, opened = 0, allocations = 0;
    std::uint64_t pending = 0;
    std::uint32_t displayed = 0;
    drm_mode_fb_cmd2 last_fb{};
    std::function<void()> on_wait, on_close;
    std::array<std::array<std::uint8_t, 64>, 2> scratch{};
    bool open_card(const std::string& card) override {
        assert(!open && card == "card3");
        ++opened;
        return open = true;
    }
    bool request(unsigned long opcode, void* arg) override {
        assert(open);
        switch (opcode) {
        case DRM_IOCTL_MODE_GETRESOURCES: {
            auto& r = *static_cast<drm_mode_card_res*>(arg);
            assert(r.count_crtcs && r.count_connectors >= 2);
            r.count_crtcs = 1;
            r.count_connectors = 2;
            reinterpret_cast<std::uint32_t*>(r.crtc_id_ptr)[0] = 17;
            auto* ids = reinterpret_cast<std::uint32_t*>(r.connector_id_ptr);
            ids[0] = 72; ids[1] = 113;
            break;
        }
        case DRM_IOCTL_MODE_GETCONNECTOR: {
            auto& c = *static_cast<drm_mode_get_connector*>(arg);
            const bool hdmi = c.connector_id == 113;
            c.connection = 1;
            c.connector_type = hdmi ? DRM_MODE_CONNECTOR_HDMIA : DRM_MODE_CONNECTOR_DisplayPort;
            c.connector_type_id = 2;
            c.encoder_id = hdmi ? 32 : 77;
            if (!hdmi) return true;
            if (c.count_modes >= 2) {
                auto* modes = reinterpret_cast<drm_mode_modeinfo*>(c.modes_ptr);
                for (int i = 0; i < 2; ++i) {
                    modes[i] = {};
                    modes[i].hdisplay = 4; modes[i].vdisplay = 2;
                    modes[i].htotal = modes[i].vtotal = 10;
                    modes[i].clock = i ? 12 : 6;
                }
                modes[0].type = DRM_MODE_TYPE_PREFERRED;
            }
            if (c.count_encoders) reinterpret_cast<std::uint32_t*>(c.encoders_ptr)[0] = 32;
            c.count_modes = 2;
            c.count_encoders = 1;
            break;
        }
        case DRM_IOCTL_MODE_GETENCODER: {
            auto& e = *static_cast<drm_mode_get_encoder*>(arg);
            e.possible_crtcs = 1;
            e.crtc_id = e.encoder_id == 32 || shared_crtc ? 17 : 0;
            break;
        }
        case DRM_IOCTL_MODE_GETCRTC: {
            auto& c = *static_cast<drm_mode_crtc*>(arg);
            assert(c.crtc_id == 17);
            c.mode_valid = 1;
            c.fb_id = 5;
            break;
        }
        case DRM_IOCTL_PRIME_FD_TO_HANDLE: {
            auto& p = *static_cast<drm_prime_handle*>(arg);
            ++imports;
            p.handle = p.fd + 50;
            break;
        }
        case DRM_IOCTL_MODE_ADDFB2: {
            auto& fb = *static_cast<drm_mode_fb_cmd2*>(arg);
            assert(fb.width == 4 && fb.height == 2 && fb.handles[0] && !fb.flags);
            fb.fb_id = fb.handles[0] + 400;
            last_fb = fb;
            break;
        }
        case DRM_IOCTL_MODE_SETCRTC: {
            auto& c = *static_cast<drm_mode_crtc*>(arg);
            assert(c.crtc_id == 17 && c.mode_valid && c.count_connectors == 1);
            assert(*reinterpret_cast<std::uint32_t*>(c.set_connectors_ptr) == 113);
            if (busy) { errno = EACCES; return false; }
            if (c.fb_id == 5) ++restores;
            else assert(c.mode.clock == 12);
            displayed = c.fb_id;
            break;
        }
        case DRM_IOCTL_MODE_PAGE_FLIP: {
            auto& f = *static_cast<drm_mode_crtc_page_flip*>(arg);
            assert(f.crtc_id == 17 && f.fb_id != displayed && f.flags == DRM_MODE_PAGE_FLIP_EVENT);
            ++flips;
            pending = f.user_data;
            displayed = f.fb_id;
            break;
        }
        case DRM_IOCTL_MODE_CREATE_DUMB: {
            auto& d = *static_cast<drm_mode_create_dumb*>(arg);
            assert(d.width == 4 && d.height == 2 && d.bpp == 32);
            d.handle = ++allocations;
            d.pitch = 32; d.size = 64;
            break;
        }
        case DRM_IOCTL_MODE_MAP_DUMB: {
            auto& map = *static_cast<drm_mode_map_dumb*>(arg);
            map.offset = map.handle - 1;
            break;
        }
        case DRM_IOCTL_MODE_RMFB:
            ++releases;
            assert(*static_cast<std::uint32_t*>(arg) != displayed);
            break;
        default:
            assert(false && "unexpected KMS request");
        }
        return true;
    }
    std::uint8_t* map_buffer(std::size_t size, std::uint64_t offset) override {
        assert(size == 64 && offset < scratch.size());
        return scratch[offset].data();
    }
    void unmap_buffer(std::uint8_t*, std::size_t) noexcept override {}
    bool wait_flip(std::uint64_t cookie) override {
        assert(cookie && cookie == pending);
        if (on_wait) on_wait();
        return !timeout;
    }
    void close_card() noexcept override {
        assert(open);
        if (on_close) on_close();
        open = false;
    }
};

struct Fixture {
    fs::path root;
    fs::path port;
    ScriptedDevice* dev;
    std::unique_ptr<LoopoutSink> sink;
    LoopoutStream stream{{true, 4, 2, 120}, 7, {}, false};
    Fixture() {
        char dir[] = "/tmp/aiyolo-kms-XXXXXX";
        auto* path = ::mkdtemp(dir);
        assert(path);
        root = path;
        port = root / "card3-HDMI-A-2";
        fs::create_directory(port);
        std::ofstream(port / "status") << "connected\n";
        std::vector<std::uint8_t> edid(128, 37);
        std::ofstream(port / "edid", std::ios::binary).write(
            reinterpret_cast<char*>(edid.data()), edid.size());
        stream.verified_edid_sha256 = sha256_bytes_hex_str(edid.data(), edid.size());
        auto d = std::make_unique<ScriptedDevice>();
        dev = d.get();
        sink = kms::make_sink(std::move(d), root);
    }
    ~Fixture() { sink->close(); fs::remove_all(root); }
};

VideoFrame capture(int fd, PixelFormat fmt = PixelFormat::BGR3) {
    VideoFrame f;
    f.signal_generation = 7;
    f.format = fmt;
    f.bytes_per_line = 16;
    f.width = 4;
    f.height = 2;
    if (fd >= 0) {
        f.dmabuf_fd = fd;
        f.has_dmabuf_lease = true;
        f.buffer_lease = std::make_shared<int>(fd);
        auto bytes = std::make_shared<std::array<std::uint8_t, 96>>();
        f.mapped_plane = std::shared_ptr<const std::uint8_t>(bytes, bytes->data());
        f.mapped_bytes = bytes->size();
    } else {
        f.data.resize(32);
        f.data[0] = 7; f.data[1] = 5; f.data[2] = 3;
    }
    return f;
}

void modes_and_leases() {
    Fixture a;
    auto f1 = capture(100), f2 = capture(101);
    std::weak_ptr<void> old = f1.buffer_lease;
    auto res = a.sink->present(f1, a.stream);
    assert(res.state == "active" && res.connector == "card3-HDMI-A-2");
    assert(res.mode == "4x2@120.00 Hz" && res.path == "dmabuf" && a.dev->allocations == 0);
    assert(a.dev->last_fb.pixel_format == DRM_FORMAT_RGB888);
    f1 = {};
    assert(!old.expired());
    a.dev->on_wait = [&] { assert(!old.expired()); };
    assert(a.sink->present(f2, a.stream).state == "active");
    assert(old.expired());
    a.dev->on_wait = {};
    f2 = {};
    auto recycled = capture(100);
    assert(a.sink->present(recycled, a.stream).path == "dmabuf");
    assert(a.dev->imports == 2 && a.dev->flips == 2);
    std::weak_ptr<void> displayed = recycled.buffer_lease;
    recycled = {};
    a.dev->timeout = true;
    auto uncertain = capture(102);
    auto result = a.sink->present(uncertain, a.stream);
    assert(result.state == "error" && result.last_error.find("超时") != std::string::npos);
    a.dev->on_close = [&] { assert(!displayed.expired()); };
    a.sink->close();
    assert(displayed.expired() && a.dev->restores == 1 && a.dev->releases == 3);
    a.dev->on_close = {};
    auto nv = capture(100, PixelFormat::NV24);
    assert(a.sink->present(nv, a.stream).path == "dmabuf");
    auto fb = a.dev->last_fb;
    assert(fb.pixel_format == DRM_FORMAT_NV24 && fb.handles[1] == fb.handles[0] &&
           fb.pitches[1] == 32 && fb.offsets[1] == 32 && a.dev->imports == 4);
}

void cpu_and_guards() {
    Fixture b;
    auto f = capture(-1);
    std::ofstream(b.port / "status") << "disconnected\n";
    assert(b.sink->present(f, b.stream).state == "waiting_display");
    std::ofstream(b.port / "status") << "connected\n";
    fs::create_directory(b.root / "card0-HDMI-A-1");
    std::ofstream(b.root / "card0-HDMI-A-1/status") << "connected\n";
    assert(b.sink->present(f, b.stream).state == "error");
    std::ofstream(b.root / "card0-HDMI-A-1/status") << "disconnected\n";
    auto mismatch = b.stream;
    mismatch.verified_edid_sha256.assign(64, 'f');
    assert(b.sink->present(f, mismatch).state == "error");
    assert(!b.dev->opened);
    b.dev->shared_crtc = true;
    assert(b.sink->present(f, b.stream).state == "error");
    b.sink->close();
    b.dev->shared_crtc = false;
    b.dev->busy = true;
    assert(b.sink->present(capture(101), b.stream).state == "error");
    assert(!b.dev->allocations && !b.dev->restores);
    b.sink->close();
    b.dev->busy = false;
    for (int i = 0; i < 5; ++i) {
        f.data[0] = 10 + i;
        assert(b.sink->present(f, b.stream).path == "cpu");
        assert(b.dev->last_fb.pixel_format == DRM_FORMAT_XRGB8888);
        assert(b.dev->scratch[i % 2][0] == 10 + i);
        assert(b.dev->scratch[i % 2][1] == 5 && b.dev->scratch[i % 2][2] == 3);
    }
    assert(b.dev->allocations == 2 && b.dev->flips == 4);
    std::ofstream(b.port / "status") << "disconnected\n";
    std::this_thread::sleep_for(std::chrono::milliseconds(420));
    assert(b.sink->present(f, b.stream).state == "waiting_display");
    b.sink->close();
    assert(b.dev->restores == 1 && !b.dev->open);
}

}  // namespace
int main() {
    modes_and_leases();
    cpu_and_guards();
    std::cout << "KMS simulated connector, EDID guards, routing, lease lifetime and flip recovery passed\n";
}

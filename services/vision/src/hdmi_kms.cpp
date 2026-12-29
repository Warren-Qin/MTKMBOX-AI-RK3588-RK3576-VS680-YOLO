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
#include "aiyolo/vision/preprocess.hpp"

#include <algorithm>
#include <array>
#include <cerrno>
#include <charconv>
#include <chrono>
#include <cstring>
#include <fcntl.h>
#include <fstream>
#include <iomanip>
#include <poll.h>
#include <sstream>
#include <string_view>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <unistd.h>
#include <linux/dma-buf.h>
#include <drm.h>
#include <drm_fourcc.h>

#ifdef AIYOLO_WITH_RGA
#include "im2d.h"
#include "rga.h"
#endif

namespace aiyolo::vision::kms {
namespace {

using Clock = std::chrono::steady_clock;
using namespace std::chrono_literals;
namespace fs = std::filesystem;

bool ioctl_retry(int fd, unsigned long op, void* data) {
    int rc;
    do { rc = ::ioctl(fd, op, data); } while (rc == -1 && errno == EINTR);
    return rc >= 0;
}

class LinuxDevice final : public Device {
public:
    ~LinuxDevice() override { close_card(); }
    bool open_card(const std::string& card) override {
        // The first primary client on a headless system may become master.
        // Never take over a compositor or try to elevate the service.
        fd_ = ::open(("/dev/dri/" + card).c_str(), O_RDWR | O_CLOEXEC | O_NONBLOCK | O_NOFOLLOW);
        return fd_ >= 0;
    }
    bool request(unsigned long op, void* data) override { return ioctl_retry(fd_, op, data); }
    std::uint8_t* map_buffer(std::size_t size, std::uint64_t offset) override {
        void* ptr = ::mmap(nullptr, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd_, offset);
        return ptr == MAP_FAILED ? nullptr : static_cast<std::uint8_t*>(ptr);
    }
    void unmap_buffer(std::uint8_t* ptr, std::size_t size) noexcept override {
        ::munmap(ptr, size);
    }
    void close_card() noexcept override {
        if (fd_ >= 0) ::close(fd_);
        fd_ = -1;
    }
    bool wait_flip(std::uint64_t cookie) override {
        const auto deadline = Clock::now() + 200ms;
        while (Clock::now() < deadline) {
            const auto remaining = std::chrono::duration_cast<std::chrono::milliseconds>(deadline - Clock::now());
            pollfd pfd{fd_, POLLIN, 0};
            const int rc = ::poll(&pfd, 1, std::max(1, static_cast<int>(remaining.count())));
            if (rc < 0 && errno == EINTR) continue;
            if (rc <= 0 || !(pfd.revents & POLLIN)) return false;
            std::array<std::uint8_t, 4096> events;
            auto n = ::read(fd_, events.data(), events.size());
            if (n < 0 && (errno == EINTR || errno == EAGAIN)) continue;
            if (n <= 0) return false;
            const auto len = static_cast<std::size_t>(n);
            for (std::size_t off = 0; off + sizeof(drm_event) <= len;) {
                drm_event ev{};
                std::memcpy(&ev, events.data() + off, sizeof(ev));
                if (ev.length < sizeof(ev) || ev.length > len - off) return false;
                if (ev.type == DRM_EVENT_FLIP_COMPLETE && ev.length >= sizeof(drm_event_vblank)) {
                    drm_event_vblank vblank{};
                    std::memcpy(&vblank, events.data() + off, sizeof(vblank));
                    if (vblank.user_data == cookie) return true;
                }
                off += ev.length;
            }
        }
        return false;
    }
private:
    int fd_ = -1;
};

struct Display {
    std::string name;
    std::string card;
    std::uint32_t port = 0;
};

LoopoutResult problem(std::string message, bool waiting = false) {
    return {waiting ? "waiting_display" : "error", {}, {}, {}, std::move(message)};
}

LoopoutResult system_error(const char* where) {
    const int code = errno;
    if (code == EACCES || code == EPERM || code == EBUSY) {
        return problem("无法控制 HDMI OUT，请检查 video 组权限及桌面或其他显示服务占用");
    }
    return problem(std::string(where) + " (" + std::to_string(code) + ")");
}

bool number(std::string_view s, std::uint32_t& n) {
    if (s.empty()) return false;
    const auto r = std::from_chars(s.data(), s.data() + s.size(), n);
    return r.ec == std::errc{} && r.ptr == s.data() + s.size();
}

std::optional<LoopoutResult> probe(const fs::path& root, const std::string& bound_sha,
                                    Display& out) {
    constexpr std::string_view sep = "-HDMI-A-";
    std::error_code ec;
    for (fs::directory_iterator it(root, ec), end; it != end && !ec; it.increment(ec)) {
        const auto name = it->path().filename().string();
        const auto pos = name.find(sep);
        std::uint32_t index = 0, port = 0;
        if (!name.starts_with("card") || pos == std::string::npos ||
            !number(std::string_view(name).substr(4, pos - 4), index) ||
            !number(std::string_view(name).substr(pos + sep.size()), port)) continue;
        std::ifstream st(it->path() / "status");
        std::string word;
        if (!(st >> word)) return problem("无法读取显示器连接状态");
        if (word != "connected") continue;
        if (!out.name.empty()) return problem("检测到多个 HDMI OUT 显示器，请只保留一台");
        out = Display{name, name.substr(0, pos), port};
    }
    if (ec) return problem("无法读取系统 DRM 显示设备");
    if (out.name.empty()) return problem("请将显示器接到一个 HDMI OUT", true);
    // Read only the sink's capability data. Never provision, overwrite or log
    // EDID from the display worker, even when the cable is moved mid-session.
    std::ifstream f(root / out.name / "edid", std::ios::binary);
    std::array<std::uint8_t, 32769> edid;
    f.read(reinterpret_cast<char*>(edid.data()), edid.size());
    const auto size = static_cast<std::size_t>(f.gcount());
    if (f.bad() || size < 128 || size % 128) return problem("等待读取有效的显示器 EDID", true);
    if (sha256_bytes_hex_str(edid.data(), size) != bound_sha) {
        return problem("当前显示器与已核验的 EDID 不一致，请接回原屏或确认换屏后重新绑定");
    }
    return {};
}

double refresh(const drm_mode_modeinfo& m) {
    if (m.clock && m.htotal && m.vtotal) {
        return (1000.0 * m.clock) / (static_cast<double>(m.htotal) * m.vtotal * std::max(1, int(m.vscan)));
    }
    return m.vrefresh;
}

// Snapshot all connector routing, but touch only the one selected HDMI port.
// GETCONNECTOR with a nonzero mode capacity uses the EDID cached by the kernel
// and avoids repeatedly forcing a slow DDC probe while video is running.
struct Route {
    std::uint32_t connector = 0;
    drm_mode_crtc previous{};
    drm_mode_modeinfo mode{};
    std::string label;
};

std::optional<LoopoutResult> find_route(Device& dev, const Display& display,
                                       const DvTimingsInfo& input, Route& out) {
    std::array<std::uint32_t, 32> crtcs{};
    std::array<std::uint32_t, 64> connectors{};
    drm_mode_card_res resources{};
    resources.count_crtcs = crtcs.size();
    resources.count_connectors = connectors.size();
    resources.crtc_id_ptr = reinterpret_cast<std::uintptr_t>(crtcs.data());
    resources.connector_id_ptr = reinterpret_cast<std::uintptr_t>(connectors.data());
    if (!dev.request(DRM_IOCTL_MODE_GETRESOURCES, &resources))
        return system_error("无法读取 DRM 资源");
    if (resources.count_crtcs > crtcs.size() || resources.count_connectors > connectors.size())
        return problem("DRM 资源数量超出支持范围");
    std::uint32_t current = 0, possible = 0;
    std::vector<std::uint32_t> occupied;
    for (unsigned i = 0; i < resources.count_connectors; ++i) {
        drm_mode_get_connector c{};
        c.connector_id = connectors[i];
        drm_mode_modeinfo tmp{};
        c.modes_ptr = reinterpret_cast<std::uintptr_t>(&tmp);
        c.count_modes = 1;
        if (!dev.request(DRM_IOCTL_MODE_GETCONNECTOR, &c)) return system_error("无法查询显示接口");
        const bool target = c.connector_type == DRM_MODE_CONNECTOR_HDMIA &&
                            c.connector_type_id == display.port;
        if (c.encoder_id) {
            drm_mode_get_encoder e{};
            e.encoder_id = c.encoder_id;
            if (!dev.request(DRM_IOCTL_MODE_GETENCODER, &e)) return system_error("无法读取当前显示路由");
            if (target) current = e.crtc_id;
            else if (e.crtc_id) occupied.push_back(e.crtc_id);
        }
        if (!target) continue;
        if (c.connection != 1 || !c.count_modes) return problem("等待 HDMI OUT 连接及可用时序", true);
        if (c.count_modes > 4096 || c.count_encoders > 64) return problem("显示接口时序或编码器数量异常");
        std::vector<drm_mode_modeinfo> modes(c.count_modes);
        std::vector<std::uint32_t> encoders(c.count_encoders);
        c.modes_ptr = reinterpret_cast<std::uintptr_t>(modes.data());
        c.encoders_ptr = reinterpret_cast<std::uintptr_t>(encoders.data());
        c.count_props = 0;
        if (!dev.request(DRM_IOCTL_MODE_GETCONNECTOR, &c)) return system_error("读取 HDMI 输出时序失败");
        if (c.connection != 1 || c.count_modes != modes.size() || c.count_encoders != encoders.size())
            return problem("显示器时序发生变化，正在重新匹配", true);
        std::vector<LoopoutMode> choices;
        for (const auto& m : modes) {
            const auto skip = DRM_MODE_FLAG_INTERLACE | DRM_MODE_FLAG_DBLSCAN | DRM_MODE_FLAG_3D_MASK;
            choices.push_back({m.hdisplay, m.vdisplay, refresh(m),
                               (m.type & DRM_MODE_TYPE_PREFERRED) != 0, !(m.flags & skip)});
        }
        const auto best = choose_loopout_mode(input, choices);
        if (!best) return problem("显示器未提供同分辨率的逐行模式，请核对电脑活动信号与显示器能力");
        out.connector = c.connector_id;
        out.mode = modes[*best];
        std::ostringstream os;
        os << input.width << "x" << input.height << "@" << std::fixed << std::setprecision(2)
           << choices[*best].hz << " Hz";
        out.label = os.str();
        for (const auto id : encoders) {
            drm_mode_get_encoder e{};
            e.encoder_id = id;
            if (!dev.request(DRM_IOCTL_MODE_GETENCODER, &e)) return system_error("读取显示编码器失败");
            possible |= e.possible_crtcs;
        }
    }
    if (!out.connector) return problem("未找到对应的 HDMI 显示接口", true);
    for (unsigned i = 0; i < resources.count_crtcs; ++i) {
        if (!(possible & (1U << i)) || (current && current != crtcs[i])) continue;
        if (std::find(occupied.begin(), occupied.end(), crtcs[i]) != occupied.end()) continue;
        drm_mode_crtc previous{};
        previous.crtc_id = crtcs[i];
        if (!dev.request(DRM_IOCTL_MODE_GETCRTC, &previous)) return system_error("读取显示控制器失败");
        if (!current && previous.mode_valid) continue;
        out.previous = previous;
        return {};
    }
    return problem("没有可独立使用的显示控制器，请检查其他显示输出");
}

std::uint32_t drm_format(PixelFormat f) {
    // DRM names are bit significance. V4L2 BGR24 in little-endian memory
    // therefore corresponds to DRM RGB888, not DRM BGR888.
    switch (f) {
        case PixelFormat::BGR3: return DRM_FORMAT_RGB888;
        case PixelFormat::RGB3: return DRM_FORMAT_BGR888;
        case PixelFormat::NV12: return DRM_FORMAT_NV12;
        case PixelFormat::NV16: return DRM_FORMAT_NV16;
        case PixelFormat::NV24: return DRM_FORMAT_NV24;
        case PixelFormat::YUYV: return DRM_FORMAT_YUYV;
        default: return 0;
    }
}

struct Surface {
    std::uint32_t fb = 0;
    std::uint32_t pitch = 0;
    std::size_t bytes = 0;
    std::uint8_t* mapping = nullptr;
    int prime = -1;
};

#ifdef AIYOLO_WITH_RGA
bool rga_convert(const VideoFrame& frame, const Surface& dst) {
    if (dst.prime < 0 || dst.pitch % 4 || !frame.has_dmabuf_lease ||
        !frame.buffer_lease || frame.dmabuf_fd < 0) return false;
    RgaSourceLayout layout;
    const im_rect full{0, 0, frame.width, frame.height};
    if (!compute_rga_source_layout(frame.format, frame.width, frame.height, frame.bytes_per_line,
                                   {0, 0, frame.width, frame.height}, layout)) return false;
    int fmt;
    switch (frame.format) {
        case PixelFormat::BGR3: fmt = RK_FORMAT_BGR_888; break;
        case PixelFormat::RGB3: fmt = RK_FORMAT_RGB_888; break;
        case PixelFormat::NV12: fmt = RK_FORMAT_YCbCr_420_SP; break;
        case PixelFormat::NV16: fmt = RK_FORMAT_YCbCr_422_SP; break;
        default: return false;
    }
    const auto in = wrapbuffer_fd(frame.dmabuf_fd, frame.width, frame.height,
                                  fmt, layout.wstride_px, layout.hstride_px);
    auto out = wrapbuffer_fd(dst.prime, frame.width, frame.height,
                             RK_FORMAT_BGRA_8888, static_cast<int>(dst.pitch / 4), frame.height);
    if (frame.format == PixelFormat::NV12 || frame.format == PixelFormat::NV16) {
        if (frame.display_matrix == YuvMatrix::Bt2020 ||
            (frame.display_matrix == YuvMatrix::Bt709 && frame.display_full_range)) return false;
        out.color_space_mode = frame.display_matrix == YuvMatrix::Bt709 ? IM_YUV_TO_RGB_BT709_LIMIT :
                               frame.display_full_range ? IM_YUV_TO_RGB_BT601_FULL : IM_YUV_TO_RGB_BT601_LIMIT;
    }
    return improcess(in, out, {}, full, full, {}, IM_SYNC) == IM_STATUS_SUCCESS;
}
#endif

bool cpu_convert(const VideoFrame& frame, Surface& dst) {
    const int fd = frame.has_dmabuf_lease ? frame.dmabuf_fd : -1;
    dma_buf_sync sync{DMA_BUF_SYNC_START | DMA_BUF_SYNC_READ};
    if (fd >= 0 && !ioctl_retry(fd, DMA_BUF_IOCTL_SYNC, &sync)) return false;
    const bool ok = loopout_copy_xrgb(frame, {dst.mapping, dst.bytes}, dst.pitch);
    sync.flags = DMA_BUF_SYNC_END | DMA_BUF_SYNC_READ;
    if (fd >= 0 && !ioctl_retry(fd, DMA_BUF_IOCTL_SYNC, &sync)) return false;
    return ok;
}
}  // namespace

namespace {

class KmsSink final : public LoopoutSink {
public:
    KmsSink(std::unique_ptr<Device> dev, fs::path sysfs) : dev_(std::move(dev)), root_(std::move(sysfs)) {}
    ~KmsSink() override { close(); }

    LoopoutResult present(const VideoFrame& frame, const LoopoutStream& stream) override {
        const auto layout = loopout_layout(frame.format, frame.width, frame.height, frame.bytes_per_line);
        if (!layout || !frame.contiguous || frame.cpu_pixels().size() < layout->bytes)
            return problem("输入帧格式、步长或长度不适用于环出");
        if (!opened_ || Clock::now() >= next_probe_) {
            Display display;
            if (auto issue = probe(root_, stream.verified_edid_sha256, display)) return *issue;
            if (display.name != name_) close();
            if (!opened_) {
                if (!dev_->open_card(display.card)) return system_error("无法打开 DRM 显示设备");
                opened_ = true;
                if (auto issue = find_route(*dev_, display, stream.input, route_)) return *issue;
                name_ = display.name;
                use_rga_ = stream.use_rga;
            }
            next_probe_ = Clock::now() + 400ms;
        }
        if (direct_ && frame.has_dmabuf_lease && frame.buffer_lease && frame.dmabuf_fd >= 0) {
            const auto fb = import_frame(frame, *layout);
            if (fb && commit(fb, false)) {
                // The old buffer may be QBUF'd only after the flip event.
                front_lease_ = frame.buffer_lease;
                return {"active", name_, route_.label, "dmabuf", {}};
            }
            if (pending_flip_) return problem("等待 HDMI 翻页超时，正在重建显示通路");
            if (fb && (errno == EPERM || errno == EACCES || errno == EBUSY)) return system_error("无法设置 HDMI 模式");
        }

        // No compatible primary plane for this format. Use two XRGB surfaces;
        // a synchronous blit completes before submitting the back surface.
        direct_ = false;
        auto& back = surfaces_[next_surface_];
        if (!back.fb && !create_surface(frame.width, frame.height, back))
            return system_error("无法建立 HDMI 显示缓冲");
        bool rendered = false;
#ifdef AIYOLO_WITH_RGA
        if (use_rga_) {
            rendered = rga_convert(frame, back);
            if (!rendered) use_rga_ = false;
        }
#endif
        if (!rendered && !cpu_convert(frame, back)) return problem("无法转换 HDMI 输出像素");
        if (!commit(back.fb, static_cast<bool>(front_lease_))) {
            if (pending_flip_) return problem("等待 HDMI 翻页超时，正在重建显示通路");
            return system_error("显示器或驱动拒绝输出时序");
        }
        front_lease_.reset();
        next_surface_ ^= 1;
        return {"active", name_, route_.label, rendered ? "rga" : "cpu", {}};
    }

    void close() noexcept override {
        if (!opened_) return;
        if (active_) {
            auto saved = route_.previous;
            bool restored = false;
            if (saved.mode_valid && saved.fb_id) {
                saved.set_connectors_ptr = reinterpret_cast<std::uintptr_t>(&route_.connector);
                saved.count_connectors = 1;
                restored = dev_->request(DRM_IOCTL_MODE_SETCRTC, &saved);
            }
            if (!restored) {
                drm_mode_crtc disable{};
                disable.crtc_id = route_.previous.crtc_id;
                (void)dev_->request(DRM_IOCTL_MODE_SETCRTC, &disable);
            }
        }
        // RMFB also detaches a still-active framebuffer if restoring a prior
        // console failed. The per-stream DRM file owns all GEM handles.
        for (auto& item : imported_) {
            if (item.fb) (void)dev_->request(DRM_IOCTL_MODE_RMFB, &item.fb);
        }
        for (auto& s : surfaces_) {
            if (s.fb) (void)dev_->request(DRM_IOCTL_MODE_RMFB, &s.fb);
            if (s.mapping) dev_->unmap_buffer(s.mapping, s.bytes);
            if (s.prime >= 0) ::close(s.prime);
            s = {};
        }
        dev_->close_card();
        front_lease_.reset();
        imported_.clear();
        name_.clear();
        route_ = {};
        opened_ = active_ = pending_flip_ = use_rga_ = false;
        direct_ = true;
        next_surface_ = 0;
    }

private:
    std::uint32_t import_frame(const VideoFrame& f, const LoopoutLayout& layout) {
        // V4L2 owns a fixed set of exported FDs until stop_stream() has
        // drained this worker. Never carry this cache across reopen/hotplug.
        for (const auto& item : imported_) {
            if (item.fd == f.dmabuf_fd) return item.fb;
        }
        drm_prime_handle prime{};
        prime.fd = f.dmabuf_fd;
        if (!dev_->request(DRM_IOCTL_PRIME_FD_TO_HANDLE, &prime)) return 0;
        drm_mode_fb_cmd2 cmd{};
        cmd.width = f.width;
        cmd.height = f.height;
        cmd.pixel_format = drm_format(f.format);
        cmd.handles[0] = prime.handle;
        cmd.pitches[0] = layout.pitch;
        if (layout.uv_pitch) {
            cmd.handles[1] = prime.handle;
            cmd.pitches[1] = layout.uv_pitch;
            cmd.offsets[1] = layout.uv_offset;
        }
        if (!dev_->request(DRM_IOCTL_MODE_ADDFB2, &cmd)) return 0;
        imported_.push_back({f.dmabuf_fd, cmd.fb_id});
        return cmd.fb_id;
    }

    bool create_surface(int width, int height, Surface& s) {
        drm_mode_create_dumb create{};
        create.width = width;
        create.height = height;
        create.bpp = 32;
        if (!dev_->request(DRM_IOCTL_MODE_CREATE_DUMB, &create)) return false;
        if (create.pitch / 4 < create.width || create.size > SIZE_MAX ||
            create.size < static_cast<std::uint64_t>(create.pitch) * create.height) {
            errno = EINVAL;
            return false;
        }
        s.pitch = create.pitch;
        s.bytes = create.size;
        drm_mode_fb_cmd2 cmd{};
        cmd.width = width;
        cmd.height = height;
        cmd.pixel_format = DRM_FORMAT_XRGB8888;
        cmd.handles[0] = create.handle;
        cmd.pitches[0] = s.pitch;
        if (!dev_->request(DRM_IOCTL_MODE_ADDFB2, &cmd)) return false;
        s.fb = cmd.fb_id;
        drm_mode_map_dumb map{};
        map.handle = create.handle;
        if (!dev_->request(DRM_IOCTL_MODE_MAP_DUMB, &map)) return false;
        s.mapping = dev_->map_buffer(s.bytes, map.offset);
        if (!s.mapping) return false;
#ifdef AIYOLO_WITH_RGA
        if (use_rga_) {
            drm_prime_handle export_fd{};
            export_fd.handle = create.handle;
            export_fd.flags = DRM_CLOEXEC | DRM_RDWR;
            if (dev_->request(DRM_IOCTL_PRIME_HANDLE_TO_FD, &export_fd)) s.prime = export_fd.fd;
        }
#endif
        return true;
    }

    bool commit(std::uint32_t fb, bool format_change) {
        if (!active_ || format_change) {
            drm_mode_crtc set{};
            set.crtc_id = route_.previous.crtc_id;
            set.set_connectors_ptr = reinterpret_cast<std::uintptr_t>(&route_.connector);
            set.count_connectors = 1;
            set.mode = route_.mode;
            set.mode_valid = 1;
            set.fb_id = fb;
            if (!dev_->request(DRM_IOCTL_MODE_SETCRTC, &set)) return false;
            active_ = true;
            return true;
        }
        drm_mode_crtc_page_flip flip{};
        flip.crtc_id = route_.previous.crtc_id;
        flip.fb_id = fb;
        flip.flags = DRM_MODE_PAGE_FLIP_EVENT;
        flip.user_data = ++cookie_;
        if (!dev_->request(DRM_IOCTL_MODE_PAGE_FLIP, &flip)) return false;
        pending_flip_ = true;
        if (!dev_->wait_flip(cookie_)) return false;
        pending_flip_ = false;
        return true;
    }

    struct Imported { int fd; std::uint32_t fb; };
    std::unique_ptr<Device> dev_;
    fs::path root_;
    std::string name_;
    Route route_{};
    bool opened_ = false, active_ = false, pending_flip_ = false;
    bool direct_ = true, use_rga_ = false;
    Clock::time_point next_probe_{};
    std::vector<Imported> imported_;
    std::array<Surface, 2> surfaces_{};
    int next_surface_ = 0;
    std::uint64_t cookie_ = 0;
    std::shared_ptr<void> front_lease_;
};

}  // namespace

std::unique_ptr<LoopoutSink> make_sink(std::unique_ptr<Device> dev, std::filesystem::path root) {
    return std::make_unique<KmsSink>(std::move(dev), std::move(root));
}
}  // namespace aiyolo::vision::kms

namespace aiyolo::vision {
std::unique_ptr<LoopoutSink> make_kms_loopout_sink() {
    return kms::make_sink(std::make_unique<kms::LinuxDevice>(), "/sys/class/drm");
}
}  // namespace aiyolo::vision

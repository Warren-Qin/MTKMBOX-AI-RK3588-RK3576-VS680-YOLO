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

#include "aiyolo/vision/capture_backend.hpp"
#include "aiyolo/vision/hdmi_loopout.hpp"
#include "aiyolo/vision/preprocess.hpp"

#include <algorithm>
#include <cctype>
#include <cerrno>
#include <cmath>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <memory>
#include <mutex>
#include <sstream>

#ifdef __linux__
#include <fcntl.h>
#include <linux/videodev2.h>
#include <poll.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <unistd.h>
#endif

namespace aiyolo::vision {
namespace {

std::string to_lower(std::string s) {
    std::transform(s.begin(), s.end(), s.begin(), [](unsigned char c) {
        return static_cast<char>(std::tolower(c));
    });
    return s;
}

std::string read_small_file(const std::filesystem::path& p) {
    std::ifstream ifs(p);
    if (!ifs.is_open()) {
        return {};
    }
    std::string line;
    std::getline(ifs, line);
    return line;
}

#ifdef __linux__
std::string format_errno(const char* prefix) {
    return std::string(prefix) + ": " + std::strerror(errno);
}

int xioctl(int fd, unsigned long req, void* arg) {
    int r = 0;
    do {
        r = ::ioctl(fd, req, arg);
    } while (r == -1 && errno == EINTR);
    return r;
}

PixelFormat v4l2_fourcc_to_enum(std::uint32_t fmt) {
    switch (fmt) {
        case V4L2_PIX_FMT_NV12: return PixelFormat::NV12;
        case V4L2_PIX_FMT_NV16: return PixelFormat::NV16;
        case V4L2_PIX_FMT_NV24: return PixelFormat::NV24;
        case V4L2_PIX_FMT_BGR24: return PixelFormat::BGR3;
        case V4L2_PIX_FMT_RGB24: return PixelFormat::RGB3;
        case V4L2_PIX_FMT_YUYV: return PixelFormat::YUYV;
        default: return PixelFormat::Unknown;
    }
}

bool timings_changed(const DvTimingsInfo& a, const DvTimingsInfo& b) {
    if (!b.locked) return true;
    if (a.width != b.width || a.height != b.height || a.interlaced != b.interlaced) return true;
    if (std::fabs(a.fps - b.fps) > 1.5) return true;
    return false;
}

class V4l2HdmiRxCapture final : public IVideoCaptureBackend {
public:
    ~V4l2HdmiRxCapture() override { close(); }

    bool open(const CaptureConfig& cfg, std::string& err) override {
        close();
        const auto nodes = discover_hdmirx_nodes("/sys/class/video4linux", cfg.driver_match);
        if (nodes.empty()) {
            err = "No HDMI RX V4L2 node discovered by capability/driver match: " + cfg.driver_match;
            return false;
        }
        node_path_ = nodes.front().path;
        fd_ = ::open(node_path_.c_str(), O_RDWR | O_NONBLOCK | O_CLOEXEC);
        if (fd_ < 0) {
            err = "open(" + node_path_ + ") failed: " + std::strerror(errno);
            return false;
        }

        v4l2_capability cap{};
        if (xioctl(fd_, VIDIOC_QUERYCAP, &cap) < 0) {
            err = format_errno("VIDIOC_QUERYCAP failed");
            close();
            return false;
        }
        const bool is_mplane = (cap.device_caps & V4L2_CAP_VIDEO_CAPTURE_MPLANE) != 0 ||
                               (cap.capabilities & V4L2_CAP_VIDEO_CAPTURE_MPLANE) != 0;
        buf_type_ = is_mplane ? V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE : V4L2_BUF_TYPE_VIDEO_CAPTURE;

        // R11: 订阅输入源时序变化事件（支持 1080p -> 720p -> 1080p 热切换）
#ifdef V4L2_EVENT_SOURCE_CHANGE
        v4l2_event_subscription sub{};
        sub.type = V4L2_EVENT_SOURCE_CHANGE;
        (void)xioctl(fd_, VIDIOC_SUBSCRIBE_EVENT, &sub);
#endif

        v4l2_dv_timings dvt{};
        if (xioctl(fd_, VIDIOC_QUERY_DV_TIMINGS, &dvt) < 0 || dvt.type != V4L2_DV_BT_656_1120) {
            err = "HDMI RX node opened (" + node_path_ + ") but no locked DV timings detected";
            close();
            return false;
        }
        // 在 Rockchip rk_hdmirx 上必须 S_DV_TIMINGS 以同步当前锁定分辨率到 V4L2 格式
        (void)xioctl(fd_, VIDIOC_S_DV_TIMINGS, &dvt);
        timings_ = parse_dv_timings(dvt);

        v4l2_format fmt{};
        fmt.type = buf_type_;
        if (xioctl(fd_, VIDIOC_G_FMT, &fmt) < 0) {
            err = format_errno("VIDIOC_G_FMT failed");
            close();
            return false;
        }
        if (is_mplane) {
            width_ = static_cast<int>(fmt.fmt.pix_mp.width);
            height_ = static_cast<int>(fmt.fmt.pix_mp.height);
            bytes_per_line_ = static_cast<int>(fmt.fmt.pix_mp.plane_fmt[0].bytesperline);
            pix_fmt_ = v4l2_fourcc_to_enum(fmt.fmt.pix_mp.pixelformat);
            num_planes_ = std::max<std::uint32_t>(1, fmt.fmt.pix_mp.num_planes);
        } else {
            width_ = static_cast<int>(fmt.fmt.pix.width);
            height_ = static_cast<int>(fmt.fmt.pix.height);
            bytes_per_line_ = static_cast<int>(fmt.fmt.pix.bytesperline);
            pix_fmt_ = v4l2_fourcc_to_enum(fmt.fmt.pix.pixelformat);
            num_planes_ = 1;
        }

        const auto space = is_mplane ? fmt.fmt.pix_mp.colorspace : fmt.fmt.pix.colorspace;
        auto encoding = is_mplane ? fmt.fmt.pix_mp.ycbcr_enc : fmt.fmt.pix.ycbcr_enc;
        auto quantization = is_mplane ? fmt.fmt.pix_mp.quantization : fmt.fmt.pix.quantization;
        if (encoding == V4L2_YCBCR_ENC_DEFAULT) encoding = V4L2_MAP_YCBCR_ENC_DEFAULT(space);
        if (quantization == V4L2_QUANTIZATION_DEFAULT)
            quantization = V4L2_MAP_QUANTIZATION_DEFAULT(false, space, encoding);
        matrix_ = encoding == V4L2_YCBCR_ENC_709 ? YuvMatrix::Bt709 :
                  encoding == V4L2_YCBCR_ENC_BT2020 ? YuvMatrix::Bt2020 : YuvMatrix::Bt601;
        full_range_ = quantization == V4L2_QUANTIZATION_FULL_RANGE;

        if (width_ <= 0 || height_ <= 0 ||
            (timings_.width > 0 && timings_.height > 0 &&
             (width_ != timings_.width || height_ != timings_.height))) {
            std::ostringstream oss;
            oss << "HDMI RX V4L2 format (" << width_ << "x" << height_
                << ") not yet synced with locked DV timings ("
                << timings_.width << "x" << timings_.height << "), waiting for format_change";
            err = oss.str();
            close();
            return false;
        }

        // KMS can import contiguous NV24/YUYV even when the NPU preprocess
        // path cannot. A disabled display retains the original RGA policy.
#ifdef AIYOLO_WITH_RGA
        const bool rga_compiled = true;
#else
        const bool rga_compiled = false;
#endif
        const bool rga_lease = rga_compiled && cfg.use_rga && !cfg.copy_cpu_data &&
                               is_rga_dmabuf_pixel_format(pix_fmt_);
        layout_ = loopout_layout(pix_fmt_, width_, height_, bytes_per_line_);
        allow_zero_copy_lease_ = cfg.request_dmabuf && num_planes_ == 1U && layout_ &&
                                 (rga_lease || cfg.hdmi_loopout);

        v4l2_requestbuffers req{};
        req.count = cfg.buffer_count;
        req.type = buf_type_;
        req.memory = V4L2_MEMORY_MMAP;
        if (xioctl(fd_, VIDIOC_REQBUFS, &req) < 0 || req.count < 2) {
            err = format_errno("VIDIOC_REQBUFS failed");
            close();
            return false;
        }

        actual_buffer_count_ = req.count;
        if (cfg.hdmi_loopout && req.count < cfg.buffer_count && !rga_lease) allow_zero_copy_lease_ = false;
        buffers_.resize(req.count);
        for (std::uint32_t i = 0; i < req.count; ++i) {
            v4l2_buffer buf{};
            std::vector<v4l2_plane> planes(num_planes_);
            buf.type = buf_type_;
            buf.memory = V4L2_MEMORY_MMAP;
            buf.index = i;
            if (is_mplane) {
                buf.m.planes = planes.data();
                buf.length = num_planes_;
            }
            if (xioctl(fd_, VIDIOC_QUERYBUF, &buf) < 0) {
                err = format_errno("VIDIOC_QUERYBUF failed");
                close();
                return false;
            }
            const std::uint32_t pcount = is_mplane ? num_planes_ : 1U;
            buffers_[i].planes.resize(pcount);
            for (std::uint32_t p = 0; p < pcount; ++p) {
                const std::size_t len = is_mplane ? planes[p].length : buf.length;
                const off_t off = is_mplane ? static_cast<off_t>(planes[p].m.mem_offset) : static_cast<off_t>(buf.m.offset);
                void* ptr = ::mmap(nullptr, len, PROT_READ | PROT_WRITE, MAP_SHARED, fd_, off);
                if (ptr == MAP_FAILED) {
                    err = format_errno("mmap failed");
                    close();
                    return false;
                }
                buffers_[i].planes[p] = MappedPlane{
                    std::shared_ptr<std::uint8_t>(static_cast<std::uint8_t*>(ptr),
                        [len](std::uint8_t* addr) { ::munmap(addr, len); }), len, -1};
                if (allow_zero_copy_lease_) {
                    v4l2_exportbuffer exp{};
                    exp.type = buf_type_;
                    exp.index = i;
                    exp.plane = p;
                    exp.flags = O_CLOEXEC | O_RDONLY;
                    if (xioctl(fd_, VIDIOC_EXPBUF, &exp) == 0) {
                        buffers_[i].planes[p].dmabuf_fd = exp.fd;
                    }
                }
            }
            if (xioctl(fd_, VIDIOC_QBUF, &buf) < 0) {
                err = format_errno("VIDIOC_QBUF failed");
                close();
                return false;
            }
        }

        int type = static_cast<int>(buf_type_);
        if (xioctl(fd_, VIDIOC_STREAMON, &type) < 0) {
            err = format_errno("VIDIOC_STREAMON failed");
            close();
            return false;
        }
        streaming_ = true;
        const std::uint32_t btype = buf_type_;
        const std::uint32_t nplanes = num_planes_;
        lease_ctrl_.open(fd_, [btype, nplanes](int lease_fd, std::uint32_t index) {
            v4l2_buffer qbuf{};
            std::vector<v4l2_plane> qplanes(nplanes);
            qbuf.type = btype;
            qbuf.memory = V4L2_MEMORY_MMAP;
            qbuf.index = index;
            if (btype == V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE) {
                qbuf.m.planes = qplanes.data();
                qbuf.length = nplanes;
            }
            (void)xioctl(lease_fd, VIDIOC_QBUF, &qbuf);
        });
        ++signal_generation_;
        last_seq_.reset();
        timing_check_counter_ = 0;
        consecutive_poll_timeouts_ = 0;
        return true;
    }

    void close() override {
        // R11/E06: 先通过 StreamLeaseController 安全置位并解锁，再析构最后所有权，杜绝持锁销毁 mutex 的 UB
        lease_ctrl_.close();
        if (fd_ >= 0 && streaming_) {
            int type = static_cast<int>(buf_type_);
            xioctl(fd_, VIDIOC_STREAMOFF, &type);
            streaming_ = false;
        }
        for (auto& b : buffers_) {
            for (auto& pl : b.planes) {
                if (pl.dmabuf_fd >= 0) {
                    ::close(pl.dmabuf_fd);
                    pl.dmabuf_fd = -1;
                }
            }
            b.planes.clear();
        }
        buffers_.clear();
        actual_buffer_count_ = 0;
        if (fd_ >= 0) {
            ::close(fd_);
            fd_ = -1;
        }
    }

    DvTimingsInfo query_timings() const override { return timings_; }

    std::optional<VideoFrame> next_frame(int timeout_ms, bool& signal_lost, std::string& err) override {
        signal_lost = false;
        if (fd_ < 0 || !streaming_) {
            err = "capture stream not active";
            return std::nullopt;
        }
        pollfd pfd{};
        pfd.fd = fd_;
        pfd.events = POLLIN | POLLPRI | POLLERR;
        const int pr = ::poll(&pfd, 1, timeout_ms);
        if (pr == 0) {
            ++consecutive_poll_timeouts_;
            const auto current = query_timings_locked();
            // 实板 rk_hdmirx 防卡死看门狗：若流已开启但连续 >= 6 次超时（~1.5s 零帧到达），主动触发安全重开流
            if (timings_changed(timings_, current) || consecutive_poll_timeouts_ >= 6) {
                signal_lost = true;
                ++signal_generation_;
                last_seq_.reset();
                consecutive_poll_timeouts_ = 0;
            }
            return std::nullopt;
        }
        if (pr < 0) {
            err = format_errno("poll failed");
            return std::nullopt;
        }

        // R11 + 实板 rk_hdmirx：收到 V4L2_EVENT_SOURCE_CHANGE（含像素格式/色彩空间切换或 format_change 完成）时无条件安全重开流
        if ((pfd.revents & POLLPRI) != 0) {
            bool is_source_change = false;
#ifdef VIDIOC_DQEVENT
            v4l2_event ev{};
            if (xioctl(fd_, VIDIOC_DQEVENT, &ev) == 0) {
#ifdef V4L2_EVENT_SOURCE_CHANGE
                if (ev.type == V4L2_EVENT_SOURCE_CHANGE) {
                    is_source_change = true;
                }
#endif
            }
#endif
            const auto current = query_timings_locked();
            if (is_source_change || timings_changed(timings_, current)) {
                signal_lost = true;
                ++signal_generation_;
                last_seq_.reset();
                consecutive_poll_timeouts_ = 0;
                return std::nullopt;
            }
        }

        if ((pfd.revents & POLLIN) == 0) {
            return std::nullopt;
        }

        v4l2_buffer buf{};
        std::vector<v4l2_plane> planes(num_planes_);
        buf.type = buf_type_;
        buf.memory = V4L2_MEMORY_MMAP;
        const bool is_mplane = (buf_type_ == V4L2_BUF_TYPE_VIDEO_CAPTURE_MPLANE);
        if (is_mplane) {
            buf.m.planes = planes.data();
            buf.length = num_planes_;
        }
        if (xioctl(fd_, VIDIOC_DQBUF, &buf) < 0) {
            if (errno == EAGAIN) {
                return std::nullopt;
            }
            err = format_errno("VIDIOC_DQBUF failed");
            signal_lost = true;
            ++signal_generation_;
            last_seq_.reset();
            return std::nullopt;
        }

        consecutive_poll_timeouts_ = 0;
        if (last_seq_.has_value() && buf.sequence > *last_seq_ + 1) {
            driver_dropped_frames_ += (buf.sequence - *last_seq_ - 1);
        }
        last_seq_ = buf.sequence;

        // 每 30 帧复查一次 DV timings，兜底不发 SOURCE_CHANGE 事件的驱动分支
        if (++timing_check_counter_ >= 30) {
            timing_check_counter_ = 0;
            const auto current = query_timings_locked();
            if (timings_changed(timings_, current)) {
                (void)xioctl(fd_, VIDIOC_QBUF, &buf);
                signal_lost = true;
                ++signal_generation_;
                last_seq_.reset();
                return std::nullopt;
            }
        }

        VideoFrame frame;
        frame.frame_id = ++frame_counter_;
        frame.signal_generation = signal_generation_;
        frame.driver_sequence = buf.sequence;
        frame.monotonic_ts_ns = static_cast<std::uint64_t>(buf.timestamp.tv_sec) * 1000000000ULL +
                                static_cast<std::uint64_t>(buf.timestamp.tv_usec) * 1000ULL;
        frame.width = width_;
        frame.height = height_;
        frame.bytes_per_line = bytes_per_line_;
        frame.format = pix_fmt_;
        frame.display_matrix = matrix_;
        frame.display_full_range = full_range_;

        if (buf.index >= buffers_.size() || (is_mplane && buf.length != num_planes_)) {
            err = "invalid V4L2 index or plane count";
            signal_lost = true;
            return std::nullopt;
        }
        const auto& mb = buffers_[buf.index];
        frame.contiguous = mb.planes.size() == 1;
        const int exported_fd = mb.planes.empty() ? -1 : mb.planes[0].dmabuf_fd;
        std::vector<std::size_t> offsets(mb.planes.size(), 0);

        std::vector<std::size_t> plane_used(mb.planes.size(), 0);
        for (std::size_t p = 0; p < mb.planes.size(); ++p) {
            const std::size_t used = is_mplane ? planes[p].bytesused : buf.bytesused;
            offsets[p] = is_mplane ? planes[p].data_offset : 0;
            if (used > mb.planes[p].length || offsets[p] >= used) {
                (void)xioctl(fd_, VIDIOC_QBUF, &buf);
                err = "invalid V4L2 payload size or data offset";
                return std::nullopt;
            }
            plane_used[p] = used - offsets[p];
        }

        // wrapbuffer_fd starts at offset zero. Never expose a prefix or truncated plane to RGA.
        const bool use_lease = allow_zero_copy_lease_ && exported_fd >= 0 && offsets[0] == 0 &&
                               layout_ && layout_->bytes <= plane_used[0];

        auto copy_planes_into = [&offsets](const MappedBuffer& src_buf,
                                   const std::vector<std::size_t>& used_vec,
                                   std::vector<std::uint8_t>& dst) -> bool {
            std::size_t total_copy = 0;
            for (std::size_t clen : used_vec) total_copy += clen;
            if (total_copy == 0) return false;
            dst.resize(total_copy);
            std::size_t offset = 0;
            for (std::size_t p = 0; p < src_buf.planes.size(); ++p) {
                const std::size_t clen = used_vec[p];
                if (clen > 0 && src_buf.planes[p].start != nullptr) {
                    std::memcpy(dst.data() + offset, src_buf.planes[p].start.get() + offsets[p], clen);
                    offset += clen;
                }
            }
            return offset == total_copy;
        };

        if (!use_lease) {
            (void)copy_planes_into(mb, plane_used, frame.data);
            // R04: 立即归还缓冲时必须把 dmabuf_fd 置 -1，严禁下游读取已归还的内核缓冲
            frame.dmabuf_fd = -1;
            frame.has_dmabuf_lease = false;
            if (xioctl(fd_, VIDIOC_QBUF, &buf) < 0) {
                err = format_errno("re-QBUF failed");
            }
        } else {
            frame.dmabuf_fd = exported_fd;
            frame.has_dmabuf_lease = true;
            auto lease = lease_ctrl_.acquire(buf.index);
            frame.buffer_lease = lease;
            // Single-plane, zero-offset layouts validated against the dequeued payload.
            // The lease prevents QBUF while preview and tracker still sample the frame.
            frame.mapped_plane = mb.planes[0].start;
            frame.mapped_bytes = plane_used[0];
            // 持有租约期间允许按需物化 CPU 像素（RGA 失败回退、预览编码或外观特征提取）
            std::vector<std::pair<const void*, std::size_t>> slices;
            slices.reserve(mb.planes.size());
            for (std::size_t p = 0; p < mb.planes.size(); ++p) {
                slices.emplace_back(mb.planes[p].start.get(), plane_used[p]);
            }
            auto lstate = lease_ctrl_.state();
            frame.materialize_cpu = [lstate, lease, slices](std::vector<std::uint8_t>& dst) -> bool {
                if (!lstate) return false;
                std::lock_guard<std::mutex> lk(lstate->mu);
                if (!lstate->active || lstate->fd < 0) return false;
                std::size_t total = 0;
                for (const auto& sl : slices) total += sl.second;
                if (total == 0) return false;
                dst.resize(total);
                std::size_t off = 0;
                for (const auto& sl : slices) {
                    if (sl.first != nullptr && sl.second > 0) {
                        std::memcpy(dst.data() + off, sl.first, sl.second);
                        off += sl.second;
                    }
                }
                return off == total;
            };
        }
        return frame;
    }

    std::uint64_t driver_dropped_frames() const override { return driver_dropped_frames_; }
    std::uint64_t signal_generation() const override { return signal_generation_; }
    std::uint32_t actual_buffer_count() const override { return actual_buffer_count_; }

private:
    struct MappedPlane {
        std::shared_ptr<std::uint8_t> start;
        std::size_t length = 0;
        int dmabuf_fd = -1;
    };
    struct MappedBuffer {
        std::vector<MappedPlane> planes;
    };

    static DvTimingsInfo parse_dv_timings(const v4l2_dv_timings& dvt) {
        DvTimingsInfo info;
        if (dvt.type == V4L2_DV_BT_656_1120) {
            const auto& bt = dvt.bt;
            info.locked = true;
            info.width = static_cast<int>(bt.width);
            info.height = static_cast<int>(bt.height);
            info.pixel_clock_hz = bt.pixelclock;
            info.interlaced = bt.interlaced != 0;
            const double total_w = static_cast<double>(bt.width + bt.hfrontporch + bt.hsync + bt.hbackporch);
            const double total_h = static_cast<double>(bt.height + bt.vfrontporch + bt.vsync + bt.vbackporch);
            if (total_w > 0 && total_h > 0) {
                info.fps = static_cast<double>(bt.pixelclock) / (total_w * total_h);
            }
        }
        return info;
    }

    DvTimingsInfo query_timings_locked() const {
        if (fd_ < 0) return {};
        v4l2_dv_timings dvt{};
        if (xioctl(fd_, VIDIOC_QUERY_DV_TIMINGS, &dvt) == 0) {
            return parse_dv_timings(dvt);
        }
        return {};
    }

    std::string node_path_;
    int fd_ = -1;
    bool allow_zero_copy_lease_ = false;
    std::optional<LoopoutLayout> layout_;
    std::uint32_t buf_type_ = V4L2_BUF_TYPE_VIDEO_CAPTURE;
    std::uint32_t num_planes_ = 1;
    int width_ = 0;
    int height_ = 0;
    int bytes_per_line_ = 0;
    PixelFormat pix_fmt_ = PixelFormat::Unknown;
    YuvMatrix matrix_ = YuvMatrix::Bt601;
    bool full_range_ = false;
    DvTimingsInfo timings_;
    std::vector<MappedBuffer> buffers_;
    std::uint32_t actual_buffer_count_ = 0;
    StreamLeaseController lease_ctrl_;
    bool streaming_ = false;
    std::uint64_t frame_counter_ = 0;
    std::uint64_t signal_generation_ = 0;
    std::uint64_t driver_dropped_frames_ = 0;
    std::optional<std::uint64_t> last_seq_;
    int timing_check_counter_ = 0;
    int consecutive_poll_timeouts_ = 0;
};
#else
class NonLinuxCaptureStub final : public IVideoCaptureBackend {
public:
    bool open(const CaptureConfig&, std::string& err) override {
        err = "V4L2 HDMI RX capture requires Linux (Orange Pi 5 Plus / RK3588)";
        return false;
    }
    void close() override {}
    DvTimingsInfo query_timings() const override { return {}; }
    std::optional<VideoFrame> next_frame(int, bool& signal_lost, std::string& err) override {
        signal_lost = false;
        err = "V4L2 unavailable on non-Linux host";
        return std::nullopt;
    }
    std::uint64_t driver_dropped_frames() const override { return 0; }
    std::uint64_t signal_generation() const override { return 0; }
};
#endif

}  // namespace

std::vector<DiscoveredVideoNode> discover_hdmirx_nodes(
    const std::string& sysfs_root,
    const std::string& driver_match) {
    namespace fs = std::filesystem;
    std::vector<DiscoveredVideoNode> nodes;
    if (!fs::exists(sysfs_root) || !fs::is_directory(sysfs_root)) {
        return nodes;
    }
    const std::string needle = to_lower(driver_match);
    for (const auto& entry : fs::directory_iterator(sysfs_root)) {
        const std::string fname = entry.path().filename().string();
        if (fname.rfind("video", 0) != 0) {
            continue;
        }
        const std::string dev_name = read_small_file(entry.path() / "name");
        std::string driver = "unknown";
        const auto drv_path = entry.path() / "device" / "driver";
        std::error_code ec;
        if (fs::exists(drv_path, ec) && !ec) {
            const auto canon = fs::canonical(drv_path, ec);
            if (!ec) {
                driver = canon.filename().string();
            }
        }
        const std::string hay = to_lower(dev_name + " " + driver);
        if (hay.find(needle) != std::string::npos || hay.find("hdmi_rx") != std::string::npos) {
            nodes.push_back(DiscoveredVideoNode{"/dev/" + fname, dev_name, driver});
        }
    }
    std::sort(nodes.begin(), nodes.end(), [](const auto& a, const auto& b) {
        return a.path < b.path;
    });
    return nodes;
}

std::unique_ptr<IVideoCaptureBackend> create_v4l2_hdmirx_capture() {
#ifdef __linux__
    return std::make_unique<V4l2HdmiRxCapture>();
#else
    return std::make_unique<NonLinuxCaptureStub>();
#endif
}

}  // namespace aiyolo::vision

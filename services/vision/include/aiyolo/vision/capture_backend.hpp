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
#include <functional>
#include <memory>
#include <mutex>
#include <optional>
#include <string>
#include <vector>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

// R11/E06: 跨平台可测的流租约生命周期控制器。
// 关闭流时先将强引用移至局部对象再加锁置位，保证先解锁再释放最后一个所有者，杜绝持锁销毁 mutex 的 UB。
class StreamLeaseController {
public:
    using ReturnFn = std::function<void(int fd, std::uint32_t index)>;

    struct State {
        std::mutex mu;
        int fd = -1;
        bool active = false;
        ReturnFn return_fn;
    };

    class LeaseGuard {
    public:
        LeaseGuard(std::shared_ptr<State> st, std::uint32_t index)
            : state_(std::move(st)), index_(index) {}

        ~LeaseGuard() {
            if (!state_) return;
            std::lock_guard<std::mutex> lk(state_->mu);
            if (!state_->active || state_->fd < 0) return;
            if (state_->return_fn) {
                state_->return_fn(state_->fd, index_);
            }
        }

        LeaseGuard(const LeaseGuard&) = delete;
        LeaseGuard& operator=(const LeaseGuard&) = delete;

    private:
        std::shared_ptr<State> state_;
        std::uint32_t index_ = 0;
    };

    void open(int fd, ReturnFn return_fn) {
        close();
        auto st = std::make_shared<State>();
        st->fd = fd;
        st->active = true;
        st->return_fn = std::move(return_fn);
        state_ = std::move(st);
    }

    std::shared_ptr<void> acquire(std::uint32_t index) const {
        if (!state_) return {};
        return std::make_shared<LeaseGuard>(state_, index);
    }

    std::shared_ptr<State> state() const { return state_; }

    void close() {
        // 先将最后一个可能的 shared_ptr 所有者移到局部变量，再加锁修改状态，
        // 离开内层作用域先解锁 lk，离开 if 作用域才析构 local_state（含 mutex）。
        if (auto local_state = std::move(state_)) {
            std::lock_guard<std::mutex> lk(local_state->mu);
            local_state->active = false;
            local_state->fd = -1;
            local_state->return_fn = nullptr;
        }
    }

private:
    std::shared_ptr<State> state_;
};

struct DiscoveredVideoNode {
    std::string path;
    std::string name;
    std::string driver;
};

struct CaptureConfig {
    std::string driver_match = "hdmirx";
    std::uint32_t buffer_count = 4;
    bool use_rga = true;
    bool request_dmabuf = true;
    bool copy_cpu_data = true;  // R04: 仅在明确允许零拷贝且实际像素格式受 RGA 支持时跳过主动 CPU 拷贝
    bool hdmi_loopout = false;  // Display may import formats that RGA cannot preprocess.
};

struct DvTimingsInfo {
    bool locked = false;
    int width = 0;
    int height = 0;
    double fps = 0.0;
    std::uint64_t pixel_clock_hz = 0;
    bool interlaced = false;
};

class IVideoCaptureBackend {
public:
    virtual ~IVideoCaptureBackend() = default;
    virtual bool open(const CaptureConfig& cfg, std::string& err) = 0;
    virtual void close() = 0;
    virtual DvTimingsInfo query_timings() const = 0;
    virtual std::optional<VideoFrame> next_frame(int timeout_ms, bool& signal_lost, std::string& err) = 0;
    virtual std::uint64_t driver_dropped_frames() const = 0;
    virtual std::uint64_t signal_generation() const = 0;
    virtual std::uint32_t actual_buffer_count() const { return 0; }
};

// 按 sysfs 驱动/名称能力发现 HDMI RX 节点，不假设 /dev/video0。
std::vector<DiscoveredVideoNode> discover_hdmirx_nodes(
    const std::string& sysfs_root = "/sys/class/video4linux",
    const std::string& driver_match = "hdmirx");

std::unique_ptr<IVideoCaptureBackend> create_v4l2_hdmirx_capture();

}  // namespace aiyolo::vision

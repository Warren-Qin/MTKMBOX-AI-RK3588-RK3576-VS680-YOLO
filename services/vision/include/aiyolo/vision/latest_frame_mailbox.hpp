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

#include <condition_variable>
#include <cstdint>
#include <mutex>
#include <optional>
#include <utility>

namespace aiyolo::vision {

// 单槽最新帧邮箱：严格用于视频推理入口，避免积压造成延迟爬升。
// 严禁用于鼠标按键/位移/滚轮事件。
template <typename FrameT>
class LatestFrameMailbox {
public:
    void publish(FrameT frame) {
        std::lock_guard<std::mutex> lock(mu_);
        if (slot_.has_value()) {
            ++overwritten_count_;
        }
        slot_.emplace(std::move(frame));
        cv_.notify_one();
    }

    // 失锁或分辨率变化时清空待处理旧帧，避免推理输出过期检测框。
    void clear() {
        std::lock_guard<std::mutex> lock(mu_);
        slot_.reset();
    }

    void stop() {
        std::lock_guard<std::mutex> lock(mu_);
        stopped_ = true;
        cv_.notify_all();
    }

    std::optional<FrameT> wait_take() {
        std::unique_lock<std::mutex> lock(mu_);
        cv_.wait(lock, [this]() { return stopped_ || slot_.has_value(); });
        if (!slot_.has_value()) {
            return std::nullopt;
        }
        FrameT out = std::move(*slot_);
        slot_.reset();
        return out;
    }

    std::uint64_t overwritten_count() const {
        std::lock_guard<std::mutex> lock(mu_);
        return overwritten_count_;
    }

private:
    mutable std::mutex mu_;
    std::condition_variable cv_;
    std::optional<FrameT> slot_;
    std::uint64_t overwritten_count_ = 0;
    bool stopped_ = false;
};

}  // namespace aiyolo::vision

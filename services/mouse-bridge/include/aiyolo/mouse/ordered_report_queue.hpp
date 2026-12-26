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
#include <cstddef>
#include <cstdint>
#include <deque>
#include <mutex>
#include <optional>
#include <utility>

namespace aiyolo::mouse {

// 严格有序 FIFO 事件队列：用于鼠标位移、按键、滚轮与控制请求。
// 绝不套用视频最新帧覆盖/丢帧策略。
template <typename EventT>
class OrderedReportQueue {
public:
    explicit OrderedReportQueue(std::size_t capacity = 1024) : capacity_(capacity) {}

    bool push(EventT ev) {
        std::lock_guard<std::mutex> lock(mu_);
        if (queue_.size() >= capacity_) {
            ++overflow_reject_count_;
            return false;
        }
        queue_.push_back(std::move(ev));
        cv_.notify_one();
        return true;
    }

    std::optional<EventT> pop() {
        std::lock_guard<std::mutex> lock(mu_);
        if (queue_.empty()) {
            return std::nullopt;
        }
        EventT out = std::move(queue_.front());
        queue_.pop_front();
        return out;
    }

    void clear_on_disconnect() {
        std::lock_guard<std::mutex> lock(mu_);
        cleared_on_disconnect_ += queue_.size();
        queue_.clear();
    }

    std::size_t size() const {
        std::lock_guard<std::mutex> lock(mu_);
        return queue_.size();
    }

    std::uint64_t overflow_reject_count() const {
        std::lock_guard<std::mutex> lock(mu_);
        return overflow_reject_count_;
    }

    std::uint64_t cleared_on_disconnect() const {
        std::lock_guard<std::mutex> lock(mu_);
        return cleared_on_disconnect_;
    }

private:
    std::size_t capacity_;
    mutable std::mutex mu_;
    std::condition_variable cv_;
    std::deque<EventT> queue_;
    std::uint64_t overflow_reject_count_ = 0;
    std::uint64_t cleared_on_disconnect_ = 0;
};

}  // namespace aiyolo::mouse

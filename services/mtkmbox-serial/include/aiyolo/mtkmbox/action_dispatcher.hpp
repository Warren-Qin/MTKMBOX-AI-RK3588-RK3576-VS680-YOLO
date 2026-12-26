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

#include "aiyolo/mtkmbox/protocol.hpp"
#include <algorithm>
#include <condition_variable>
#include <deque>
#include <functional>
#include <mutex>
#include <thread>
#include <utility>

namespace aiyolo::mtkmbox {

// One ordered consumer. Serial input never waits for an IPC acknowledgement.
// Pending hold actions are level-sensitive. Press/release are discrete events.
class ActionDispatcher {
public:
    struct Status {
        std::string last_trigger = "无";
        std::string error;
        std::uint64_t dropped = 0;
    };
    using Execute = std::function<bool(const TriggerEvent&, std::string&)>;
    static constexpr std::size_t capacity = 64;

    explicit ActionDispatcher(Execute execute)
        : execute_(std::move(execute)), worker_([this] { run(); }) {}
    ~ActionDispatcher() { stop(); }
    ActionDispatcher(const ActionDispatcher&) = delete;
    ActionDispatcher& operator=(const ActionDispatcher&) = delete;

    void update(const MouseButtonState& state, std::vector<TriggerEvent> events) {
        std::lock_guard lock(mu_);
        if (stopping_) return;
        std::erase_if(queue_, [&](const TriggerEvent& e) {
            return e.edge == TriggerEdge::WhileHeld && !state.get(e.button);
        });
        for (auto& e : events) {
            if (e.edge == TriggerEdge::WhileHeld &&
                std::any_of(queue_.begin(), queue_.end(), [&](const TriggerEvent& q) {
                    return q.edge == e.edge && q.button == e.button && q.rule_id == e.rule_id;
                })) continue;
            if (queue_.size() == capacity) {
                ++status_.dropped;
                status_.error = "动作队列已满，请检查视觉服务响应";
                auto hold = std::find_if(queue_.begin(), queue_.end(), [](const auto& q) {
                    return q.edge == TriggerEdge::WhileHeld;
                });
                if (hold == queue_.end() || e.edge == TriggerEdge::WhileHeld) continue;
                queue_.erase(hold);
            }
            queue_.push_back(std::move(e));
        }
        if (!queue_.empty()) ready_.notify_one();
    }

    // A dispatched command may already have taken effect. Never replay it or
    // let an acknowledgement from the previous connection change new status.
    void reset() {
        std::lock_guard lock(mu_);
        ++generation_;
        queue_.clear();
        status_ = {};
    }
    Status status() const {
        std::lock_guard lock(mu_);
        return status_;
    }
    void stop() {
        {
            std::lock_guard lock(mu_);
            stopping_ = true;
            queue_.clear();
            ready_.notify_all();
        }
        if (worker_.joinable()) worker_.join();
    }

private:
    void run() {
        std::unique_lock lock(mu_);
        for (;;) {
            ready_.wait(lock, [this] { return stopping_ || !queue_.empty(); });
            if (stopping_) return;
            auto e = std::move(queue_.front());
            queue_.pop_front();
            const auto version = generation_;
            lock.unlock();
            std::string error;
            const bool ok = execute_(e, error);
            auto label = e.rule_name + " (" + button_name(e.button) + " -> " + e.action +
                         (ok ? " [已执行])" : " [执行失败: " + error + "])");
            lock.lock();
            if (version != generation_) continue;
            status_.last_trigger = std::move(label);
            status_.error = std::move(error);
        }
    }

    Execute execute_;
    mutable std::mutex mu_;
    std::condition_variable ready_;
    std::deque<TriggerEvent> queue_;
    Status status_;
    std::uint64_t generation_ = 0;
    bool stopping_ = false;
    std::thread worker_;
};

}  // namespace aiyolo::mtkmbox

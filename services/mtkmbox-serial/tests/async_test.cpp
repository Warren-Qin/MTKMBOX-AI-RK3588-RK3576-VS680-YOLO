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

#include "aiyolo/mtkmbox/action_dispatcher.hpp"
#include <chrono>
#include <future>
#include <stdexcept>

using namespace aiyolo::mtkmbox;
using namespace std::chrono_literals;

static void check(bool ok) {
    if (!ok) throw std::runtime_error("button dispatcher regression");
}

int main() {
    // Synthetic event spacing, including two reports in the same serial read.
    for (unsigned dt : {0, 1, 2, 5, 10}) {
        BinaryStreamParser parser;
        EdgeTriggerEngine engine(15);
        engine.set_rules({
            {"down", "down", true, MouseButton::Right, TriggerEdge::OnPress, "log_event", ""},
            {"up", "up", true, MouseButton::Right, TriggerEdge::OnRelease, "log_event", ""}
        }, 15);
        std::vector<std::uint8_t> down{'k','m','.',2,13,10,'>','>','>',' '};
        auto up = down;
        up[3] = 0;
        if (!dt) down.insert(down.end(), up.begin(), up.end());
        auto frames = parser.feed(down, 50);
        if (dt) {
            auto rest = parser.feed(up, 50 + dt);
            frames.insert(frames.end(), rest.begin(), rest.end());
        }
        check(frames.size() == 2);
        const auto a = engine.process(frames.front().buttons);
        const auto b = engine.process(frames.back().buttons);
        check(a.size() == 1 && a.front().edge == TriggerEdge::OnPress);
        check(b.size() == 1 && b.front().edge == TriggerEdge::OnRelease);
    }

    for (bool reset : {false, true}) {
        std::promise<void> started, resume, finished;
        auto gate = resume.get_future();
        std::vector<std::string> seen;
        ActionDispatcher worker([&](const TriggerEvent& e, std::string&) {
            seen.push_back(e.rule_id);
            if (e.rule_id == "first") {
                started.set_value();
                check(gate.wait_for(3s) == std::future_status::ready);
            }
            if (e.rule_id == "done") finished.set_value();
            return true;
        });
        MouseButtonState down;
        down.right = true;
        auto event = [](std::string id, TriggerEdge edge) {
            return TriggerEvent{id,id,MouseButton::Right,edge,"log_event","",0};
        };
        worker.update(down, {event("first", TriggerEdge::OnPress)});
        check(started.get_future().wait_for(2s) == std::future_status::ready);
        // Keep reading while the first IPC command is waiting for its reply.
        for (int i = 0; i < 1000; ++i)
            worker.update(down, {event("hold", TriggerEdge::WhileHeld)});
        check(worker.status().dropped == 0);
        worker.update({}, {event("up", TriggerEdge::OnRelease)});
        if (reset) {
            for (unsigned i = 0; i < ActionDispatcher::capacity; ++i)
                worker.update(down, {event("old", TriggerEdge::OnPress)});
            check(worker.status().dropped == 1);
            worker.reset();
        }
        worker.update({}, {event("done", TriggerEdge::OnRelease)});
        resume.set_value();
        check(finished.get_future().wait_for(2s) == std::future_status::ready);
        worker.stop();
        const std::vector<std::string> expected = reset ?
            std::vector<std::string>{"first","done"} :
            std::vector<std::string>{"first","up","done"};
        check(seen == expected);
    }
}

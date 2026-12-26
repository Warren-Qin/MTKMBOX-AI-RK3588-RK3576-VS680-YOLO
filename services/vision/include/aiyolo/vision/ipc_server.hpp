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

#include <functional>
#include <string>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

// 将 DetectionFrame 序列化为符合 schemas/detection_frame.schema.json 的单行 JSON。
std::string serialize_detection_frame_json(const DetectionFrame& frame);

// 将运行时统计摘要序列化为单行 JSON，供 Unix Socket IPC 返回给 control-api。
std::string serialize_runtime_status_json(
    bool running,
    bool signal_locked,
    const std::string& active_model_id,
    const std::string& preprocess_path,
    const RuntimeCounters& counters,
    const std::string& last_error);

// 基于 Unix Domain Socket 的本地受限 JSONL IPC 服务端（仅支持 Linux）。
class VisionIpcServer {
public:
    using CommandHandler = std::function<std::string(const std::string& line)>;

    explicit VisionIpcServer(std::string socket_path);
    ~VisionIpcServer();

    bool start(CommandHandler handler, std::string& err);
    void stop();
    void poll_once(int timeout_ms);

private:
    std::string socket_path_;
    int listen_fd_ = -1;
    CommandHandler handler_;
};

}  // namespace aiyolo::vision

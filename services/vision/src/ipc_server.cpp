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

#include "aiyolo/vision/ipc_server.hpp"

#include <cerrno>
#include <cstring>
#include <iomanip>
#include <sstream>

#ifdef __linux__
#include <poll.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <unistd.h>
#endif

namespace aiyolo::vision {
namespace {

std::string json_escape(const std::string& s) {
    std::ostringstream oss;
    for (unsigned char c : s) {
        switch (c) {
            case '"': oss << "\\\""; break;
            case '\\': oss << "\\\\"; break;
            case '\n': oss << "\\n"; break;
            case '\r': oss << "\\r"; break;
            case '\t': oss << "\\t"; break;
            default:
                if (c < 0x20) {
                    oss << "\\u" << std::hex << std::setw(4) << std::setfill('0') << static_cast<int>(c) << std::dec;
                } else {
                    oss << static_cast<char>(c);
                }
        }
    }
    return oss.str();
}

const char* preprocess_path_name(PreprocessPath p) {
    switch (p) {
        case PreprocessPath::RgaDmabuf: return "rga_dmabuf";
        case PreprocessPath::RgaCopy: return "rga_copy";
        case PreprocessPath::CpuRef: return "cpu_ref";
        case PreprocessPath::Simulated: return "simulated";
    }
    return "cpu_ref";
}

}  // namespace

std::string serialize_detection_frame_json(const DetectionFrame& f) {
    std::ostringstream oss;
    oss << std::fixed << std::setprecision(3);
    oss << "{\"frame_id\":" << f.frame_id
        << ",\"signal_generation\":" << f.signal_generation
        << ",\"monotonic_ts_ns\":" << f.monotonic_ts_ns
        << ",\"roi_changed_ns\":" << f.roi_changed_ns
        << ",\"simulated\":" << (f.simulated ? "true" : "false")
        << ",\"vision_instance_id\":\"" << json_escape(f.vision_instance_id) << "\""
        << ",\"source_width\":" << f.source_width
        << ",\"source_height\":" << f.source_height
        << ",\"model_id\":\"" << json_escape(f.model_id) << "\""
        << ",\"model_sha256\":\"" << json_escape(f.model_sha256) << "\""
        << ",\"model_manifest_sha256\":\"" << json_escape(f.model_manifest_sha256) << "\""
        << ",\"preprocess_path\":\"" << preprocess_path_name(f.preprocess_path) << "\""
        << ",\"roi_px\":{\"x\":" << f.roi_px.x << ",\"y\":" << f.roi_px.y
        << ",\"width\":" << f.roi_px.width << ",\"height\":" << f.roi_px.height << "}"
        << ",\"letterbox\":{\"input_width\":" << f.letterbox.input_width
        << ",\"input_height\":" << f.letterbox.input_height
        << ",\"scale\":" << std::setprecision(6) << f.letterbox.scale << std::setprecision(3)
        << ",\"pad_x\":" << f.letterbox.pad_x
        << ",\"pad_y\":" << f.letterbox.pad_y << "}"
        << ",\"boxes\":[";
    for (std::size_t i = 0; i < f.boxes.size(); ++i) {
        const auto& b = f.boxes[i];
        if (i > 0) oss << ",";
        oss << "{\"x1\":" << b.x1 << ",\"y1\":" << b.y1
            << ",\"x2\":" << b.x2 << ",\"y2\":" << b.y2
            << ",\"score\":" << std::setprecision(4) << b.score << std::setprecision(3)
            << ",\"class_id\":" << b.class_id
            << ",\"class_name\":\"" << json_escape(b.class_name) << "\""
            << ",\"track_id\":" << b.track_id
            << ",\"appearance_sim\":" << std::setprecision(3) << b.appearance_sim
            << ",\"is_locked_target\":" << (b.is_locked_target ? "true" : "false")
            << ",\"is_predicted\":" << (b.is_predicted ? "true" : "false") << "}";
    }
    oss << "],\"timings_ms\":{\"capture_wait_ms\":" << f.timings_ms.capture_wait_ms
        << ",\"queue_wait_ms\":" << f.timings_ms.queue_wait_ms
        << ",\"preprocess_ms\":" << f.timings_ms.preprocess_ms
        << ",\"infer_ms\":" << f.timings_ms.infer_ms
        << ",\"postprocess_ms\":" << f.timings_ms.postprocess_ms
        << ",\"board_total_ms\":" << f.timings_ms.board_total_ms << "}}";
    return oss.str();
}

std::string serialize_runtime_status_json(
    bool running,
    bool signal_locked,
    const std::string& active_model_id,
    const std::string& preprocess_path,
    const RuntimeCounters& counters,
    const std::string& last_error) {
    std::ostringstream oss;
    oss << "{\"running\":" << (running ? "true" : "false")
        << ",\"signal_locked\":" << (signal_locked ? "true" : "false")
        << ",\"signal_generation\":" << counters.signal_generation
        << ",\"captured_frames\":" << counters.captured_frames
        << ",\"driver_dropped_frames\":" << counters.driver_dropped_frames
        << ",\"infer_skipped_stale_frames\":" << counters.infer_skipped_stale_frames
        << ",\"inferred_frames\":" << counters.inferred_frames
        << ",\"preview_dropped_frames\":" << counters.preview_dropped_frames
        << ",\"active_model_id\":\"" << json_escape(active_model_id) << "\""
        << ",\"preprocess_path\":\"" << json_escape(preprocess_path) << "\""
        << ",\"last_error\":\"" << json_escape(last_error) << "\"}";
    return oss.str();
}

VisionIpcServer::VisionIpcServer(std::string socket_path) : socket_path_(std::move(socket_path)) {}
VisionIpcServer::~VisionIpcServer() { stop(); }

bool VisionIpcServer::start(CommandHandler handler, std::string& err) {
    handler_ = std::move(handler);
#ifdef __linux__
    ::unlink(socket_path_.c_str());
    listen_fd_ = ::socket(AF_UNIX, SOCK_STREAM, 0);
    if (listen_fd_ < 0) {
        err = std::string("socket(AF_UNIX) failed: ") + std::strerror(errno);
        return false;
    }
    sockaddr_un addr{};
    addr.sun_family = AF_UNIX;
    if (socket_path_.size() >= sizeof(addr.sun_path)) {
        err = "socket path too long";
        stop();
        return false;
    }
    std::strncpy(addr.sun_path, socket_path_.c_str(), sizeof(addr.sun_path) - 1);
    if (::bind(listen_fd_, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) < 0) {
        err = std::string("bind failed: ") + std::strerror(errno);
        stop();
        return false;
    }
    ::chmod(socket_path_.c_str(), 0660);
    if (::listen(listen_fd_, 8) < 0) {
        err = std::string("listen failed: ") + std::strerror(errno);
        stop();
        return false;
    }
    return true;
#else
    err = "Unix domain socket IPC requires Linux";
    return false;
#endif
}

void VisionIpcServer::stop() {
#ifdef __linux__
    if (listen_fd_ >= 0) {
        ::close(listen_fd_);
        listen_fd_ = -1;
        ::unlink(socket_path_.c_str());
    }
#endif
}

void VisionIpcServer::poll_once(int timeout_ms) {
#ifdef __linux__
    if (listen_fd_ < 0) return;
    pollfd pfd{};
    pfd.fd = listen_fd_;
    pfd.events = POLLIN;
    if (::poll(&pfd, 1, timeout_ms) <= 0) return;
    const int client = ::accept(listen_fd_, nullptr, nullptr);
    if (client < 0) return;
    char buf[4096];
    const ssize_t n = ::read(client, buf, sizeof(buf) - 1);
    if (n > 0 && handler_) {
        buf[n] = '\0';
        std::string req(buf);
        while (!req.empty() && (req.back() == '\n' || req.back() == '\r')) req.pop_back();
        const std::string resp = handler_(req) + "\n";
        std::size_t off = 0;
        while (off < resp.size()) {
            const ssize_t w = ::write(client, resp.data() + off, resp.size() - off);
            if (w <= 0) {
                if (w < 0 && errno == EINTR) continue;
                break;
            }
            off += static_cast<std::size_t>(w);
        }
    }
    ::close(client);
#else
    (void)timeout_ms;
#endif
}

}  // namespace aiyolo::vision

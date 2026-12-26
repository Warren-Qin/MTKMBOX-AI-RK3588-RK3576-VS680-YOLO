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

#include <algorithm>
#include "aiyolo/mtkmbox/personal_curve.hpp"
#include <array>
#include "aiyolo/mtkmbox/circle_test.hpp"
#include "aiyolo/mtkmbox/action_dispatcher.hpp"
#include <atomic>
#include <chrono>
#include <condition_variable>
#include <csignal>
#include <cstdint>
#include <cstring>
#include <fstream>
#include <iostream>
#include <mutex>
#include <sstream>
#include <string>
#include <thread>
#include <vector>

#ifdef __linux__
#include <poll.h>
#include <sys/eventfd.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/un.h>
#include <unistd.h>
#endif

#include "aiyolo/mtkmbox/protocol.hpp"

namespace {

std::atomic<bool> g_running{true};

void handle_signal(int) {
    g_running.store(false);
}

std::uint64_t monotonic_now_us() {
    const auto now = std::chrono::steady_clock::now().time_since_epoch();
    return static_cast<std::uint64_t>(std::chrono::duration_cast<std::chrono::microseconds>(now).count());
}

std::string json_esc(const std::string& s) {
    std::ostringstream oss;
    for (unsigned char c : s) {
        switch (c) {
            case '"': oss << "\\\""; break;
            case '\\': oss << "\\\\"; break;
            case '\n': oss << "\\n"; break;
            case '\r': oss << "\\r"; break;
            case '\t': oss << "\\t"; break;
            default:
                if (c >= 0x20) oss << static_cast<char>(c);
                break;
        }
    }
    return oss.str();
}

// R14: 发送并核验同机受限 Unix Socket 指令回执，绝不把通信失败伪装为触发成功
bool send_local_unix_cmd(const std::string& sock_path, const std::string& cmd, std::string& err) {
#ifdef __linux__
    const int fd = ::socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) {
        err = "socket(AF_UNIX) failed";
        return false;
    }
    timeval tv{};
    tv.tv_sec = 0;
    tv.tv_usec = 200000;  // 200ms
    ::setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    ::setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));
    sockaddr_un addr{};
    addr.sun_family = AF_UNIX;
    if (sock_path.size() >= sizeof(addr.sun_path)) {
        ::close(fd);
        err = "socket path too long";
        return false;
    }
    std::strncpy(addr.sun_path, sock_path.c_str(), sizeof(addr.sun_path) - 1);
    if (::connect(fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) != 0) {
        ::close(fd);
        err = "无法连接视觉服务 IPC";
        return false;
    }
    const std::string line = cmd + "\n";
    if (::write(fd, line.data(), line.size()) != static_cast<ssize_t>(line.size())) {
        ::close(fd);
        err = "写入视觉服务 IPC 失败";
        return false;
    }
    char resp[256]{};
    const ssize_t n = ::read(fd, resp, sizeof(resp) - 1);
    ::close(fd);
    if (n <= 0) {
        err = "视觉服务 IPC 未返回确认";
        return false;
    }
    const std::string reply(resp, static_cast<std::size_t>(n));
    if (reply.find("\"ok\":true") == std::string::npos) {
        err = "视觉服务拒绝执行动作: " + reply;
        return false;
    }
    return true;
#else
    (void)sock_path;
    (void)cmd;
    err = "Unix domain socket IPC requires Linux";
    return false;
#endif
}

struct MtkmboxRunConfig {
    bool enabled = true;
    std::string port_path;
    int baud_rate = 4000000;
    std::string protocol = "auto";
    int poll_interval_ms = 20;
    std::uint64_t debounce_ms = 15;
    std::vector<aiyolo::mtkmbox::TriggerRule> triggers, circles;
};

std::string extract_json_str(const std::string& text, const std::string& key, const std::string& def) {
    const std::string needle = "\"" + key + "\"";
    const auto kpos = text.find(needle);
    if (kpos == std::string::npos) return def;
    const auto colon = text.find(':', kpos + needle.size());
    if (colon == std::string::npos) return def;
    const auto q1 = text.find('"', colon + 1);
    if (q1 == std::string::npos) return def;
    const auto q2 = text.find('"', q1 + 1);
    if (q2 == std::string::npos) return def;
    return text.substr(q1 + 1, q2 - q1 - 1);
}

int extract_json_int(const std::string& text, const std::string& key, int def) {
    const std::string needle = "\"" + key + "\"";
    const auto kpos = text.find(needle);
    if (kpos == std::string::npos) return def;
    const auto colon = text.find(':', kpos + needle.size());
    if (colon == std::string::npos) return def;
    std::size_t p = colon + 1;
    while (p < text.size() && (text[p] == ' ' || text[p] == '\t' || text[p] == '\n' || text[p] == '\r')) ++p;
    if (p >= text.size()) return def;
    try {
        return std::stoi(text.substr(p));
    } catch (...) {
        return def;
    }
}

bool extract_json_bool(const std::string& text, const std::string& key, bool def) {
    const std::string needle = "\"" + key + "\"";
    const auto kpos = text.find(needle);
    if (kpos == std::string::npos) return def;
    const auto colon = text.find(':', kpos + needle.size());
    if (colon == std::string::npos) return def;
    const auto tpos = text.find("true", colon + 1);
    const auto fpos = text.find("false", colon + 1);
    if (tpos != std::string::npos && (fpos == std::string::npos || tpos < fpos) && tpos - colon < 12) return true;
    if (fpos != std::string::npos && fpos - colon < 12) return false;
    return def;
}

aiyolo::mtkmbox::MouseButton parse_btn(const std::string& s) {
    using aiyolo::mtkmbox::MouseButton;
    if (s == "left") return MouseButton::Left;
    if (s == "right") return MouseButton::Right;
    if (s == "middle") return MouseButton::Middle;
    if (s == "side2") return MouseButton::Side2;
    return MouseButton::Side1;
}

aiyolo::mtkmbox::TriggerEdge parse_edge(const std::string& s) {
    using aiyolo::mtkmbox::TriggerEdge;
    if (s == "on_release") return TriggerEdge::OnRelease;
    if (s == "while_held") return TriggerEdge::WhileHeld;
    return TriggerEdge::OnPress;
}

bool load_mtkmbox_config(const std::string& path, MtkmboxRunConfig& out) {
    std::ifstream ifs(path);
    if (!ifs.is_open()) return false;
    std::ostringstream oss;
    oss << ifs.rdbuf();
    const std::string full = oss.str();
    const auto mpos = full.find("\"mtkmbox\"");
    if (mpos == std::string::npos) return false;
    const auto bstart = full.find('{', mpos);
    if (bstart == std::string::npos) return false;

    int depth = 0;
    std::size_t bend = std::string::npos;
    for (std::size_t i = bstart; i < full.size(); ++i) {
        if (full[i] == '{') ++depth;
        else if (full[i] == '}') {
            --depth;
            if (depth == 0) {
                bend = i;
                break;
            }
        }
    }
    if (bend == std::string::npos) return false;
    const std::string sec = full.substr(bstart, bend - bstart + 1);

    out.enabled = extract_json_bool(sec, "enabled", true);
    out.port_path = extract_json_str(sec, "port_path", out.port_path);
    out.protocol = extract_json_str(sec, "protocol", out.protocol);
    out.baud_rate = extract_json_int(sec, "baud_rate", out.baud_rate);
    out.poll_interval_ms = std::clamp(extract_json_int(sec, "poll_interval_ms", out.poll_interval_ms), 1, 500);
    out.debounce_ms = static_cast<std::uint64_t>(std::max(0, extract_json_int(sec, "debounce_ms", 15)));

    out.triggers.clear();
    out.circles.clear();
    const auto tpos = sec.find("\"triggers\"");
    if (tpos != std::string::npos) {
        const auto astart = sec.find('[', tpos);
        const auto aend = (astart != std::string::npos) ? sec.find(']', astart) : std::string::npos;
        if (astart != std::string::npos && aend != std::string::npos) {
            std::size_t cur = astart + 1;
            while (cur < aend) {
                const auto o1 = sec.find('{', cur);
                if (o1 == std::string::npos || o1 >= aend) break;
                const auto o2 = sec.find('}', o1);
                if (o2 == std::string::npos || o2 > aend) break;
                const std::string obj = sec.substr(o1, o2 - o1 + 1);
                aiyolo::mtkmbox::TriggerRule r;
                r.id = extract_json_str(obj, "id", "");
                r.name = extract_json_str(obj, "name", "");
                r.enabled = extract_json_bool(obj, "enabled", true);
                r.button = parse_btn(extract_json_str(obj, "button", "side1"));
                r.edge = parse_edge(extract_json_str(obj, "edge", "on_press"));
                r.action = extract_json_str(obj, "action", "log_event");
                r.target = extract_json_str(obj, "target", "");
                if (r.action == "circle_test") {
                    const auto btn = extract_json_str(obj, "button", "");
                    if (extract_json_bool(obj, "enabled", false) &&
                        (btn == "left" || btn == "right" || btn == "middle" ||
                         btn == "side1" || btn == "side2"))
                        out.circles.push_back(std::move(r));
                } else if (!r.action.empty()) out.triggers.push_back(std::move(r));
                cur = o2 + 1;
            }
        }
    }
    return true;
}

[[maybe_unused]] std::string serialize_ports_json(const std::vector<aiyolo::mtkmbox::SerialPortCandidate>& ports) {
    std::ostringstream oss;
    oss << "[";
    for (std::size_t i = 0; i < ports.size(); ++i) {
        if (i > 0) oss << ",";
        oss << "{\"device\":\"" << json_esc(ports[i].path) << "\""
            << ",\"description\":\"" << (ports[i].is_ch343_candidate ? "CH343 USB Serial" : "Non-CH343 USB Serial") << "\""
            << ",\"vid\":\"" << json_esc(ports[i].vid) << "\""
            << ",\"pid\":\"" << json_esc(ports[i].pid) << "\""
            << ",\"is_ch343_candidate\":" << (ports[i].is_ch343_candidate ? "true" : "false") << "}";
    }
    oss << "]";
    return oss.str();
}

// Only change the device speed after a valid version AND an explicit report
// of the working speed. A host-side termios setting is not a device ACK.
std::string query_line(aiyolo::mtkmbox::LinuxSerialPort& port, const std::string& command,
                       std::string& error) {
    if (!port.write_all(command + "\r\n", error)) return {};
    std::string raw;
    const auto until = monotonic_now_us() + 200000;
    while (g_running.load() && raw.size() < 2048) {
        const auto now = monotonic_now_us();
        if (now >= until) break;
        std::uint8_t buf[512];
        bool disconnected = false;
        const int ms = static_cast<int>((until - now + 999) / 1000);
        const auto n = port.read_poll(buf, sizeof(buf), ms, disconnected, error);
        if (disconnected) return {};
        raw.append(reinterpret_cast<const char*>(buf), n);
        if (raw.find(">>>") != std::string::npos) break;
    }
    return raw;
}

int connect_verified(aiyolo::mtkmbox::LinuxSerialPort& port, const std::string& path,
                     int requested, const std::string& protocol, int prior,
                     aiyolo::mtkmbox::VersionProbeResult& result, std::string& error) {
    auto probe = [&](int speed) {
        error.clear();
        if (!port.open(path, speed, error)) return false;
        result = aiyolo::mtkmbox::parse_version_reply(query_line(port, "km.version()", error));
        if ((result.protocol == "makcu_ascii" || result.protocol == "ferrum_ascii") &&
            (protocol.empty() || protocol == "auto" || protocol == result.protocol)) return true;
        port.close();
        if (error.empty()) error = "未收到与所选协议匹配的版本响应";
        return false;
    };
    if (probe(requested)) return requested;
    // A failed strict protocol check must never trigger a device mutation.
    std::vector<int> alternatives;
    for (int rate : {prior, 115200, 4000000}) {
        if (rate > 0 && rate != requested &&
            std::find(alternatives.begin(), alternatives.end(), rate) == alternatives.end())
            alternatives.push_back(rate);
    }
    for (int speed : alternatives) {
        if (!g_running.load() || !probe(speed)) continue;
        if (result.protocol != "makcu_ascii") return speed;
        const auto reply = query_line(port, "km.baud()", error);
        const auto expected = "km.baud(" + std::to_string(speed) + ")";
        if (reply.find(expected) == std::string::npos || !g_running.load()) return speed;
        if (!port.write_all("km.baud(" + std::to_string(requested) + ")\r\n", error)) return 0;
        std::this_thread::sleep_for(std::chrono::milliseconds(80));
        if (probe(requested)) return requested;
        if (probe(speed)) return speed;
        return 0;
    }
    return 0;
}

}  // namespace

int main(int argc, char** argv) {
#ifdef __linux__
    std::signal(SIGPIPE, SIG_IGN);
#endif
    std::signal(SIGINT, handle_signal);
    std::signal(SIGTERM, handle_signal);

    std::string mode = "probe";
    std::string port_override;
    int baud_override = 0;
    std::string config_path = "/var/lib/aiyolo/config.json";
    std::string socket_path = "/run/aiyolo-mtkmbox/mtkmbox.sock";
    std::string vision_socket = "/run/aiyolo-vision/vision.sock";

    for (int i = 1; i < argc; ++i) {
        const std::string arg = argv[i];
        if (arg == "--mode" && i + 1 < argc) {
            mode = argv[++i];
        } else if (arg == "--port" && i + 1 < argc) {
            port_override = argv[++i];
        } else if (arg == "--baud" && i + 1 < argc) {
            baud_override = std::stoi(argv[++i]);
        } else if (arg == "--config" && i + 1 < argc) {
            config_path = argv[++i];
        } else if (arg == "--socket" && i + 1 < argc) {
            socket_path = argv[++i];
        } else if (arg == "--vision-socket" && i + 1 < argc) {
            vision_socket = argv[++i];
        } else if (arg == "--help" || arg == "-h") {
            std::cout << "Usage: aiyolo-mtkmbox [--mode probe|run] [--port /dev/ttyACM0] [--baud 115200] "
                         "[--config /var/lib/aiyolo/config.json] [--socket /run/aiyolo-mtkmbox/mtkmbox.sock]\n";
            return 0;
        }
    }

    const auto init_ports = aiyolo::mtkmbox::discover_ch343_serial_ports();
    std::cout << "[aiyolo-mtkmbox] mode=" << mode
              << " candidates=" << init_ports.size() << "\n";
    for (const auto& p : init_ports) {
        std::cout << "  - " << p.path << " vid=" << p.vid << " pid=" << p.pid
                  << " ch343=" << (p.is_ch343_candidate ? "yes" : "no") << "\n";
    }
    if (mode == "probe") {
        return 0;
    }

    std::mutex state_mu;
    MtkmboxRunConfig cfg;
    load_mtkmbox_config(config_path, cfg);
    if (!port_override.empty()) cfg.port_path = port_override;
    if (baud_override > 0) cfg.baud_rate = baud_override;

    // Fixed, short-lived permit from control-api, bound to a physical press.
    // One point command at a time. Only the serial thread writes the port.
    struct PointRequest {
        unsigned bit = 0, press = 0;
        int dx = 0, dy = 0;
        std::uint64_t frame = 0, deadline = 0;
        bool pending = false, written = false, expired = false, sample = false, busy = false;
    } point;
    // Service lifetime, under state_mu. Keep counters across a link reset.
    struct {
        std::uint64_t handshakes{}, disconnects{}, busy{}, expired{}, writes{}, failures{};
        std::uint64_t side1_up{}, side2_up{}, last_write{}, last_gap{}, last_fault{};
        std::uint64_t window_start{}, window_count{}, peak_per_second{};
        std::string reason;
    } link;
    std::condition_variable point_done;
#ifdef __linux__
    // Wake the sole serial owner without polling continuously or issuing I/O from IPC.
    const int point_wake = ::eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
    if (point_wake < 0) std::cerr << "eventfd unavailable, using serial poll timeout\n";
#else
    const int point_wake = -1;
#endif
    std::array<std::uint64_t, 5> moved_frame{};
    unsigned permit = 0;
    std::uint64_t permit_until = 0;
    std::array<std::uint64_t, 5> pressed_at{};
    std::atomic<std::uint64_t> circle_writes{0};
    std::atomic<bool> reload_requested{false};
    bool connected = false;
    bool handshake_ok = false;
    aiyolo::mtkmbox::PersonalCurve curve;
    std::string active_port;
    int active_baud = 0;
    std::string detected_protocol = "等待接入 CH343 串口";
    aiyolo::mtkmbox::MouseButtonState buttons;
    std::uint64_t last_update_us = 0;
    std::array<std::uint32_t, 5> presses{};
    std::uint8_t mask = 0;
    aiyolo::mtkmbox::ActionDispatcher actions([&](const auto& ev, std::string& error) {
        if (ev.action == "toggle_detection") return send_local_unix_cmd(vision_socket, "TOGGLE", error);
        if (ev.action == "start_detection") return send_local_unix_cmd(vision_socket, "RESUME", error);
        if (ev.action == "stop_detection") return send_local_unix_cmd(vision_socket, "PAUSE", error);
        if (ev.action == "log_event") return true;
        error = "动作 '" + ev.action + "' 尚未接入板端执行通道";
        return false;
    });
    std::string last_error;

    aiyolo::mtkmbox::EdgeTriggerEngine trigger_engine(cfg.debounce_ms);
    trigger_engine.set_rules(cfg.triggers, cfg.debounce_ms);

    // 启动受限本地 Unix Socket IPC 线程供 aiyolo-ctl 查询串口实时状态与硬件自检信息（R16）
    std::thread ipc_thread([&]() {
#ifdef __linux__
        ::unlink(socket_path.c_str());
        const int listen_fd = ::socket(AF_UNIX, SOCK_STREAM, 0);
        if (listen_fd < 0) return;
        sockaddr_un addr{};
        addr.sun_family = AF_UNIX;
        if (socket_path.size() >= sizeof(addr.sun_path)) {
            ::close(listen_fd);
            return;
        }
        std::strncpy(addr.sun_path, socket_path.c_str(), sizeof(addr.sun_path) - 1);
        if (::bind(listen_fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) < 0) {
            ::close(listen_fd);
            return;
        }
        ::chmod(socket_path.c_str(), 0660);
        if (::listen(listen_fd, 8) < 0) {
            ::close(listen_fd);
            ::unlink(socket_path.c_str());
            return;
        }
        while (g_running.load()) {
            pollfd pfd{listen_fd, POLLIN, 0};
            if (::poll(&pfd, 1, 100) <= 0) continue;
            const int cli = ::accept(listen_fd, nullptr, nullptr);
            if (cli < 0) continue;
            timeval deadline{0, 100000};
            ::setsockopt(cli, SOL_SOCKET, SO_RCVTIMEO, &deadline, sizeof(deadline));
            ::setsockopt(cli, SOL_SOCKET, SO_SNDTIMEO, &deadline, sizeof(deadline));
            // A 3856-byte PSTR fits in a single bounded hex line. Stream
            // sockets may split it at any byte, including inside the prefix.
            char buf[8192];
            ssize_t n = ::read(cli, buf, sizeof(buf) - 1);
            while (n>0 && static_cast<std::size_t>(n)<sizeof(buf)-1 && buf[n-1]!='\n' &&
                   std::string_view(buf,n).starts_with("C")) {
                auto more=::read(cli,buf+n,sizeof(buf)-1-n);
                if (more<=0) { n=0; break; }
                n+=more;
            }
            if (n > 0) {
                buf[n] = '\0';
                std::string cmd(buf);
                while (!cmd.empty() && (cmd.back() == '\n' || cmd.back() == '\r')) cmd.pop_back();
                std::string resp;
                if (cmd=="CURVE" || cmd.starts_with("CURVE ")) {
                    std::lock_guard<std::mutex> lk(state_mu);
                    bool ok = connected && handshake_ok;
                    if (cmd!="CURVE") {
                        ok = ok && !mask && !permit && !point.pending && !reload_requested &&
                            curve.start(cmd.substr(6),monotonic_now_us());
                        if (ok && point_wake>=0) (void)::eventfd_write(point_wake,1);
                    }
                    resp=std::string("{\"ok\":")+(ok?"true":"false")+
                        ",\"connected\":"+(connected?"true":"false")+",\"curve\":"+curve.json()+"}\n";
                } else if (cmd == "BUTTONS") {
                    // No port enumeration or motion data on the live UI path.
                    std::ostringstream out;
                    {
                        std::lock_guard<std::mutex> lk(state_mu);
                        out << "{\"connected\":" << (connected ? "true" : "false")
                            << ",\"mask\":" << static_cast<unsigned>(mask)
                            << ",\"presses\":[" << presses[0] << ',' << presses[1] << ','
                            << presses[2] << ',' << presses[3] << ',' << presses[4] << "]"
                            << ",\"pressed_at_us\":[" << pressed_at[0] << ',' << pressed_at[1] << ','
                            << pressed_at[2] << ',' << pressed_at[3] << ',' << pressed_at[4] << "]}";
                    }
                    resp = out.str() + "\n";
                } else if (cmd=="SAMPLE_SHORT" || cmd=="SAMPLE_LONG") {
                    // One fixed test per fresh, exclusive physical middle press.
                    std::unique_lock<std::mutex> lk(state_mu);
                    const auto now=monotonic_now_us();
                    auto middle=[](const auto& r){return r.enabled && static_cast<unsigned>(r.button)==2;};
                    bool ok=connected && handshake_ok && mask==4 && !permit && !curve.busy() &&
                        !point.pending && !moved_frame[2] && now-pressed_at[2]<850000 &&
                        !std::any_of(cfg.triggers.begin(),cfg.triggers.end(),middle) &&
                        !std::any_of(cfg.circles.begin(),cfg.circles.end(),middle);
                    if (ok) {
                        point={2,presses[2],cmd=="SAMPLE_SHORT"?35:240,0,1,now+30000,true,false,false,true};
                        if (point_wake>=0) (void)::eventfd_write(point_wake,1);
                        point_done.wait_for(lk,std::chrono::milliseconds(35),[&]{return !point.pending;});
                        point.pending=false;
                        ok=point.written;
                    }
                    resp=ok?"{\"ok\":true}\n":"{\"ok\":false}\n";
                } else if (cmd.rfind("AUTO_POINT ", 0) == 0 || cmd.rfind("AUTO_POINT_UNTIL ", 0) == 0) {
                    const bool timed = cmd.rfind("AUTO_POINT_UNTIL ", 0) == 0;
                    std::istringstream input(cmd.substr(cmd.find(' ') + 1));
                    unsigned bit = 0, count = 0;
                    std::uint64_t frame = 0;
                    int dx = 0, dy = 0;
                    std::string extra;
                    bool ok = false, expired = false, busy = false;
                    std::int64_t until_us = 0;
                    std::unique_lock<std::mutex> lk(state_mu);
                    if ((input >> bit >> count >> frame >> dx >> dy) &&
                        (!timed || ((input >> until_us) && until_us > 0)) && !(input >> extra) &&
                        bit < presses.size() && count && count == presses[bit] &&
                        frame > moved_frame[bit] && (mask & (1u << bit)) && connected &&
                        !permit && !curve.transferring() &&
                        detected_protocol.rfind("makcu_ascii", 0) == 0 &&
                        dx >= -8192 && dx <= 8192 && dy >= -8192 && dy <= 8192 && (dx || dy)) {
                        const auto now = monotonic_now_us();
                        auto deadline = now + 30000;
                        if (timed) deadline = std::min(deadline, static_cast<std::uint64_t>(until_us));
                        expired = now >= deadline;
                        if (!expired) {
                            point = {bit, count, dx, dy, frame, deadline, true, false, false};
                            if (point_wake >= 0) (void)::eventfd_write(point_wake, 1);
                            // Both cancellation and the only write are under state_mu.
                            // A still pending request was never written. Cancel it before
                            // releasing the lock so a later wake cannot execute it.
                            if (!point_done.wait_for(lk, std::chrono::milliseconds(35), [&]{ return !point.pending; }))
                                point.expired = true;
                            point.pending = false;
                            ok = point.written;
                            expired = point.expired;
                            busy = point.busy;
                        }
                    }
                    if (expired && !busy) ++link.expired;
                    resp = ok ? "{\"ok\":true}\n" : busy ? "{\"ok\":false,\"expired\":true,\"busy\":true}\n" :
                        expired ? "{\"ok\":false,\"expired\":true}\n" : "{\"ok\":false}\n";
                } else if (cmd == "AUTO_STOP" || cmd.rfind("AUTO_CIRCLE ", 0) == 0) {
                    std::lock_guard<std::mutex> lk(state_mu);
                    bool ok = cmd == "AUTO_STOP";
                    if (ok) {
                        permit = 0;
                    } else {
                        std::istringstream input(cmd.substr(12));
                        unsigned bit = 0, count = 0;
                        if ((input >> bit >> count) && bit < presses.size() && count &&
                            count == presses[bit] && (mask & (1u << bit)) && connected && !curve.transferring() &&
                            monotonic_now_us() - pressed_at[bit] < 30000000 &&
                            detected_protocol.rfind("makcu_ascii", 0) == 0) {
                            ok = std::none_of(cfg.circles.begin(), cfg.circles.end(), [&](const auto& r) {
                                return r.enabled && (mask & (1u << static_cast<unsigned>(r.button)));
                            });
                            if (ok) {
                                permit = 1u << bit;
                                permit_until = std::min(monotonic_now_us() + 160000, pressed_at[bit] + 30000000);
                            }
                        }
                    }
                    resp = ok ? "{\"ok\":true}\n" : "{\"ok\":false}\n";
                } else if (cmd == "STATUS") {
                    const auto ports = aiyolo::mtkmbox::discover_ch343_serial_ports();
                    int ch343_cnt = 0;
                    for (const auto& pt : ports) {
                        if (pt.is_ch343_candidate) ++ch343_cnt;
                    }
                    const auto action = actions.status();
                    std::lock_guard<std::mutex> lk(state_mu);
                    std::ostringstream oss;
                    oss << "{\"running\":true"
                        << ",\"enabled\":" << (cfg.enabled ? "true" : "false")
                        << ",\"connected\":" << (connected ? "true" : "false")
                        << ",\"handshake_ok\":" << (handshake_ok ? "true" : "false")
                        << ",\"port_path\":\"" << json_esc(active_port.empty() ? cfg.port_path : active_port) << "\""
                        << ",\"baud_rate\":" << cfg.baud_rate
                        << ",\"active_baud_rate\":" << active_baud
                        << ",\"baud_fallback\":" << (active_baud && active_baud != cfg.baud_rate ? "true" : "false")
                        << ",\"poll_interval_ms\":" << cfg.poll_interval_ms
                        << ",\"protocol\":\"" << json_esc(cfg.protocol) << "\""
                        << ",\"detected_protocol\":\"" << json_esc(detected_protocol) << "\""
                        << ",\"curve\":" << curve.json()
                        << ",\"buttons\":{\"left\":" << (buttons.left ? "true" : "false")
                        << ",\"right\":" << (buttons.right ? "true" : "false")
                        << ",\"middle\":" << (buttons.middle ? "true" : "false")
                        << ",\"side1\":" << (buttons.side1 ? "true" : "false")
                        << ",\"side2\":" << (buttons.side2 ? "true" : "false") << "}"
                        << ",\"last_button_update_us\":" << last_update_us
                        << ",\"circle_writes\":" << circle_writes.load()
                        << ",\"follow_link\":{\"handshakes\":" << link.handshakes
                        << ",\"disconnects\":" << link.disconnects << ",\"writes\":" << link.writes
                        << ",\"busy\":" << link.busy << ",\"expired\":" << link.expired
                        << ",\"failures\":" << link.failures << ",\"last_gap_us\":" << link.last_gap
                        << ",\"peak_per_second\":" << link.peak_per_second
                        << ",\"side1_up\":" << link.side1_up << ",\"side2_up\":" << link.side2_up
                        << ",\"last_fault\":\"" << json_esc(link.reason) << "\""
                        << ",\"fault_age_ms\":" << (link.last_fault ? (monotonic_now_us()-link.last_fault)/1000 : 0) << "}"
                        << ",\"action_drops\":" << action.dropped
                        << ",\"last_trigger\":\"" << json_esc(action.last_trigger) << "\""
                        << ",\"last_error\":\"" << json_esc(last_error.empty() ? action.error : last_error) << "\""
                        << ",\"hardware\":{\"ch343_count\":" << ch343_cnt
                        << ",\"total_serial_count\":" << ports.size()
                        << ",\"handshake_ok\":" << (handshake_ok ? "true" : "false") << "}"
                        << ",\"ch343_ports\":" << serialize_ports_json(ports) << "}";
                    resp = oss.str() + "\n";
                } else if (cmd == "PORTS") {
                    resp = serialize_ports_json(aiyolo::mtkmbox::discover_ch343_serial_ports()) + "\n";
                } else if (cmd == "RELOAD_CONFIG") {
                    reload_requested.store(true);
                    resp = "{\"ok\":true}\n";
                } else {
                    resp = "{\"error\":\"unknown command\"}\n";
                }
                (void)::write(cli, resp.data(), resp.size());
            }
            ::close(cli);
        }
        ::close(listen_fd);
        ::unlink(socket_path.c_str());
#else
        (void)socket_path;
#endif
    });

    aiyolo::mtkmbox::LinuxSerialPort serial;
    aiyolo::mtkmbox::BinaryStreamParser parser;
    std::uint8_t rx_buf[512];
    aiyolo::mtkmbox::CircleTest circle;
    bool makcu = false;
    aiyolo::mtkmbox::CircleTest automatic;
    unsigned prior_permit = 0;
    int prior_baud = 0;

    auto reset_connection_state = [&](const std::string& proto_msg, const std::string& err_msg) {
        serial.close();
        circle = {};
        automatic = {};
        prior_permit = 0;
        makcu = false;
        parser.reset();
        trigger_engine.reset();
        actions.reset();
        std::lock_guard<std::mutex> lk(state_mu);
        if (connected && !err_msg.empty()) {
            ++link.disconnects;
            link.reason = proto_msg;
            link.last_fault = monotonic_now_us();
        }
        link.last_write = link.last_gap = 0;
        permit = 0;
        connected = false;
        handshake_ok = false;
        curve = {};
        active_port.clear();
        active_baud = 0;
        buttons = {};
        last_update_us = 0;
        mask = 0;
        presses = {};
        pressed_at = {};
        moved_frame = {};
        if (point.pending) {
            point.pending = false;
            point_done.notify_one();
        }
        detected_protocol = proto_msg;
        last_error = err_msg;
    };

    while (g_running.load()) {
        if (reload_requested.exchange(false)) {
            MtkmboxRunConfig next_cfg;
            if (load_mtkmbox_config(config_path, next_cfg)) {
                if (!port_override.empty()) next_cfg.port_path = port_override;
                if (baud_override > 0) next_cfg.baud_rate = baud_override;
                actions.reset();
                bool need_reset = false;
                {
                    std::lock_guard<std::mutex> lk(state_mu);
                    need_reset = (!next_cfg.enabled || next_cfg.port_path != cfg.port_path ||
                                  next_cfg.baud_rate != cfg.baud_rate || next_cfg.protocol != cfg.protocol);
                    permit = 0;
                    cfg = next_cfg;
                    trigger_engine.set_rules(cfg.triggers, cfg.debounce_ms);
                }
                circle.configure(cfg.circles, mask);
                if (need_reset) {
                    reset_connection_state(
                        next_cfg.enabled ? "串口配置已更新，正在重连..." : "已在配置中禁用串口监控",
                        "");
                }
            }
        }

        // R14: 严格执行总开关 mtkmbox.enabled
        bool is_enabled = true;
        {
            std::lock_guard<std::mutex> lk(state_mu);
            is_enabled = cfg.enabled;
        }
        if (!is_enabled) {
            if (serial.is_open() || connected) {
                reset_connection_state("已在配置中停用串口监控", "");
            } else {
                std::lock_guard<std::mutex> lk(state_mu);
                detected_protocol = "已在配置中停用串口监控";
                last_error.clear();
            }
            std::this_thread::sleep_for(std::chrono::milliseconds(200));
            continue;
        }

        if (!serial.is_open()) {
            std::string target_port;
            int target_baud = 4000000;
            std::string wanted_proto = "auto";
            {
                std::lock_guard<std::mutex> lk(state_mu);
                target_port = cfg.port_path;
                target_baud = cfg.baud_rate;
                wanted_proto = cfg.protocol;
            }
            if (target_port.empty()) {
                // R15: 仅自动选择已识别的 CH343 候选（1a86:55d3 / 1a86:55d4），绝不误选通用 CH340/CH341 (7523) 或无关 USB 串口；
                // 若同时存在多个 CH343 设备，要求用户在网页明确指定，避免盲选写入。
                const auto all_ports = aiyolo::mtkmbox::discover_ch343_serial_ports();
                std::vector<aiyolo::mtkmbox::SerialPortCandidate> ch343_only;
                for (const auto& c : all_ports) {
                    if (c.is_ch343_candidate) ch343_only.push_back(c);
                }
                if (ch343_only.size() == 1) {
                    target_port = ch343_only.front().path;
                } else if (ch343_only.size() > 1) {
                    reset_connection_state(
                        "检测到多个 CH343 串口，待人工指定",
                        "检测到 " + std::to_string(ch343_only.size()) + " 个 CH343 设备，请在网页「硬件」页手动填写 port_path");
                    for (int i = 0; i < 10 && g_running.load(); ++i) {
                        std::this_thread::sleep_for(std::chrono::milliseconds(100));
                    }
                    continue;
                }
            }
            if (target_port.empty()) {
                reset_connection_state("未检测到 CH343 串口", "等待接入外接 MT血手盒子 CH343 串口线");
                for (int i = 0; i < 10 && g_running.load(); ++i) {
                    std::this_thread::sleep_for(std::chrono::milliseconds(100));
                }
                continue;
            }

            std::string werr;
            aiyolo::mtkmbox::VersionProbeResult vres;
            const int verified = connect_verified(serial, target_port, target_baud, wanted_proto, prior_baud, vres, werr);
            if (!verified || reload_requested.load() || !g_running.load()) {
                reset_connection_state("串口握手未通过", werr);
                for (int i = 0; i < 10 && g_running.load() && !reload_requested.load(); ++i) {
                    std::this_thread::sleep_for(std::chrono::milliseconds(100));
                }
                continue;
            }
            prior_baud = verified;
            if (!serial.write_all("km.echo(0)\r\nkm.buttons(1)\r\n", werr)) {
                reset_connection_state("串口初始化写入失败", werr);
                for (int i = 0; i < 10 && g_running.load(); ++i) {
                    std::this_thread::sleep_for(std::chrono::milliseconds(100));
                }
                continue;
            }

            parser.reset();
            trigger_engine.reset();
            actions.reset();
            makcu = vres.protocol == "makcu_ascii";
            circle.configure(cfg.circles, 0);
            const std::string proto_label = vres.protocol + " (" + vres.version_text + ")";
            {
                std::lock_guard<std::mutex> lk(state_mu);
                connected = true;
                handshake_ok = true;
                ++link.handshakes;
                curve.start("READ", monotonic_now_us());
                active_port = target_port;
                active_baud = verified;
                detected_protocol = proto_label;
                last_error.clear();
            }
            std::cout << "[aiyolo-mtkmbox] verified handshake on " << target_port << " @" << verified
                      << " (" << proto_label << ")\n";
        }

        int poll_ms = 20;
        {
            std::lock_guard<std::mutex> lk(state_mu);
            poll_ms = std::clamp(cfg.poll_interval_ms, 1, 500);
            if (curve.busy()) poll_ms = std::min(poll_ms, 5);
        }
        if (circle.running() || automatic.running()) poll_ms = std::min(poll_ms, 2);
        else if (mask) poll_ms = std::min(poll_ms, 10);
        bool disconnected = false;
        std::string rerr;
        const std::size_t n = serial.read_poll(rx_buf, sizeof(rx_buf), poll_ms, disconnected, rerr, point_wake);
        if (disconnected) {
            reset_connection_state("串口已断开，等待自动重连", rerr);
            continue;
        }


        const auto received_us = monotonic_now_us();
        const auto stream_events = parser.feed(rx_buf, n, received_us / 1000);
        for (const auto& sev : stream_events) {
            {
                std::lock_guard<std::mutex> lk(state_mu);
                const auto next = static_cast<std::uint8_t>(sev.button_mask & 31);
                const auto pressed = next & ~mask;
                const auto released = mask & ~next;
                if (released & 8) ++link.side1_up;
                if (released & 16) ++link.side2_up;
                if (pressed || released) link.last_write = 0;
                for (unsigned bit = 0; bit < presses.size(); ++bit) {
                    if (pressed & (1u << bit)) {
                        ++presses[bit];
                        moved_frame[bit] = 0;
                        pressed_at[bit] = received_us;
                    }
                }
                mask = next;
                permit &= mask;
                buttons = sev.buttons;
                last_update_us = monotonic_now_us();
            }
            if (makcu) circle.update(mask, received_us);
            // Only the serial thread owns the edge detector.
            actions.update(sev.buttons, trigger_engine.process(sev.buttons));
        }
        std::string curve_command;
        {
            std::lock_guard<std::mutex> lk(state_mu);
            curve_command=curve.tick(rx_buf,n,received_us,mask || permit || point.pending ||
                                    circle.running() || automatic.running() || reload_requested || !g_running);
        }
        if (!curve_command.empty() && !serial.write_all(curve_command,rerr)) {
            reset_connection_state("读取个人曲线失败，等待重连",rerr);
            continue;
        }
        if (n == 0 && !circle.running() && !mask && !prior_permit) continue;
        std::string point_error;
        unsigned allowed = 0;
        {
            std::lock_guard<std::mutex> lk(state_mu);
            if (received_us >= permit_until || circle.running()) permit = 0;
            allowed = permit & mask;
            if (point.pending) {
                point.expired = monotonic_now_us() >= point.deadline;
                if (g_running.load() && !reload_requested.load() && makcu && !allowed &&
                    !circle.running() && !automatic.running() && !point.expired &&
                    (mask & (1u << point.bit)) && presses[point.bit] == point.press &&
                    (!point.sample || mask==4) && point.frame > moved_frame[point.bit]) {
                    const auto command = "km.move(" + std::to_string(point.dx) + "," +
                                         std::to_string(point.dy) + ")\r\n";
                    moved_frame[point.bit] = point.frame;
                    using Result = aiyolo::mtkmbox::LinuxSerialPort::PointResult;
                    if (monotonic_now_us() >= point.deadline) {
                        point.expired = true;
                    } else {
                        const auto result = serial.try_point(command, point_error);
                        point.written = result == Result::Written;
                        point.busy = point.expired = result == Result::Busy;
                        if (!point.sample) {
                            if (point.busy) ++link.busy;
                            if (result == Result::Failed) ++link.failures;
                            if (point.written) {
                                const auto sent = monotonic_now_us();
                                link.last_gap = link.last_write ? sent - link.last_write : 0;
                                link.last_write = sent;
                                ++link.writes;
                                if (!link.window_start || sent-link.window_start >= 1000000) {
                                    link.window_start = sent;
                                    link.window_count = 0;
                                }
                                link.peak_per_second = std::max(link.peak_per_second, ++link.window_count);
                            }
                        }
                    }
                }
                point.pending = false;
                point_done.notify_one();
            }
        }
        if (!point_error.empty()) {
            reset_connection_state("目标移动串口写入失败", point_error);
            continue;
        }
        if (allowed != prior_permit) {
            automatic = {};
            if (allowed) {
                aiyolo::mtkmbox::TriggerRule r{};
                r.action = "circle_test";
                r.enabled = true;
                r.edge = aiyolo::mtkmbox::TriggerEdge::WhileHeld;
                for (unsigned i = 0; i < 5; ++i)
                    if (allowed == (1u << i)) r.button = static_cast<aiyolo::mtkmbox::MouseButton>(i);
                automatic.configure({r}, 0);
                automatic.update(allowed, received_us);
            }
            prior_permit = allowed;
        }
        if (g_running.load() && !reload_requested.load() && makcu &&
            (circle.running() || automatic.running())) {
            const auto cmd = (circle.running() ? circle : automatic).tick(monotonic_now_us());
            if (!cmd.empty()) {
                std::string err;
                bool written;
                {
                    // AUTO_STOP can revoke an automatic circle between tick and
                    // write. Serialize its acknowledgement with the last write.
                    std::lock_guard<std::mutex> lk(state_mu);
                    if (automatic.running() && (!(permit & allowed & mask) ||
                                                monotonic_now_us() >= permit_until)) continue;
                    written = serial.write_all(cmd, err);
                }
                if (!written) {
                    reset_connection_state("转圈测试串口写入失败", err);
                    continue;
                }
                ++circle_writes;
            }
        }
    }

    serial.close();
    actions.stop();
    if (ipc_thread.joinable()) {
        ipc_thread.join();
    }
#ifdef __linux__
    if (point_wake >= 0) ::close(point_wake);
#endif
    return 0;
}

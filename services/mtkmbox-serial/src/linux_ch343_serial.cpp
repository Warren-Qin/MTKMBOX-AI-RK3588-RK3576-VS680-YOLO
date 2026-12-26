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

#include "aiyolo/mtkmbox/protocol.hpp"

#include <algorithm>
#include <cctype>
#include <cerrno>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <string>

#ifdef __linux__
#include <fcntl.h>
#include <poll.h>
#include <termios.h>
#include <unistd.h>
#endif

namespace aiyolo::mtkmbox {
namespace {

std::string read_small_trimmed(const std::filesystem::path& p) {
    std::ifstream ifs(p);
    if (!ifs.is_open()) return {};
    std::string line;
    std::getline(ifs, line);
    while (!line.empty() && std::isspace(static_cast<unsigned char>(line.back()))) {
        line.pop_back();
    }
    return line;
}

std::string to_lower(std::string s) {
    std::transform(s.begin(), s.end(), s.begin(), [](unsigned char c) {
        return static_cast<char>(std::tolower(c));
    });
    return s;
}

#ifdef __linux__
speed_t to_termios_baud(int baud) {
    switch (baud) {
        case 115200: return B115200;
#ifdef B921600
        case 921600: return B921600;
#endif
#ifdef B1000000
        case 1000000: return B1000000;
#endif
#ifdef B2000000
        case 2000000: return B2000000;
#endif
#ifdef B3000000
        case 3000000: return B3000000;
#endif
#ifdef B4000000
        case 4000000: return B4000000;
#endif
        default: return B0;
    }
}
#endif

}  // namespace

std::vector<SerialPortCandidate> discover_ch343_serial_ports(const std::string& sysfs_tty) {
    namespace fs = std::filesystem;
    std::vector<SerialPortCandidate> out;
    std::error_code ec;
    if (!fs::exists(sysfs_tty, ec) || !fs::is_directory(sysfs_tty, ec)) {
        return out;
    }
    for (const auto& entry : fs::directory_iterator(sysfs_tty, ec)) {
        if (ec) break;
        const std::string name = entry.path().filename().string();
        // 兼容内核 cdc_acm (/dev/ttyACM*)、usb-serial (/dev/ttyUSB*) 及 WCH 原厂 ch343.ko (/dev/ttyCH343USB*)
        if (name.rfind("ttyACM", 0) != 0 &&
            name.rfind("ttyUSB", 0) != 0 &&
            (name.rfind("ttyCH343USB", 0) != 0 || name.size() == 11 ||
             name.find_first_not_of("0123456789", 11) != std::string::npos)) {
            continue;
        }
        SerialPortCandidate c;
        c.path = "/dev/" + name;

        // 向上最多回溯 4 层查找 USB 设备的 idVendor / idProduct
        fs::path cur = entry.path() / "device";
        for (int depth = 0; depth < 4; ++depth) {
            const std::string vid = to_lower(read_small_trimmed(cur / "idVendor"));
            const std::string pid = to_lower(read_small_trimmed(cur / "idProduct"));
            if (!vid.empty() && !pid.empty()) {
                c.vid = vid;
                c.pid = pid;
                // R15: 仅将 CH343 (1a86:55d3 / 1a86:55d4) 作为自动探测候选；
                // 通用 CH340/CH341 (1a86:7523) 不纳入自动候选，避免未明确指定时向无关 USB 串口发送握手查询。
                if (vid == "1a86" && (pid == "55d3" || pid == "55d4")) {
                    c.is_ch343_candidate = true;
                }
                break;
            }
            cur = cur / "..";
        }
        out.push_back(std::move(c));
    }
    std::sort(out.begin(), out.end(), [](const auto& a, const auto& b) {
        if (a.is_ch343_candidate != b.is_ch343_candidate) {
            return a.is_ch343_candidate > b.is_ch343_candidate;
        }
        return a.path < b.path;
    });
    return out;
}

LinuxSerialPort::~LinuxSerialPort() {
    close();
}

bool LinuxSerialPort::open(const std::string& path, int baud_rate, std::string& err) {
    close();
#ifdef __linux__
    fd_ = ::open(path.c_str(), O_RDWR | O_NOCTTY | O_NONBLOCK);
    if (fd_ < 0) {
        err = "open(" + path + ") failed: " + std::strerror(errno);
        return false;
    }
    termios tio{};
    if (::tcgetattr(fd_, &tio) != 0) {
        err = std::string("tcgetattr failed: ") + std::strerror(errno);
        close();
        return false;
    }
    ::cfmakeraw(&tio);
    tio.c_cflag |= (CLOCAL | CREAD);
    tio.c_cflag &= ~static_cast<tcflag_t>(PARENB | CSTOPB | CSIZE);
    tio.c_cflag |= CS8;
    const speed_t spd = to_termios_baud(baud_rate);
    if (spd == B0 || ::cfsetispeed(&tio, spd) != 0 || ::cfsetospeed(&tio, spd) != 0) {
        err = "unsupported baud rate: " + std::to_string(baud_rate);
        close();
        return false;
    }
    tio.c_cc[VMIN] = 0;
    tio.c_cc[VTIME] = 0;
    if (::tcsetattr(fd_, TCSANOW, &tio) != 0) {
        err = std::string("tcsetattr failed: ") + std::strerror(errno);
        close();
        return false;
    }
    if (::tcgetattr(fd_, &tio) != 0 || ::cfgetospeed(&tio) != spd || ::cfgetispeed(&tio) != spd) {
        err = "host baud readback mismatch";
        close();
        return false;
    }
    ::tcflush(fd_, TCIOFLUSH);
    return true;
#else
    (void)path;
    (void)baud_rate;
    err = "LinuxSerialPort requires Linux termios";
    return false;
#endif
}

void LinuxSerialPort::close() {
#ifdef __linux__
    if (fd_ >= 0) {
        ::close(fd_);
        fd_ = -1;
    }
#endif
}

// The tracking loop holds the button mutex. Never wait for POLLOUT here.
// Only the zero-byte case is safe to discard without resetting the link.
LinuxSerialPort::PointResult LinuxSerialPort::try_point(const std::string& data, std::string& err) {
#ifdef __linux__
    const ssize_t n = ::write(fd_, data.data(), data.size());
    if (n == static_cast<ssize_t>(data.size())) return PointResult::Written;
    if (!n || (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR))) {
        return PointResult::Busy;
    }
    err = n < 0 ? std::string("serial point write failed: ") + std::strerror(errno)
                : "incomplete serial point command";
#else
    (void)data;
    err = "LinuxSerialPort requires Linux";
#endif
    return PointResult::Failed;
}

bool LinuxSerialPort::write_all(const std::string& data, std::string& err) {
#ifdef __linux__
    if (fd_ < 0) {
        err = "serial port not open";
        return false;
    }
    std::size_t off = 0;
    while (off < data.size()) {
        const ssize_t n = ::write(fd_, data.data() + off, data.size() - off);
        if (n < 0) {
            if (errno == EINTR) continue;
            if (errno == EAGAIN || errno == EWOULDBLOCK) {
                pollfd pfd{fd_, POLLOUT, 0};
                if (::poll(&pfd, 1, 200) <= 0) {
                    err = "serial write timeout";
                    return false;
                }
                continue;
            }
            err = std::string("serial write failed: ") + std::strerror(errno);
            return false;
        }
        if (!n) {
            err = "serial write made no progress";
            return false;
        }
        off += static_cast<std::size_t>(n);
    }
    return true;
#else
    (void)data;
    err = "LinuxSerialPort requires Linux";
    return false;
#endif
}

std::size_t LinuxSerialPort::read_poll(
    std::uint8_t* dst,
    std::size_t cap,
    int timeout_ms,
    bool& disconnected,
    std::string& err,
    int wake_fd) {
    disconnected = false;
#ifdef __linux__
    if (fd_ < 0) {
        disconnected = true;
        err = "serial port not open";
        return 0;
    }
    pollfd fds[] = {{fd_, POLLIN, 0}, {wake_fd, POLLIN, 0}};
    const int pr = ::poll(fds, 2, timeout_ms);
    if (pr == 0) {
        return 0;
    }
    if (pr < 0) {
        if (errno == EINTR) return 0;
        disconnected = true;
        err = std::string("serial poll failed: ") + std::strerror(errno);
        return 0;
    }
    if ((fds[0].revents & (POLLHUP | POLLERR | POLLNVAL)) != 0) {
        disconnected = true;
        err = "serial device disconnected (HUP/ERR)";
        return 0;
    }
    if (fds[1].revents & POLLIN) {
        std::uint64_t count;
        (void)::read(wake_fd, &count, sizeof(count));
    }
    // Process a simultaneous release before the caller considers a pending move.
    if (!(fds[0].revents & POLLIN)) return 0;
    const ssize_t n = ::read(fd_, dst, cap);
    if (n < 0) {
        if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) return 0;
        disconnected = true;
        err = std::string("serial read failed: ") + std::strerror(errno);
        return 0;
    }
    if (n == 0) {
        disconnected = true;
        err = "serial EOF (device unplugged)";
        return 0;
    }
    return static_cast<std::size_t>(n);
#else
    (void)dst;
    (void)cap;
    (void)timeout_ms;
    (void)wake_fd;
    disconnected = true;
    err = "LinuxSerialPort requires Linux";
    return 0;
#endif
}

}  // namespace aiyolo::mtkmbox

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

#include <algorithm>
#include <chrono>
#include <cstdint>
#include <cstring>
#include <string>
#include <thread>
#include <vector>

#ifdef __linux__
#include <cerrno>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <spawn.h>
#include <sys/wait.h>
#include <unistd.h>
extern char** environ;
#endif

namespace aiyolo::vision {

struct SubprocessPgroupResult {
    int exit_code = -1;
    bool timed_out = false;
    bool subprocess_still_alive = false;
    std::int64_t stuck_pgid = 0;
    std::string stdout_out;
};

inline std::string edid_json_esc(const std::string& s) {
    std::string out;
    out.reserve(s.size() + 8);
    for (char c : s) {
        if (c == '\\' || c == '"') {
            out.push_back('\\');
            out.push_back(c);
        } else if (c == '\n') {
            out += "\\n";
        } else if (c == '\r') {
            out += "\\r";
        } else if (c == '\t') {
            out += "\\t";
        } else {
            out.push_back(c);
        }
    }
    return out;
}

// 附加检查 / T11 极端残存检测：非阻塞复查滞留进程组是否已彻底退出并回收，返回 true 表示已确认完全清零。
inline bool check_and_reap_stuck_pgroup(std::int64_t pgid) {
#ifdef __linux__
    if (pgid <= 1) return true;
    const pid_t p = static_cast<pid_t>(pgid);
    int st = 0;
    (void)::waitpid(p, &st, WNOHANG);
    if (::kill(-p, 0) == 0) {
        return false;
    }
    return errno == ESRCH;
#else
    (void)pgid;
    return true;
#endif
}

// T11 / E06 / R4 附加检查：
// 1. 使用独立进程组 (POSIX_SPAWN_SETPGROUP) + 非阻塞 poll/waitpid 总时限覆盖读输出、EOF 后退出等待与孙进程组收尾。
// 2. 超时后统一向整个进程组 -pid 发送 SIGTERM -> 升级 SIGKILL；SIGKILL 后采用有限时限 WNOHANG 轮询而非无界阻塞 waitpid(0)。
// 3. 若子命令因卡在内核驱动 I/O 而在强杀时限后仍未确认退出，显式上报 subprocess_still_alive=true (rc=-3) 与 stuck_pgid，
//    由上层 EDID 执行器持续维持设备忙/暂停采集并拒绝任何并发新写入。
inline SubprocessPgroupResult run_subprocess_with_pgroup_deadline_ex(
    const std::string& program,
    const std::vector<std::string>& args,
    int timeout_ms = 25000) {
    SubprocessPgroupResult res;
#ifdef __linux__
    int pipefd[2] = {-1, -1};
    if (::pipe(pipefd) != 0) {
        res.stdout_out = "{\"ok\":false,\"error\":\"pipe failed\"}";
        res.exit_code = -1;
        return res;
    }
    (void)::fcntl(pipefd[0], F_SETFD, FD_CLOEXEC);
    (void)::fcntl(pipefd[1], F_SETFD, FD_CLOEXEC);
    (void)::fcntl(pipefd[0], F_SETFL, O_NONBLOCK);

    std::vector<std::string> argv_storage;
    argv_storage.reserve(args.size() + 1);
    argv_storage.push_back(program);
    for (const auto& a : args) {
        argv_storage.push_back(a);
    }
    std::vector<char*> argv_ptrs;
    argv_ptrs.reserve(argv_storage.size() + 1);
    for (auto& s : argv_storage) {
        argv_ptrs.push_back(s.data());
    }
    argv_ptrs.push_back(nullptr);

    posix_spawn_file_actions_t actions;
    posix_spawn_file_actions_init(&actions);
    posix_spawn_file_actions_addclose(&actions, pipefd[0]);
    posix_spawn_file_actions_adddup2(&actions, pipefd[1], STDOUT_FILENO);
    posix_spawn_file_actions_addclose(&actions, pipefd[1]);

    posix_spawnattr_t attr;
    posix_spawnattr_init(&attr);
    posix_spawnattr_setflags(&attr, POSIX_SPAWN_SETPGROUP);
    posix_spawnattr_setpgroup(&attr, 0);

    pid_t pid = -1;
    const int sp_rc = ::posix_spawnp(&pid, program.c_str(), &actions, &attr, argv_ptrs.data(), environ);
    posix_spawn_file_actions_destroy(&actions);
    posix_spawnattr_destroy(&attr);
    ::close(pipefd[1]);
    if (sp_rc != 0 || pid <= 0) {
        ::close(pipefd[0]);
        res.stdout_out = std::string("{\"ok\":false,\"error\":\"posix_spawnp failed: ") +
                         edid_json_esc(std::strerror(sp_rc)) + "\"}";
        res.exit_code = -1;
        return res;
    }

    const auto deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(std::max(100, timeout_ms));
    bool timed_out = false;
    bool eof = false;
    char buf[1024];

    // 阶段 1：读取标准输出，受总截止时间约束
    while (!eof) {
        const auto now = std::chrono::steady_clock::now();
        if (now >= deadline) {
            timed_out = true;
            break;
        }
        const int rem_ms = static_cast<int>(std::min<std::int64_t>(
            100,
            std::chrono::duration_cast<std::chrono::milliseconds>(deadline - now).count()));
        pollfd pfd{};
        pfd.fd = pipefd[0];
        pfd.events = POLLIN | POLLHUP | POLLERR;
        const int pr = ::poll(&pfd, 1, std::max(1, rem_ms));
        if (pr < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (pr == 0) {
            continue;
        }
        while (true) {
            const ssize_t n = ::read(pipefd[0], buf, sizeof(buf));
            if (n > 0) {
                if (res.stdout_out.size() < 65536U) {
                    const std::size_t keep = std::min<std::size_t>(static_cast<std::size_t>(n), 65536U - res.stdout_out.size());
                    res.stdout_out.append(buf, keep);
                }
            } else if (n == 0) {
                eof = true;
                break;
            } else {
                if (errno == EINTR) continue;
                if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                eof = true;
                break;
            }
        }
    }
    ::close(pipefd[0]);

    auto pgroup_alive = [&](pid_t pgid) -> bool {
        if (::kill(-pgid, 0) == 0) return true;
        return errno != ESRCH;
    };

    int wstatus = 0;
    pid_t wp = 0;
    bool reaped = false;

    // 阶段 2（T11）：即使子进程已提前关闭 stdout，退出等待仍严格受同一总 deadline 约束，绝不无界阻塞！
    if (!timed_out) {
        while (true) {
            wp = ::waitpid(pid, &wstatus, WNOHANG);
            if (wp == pid) {
                reaped = true;
                break;
            }
            if (wp < 0) {
                if (errno == EINTR) continue;
                break;
            }
            if (std::chrono::steady_clock::now() >= deadline) {
                timed_out = true;
                break;
            }
            std::this_thread::sleep_for(std::chrono::milliseconds(15));
        }
    }

    // 阶段 3（T11）：主进程退出后，若进程组内仍有派生子命令存活，在剩余总时限内等待其收尾，超时则强杀进程组
    if (!timed_out && reaped) {
        while (pgroup_alive(pid)) {
            if (std::chrono::steady_clock::now() >= deadline) {
                timed_out = true;
                break;
            }
            std::this_thread::sleep_for(std::chrono::milliseconds(15));
        }
    }

    if (timed_out) {
        res.timed_out = true;
        (void)::kill(-pid, SIGTERM);
        const auto term_deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(600);
        while (std::chrono::steady_clock::now() < term_deadline) {
            if (!reaped) {
                wp = ::waitpid(pid, &wstatus, WNOHANG);
                if (wp == pid || (wp < 0 && errno != EINTR)) {
                    reaped = true;
                }
            }
            if (reaped && !pgroup_alive(pid)) break;
            std::this_thread::sleep_for(std::chrono::milliseconds(20));
        }
        if (!reaped || pgroup_alive(pid)) {
            (void)::kill(-pid, SIGKILL);
            const auto kill_deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(1000);
            while (std::chrono::steady_clock::now() < kill_deadline) {
                if (!reaped) {
                    wp = ::waitpid(pid, &wstatus, WNOHANG);
                    if (wp == pid || (wp < 0 && errno != EINTR)) {
                        reaped = true;
                    }
                }
                if (reaped && !pgroup_alive(pid)) break;
                std::this_thread::sleep_for(std::chrono::milliseconds(20));
            }
        }
        const bool still_alive = (!reaped || pgroup_alive(pid));
        if (still_alive) {
            res.subprocess_still_alive = true;
            res.stuck_pgid = static_cast<std::int64_t>(pid);
            res.stdout_out =
                "{\"ok\":false,\"timed_out\":true,\"subprocess_still_alive\":true,"
                "\"error\":\"EDID 子进程强杀后仍未确认退出（可能卡在内核设备调用），已锁定写入并暂停采集\"}";
            res.exit_code = -3;
            return res;
        }
        res.stdout_out = "{\"ok\":false,\"timed_out\":true,\"error\":\"EDID 硬件操作超过总时限，已终止帮助进程及下级子命令进程组\"}";
        res.exit_code = -2;
        return res;
    }

    while (!res.stdout_out.empty() && (res.stdout_out.back() == '\n' || res.stdout_out.back() == '\r')) {
        res.stdout_out.pop_back();
    }
    if (!reaped || wp != pid) {
        res.stdout_out = "{\"ok\":false,\"error\":\"waitpid failed to reap edid helper\"}";
        res.exit_code = -1;
        return res;
    }
    if (!WIFEXITED(wstatus)) {
        res.stdout_out = "{\"ok\":false,\"error\":\"edid helper terminated abnormally by signal\"}";
        res.exit_code = -1;
        return res;
    }
    const int exit_code = WEXITSTATUS(wstatus);
    if (res.stdout_out.empty()) {
        res.stdout_out = "{\"ok\":false,\"error\":\"edid helper returned empty output\"}";
        res.exit_code = (exit_code == 0) ? -1 : exit_code;
        return res;
    }
    res.exit_code = exit_code;
    return res;
#else
    (void)program;
    (void)args;
    (void)timeout_ms;
    res.stdout_out = "{\"ok\":false,\"error\":\"EDID 硬件操作仅在 Linux 实板运行\"}";
    res.exit_code = -1;
    return res;
#endif
}

inline int run_subprocess_with_pgroup_deadline_ms(
    const std::string& program,
    const std::vector<std::string>& args,
    std::string& stdout_out,
    int timeout_ms = 25000) {
    const auto r = run_subprocess_with_pgroup_deadline_ex(program, args, timeout_ms);
    stdout_out = r.stdout_out;
    return r.exit_code;
}

}  // namespace aiyolo::vision

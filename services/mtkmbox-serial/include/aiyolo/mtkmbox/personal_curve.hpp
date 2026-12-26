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
#include <array>
#include <charconv>
#include <cstdint>
#include <sstream>
#include <string>
#include <string_view>

namespace aiyolo::mtkmbox {

// Owned by the serial loop. IPC only schedules an operation or reads the cache
// under state_mu. Incoming bytes still go through the normal button parser.
class PersonalCurve {
    enum class Step { Idle, Model, Trace, Version, Human, Limit, Begin, Data, Commit, Write };
    struct Snapshot {
        bool known = false, modelKnown = false, valid = false, legacy = false;
        int count = 0, type = 0, value = 0, human = -1;
        std::string version, signature;
        bool enabled() const { return known && valid && type == 5 && value > 0; }
    } current, next;
    Step step = Step::Idle;
    std::string line, error;
    std::uint64_t deadline = 0, revision = 0;
    enum class Change { Read, CloneOn, CloneOff, Trace, Human, Install, Clear };
    Change change = Change::Read;
    int requestedType = 0, requestedValue = 0;
    std::string payload, signature;
    std::size_t sent = 0;
    bool activating = false;
    bool wrote = false, ack = false;

    static bool number(std::string_view s, int& n) {
        if (s.empty()) return false;
        const auto result = std::from_chars(s.data(), s.data()+s.size(), n);
        return result.ec == std::errc{} && result.ptr == s.data()+s.size();
    }
    bool model(std::string_view s) {
        std::array<int,3> fields{};
        for (int& n : fields) {
            const auto pos = s.find(',');
            if (pos == s.npos || !number(s.substr(0,pos), n)) return false;
            s.remove_prefix(pos+1);
        }
        if (s.size()!=8 || s.find_first_not_of("0123456789abcdefABCDEF")!=s.npos) return false;
        auto [valid,count,len] = fields;
        if (valid==0) return count==0 && len==0 && s=="00000000";
        if (valid!=1 || count<=0 || len<36 || len>3856 || count>len) return false;
        next.signature=s;
        for (auto& c : next.signature) if (c>='a' && c<='f') c-=32;
        next.valid=true;
        next.count=count;
        return true; // No model data or checksum in STATUS or logs.
    }
    void finish(std::string reason = {}) {
        payload.clear();
        signature.clear();
        current=next;
        error=std::move(reason);
        step=Step::Idle;
        deadline=0;
        line.clear();
    }
    bool allowed(const Snapshot& state) const {
        if (!state.known) return false;
        switch (change) {
            case Change::Read: return true;
            case Change::Install: return state.modelKnown;
            case Change::Clear: return state.modelKnown && state.valid && !state.enabled();
            case Change::CloneOn: return state.valid && !state.enabled();
            case Change::CloneOff: return state.enabled();
            case Change::Trace:
                return requestedType>=0 && requestedType<=4 && requestedValue>=0 && requestedValue<=100;
            case Change::Human:
                return state.human>=0 && requestedValue>=0 && requestedValue<=3 &&
                       !(requestedValue>0 && state.type==5 && state.value>0);
        }
        return false;
    }
    bool matches(const Snapshot& state) const {
        switch (change) {
            case Change::Install: return state.valid && state.signature==signature;
            case Change::Clear: return state.modelKnown && !state.valid;
            case Change::CloneOn: return state.enabled();
            case Change::CloneOff: return state.value==0;
            case Change::Trace:
                return state.value==requestedValue && (!requestedValue || state.type==requestedType);
            case Change::Human: return state.human==requestedValue;
            default: return true;
        }
    }
    void checked() {
        if (change==Change::Read) return finish();
        if (wrote) {
            if (!matches(next) || !ack) return finish("unconfirmed");
            if (change==Change::Install && !next.enabled()) {
                if (activating) return finish("unconfirmed");
                // Only enable after the device reports the expected model.
                activating=true;
                wrote=ack=false;
                step=Step::Write;
                return;
            }
            if ((change==Change::CloneOn || change==Change::Install) && next.human!=0) return finish("interlock");
            if (change==Change::Human && (next.type!=current.type || next.value!=current.value))
                return finish("changed");
            if (change==Change::Trace && current.human>=0 && current.human!=next.human)
                return finish("changed");
            return finish();
        }
        if (change==Change::CloneOn && !next.valid) return finish("empty");
        if (!allowed(next) || current.type!=next.type || current.value!=next.value ||
            current.human!=next.human || current.version!=next.version ||
            current.valid!=next.valid || current.count!=next.count ||
            current.signature!=next.signature || current.modelKnown!=next.modelKnown ||
            current.legacy!=next.legacy)
            return finish("changed");
        if (change==Change::Install) {
            if (!matches(next)) { step=Step::Begin; return; }
            if (next.enabled()) return finish();
            activating=true;
        } else if (matches(next)) return finish();
        step=Step::Write;
    }
    static int readLevel(std::string_view s) {
        if (!s.starts_with("HUMANIZE:") && !s.starts_with("MOVE_LIMIT:")) return -1;
        int n;
        return number(s.substr(s.find(':')+1),n) && n>=0 && n<=3 ? n : -1;
    }
    void advance(std::string_view s) {
        while (s.starts_with(">>> ")) s.remove_prefix(4);
        if (s.empty() || s.starts_with("km.") || s.starts_with("net.")) return;
        if (step==Step::Begin || step==Step::Data) {
            if (step==Step::Begin && s.starts_with("OK PCURVE_BEGIN:")) {
                step=Step::Data;
            } else if (step==Step::Data && s.starts_with("OK PCURVE_DATA:") &&
                       s.substr(15)==std::to_string(sent)) {
                if (sent*2==payload.size()) step=Step::Commit;
            } else if (s.starts_with("ERR") || s.starts_with("OK PCURVE_")) {
                finish("transfer");
            } else return;
        } else if (step==Step::Commit || (step==Step::Write && change==Change::Clear)) {
            if (!s.starts_with("OK PCURVE:") && !s.starts_with("ERR")) return;
            ack=s.starts_with("OK PCURVE:");
            step=Step::Model;
        } else if (step==Step::Write) {
            const int level = change==Change::Human ? readLevel(s) : -1;
            if (s!="OK" && !s.starts_with("ERR") && level<0) return;
            ack=s=="OK" || (level>=0 && level==requestedValue);
            step=Step::Model;
        } else if (step==Step::Model && s.starts_with("PCURVE:")) {
            if (!model(s.substr(7))) return finish("invalid");
            next.modelKnown=true;
            step=Step::Trace;
        } else if (step==Step::Trace && s.starts_with("TRACE:")) {
            const auto comma=s.find(',');
            if (comma==s.npos || !number(s.substr(6,comma-6),next.type) ||
                !number(s.substr(comma+1),next.value) || next.type<0 || next.type>5 ||
                next.value<0 || (next.type<5 && next.value>100)) return finish("invalid");
            next.known=true;
            step=Step::Version;
        } else if (step==Step::Version && s.starts_with("VER:")) {
            s.remove_prefix(4);
            if (s.size()<=40 && s.find_first_not_of("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz.-_")==s.npos)
                next.version=s;
            step=Step::Human;
        } else if ((step==Step::Human && s.starts_with("HUMANIZE:")) ||
                   (step==Step::Limit && s.starts_with("MOVE_LIMIT:"))) {
            next.human=readLevel(s);
            next.legacy=step==Step::Limit;
            checked();
        } else if (s.starts_with("ERR")) {
            timeout();
        } else return;
        deadline=0;
    }
    void timeout() {
        deadline=0;
        line.clear();
        // Standard Trace and limit settings also exist on pre-template firmware.
        if (step==Step::Model) step=Step::Trace;
        else if (step==Step::Version) step=Step::Human;
        else if (step==Step::Human) step=Step::Limit;
        else if (step==Step::Limit) checked();
        else if (step==Step::Begin || step==Step::Data) finish("transfer");
        else if (step==Step::Write || step==Step::Commit) step=Step::Model; // never repeat a write
        else finish(wrote?"unconfirmed":"unknown");
    }
public:
    bool busy() const { return step!=Step::Idle; }
    bool transferring() const { return busy() && (change==Change::Install || change==Change::Clear); }
    bool start(const std::string& command, std::uint64_t now) {
        if (busy()) return false;
        std::istringstream input(command);
        std::string op, extra;
        std::uint64_t expected=0;
        if (!(input>>op)) return false;
        requestedType=requestedValue=0;
        std::string hex;
        if (op=="READ") change=Change::Read;
        else {
            if (!(input>>expected) || expected!=revision) return false;
            if (op=="ON") change=Change::CloneOn;
            else if (op=="OFF") change=Change::CloneOff;
            else if (op=="CLEAR") change=Change::Clear;
            else if (op=="INSTALL" && (input>>hex)) {
                if (hex.size()<72 || hex.size()>7712 || hex.size()%2 || !hex.starts_with("5053545201") ||
                    hex.find_first_not_of("0123456789ABCDEF")!=hex.npos) return false;
                change=Change::Install;
            }
            else if (op=="TRACE" && (input>>requestedType>>requestedValue)) change=Change::Trace;
            else if (op=="HUMAN" && (input>>requestedValue)) change=Change::Human;
            else return false;
            if (!allowed(current)) return false;
        }
        if (input>>extra) return false;
        revision=std::max(revision+1,now);
        sent=0;
        payload=std::move(hex);
        signature.clear();
        if (!payload.empty())
            for (std::size_t i=2;i<=8;i+=2) signature+=payload.substr(payload.size()-i,2);
        activating=wrote=ack=false;
        next={};
        error.clear();
        step=Step::Model;
        return true;
    }
    std::string tick(const std::uint8_t* bytes, std::size_t n, std::uint64_t now, bool occupied) {
        if (!busy()) return {};
        if (occupied && change!=Change::Read && !wrote) {
            if (!activating) next=current;
            finish("busy");
            return {};
        }
        for (std::size_t i=0;i<n && deadline;i++) {
            char c=static_cast<char>(bytes[i]);
            if (c=='\n') {
                if (line.ends_with('\r')) {
                    line.pop_back();
                    advance(line);
                }
                line.clear();
            } else if (line.size()<256) line.push_back(c);
            else { finish("invalid"); return {}; }
        }
        if (deadline && now>=deadline) timeout();
        if (deadline || !busy()) return {};
        deadline=now+(step==Step::Write ? 750000 : 180000);
        switch (step) {
            case Step::Model: return "net.pcurve()\r\n";
            case Step::Trace: return "net.trace()\r\n";
            case Step::Version: return "net.ver()\r\n";
            case Step::Human: return "km.humanize()\r\n";
            case Step::Limit: return "km.move_limit()\r\n";
            case Step::Begin:
                deadline=now+2000000;
                return "net.pcurve.begin("+std::to_string(payload.size()/2)+","+signature+")\r\n";
            case Step::Data: {
                deadline=now+1500000;
                auto offset=sent;
                sent=std::min(sent+32,payload.size()/2);
                return "net.pcurve.data("+std::to_string(offset)+","+payload.substr(offset*2,64)+")\r\n";
            }
            case Step::Commit:
                wrote=true;
                next={};
                deadline=now+2500000;
                return "net.pcurve.commit()\r\n";
            case Step::Write:
                wrote=true;
                next={};
                if (change==Change::Clear) {
                    deadline=now+2000000;
                    return "net.pcurve.clear()\r\n";
                }
                if (change==Change::Human)
                    return std::string(current.legacy ? "km.move_limit(" : "km.humanize(") +
                           std::to_string(requestedValue)+")\r\n";
                if (change==Change::Trace)
                    return "net.trace("+std::to_string(requestedType)+","+std::to_string(requestedValue)+")\r\n";
                return (change==Change::CloneOn || change==Change::Install) ? "net.trace(5,1)\r\n" : "net.trace(0,0)\r\n";
            default: return {};
        }
    }
    std::string json() const {
        std::ostringstream out;
        out<<std::boolalpha<<"{\"revision\":\""<<revision<<"\",\"busy\":"<<busy()
           <<",\"progress\":"<<(payload.empty() ? 0 : sent*200/payload.size())
           <<",\"known\":"<<current.known<<",\"model_known\":"<<current.modelKnown<<",\"valid\":"<<current.valid
           <<",\"enabled\":"<<current.enabled()<<",\"count\":"<<current.count
           <<",\"trace\":"<<current.type<<",\"value\":"<<current.value
           <<",\"humanize\":"<<current.human<<",\"version\":\""<<current.version
           <<"\",\"error\":\""<<error<<"\"}";
        return out.str();
    }
};
} // namespace aiyolo::mtkmbox

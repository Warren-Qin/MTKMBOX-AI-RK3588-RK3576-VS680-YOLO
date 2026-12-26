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

#include <cctype>
#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <fstream>
#include <map>
#include <sstream>
#include <string>
#include <vector>

namespace aiyolo::vision {

// 零外部依赖轻量级只读 JSON 解析器（供板端 C++20 读取 config.json 与 manifest.json）。
struct JsonValue {
    enum class Type { Null, Bool, Number, String, Array, Object };

    Type type = Type::Null;
    bool bool_val = false;
    double num_val = 0.0;
    std::string str_val;
    std::vector<JsonValue> arr_val;
    std::map<std::string, JsonValue> obj_val;

    bool is_object() const { return type == Type::Object; }
    bool is_array() const { return type == Type::Array; }
    bool is_string() const { return type == Type::String; }
    bool is_number() const { return type == Type::Number; }
    bool is_bool() const { return type == Type::Bool; }

    const JsonValue* get(const std::string& key) const {
        if (type != Type::Object) return nullptr;
        auto it = obj_val.find(key);
        return (it != obj_val.end()) ? &it->second : nullptr;
    }

    std::string get_string(const std::string& key, const std::string& def = "") const {
        const auto* v = get(key);
        return (v && v->is_string()) ? v->str_val : def;
    }

    bool get_bool(const std::string& key, bool def = false) const {
        const auto* v = get(key);
        return (v && v->is_bool()) ? v->bool_val : def;
    }

    double get_double(const std::string& key, double def = 0.0) const {
        const auto* v = get(key);
        return (v && v->is_number()) ? v->num_val : def;
    }

    int get_int(const std::string& key, int def = 0) const {
        const auto* v = get(key);
        return (v && v->is_number()) ? static_cast<int>(std::llround(v->num_val)) : def;
    }
};

namespace detail {

class JsonParser {
public:
    explicit JsonParser(const std::string& src) : s_(src) {}

    bool parse(JsonValue& out, std::string& err) {
        skip_ws();
        if (!parse_value(out, err)) {
            return false;
        }
        skip_ws();
        if (pos_ != s_.size()) {
            err = "unexpected trailing characters in JSON";
            return false;
        }
        return true;
    }

private:
    void skip_ws() {
        while (pos_ < s_.size() && std::isspace(static_cast<unsigned char>(s_[pos_]))) {
            ++pos_;
        }
    }

    bool match(const char* lit) {
        const std::size_t n = std::char_traits<char>::length(lit);
        if (s_.compare(pos_, n, lit) == 0) {
            pos_ += n;
            return true;
        }
        return false;
    }

    bool parse_value(JsonValue& out, std::string& err) {
        skip_ws();
        if (pos_ >= s_.size()) {
            err = "unexpected end of JSON";
            return false;
        }
        const char c = s_[pos_];
        if (c == '{') return parse_object(out, err);
        if (c == '[') return parse_array(out, err);
        if (c == '"') {
            out.type = JsonValue::Type::String;
            return parse_string(out.str_val, err);
        }
        if (c == 't' && match("true")) {
            out.type = JsonValue::Type::Bool;
            out.bool_val = true;
            return true;
        }
        if (c == 'f' && match("false")) {
            out.type = JsonValue::Type::Bool;
            out.bool_val = false;
            return true;
        }
        if (c == 'n' && match("null")) {
            out.type = JsonValue::Type::Null;
            return true;
        }
        if (c == '-' || std::isdigit(static_cast<unsigned char>(c))) {
            return parse_number(out, err);
        }
        err = std::string("unexpected JSON token at offset ") + std::to_string(pos_);
        return false;
    }

    bool parse_string(std::string& out, std::string& err) {
        if (pos_ >= s_.size() || s_[pos_] != '"') {
            err = "expected '\"'";
            return false;
        }
        ++pos_;
        out.clear();
        while (pos_ < s_.size()) {
            const char c = s_[pos_++];
            if (c == '"') {
                return true;
            }
            if (c == '\\') {
                if (pos_ >= s_.size()) {
                    err = "unterminated escape sequence";
                    return false;
                }
                const char esc = s_[pos_++];
                switch (esc) {
                    case '"': out.push_back('"'); break;
                    case '\\': out.push_back('\\'); break;
                    case '/': out.push_back('/'); break;
                    case 'b': out.push_back('\b'); break;
                    case 'f': out.push_back('\f'); break;
                    case 'n': out.push_back('\n'); break;
                    case 'r': out.push_back('\r'); break;
                    case 't': out.push_back('\t'); break;
                    case 'u': {
                        if (pos_ + 4 > s_.size()) {
                            err = "truncated unicode escape";
                            return false;
                        }
                        const unsigned long cp = std::strtoul(s_.substr(pos_, 4).c_str(), nullptr, 16);
                        pos_ += 4;
                        if (cp < 0x80UL) {
                            out.push_back(static_cast<char>(cp));
                        } else if (cp < 0x800UL) {
                            out.push_back(static_cast<char>(0xC0UL | (cp >> 6)));
                            out.push_back(static_cast<char>(0x80UL | (cp & 0x3FUL)));
                        } else {
                            out.push_back(static_cast<char>(0xE0UL | (cp >> 12)));
                            out.push_back(static_cast<char>(0x80UL | ((cp >> 6) & 0x3FUL)));
                            out.push_back(static_cast<char>(0x80UL | (cp & 0x3FUL)));
                        }
                        break;
                    }
                    default:
                        out.push_back(esc);
                        break;
                }
            } else {
                out.push_back(c);
            }
        }
        err = "unterminated JSON string";
        return false;
    }

    bool parse_number(JsonValue& out, std::string& err) {
        const char* start = s_.c_str() + pos_;
        char* end = nullptr;
        const double v = std::strtod(start, &end);
        if (end == start) {
            err = "invalid JSON number";
            return false;
        }
        pos_ = static_cast<std::size_t>(end - s_.c_str());
        out.type = JsonValue::Type::Number;
        out.num_val = v;
        return true;
    }

    bool parse_array(JsonValue& out, std::string& err) {
        ++pos_;  // '['
        out.type = JsonValue::Type::Array;
        out.arr_val.clear();
        skip_ws();
        if (pos_ < s_.size() && s_[pos_] == ']') {
            ++pos_;
            return true;
        }
        while (pos_ < s_.size()) {
            JsonValue elem;
            if (!parse_value(elem, err)) return false;
            out.arr_val.push_back(std::move(elem));
            skip_ws();
            if (pos_ < s_.size() && s_[pos_] == ',') {
                ++pos_;
                continue;
            }
            if (pos_ < s_.size() && s_[pos_] == ']') {
                ++pos_;
                return true;
            }
            err = "expected ',' or ']' in array";
            return false;
        }
        err = "unterminated JSON array";
        return false;
    }

    bool parse_object(JsonValue& out, std::string& err) {
        ++pos_;  // '{'
        out.type = JsonValue::Type::Object;
        out.obj_val.clear();
        skip_ws();
        if (pos_ < s_.size() && s_[pos_] == '}') {
            ++pos_;
            return true;
        }
        while (pos_ < s_.size()) {
            skip_ws();
            std::string key;
            if (!parse_string(key, err)) return false;
            skip_ws();
            if (pos_ >= s_.size() || s_[pos_] != ':') {
                err = "expected ':' in object";
                return false;
            }
            ++pos_;
            JsonValue val;
            if (!parse_value(val, err)) return false;
            out.obj_val[std::move(key)] = std::move(val);
            skip_ws();
            if (pos_ < s_.size() && s_[pos_] == ',') {
                ++pos_;
                continue;
            }
            if (pos_ < s_.size() && s_[pos_] == '}') {
                ++pos_;
                return true;
            }
            err = "expected ',' or '}' in object";
            return false;
        }
        err = "unterminated JSON object";
        return false;
    }

    const std::string& s_;
    std::size_t pos_ = 0;
};

}  // namespace detail

inline bool parse_json(const std::string& text, JsonValue& out, std::string& err) {
    detail::JsonParser parser(text);
    return parser.parse(out, err);
}

inline bool parse_json_file(const std::string& path, JsonValue& out, std::string& err) {
    std::ifstream ifs(path);
    if (!ifs.is_open()) {
        err = "failed to open JSON file: " + path;
        return false;
    }
    std::ostringstream oss;
    oss << ifs.rdbuf();
    return parse_json(oss.str(), out, err);
}

}  // namespace aiyolo::vision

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

package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"regexp"
	"time"

	"aiyolo/control-api/internal/ipc"
)

var curveRevision = regexp.MustCompile("^[1-9][0-9]{0,18}$")

// GET reads only the serial daemon's cache. POST accepts no arbitrary commands.
func (s *Server) handlePersonalCurve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cmd := "CURVE"
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if origin := r.Header.Get("Origin"); origin != "http://"+r.Host && origin != "https://"+r.Host {
			writeJSON(w, 403, map[string]string{"error": "请从本机管理页操作"})
			return
		}
		var req struct {
			Op, Revision        string
			Model               []byte
			Trace, Steps, Level *int
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 5500))
		d.DisallowUnknownFields()
		if r.Header.Get("Content-Type") != "application/json" || d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
			writeJSON(w, 400, map[string]string{"error": "曲线请求无效"})
			return
		}
		noParams := req.Trace == nil && req.Steps == nil && req.Level == nil
		validRevision := curveRevision.MatchString(req.Revision)
		switch {
		case req.Op == "install" && validRevision && noParams && validPSTR(req.Model):
			cmd += fmt.Sprintf(" INSTALL %s %X", req.Revision, req.Model)
		case req.Model != nil:
			writeJSON(w, 400, map[string]string{"error": "个人模型格式或校验值无效"})
			return
		case req.Op == "clear" && validRevision && noParams:
			cmd += " CLEAR " + req.Revision
		case (req.Op == "try_short" || req.Op == "try_long") && noParams && req.Revision == "":
			s.tryCurve(w, req.Op == "try_long")
			return
		case req.Op == "read" && req.Revision == "" && noParams:
			cmd += " READ"
		case (req.Op == "on" || req.Op == "off") && validRevision && noParams:
			if req.Op == "on" {
				cmd += " ON " + req.Revision
			} else {
				cmd += " OFF " + req.Revision
			}
		case req.Op == "trace" && validRevision && req.Level == nil &&
			req.Trace != nil && *req.Trace >= 0 && *req.Trace <= 4 &&
			req.Steps != nil && *req.Steps >= 0 && *req.Steps <= 100:
			cmd += fmt.Sprintf(" TRACE %s %d %d", req.Revision, *req.Trace, *req.Steps)
		case req.Op == "humanize" && validRevision && req.Trace == nil && req.Steps == nil &&
			req.Level != nil && *req.Level >= 0 && *req.Level <= 3:
			cmd += fmt.Sprintf(" HUMAN %s %d", req.Revision, *req.Level)
		default:
			writeJSON(w, 400, map[string]string{"error": "请刷新曲线状态"})
			return
		}
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	res, err := ipc.QueryJSON(s.mtkmboxSock, cmd, 350*time.Millisecond)
	if err != nil || res["curve"] == nil {
		writeJSON(w, 503, map[string]string{"error": "串口服务未就绪"})
	} else if r.Method == http.MethodPost && res["ok"] != true {
		writeJSON(w, 409, map[string]string{"error": "请松开按键，刷新盒子状态后重试"})
	} else {
		writeJSON(w, 200, res)
	}
}

// Accept only a complete PSTR v1. Serial framing and CRC are derived from
// these bytes, never from user-supplied command fragments or metadata.
func validPSTR(b []byte) bool {
	end := len(b) - 4
	le := binary.LittleEndian
	if len(b) < 36 || len(b) > 3856 || string(b[:4]) != "PSTR" || b[4] != 1 || b[5] < 1 || b[5] > 48 ||
		int(le.Uint16(b[6:])) != len(b) || le.Uint32(b[8:]) != 0 || le.Uint32(b[end:]) != crc32.ChecksumIEEE(b[:end]) {
		return false
	}
	seen := [48]bool{}
	pos := 12
	for i := 0; i < int(b[5]); i++ {
		if pos+8 > end {
			return false
		}
		key, n := b[pos], int(b[pos+1])
		if key >= 48 || seen[key] || n < 2 || n > 12 || b[pos+2] == 0 || b[pos+3] != 0 || le.Uint16(b[pos+4:]) == 0 || le.Uint16(b[pos+6:]) == 0 {
			return false
		}
		seen[key] = true
		pos += 8
		if pos+6*n > end {
			return false
		}
		prev := -1
		for j := 0; j < n; j++ {
			tick, u, v := int(le.Uint16(b[pos:])), le.Uint16(b[pos+2:]), le.Uint16(b[pos+4:])
			if tick <= prev || (j == 0 && (tick != 0 || u != 0 || v != 0)) || (j == n-1 && (tick != 65535 || u != 8192 || v != 0)) {
				return false
			}
			prev = tick
			pos += 6
		}
	}
	return pos == end
}

// Tests are fixed firmware movements, bound to a fresh hardware middle press.
// Keep automation edits out until the serial owner accepts or rejects the press.
func (s *Server) tryCurve(w http.ResponseWriter, long bool) {
	a := s.auto
	if a == nil {
		writeJSON(w, 503, map[string]string{"error": "自动化未就绪"})
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.rules {
		if r.Enabled && r.Button == "middle" {
			writeJSON(w, 409, map[string]string{"error": "中键已绑定自动化规则，请先停用该规则"})
			return
		}
	}
	cmd := "SAMPLE_SHORT"
	if long {
		cmd = "SAMPLE_LONG"
	}
	res, err := ipc.QueryJSON(s.mtkmboxSock, cmd, 150*time.Millisecond)
	if err != nil || res["ok"] != true {
		writeJSON(w, 409, map[string]string{"error": "请检查中键绑定和串口连接，松开后重新按住透传鼠标中键"})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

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
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"time"

	"aiyolo/control-api/internal/ipc"
)

var carSessionID = regexp.MustCompile("^[0-9a-f]{32}$")

// No persistent config writes, no serial commands, and no arbitrary class IDs.
func (s *Server) handleCarTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
		writeJSON(w, 400, map[string]string{"error": "需要 JSON POST"})
		return
	}
	if origin := r.Header.Get("Origin"); origin != "http://"+r.Host && origin != "https://"+r.Host {
		writeJSON(w, 403, map[string]string{"error": "请在本机管理页打开测试"})
		return
	}
	var req struct{ ID, Op string }
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF || !carSessionID.MatchString(req.ID) || (req.Op != "renew" && req.Op != "end") {
		writeJSON(w, 400, map[string]string{"error": "测试请求无效"})
		return
	}
	result, err := ipc.QueryJSON(s.visionSock, "CAR_TEST "+req.ID+" "+req.Op, 400*time.Millisecond)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "视觉服务未就绪"})
	} else if result["ok"] != true {
		writeJSON(w, 409, result)
	} else {
		writeJSON(w, 200, result)
	}
}

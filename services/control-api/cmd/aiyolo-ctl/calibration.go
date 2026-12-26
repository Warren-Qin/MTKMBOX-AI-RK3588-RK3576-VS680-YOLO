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
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"aiyolo/control-api/internal/ipc"
)

// Only fixed test steps are accepted. The browser cannot choose a displacement.
var calibrationSteps = [][2]int{{48, 0}, {-48, 0}, {0, 48}, {0, -48}, {-64, -64}, {64, -64}, {64, 64}, {-64, 64}}

type calibrationStep struct {
	key, button string
	count       uint32
	index       int
	expires     time.Time
}

func (s *Server) handleCalibration(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
		fail(400, "仅接受 JSON POST")
		return
	}
	origin := r.Header.Get("Origin")
	if origin != "http://"+r.Host && origin != "https://"+r.Host {
		fail(403, "仅允许本机页面发起校准")
		return
	}
	var req struct {
		Op     string `json:"op"`
		Index  int    `json:"index"`
		Button string `json:"button"`
		Ticket string `json:"ticket"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(400, "校准请求不正确")
		return
	}
	a := s.auto
	if a == nil {
		fail(503, "自动化尚未就绪")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mode != "off" {
		fail(409, "请先停止自动化再校准")
		return
	}
	if req.Op == "arm" {
		if (req.Button != "middle" && req.Button != "left" && req.Button != "right") || req.Index < 0 || req.Index >= len(calibrationSteps) {
			fail(400, "请选择中键、左键或右键和有效的测试点")
			return
		}
		for _, tr := range s.cfgStore.Get().Mtkmbox.Triggers {
			if tr.Enabled && tr.Button == req.Button {
				fail(409, "该按键已有硬件规则，请换键")
				return
			}
		}
		b := s.readButtons()
		if !b.Connected || b.Mask != 0 {
			fail(409, "请检查串口并松开所有鼠标按键")
			return
		}
		var key [16]byte
		if _, err := rand.Read(key[:]); err != nil {
			fail(500, "无法初始化")
			return
		}
		a.calibration = &calibrationStep{hex.EncodeToString(key[:]), req.Button, b.Presses[bits[req.Button]], req.Index, time.Now().Add(8 * time.Second)}
		writeJSON(w, 200, map[string]any{"ticket": a.calibration.key, "step": calibrationSteps[req.Index]})
		return
	}
	p := a.calibration
	if p == nil || p.key != req.Ticket {
		fail(409, "测试已取消，请重新回到中心")
		return
	}
	a.calibration = nil
	if req.Op == "cancel" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if req.Op != "sample" || time.Now().After(p.expires) {
		fail(409, "测试超时，请重新回到中心")
		return
	}
	for _, tr := range s.cfgStore.Get().Mtkmbox.Triggers {
		if tr.Enabled && tr.Button == p.button {
			fail(409, "该按键已有硬件规则")
			return
		}
	}
	b := s.readButtons()
	bit := bits[p.button]
	if !b.Connected || b.Mask != 1<<bit || b.Presses[bit] != p.count+1 || r.Context().Err() != nil {
		fail(409, "请等提示后仅按住指定按键")
		return
	}
	v := calibrationSteps[p.index]
	// Use sequence 1 for the only permitted sample of this physical press.
	cmd := fmt.Sprintf("AUTO_POINT %d %d 1 %d %d", bit, b.Presses[bit], v[0], v[1])
	result, err := ipc.QueryJSON(s.mtkmboxSock, cmd, 45*time.Millisecond)
	if err != nil || result["ok"] != true {
		fail(409, "未收到串口确认，请保持按住并重试")
		return
	}
	writeJSON(w, 200, map[string]any{"step": v})
}

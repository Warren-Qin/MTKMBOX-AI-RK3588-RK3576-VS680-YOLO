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
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCalibration(t *testing.T) {
	var mask, presses atomic.Int32
	writes := make(chan string, 8)
	sock, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "BUTTONS" {
			return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int32{0, 0, presses.Load(), 0, 0}}
		}
		writes <- cmd
		return map[string]any{"ok": true}
	})
	defer stop()
	s, _ := newTestServer(t, false, "", "", sock)
	s.auto = newAutomation(t.TempDir() + "/rules.json")
	post := func(body, auth, origin string, want int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/automation/calibration", strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		s.requireAuthMiddleware(s.handleCalibration)(w, req)
		if w.Code != want {
			t.Fatalf("status %d want %d %s", w.Code, want, w.Body)
		}
		var data struct{ Ticket string }
		json.Unmarshal(w.Body.Bytes(), &data)
		return fmt.Sprintf(`{"op":"sample","ticket":"%s"}`, data.Ticket)
	}
	origin := "http://example.com"
	arm := `{"op":"arm","button":"middle","index":4}`
	post(arm, "Bearer mtagent_test", origin, 403)
	post(arm, "", "http://other.invalid", 403)
	post(`{"op":"arm","button":"middle","dx":10}`, "", origin, 400)
	s.requireAuth = true
	post(arm, "", origin, 401)
	s.requireAuth = false
	s.auto.setMode(s, "live")
	post(arm, "", origin, 409)
	s.auto.setMode(s, "off")
	for _, invalid := range []string{"side1", "side2", "none", ""} {
		post(strings.Replace(arm, "middle", invalid, 1), "", origin, 400)
	}
	wrong := post(arm, "", origin, 200)
	mask.Store(16)
	post(wrong, "", origin, 409)
	mask.Store(0)
	sample := post(arm, "", origin, 200)
	post(sample, "", origin, 409)
	sample = post(arm, "", origin, 200)
	presses.Store(1)
	mask.Store(4)
	post(arm, "", origin, 409)
	post(sample, "", origin, 200)
	post(sample, "", origin, 409)
	if len(writes) != 1 || <-writes != "AUTO_POINT 2 1 1 -64 -64" {
		t.Fatal("unexpected movement")
	}
	mask.Store(0)
	sample = post(arm, "", origin, 200)
	s.auto.setMode(s, "off")
	post(sample, "", origin, 409)
}

func TestManualScaleOnly(t *testing.T) {
	s, mux := newTestServer(t, false, "", "", "")
	s.auto = newAutomation(t.TempDir() + "/rules.json")
	base := testAutoRule()
	base.Action = "follow_target"
	s.auto.rules = []rule{base}
	raw := `{"op":"apply_scale","revision":0,"rules":[{"name":"测试","scale_x":0.6,"scale_y":0.75,"enabled":false,"button":"left"}]}`
	post := func(path, body string, code int) {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatal(w.Code, w.Body)
		}
	}
	const path = "/api/v1/automation"
	post(path+"/calibration", `{"op":"arm","button":"middle","index":0}`, 404)
	post(path, raw, 400)
	if s.auto.revision != 0 || s.auto.rules[0].ScaleX != nil {
		t.Fatal("disabled calibration changed a rule")
	}
	x, y := 0.6, 0.75
	base.ScaleX, base.ScaleY = &x, &y
	rules, err := json.Marshal([]rule{base})
	if err != nil {
		t.Fatal(err)
	}
	save := fmt.Sprintf(`{"op":"save","revision":0,"rules":%s}`, rules)
	post(path, save, 200)
	post(path, save, 409)
	changed := newAutomation(s.auto.path).rules[0]
	if *changed.ScaleX != 0.6 || *changed.ScaleY != 0.75 || changed.Button != base.Button || !changed.Enabled || changed.Action != base.Action {
		t.Fatal("wrong saved rule")
	}
}

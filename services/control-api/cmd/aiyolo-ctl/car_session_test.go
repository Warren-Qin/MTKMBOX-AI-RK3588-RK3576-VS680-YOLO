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
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCarSession(t *testing.T) {
	id := strings.Repeat("a", 32)
	vision, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd != "CAR_TEST "+id+" renew" && cmd != "CAR_TEST "+id+" end" {
			t.Errorf("unexpected command %q", cmd)
		}
		return map[string]any{"ok": true}
	})
	defer stop()
	s := Server{visionSock: vision}
	for _, c := range []struct {
		host, op string
		code     int
	}{{"example.com", "renew", 200}, {"example.com", "end", 200}, {"invalid.test", "renew", 403}, {"example.com", "start", 400}} {
		r := httptest.NewRequest("POST", "/api/v1/test/car", strings.NewReader(`{"id":"`+id+`","op":"`+c.op+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+c.host)
		w := httptest.NewRecorder()
		s.handleCarTest(w, r)
		if w.Code != c.code {
			t.Fatal(w.Code)
		}
	}
}

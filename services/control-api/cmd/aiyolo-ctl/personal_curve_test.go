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

func TestPersonalCurveCommands(t *testing.T) {
	for _, c := range []struct {
		body, origin, command string
		status                int
	}{
		{"", "", "CURVE", 200},
		{`{"op":"read"}`, "http://box", "CURVE READ", 200},
		{`{"op":"on","revision":"21"}`, "http://box", "CURVE ON 21", 200},
		{`{"op":"off","revision":"22"}`, "http://box", "CURVE OFF 22", 200},
		{`{"op":"on"}`, "http://box", "", 400},
		{`{"op":"off","revision":"12\nRELOAD_CONFIG"}`, "http://box", "", 400},
		{`{"op":"read"}`, "http://other", "", 403},
		{`{"op":"clear"}`, "http://box", "", 400},
		{`{"op":"read","cmd":"other"}`, "http://box", "", 400},
		{`{"op":"trace","revision":"21","trace":0,"steps":0}`, "http://box", "CURVE TRACE 21 0 0", 200},
		{`{"op":"trace","revision":"21","trace":4,"steps":100}`, "http://box", "CURVE TRACE 21 4 100", 200},
		{`{"op":"humanize","revision":"21","level":0}`, "http://box", "CURVE HUMAN 21 0", 200},
		{`{"op":"humanize","revision":"21","level":3}`, "http://box", "CURVE HUMAN 21 3", 200},
		{`{"op":"trace","revision":"21","trace":5,"steps":1}`, "http://box", "", 400},
		{`{"op":"trace","revision":"21","trace":0,"steps":101}`, "http://box", "", 400},
		{`{"op":"trace","revision":"21","trace":2}`, "http://box", "", 400},
		{`{"op":"humanize","revision":"21","level":4}`, "http://box", "", 400},
		{`{"op":"humanize","revision":"21","level":-1}`, "http://box", "", 400},
		{`{"op":"humanize","revision":"21","level":1,"steps":1}`, "http://box", "", 400},
		{`{"op":"read","revision":"21","level":2}`, "http://box", "", 400},
		{`{"op":"on","revision":"21","steps":2}`, "http://box", "", 400},
		{`{"op":"install","revision":"21","model":"UFNUUgEBJAAAAAAAAAIBAKoAWgAAAAAAAAD//wAgAACQLJ4h"}`, "http://box", "CURVE INSTALL 21 50535452010124000000000000020100AA005A00000000000000FFFF00200000902C9E21", 200},
		{`{"op":"install","revision":"21","model":"UFNUUgEBJAAAAAAAAAIBAKoAWgAAAAAAAAD//wIAAAD7otqz"}`, "http://box", "", 400},
		{`{"op":"install","revision":"21","model":"UFNUUgEBJAAAAAAAAAIBAKoAWgAAAAAAAAD//wAgAACQLJ4="}`, "http://box", "", 400},
		{`{"op":"install","revision":"21","model":"Z2FyYmFnZQ=="}`, "http://box", "", 400},
		{`{"op":"clear","revision":"21"}`, "http://box", "CURVE CLEAR 21", 200},
	} {
		sock, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd != c.command {
				t.Errorf("unexpected command %q", cmd)
			}
			return map[string]any{"ok": true, "curve": map[string]any{}}
		})
		method := "POST"
		if c.body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "http://box/api/v1/mtkmbox/curve", strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", c.origin)
		w := httptest.NewRecorder()
		(&Server{mtkmboxSock: sock}).handlePersonalCurve(w, r)
		stop()
		if w.Code != c.status {
			t.Fatalf("%s: got %d", c.body, w.Code)
		}
	}
}

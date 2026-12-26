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
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginLifecycleAndPermissions(t *testing.T) {
	srv, mux := newTestServer(t, false, "", "", "")
	path := filepath.Join(t.TempDir(), "automation.json")
	srv.auto = newAutomation(path)
	call := func(endpoint, body, key string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/v1/"+endpoint, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d want %d", endpoint, w.Code, status)
		}
		return w.Body.String()
	}
	raw, err := os.ReadFile("../../../../sdk/examples/center-event.json")
	if err != nil {
		t.Fatal(err)
	}
	sample := strings.Replace(string(raw), "false", "true", 1)
	install := "{\"op\":\"install\",\"revision\":0,\"plugin\":" + sample + "}"
	srv.requireAuth = true
	if !strings.Contains(call("sdk/capabilities", "", "", 200), "MTKMBOX") {
		t.Fatal("missing brand")
	}
	call("plugins", "", "", 401)
	call("plugins", install, "", 401)
	srv.requireAuth = false
	call("plugins", strings.Replace(install, "\"schema\":", "\"code\":\"x\",\"schema\":", 1), "", 400)
	call("plugins", strings.Replace(install, "\"event\"", "\"shell\"", 1), "", 400)
	call("plugins", strings.Replace(install, "\"revision\":0,", "", 1), "", 409)
	call("plugins", strings.Replace(install, "install", "inspect", 1), "", 200)
	if len(srv.auto.rules) != 0 || srv.auto.revision != 0 {
		t.Fatal("preview mutated state")
	}
	call("plugins", install, "", 200)
	call("plugins", install, "", 409)
	call("plugins", strings.Replace(install, "\"revision\":0", "\"revision\":1", 1), "", 400)
	loaded := newAutomation(path)
	if len(loaded.rules) != 1 || loaded.rules[0].Enabled || loaded.mode != "off" || loaded.rules[0].Plugin == nil {
		t.Fatal("unsafe persisted state")
	}
	if !strings.Contains(call("plugins", "", "", 200), "example.center-event") {
		t.Fatal("missing plugin")
	}
	var tok struct{ Token string }
	if json.Unmarshal([]byte(call("automation", "{\"op\":\"token\",\"scopes\":[\"validate\"]}", "", 200)), &tok) != nil || tok.Token == "" {
		t.Fatal("token")
	}
	srv.requireAuth = true
	call("plugins", "", tok.Token, 403)
	call("plugins", install, tok.Token, 403)
	call("automation", "", tok.Token, 403)
	call("automation/agent", "", tok.Token, 403)
	call("automation/agent", "{\"op\":\"propose\"}", tok.Token, 403)
	call("automation/agent", "{\"op\":\"live\"}", tok.Token, 403)
	data, _ := json.Marshal(loaded.rules)
	call("automation/agent", "{\"op\":\"validate\",\"rules\":"+string(data)+"}", tok.Token, 400)
	loaded.rules[0].Plugin = nil
	data, _ = json.Marshal(loaded.rules)
	call("automation/agent", "{\"op\":\"validate\",\"rules\":"+string(data)+"}", tok.Token, 200)
	srv.requireAuth = false
	call("plugins", "{\"op\":\"uninstall\",\"revision\":1,\"id\":\"example.center-event\"}", "", 200)
	if len(newAutomation(path).rules) != 0 {
		t.Fatal("uninstall failed")
	}
}

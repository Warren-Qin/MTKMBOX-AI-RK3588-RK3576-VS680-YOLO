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
	"aiyolo/control-api/internal/auth"
	"aiyolo/control-api/internal/sshaccess"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSSHEnrollment(t *testing.T) {
	mgr, err := auth.NewManager(filepath.Join(t.TempDir(), "cred"))
	if err != nil {
		t.Fatal(err)
	}
	if err = mgr.SetupPassword("local-testing-only"); err != nil {
		t.Fatal(err)
	}
	tok, err := mgr.Login("local-testing-only")
	if err != nil {
		t.Fatal(err)
	}
	s := Server{physicalSetup: true, requireAuth: true, authMgr: mgr}
	key := "ssh-ed25519 " + base64.StdEncoding.EncodeToString([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"+strings.Repeat("K", 32)))
	_, fp := sshaccess.Public(key)
	if fp == "" {
		t.Fatal("key")
	}
	var state = sshaccess.State{Host: key}
	gestured := false
	s.ssh.gesture = func(context.Context) bool { return gestured }
	s.ssh.broker = func(cmd sshaccess.Command) (sshaccess.State, error) {
		if cmd.Op == "enable" {
			if cmd.Key != key || !gestured {
				t.Fatal("unexpected key or missing gesture")
			}
			state.Enabled = true
			state.Fingerprint = fp
		} else if cmd.Op == "disable" {
			state = sshaccess.State{Host: key}
		}
		return state, nil
	}
	run := func(path, body, token string, code int) sshStatus {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/ssh"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		if path == "/offer" {
			s.handleSSHOffer(w, r)
		} else {
			s.requireAuthMiddleware(s.handleSSH)(w, r)
		}
		if w.Code != code {
			t.Fatalf("wanted %d got %d %s", code, w.Code, w.Body.String())
		}
		var res sshStatus
		json.Unmarshal(w.Body.Bytes(), &res)
		return res
	}
	begin := `{"op":"begin"}`
	run("", begin, "", 401)
	run("", begin, "mtagent_test", 403)
	p := run("", begin, tok, 200)
	run("", begin, tok, 409)
	offer := func(pair, pub string, code int) {
		buf, _ := json.Marshal(map[string]string{"pair": pair, "public_key": pub})
		run("/offer", string(buf), "", code)
	}
	offer("wrong", key, 409)
	for _, bad := range []string{"command=x " + key, key + "\n" + key, "ssh-ed25519 Zm9v", "ssh-rsa AAAA"} {
		offer(p.Pair, bad, 409)
	}
	offer(p.Pair, key+" local name", 202)
	offer(p.Pair, key, 409)
	approval := func(pair, f string, code int) {
		run("", `{"op":"approve","pair":"`+pair+`","fingerprint":"`+f+`"}`, tok, code)
	}
	approval(p.Pair, "wrong", 409)
	approval(p.Pair, fp, 409)
	gestured = true
	approval(p.Pair, fp, 409)
	p = run("", begin, tok, 200)
	s.ssh.until = time.Now().Add(-time.Second)
	offer(p.Pair, key, 409)
	p = run("", begin, tok, 200)
	offer(p.Pair, key, 202)
	approval(p.Pair, fp, 200)
	if !state.Enabled {
		t.Fatal("not enabled")
	}
	approval(p.Pair, fp, 409)
	run("", begin, tok, 409)
	run("", `{"op":"disable"}`, tok, 200)
	if state.Enabled {
		t.Fatal("not revoked")
	}
	p = run("", begin, tok, 200)
	run("", `{"op":"cancel","pair":"`+p.Pair+`"}`, tok, 200)
	offer(p.Pair, key, 409)
}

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
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestHDMILoopoutConfig(t *testing.T) {
	reloads := make(chan struct{}, 3)
	sock, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "RELOAD_CONFIG" {
			reloads <- struct{}{}
		}
		return map[string]any{"ok": true}
	})
	defer stop()
	srv, mux := newTestServer(t, false, "", sock, "")
	request := func(method, path string, data []byte, want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(data)))
		if rec.Code != want {
			t.Fatalf("%s %s returned %d: %s", method, path, rec.Code, rec.Body.String())
		}
		if want == 200 {
			select {
			case <-reloads:
			case <-time.After(time.Second):
				t.Fatal("missing vision reload")
			}
		}
	}
	const path = "/api/v1/config"
	original := srv.cfgStore.Get()
	raw, err := json.Marshal(original)
	if err != nil || !bytes.Contains(raw, []byte(`"hdmi_loopout":false`)) {
		t.Fatalf("expected default off: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	vision := cfg["vision"].(map[string]any)
	put := func(code int) {
		t.Helper()
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		request("PUT", path, b, code)
	}
	for _, invalid := range []any{nil, 0, 1, "true", []any{}, map[string]any{}} {
		vision["hdmi_loopout"] = invalid
		put(400)
	}
	if srv.cfgStore.Get().ConfigVersion != original.ConfigVersion {
		t.Fatal("invalid data changed config")
	}
	vision["hdmi_loopout"] = true
	put(200)
	if !srv.cfgStore.Get().Vision.HDMILoopout {
		t.Fatal("switch did not persist")
	}
	if live, ok := srv.queryVisionStatus(srv.cfgStore.Get()); !ok || live["hdmi_loopout"].(map[string]any)["state"] != "unsupported" {
		t.Fatal("legacy vision must report unsupported")
	}
	delete(vision, "hdmi_loopout")
	put(200)
	if srv.cfgStore.Get().Vision.HDMILoopout {
		t.Fatal("legacy import did not default to off")
	}
	request("POST", path+"/rollback", nil, 200)
	if got := srv.cfgStore.Get(); !got.Vision.HDMILoopout || got.ConfigVersion != original.ConfigVersion+3 {
		t.Fatal("rollback lost switch or version")
	}
}

func TestHDMILoopoutStatus(t *testing.T) {
	want := map[string]any{
		"enabled": true, "supported": true, "state": "waiting_input", "connector": "HDMI-A-1",
		"mode": "", "path": "", "fps": 0.0, "displayed_frames": 0.0, "dropped_frames": 0.0, "last_error": "",
	}
	sock, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		return map[string]any{"hdmi_loopout": want}
	})
	srv, _ := newTestServer(t, false, "", sock, "")
	cfg := srv.cfgStore.Get()
	live, ok := srv.queryVisionStatus(cfg)
	stop()
	if !ok || !reflect.DeepEqual(live["hdmi_loopout"], want) {
		t.Fatalf("status was modified: %v", live)
	}
	cfg.Vision.HDMILoopout = true
	offline, ok := srv.queryVisionStatus(cfg)
	if ok || offline["hdmi_loopout"].(map[string]any)["state"] != "error" {
		t.Fatal("offline vision must not indicate output")
	}
}

func TestHDMILoopoutIsolatedWrite(t *testing.T) {
	const path = "/api/v1/hardware/hdmi/loopout"
	vision, serial := make(chan string, 4), make(chan string, 4)
	vSock, stopVision := startMockUnixIPC(t, func(cmd string) map[string]any {
		vision <- cmd
		return map[string]any{"ok": true}
	})
	defer stopVision()
	mSock, stopSerial := startMockUnixIPC(t, func(cmd string) map[string]any {
		serial <- cmd
		return map[string]any{"ok": true}
	})
	defer stopSerial()
	srv, mux := newTestServer(t, true, "", vSock, mSock)
	request := func(method, body string, want int) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewBufferString(body)))
		if rec.Code != want {
			t.Fatalf("%s %q returned %d, want %d: %s", method, body, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	const on = `{"enabled":true}`
	orig := srv.cfgStore.Get()
	request("PUT", on, 401)
	srv.protectWrites = false
	request("POST", on, 405)
	for _, bad := range []string{
		"", "null", "[]", "{}", `{"enabled":null}`, `{"enabled":0}`, `{"enabled":"true"}`, `{"Enabled":true}`,
		`{"enabled":true,"enabled":false}`, `{"enabled":true,"vision":{}}`, on + "{}", on + "junk", on + string(bytes.Repeat([]byte(" "), 1024)),
	} {
		request("PUT", bad, 400)
	}
	if !reflect.DeepEqual(orig, srv.cfgStore.Get()) {
		t.Fatal("invalid or unauthorized request changed configuration")
	}
	orig.Detection.ConfidenceThreshold = 0.71
	latest, err := srv.cfgStore.UpdateAtomic(orig)
	if err != nil {
		t.Fatal(err)
	}
	raw := request("PUT", on, 200)
	saved := srv.cfgStore.Get()
	expected := latest
	expected.Vision.HDMILoopout = true
	expected.ConfigVersion++
	expected.UpdatedAt = saved.UpdatedAt
	wantJSON, err := json.Marshal(expected)
	if err != nil || !reflect.DeepEqual(saved, expected) || !bytes.Equal(bytes.TrimSpace(raw), wantJSON) {
		t.Fatalf("isolated write changed unrelated settings or response: %s", raw)
	}
	select {
	case cmd := <-vision:
		if cmd != "RELOAD_HDMI_LOOPOUT" {
			t.Fatalf("unexpected vision command: %q", cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("vision was not notified")
	}
	select {
	case cmd := <-serial:
		t.Fatalf("unexpected serial command: %q", cmd)
	case <-time.After(100 * time.Millisecond):
	}
	rolled, err := srv.cfgStore.Rollback()
	if err != nil || rolled.Vision.HDMILoopout || rolled.Detection.ConfidenceThreshold != 0.71 {
		t.Fatalf("isolated update did not back up latest config: %v", err)
	}
}

func TestHDMILoopoutStaleFullWrite(t *testing.T) {
	srv, mux := newTestServer(t, false, "", "", "")
	put := func(path string, body any, want int) {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("PUT", path, bytes.NewReader(b)))
		if rec.Code != want || (want == 409 && !bytes.Contains(rec.Body.Bytes(), []byte("刷新"))) {
			t.Fatalf("want %d, got %d: %s", want, rec.Code, rec.Body.String())
		}
	}
	for _, enabled := range []bool{true, false} {
		stale := srv.cfgStore.Get()
		put("/api/v1/hardware/hdmi/loopout", map[string]bool{"enabled": enabled}, 200)
		latest := srv.cfgStore.Get()
		stale.Detection.ConfidenceThreshold = 0.68
		put("/api/v1/config", stale, 409)
		if !reflect.DeepEqual(srv.cfgStore.Get(), latest) {
			t.Fatal("conflicting request changed stored config")
		}
		// Stale versions with the same switch still follow normal PUT semantics.
		stale.Vision.HDMILoopout = latest.Vision.HDMILoopout
		put("/api/v1/config", stale, 200)
	}
}

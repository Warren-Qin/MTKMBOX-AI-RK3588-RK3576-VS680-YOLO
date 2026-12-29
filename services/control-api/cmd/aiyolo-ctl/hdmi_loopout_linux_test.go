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
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"aiyolo/control-api/internal/ipc"
)

// The HTTP handler, on-disk store, Unix socket and C++ process are real. The
// external EDID helper deliberately fails closed. No display or TCP listener.
func TestHDMILoopoutVisionIPC(t *testing.T) {
	bin := os.Getenv("AIYOLO_TEST_VISION_BIN")
	if bin == "" {
		t.Skip("set AIYOLO_TEST_VISION_BIN to a Linux vision build with HDMI loop-out")
	}
	sock := filepath.Join(t.TempDir(), "v.sock")
	srv, mux := newTestServer(t, false, "", sock, "")
	dir := filepath.Dir(srv.cfgStore.NetSnapPath())
	helper := filepath.Join(dir, "no_device.py")
	if err := os.WriteFile(helper, []byte("raise SystemExit(1)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	vision := exec.CommandContext(ctx, bin, "--mode", "run", "--socket", sock,
		"--config", filepath.Join(dir, "config.json"), "--models-dir", filepath.Join(dir, "models"),
		"--edid-dir", filepath.Join(dir, "edid"), "--edid-script", helper)
	if err := vision.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = vision.Process.Signal(os.Interrupt)
		if err := vision.Wait(); err != nil {
			t.Errorf("vision did not stop cleanly: %v", err)
		}
	}()
	await := func(enabled, detection bool) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/status", nil))
			var body struct {
				Vision struct {
					Running   bool           `json:"running"`
					Allowed   bool           `json:"capture_allowed"`
					Detection bool           `json:"detection_enabled"`
					Loop      map[string]any `json:"hdmi_loopout"`
				} `json:"vision"`
			}
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
				t.Fatal("status did not return JSON")
			}
			v := body.Vision
			if v.Running && v.Loop["enabled"] == enabled {
				state := "off"
				if enabled {
					state = "waiting_input"
				}
				if v.Detection != detection || v.Allowed || v.Loop["supported"] != true ||
					v.Loop["state"] != state || v.Loop["displayed_frames"] != float64(0) {
					t.Fatalf("incorrect detection, EDID gate or output: %+v", v)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for loopout=%t", enabled)
	}
	await(false, true)
	if err := ipc.SendCommand(sock, "PAUSE", time.Second); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		data, _ := json.Marshal(map[string]bool{"enabled": enabled})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/hardware/hdmi/loopout", bytes.NewReader(data)))
		if rec.Code != 200 {
			t.Fatalf("switch failed: %d", rec.Code)
		}
		await(enabled, false)
	}
}

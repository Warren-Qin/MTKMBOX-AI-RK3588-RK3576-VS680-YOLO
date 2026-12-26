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
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDebugTiming(t *testing.T) {
	var d debugSession
	if d.record(1, 2, 3) != nil {
		t.Fatal("disabled")
	}
	d.enabled = true
	if d.record(0, 1, 2) != nil || d.record(3, 1, 4) != nil {
		t.Fatal("bad timestamps")
	}
	for i := int64(1); i <= 20; i++ {
		start := i * 30_000_000
		d.record(start, start+1_000_000, start+i*1_000_000)
	}
	stats := d.stats(640_000_000)
	if stats["rate"] != 20 || stats["peak"] != 20 || stats["total_ms"] != [2]float64{10, 19} || stats["serial_ms"] != [2]float64{9, 18} || d.rate(2_000_000_000) != 0 {
		t.Fatal(stats)
	}
}

func TestDecisionImage(t *testing.T) {
	var img bytes.Buffer
	if err := jpeg.Encode(&img, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	sock, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "DECISION_CLEAR" {
			return map[string]any{"ok": true}
		}
		if cmd != "DECISION_JPEG" {
			t.Errorf("unexpected IPC %q", cmd)
		}
		return map[string]any{"frame_id": 42, "signal_generation": 8, "vision_instance_id": "A", "monotonic_ts_ns": 1234, "jpeg_b64": base64.StdEncoding.EncodeToString(img.Bytes())}
	})
	defer stop()
	s, mux := newTestServer(t, false, "", sock, "")
	s.visionSock = sock
	a := newAutomation(t.TempDir() + "/rules.json")
	s.auto = a
	call := func(path, body, token string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/v1/automation"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		if strings.HasPrefix(path, "/image/") && want == 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable")
		}
		return w.Body.String()
	}
	f := autoFrame{ID: 42, Generation: 8, Instance: "A", CapturedNS: 1234, W: 3840, H: 2160, Crop: frameROI{1760, 920, 320, 320}}
	tr := pointTracker{goalX: 1919, goalY: 1078, selected: autoBox{X1: 1900, Y1: 1040, X2: 1938, Y2: 1116, Track: 9, Class: 3, Score: .8}}
	a.log("1", "test")
	a.attachDecision(s, f, &tr, nil, slowTolerance)
	if a.events[0].decision != nil {
		t.Fatal("default must be off")
	}
	call("", `{"op":"debug_on"}`, "", 200)
	for i := 0; i < 4; i++ {
		bad := f
		switch i {
		case 0:
			bad.ID++
		case 1:
			bad.Generation++
		case 2:
			bad.Instance = "B"
		case 3:
			bad.CapturedNS++
		}
		a.log("1", "test")
		a.attachDecision(s, bad, &tr, nil, slowTolerance)
		if len(a.events[0].jpeg) != 0 {
			t.Fatal("wrong frame accepted")
		}
	}
	add := func() string {
		a.log("1", "test")
		a.attachDecision(s, f, &tr, nil, slowTolerance)
		d := a.events[0].decision
		if d == nil || d.Image == "" || d.Tolerance != slowTolerance || d.Goal != [2]int{159, 158} || d.Box != [4]float64{140, 120, 178, 196} || d.Track != 9 {
			t.Fatal(d)
		}
		return "/image/" + d.Image
	}
	key := add()
	if call(key, "", "", 200) != img.String() {
		t.Fatal("jpeg changed")
	}
	var payload map[string]any
	raw := call("?view=events", "", "", 200)
	if json.Unmarshal([]byte(raw), &payload) != nil || !strings.Contains(raw, `"goal":[159,158]`) || !strings.Contains(raw, `"message":"test"`) {
		t.Fatal("missing decision")
	}
	a.token = "mtagent_test"
	a.scopes = map[string]bool{"events": true}
	a.expires = time.Now().Add(time.Minute)
	if strings.Contains(call("/agent", "", a.token, 200), "decision") {
		t.Fatal("leaked to agent")
	}
	call(key, "", a.token, 403)
	call("/agent", `{"op":"debug_off"}`, a.token, 403)
	var newest string
	for i := 0; i < maxShots; i++ {
		newest = add()
	}
	call(key, "", "", 404)
	call(newest, "", "", 200)
	call("", `{"op":"debug_off"}`, "", 200)
	call(newest, "", "", 404)
	if strings.Contains(call("?view=events", "", "", 200), "decision") {
		t.Fatal("not cleared")
	}
}

func TestFollowTelemetry(t *testing.T) {
	d := debugSession{enabled: true}
	var tr pointTracker
	record := func(dx, dy int, ms int64) *moveTiming {
		ack := ms * 1e6
		return d.recordFollow(&tr, dx, dy, ack-8e6, ack-1e6, ack)
	}
	first := record(8, 1, 10)
	first.observe(9e6, 24e6)
	first.observe(10e6, 9e6)
	if first.feedback != 0 {
		t.Fatal("accepted unrelated frame")
	}
	first.observe(10e6, 28e6)
	first.observe(10e6, 48e6)
	second := record(-2, -1, 40)
	if second.pair.Interval != 30 || second.pair.Feedback != 18 || !second.pair.ReverseX || !second.pair.ReverseY {
		t.Fatal(second.pair)
	}
	second.observe(40e6, 60e6)
	second.idle = true
	third := record(0, 4, 340)
	third.missed = true
	third.observe(340e6, 620e6)
	record(3, 0, 660)
	tr = pointTracker{} // physical release and next press
	record(-3, 0, 9000)
	s := d.stats(9000e6)
	if s["interval_count"] != 3 || s["feedback_count"] != 3 || s["over_300"] != 2 ||
		s["reverse_x"] != 1 || s["reverse_y"] != 2 || s["reversals"] != 2 ||
		s["idle_count"] != 1 || s["missed_count"] != 1 ||
		s["interval_ms"] != [2]float64{300, 320} || s["feedback_ms"] != [2]float64{20, 280} {
		t.Fatal(s)
	}
	if p := s["longest"].(actionPair); p.Interval != 320 || !p.Missed || p.ReverseX {
		t.Fatal(p)
	}
	seq := s["recent"].([]actionPair)
	if len(seq) != 3 || !seq[1].Idle || seq[2].Interval != 30 {
		t.Fatal(seq)
	}
	a := automation{debug: d, states: []ruleState{{target: tr}}}
	a.setDebug(&Server{}, false)
	if a.states[0].target.debugPrev != nil || len(a.debug.samples) > 0 || a.debug.stats(0)["recent"] != nil {
		t.Fatal("retained debug history")
	}
}

func TestFollowTelemetryWindow(t *testing.T) {
	d := debugSession{enabled: true}
	var tr pointTracker
	for i := int64(1); i <= 230; i++ {
		ack := i * 25e6
		d.recordFollow(&tr, 1, 0, ack-5e6, ack-1e6, ack)
	}
	s := d.stats(6000e6)
	if s["samples"] != maxTimings || s["interval_count"] != maxTimings || s["feedback_ms"] != nil ||
		len(s["recent"].([]actionPair)) != 12 || s["interval_ms"] != [2]float64{25, 25} {
		t.Fatal(s)
	}
}

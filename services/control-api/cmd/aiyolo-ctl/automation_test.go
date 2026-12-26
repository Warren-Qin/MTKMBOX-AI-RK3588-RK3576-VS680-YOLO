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
	"bufio"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testAutoRule() rule {
	return rule{Name: "测试", Enabled: true, Button: "side2", When: "present", Class: 3, Score: .6, ROI: 320, Count: 1, Frames: 2, Cooldown: 500, Action: "circle_test"}
}
func TestAutoRule(t *testing.T) {
	var f autoFrame
	json.Unmarshal([]byte(`{"source_width":1920,"source_height":1080,"boxes":[{"class_id":3,"score":0.9,"x1":930,"x2":990,"y1":510,"y2":570}]}`), &f)
	r := testAutoRule()
	if validateRules([]rule{r}) != nil || !r.matches(f) {
		t.Fatal("ROI")
	}
	var st ruleState
	b := buttonSnapshot{Connected: true, Mask: 16}
	now := time.Now()
	step := func(fresh, valid, fire, live bool) {
		t.Helper()
		now = now.Add(50 * time.Millisecond)
		x, y := st.step(r, b, f, fresh, valid, now)
		if x != fire || y != live {
			t.Fatalf("got %t %t", x, y)
		}
	}
	step(true, true, false, false)
	b.Mask = 0
	step(true, true, false, false)
	b.Mask = 16
	b.Presses[4]++
	step(true, true, false, false)
	step(false, true, false, false)
	step(true, true, true, true)
	step(true, true, false, true)
	step(false, false, false, false)
	b.Connected = false
	step(true, true, false, false)
	f.Boxes[0].Predicted = true
	if r.matches(f) {
		t.Fatal("predicted")
	}
	f.Boxes[0].Predicted = false
	f.Boxes[0].X1 = 0
	f.Boxes[0].X2 = 5
	if r.matches(f) {
		t.Fatal("outside")
	}
	r.Action = "event"
	r.When = "absent"
	r.Button = "none"
	st = ruleState{}
	step(true, true, false, false)
	step(true, true, false, false)
	f.Boxes[0].X1 = 930
	f.Boxes[0].X2 = 990
	step(true, true, false, false)
	f.Boxes = nil
	step(true, true, false, false)
	step(true, true, true, true)
	r.Action = "circle_test"
	if validateRules([]rule{r}) == nil {
		t.Fatal("missing physical button")
	}
}
func TestAutoAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	s := Server{auto: newAutomation(path)}
	call := func(endpoint, token, body string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/automation"+endpoint, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.handleAutomation(w, req)
		if w.Code != want {
			t.Fatalf("%s %d %s", body, w.Code, w.Body.String())
		}
	}
	rules, _ := json.Marshal([]rule{testAutoRule()})
	call("", "", "{\"op\":\"token\"}", 200)
	key := s.auto.token
	call("/agent", "", "{}", 401)
	call("/agent", key, `{"op":"live"}`, 403)
	call("/agent", key, `{"op":"propose","rules":`+string(rules)+"}", 200)
	if len(s.auto.rules) != 0 || len(s.auto.draft) != 1 {
		t.Fatal("proposal executed")
	}
	call("", "", `{"op":"save","rules":`+string(rules)+"}", 200)
	call("", "", `{"op":"save","rules":[]}`, 409)
	call("", "", `{"op":"dry","revision":1}`, 200)
	if s.auto.mode != "dry" {
		t.Fatal("dry")
	}
	call("", "", `{"op":"off"}`, 200)
	call("", "", `{"op":"revoke"}`, 200)
	call("/agent", key, `{"op":"validate","rules":[]}`, 401)
	reloaded := newAutomation(path)
	if reloaded.mode != "off" || len(reloaded.rules) != 1 {
		t.Fatal("restart")
	}
}

// Use a separate Linux PTY, never the physical box. The helper exchanges
// press/release frames and counts commands emitted by the real C++ daemon.
func TestAutoPTY(t *testing.T) {
	binary := os.Getenv("MTK_BINARY")
	if binary == "" {
		t.Skip("requires compiled Linux mtkmbox service")
	}
	tmp := t.TempDir()
	serial := filepath.Join(tmp, "serial.sock")
	cmd := exec.Command("python3", "-u", "-c", `
import json,os,select,subprocess,sys,time
master,slave=os.openpty()
cfg=sys.argv[2]+".json"
with open(cfg,"w") as f: json.dump({"mtkmbox":{"enabled":True,"poll_interval_ms":5,"triggers":[]}},f)
p=subprocess.Popen([sys.argv[1],"--mode","run","--socket",sys.argv[2],"--port",os.ttyname(slave),"--config",cfg],stdout=subprocess.DEVNULL)
def read(seconds,until_move=False):
 end=time.monotonic()+seconds
 b=b""
 while select.select([master],[],[],max(0,end-time.monotonic()))[0]:
  b+=os.read(master,4096)
  if until_move and b"km.move(" in b and b.endswith(b"\r\n"): break
 return b
try:
 assert select.select([master],[],[],2)[0] and os.read(master,4096)==b"km.version()\r\n"
 os.write(master,b"km.MAKCU\r\n>>> ")
 assert b"km.buttons(1)" in read(.25)
 print("ready")
 for line in sys.stdin:
  if line.startswith("press"):
   mask=int(line.split()[1]) if len(line.split())>1 else 16
   os.write(master,b"km."+bytes([mask])+b"\r\n>>> ")
  if line.startswith("release"): os.write(master,b"km.\0\r\n>>> ")
  # Stop sampling the active circle on a complete write, not at an arbitrary
  # boundary that can leave a pre-stop command queued for the next assertion.
  raw=read(.06,line.startswith("second frame"))
  if line.startswith("exact"): print(raw.hex())
  else: print(raw.count(b"km.move("))
finally:
 p.terminate();p.wait(timeout=3)
`, binary, serial)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cmd.Wait() }()
	scan := bufio.NewScanner(out)
	if !scan.Scan() || scan.Text() != "ready" {
		t.Fatal("PTY startup")
	}
	expect := func(op string, motion bool) {
		t.Helper()
		fmt.Fprintln(in, op)
		if !scan.Scan() {
			t.Fatal("PTY closed")
		}
		n, err := strconv.Atoi(scan.Text())
		if err != nil || (n > 0) != motion {
			t.Fatalf("%s: %d commands", op, n)
		}
	}
	var present atomic.Bool
	var x, y, track atomic.Int64
	var seq atomic.Int64
	var freeze atomic.Bool
	var stamp atomic.Int64
	vision, stop := startMockUnixIPC(t, func(command string) map[string]any {
		boxes := []map[string]any{}
		if present.Load() {
			boxes = append(boxes, map[string]any{"track_id": track.Load(), "class_id": 3, "score": 0.9, "x1": 950 + x.Load(), "x2": 970 + x.Load(), "y1": 535 + y.Load(), "y2": 545 + y.Load()})
		}
		if !freeze.Load() {
			seq.Add(1)
		}
		captured := stamp.Load()
		if captured == 0 {
			captured = captureClockNS()
		}
		return map[string]any{"roi_changed_ns": captured, "monotonic_ts_ns": captured, "frame_id": seq.Load(), "roi_px": map[string]int{"x": 800, "y": 380, "width": 320, "height": 320}, "source_width": 1920, "source_height": 1080, "boxes": boxes}
	})
	defer stop()
	s := &Server{visionSock: vision, mtkmboxSock: serial}
	a := newAutomation(filepath.Join(tmp, "rules.json"))
	a.rules = []rule{testAutoRule()}
	a.setMode(s, "live")
	a.sample(s, regularRules)
	time.Sleep(25 * time.Millisecond)
	a.sample(s, regularRules)
	expect("press", false)
	a.sample(s, regularRules)
	expect("without target", false)
	present.Store(true)
	a.sample(s, regularRules)
	expect("first frame", false)
	a.sample(s, regularRules)
	expect("second frame", true)
	present.Store(false)
	a.sample(s, regularRules)
	expect("target gone", false)
	expect("release", false)
	a.setMode(s, "off")
	exact := func(want string) {
		t.Helper()
		fmt.Fprintln(in, "exact")
		if !scan.Scan() || scan.Text() != fmt.Sprintf("%x", want) {
			t.Fatalf("expected %q got hex %q", want, scan.Text())
		}
	}
	a.rules[0].Action = "follow_target"
	a.rules[0].AntiOvershoot = true
	a.rules[0].Cooldown = 0
	a.rules[0].Frames = 1
	x.Store(42)
	present.Store(true)
	for _, mode := range []string{"dry", "live"} {
		track.Store(28)
		a.setMode(s, mode)
		a.sample(s, followRules)
		time.Sleep(25 * time.Millisecond)
		a.sample(s, followRules)
		expect("press", false)
		if b := s.readButtons(); b.Mask != 16 || b.pressedAt[4] == 0 {
			t.Fatal("serial service did not identify the physical hold")
		}
		a.sample(s, followRules)
		if mode == "dry" {
			exact("")
		} else {
			exact("km.move(42,0)\r\n")
		}
		if !strings.Contains(a.events[0].Message, "中心 (160, 160) → 落点 (202, 160) · 偏差 (42, 0)") {
			t.Fatal(a.events[0])
		}
		freeze.Store(true)
		a.sample(s, followRules)
		exact("")
		freeze.Store(false)
		if mode == "live" {
			if a.followAfterNS <= 0 {
				t.Fatal("missing write acknowledgement time")
			}
			stamp.Store(a.followAfterNS - 1)
			a.sample(s, followRules)
			exact("")
			stamp.Store(0)
		}
		a.sample(s, followRules)
		exact("") // New frame, unchanged position: no duplicate move.
		x.Store(21)
		a.sample(s, followRules)
		if mode == "dry" {
			exact("")
		} else {
			exact("km.move(21,0)\r\n")
		}
		present.Store(false)
		a.sample(s, followRules)
		exact("")
		// Same press, new track on the opposite side, no intervening release.
		track.Store(29)
		present.Store(true)
		x.Store(-35)
		a.sample(s, followRules)
		if mode == "live" {
			exact("km.move(-35,0)\r\n")
		} else {
			exact("")
		}
		expect("release", false)
		track.Store(30)
		x.Store(42)
		a.sample(s, followRules)
		exact("")
	}
	sx, sy := 0.5, 0.75
	a.rules[0].ScaleX = &sx
	a.rules[0].ScaleY = &sy
	x.Store(100)
	y.Store(-80)
	a.setMode(s, "live")
	a.sample(s, followRules)
	time.Sleep(25 * time.Millisecond)
	a.sample(s, followRules)
	expect("press", false)
	a.sample(s, followRules)
	exact("km.move(50,-60)\r\n")
	x.Store(99)
	a.sample(s, followRules)
	exact("")
	x.Store(50)
	y.Store(-40)
	a.sample(s, followRules)
	exact("km.move(25,-30)\r\n")
	x.Store(0)
	y.Store(0)
	a.sample(s, followRules)
	exact("")
	expect("release", false)
	a.setMode(s, "off")
	cell, _ := newTestServer(t, false, "", "", serial)
	cell.auto = a
	calibration := func(body string, want int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/automation/calibration", strings.NewReader(body))
		req.Header.Set("Origin", "http://example.com")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		cell.handleCalibration(w, req)
		if w.Code != want {
			t.Fatalf("calibration %d, want %d", w.Code, want)
		}
		var data struct{ Ticket string }
		json.Unmarshal(w.Body.Bytes(), &data)
		return data.Ticket
	}
	for i, delta := range calibrationSteps {
		button := []string{"middle", "left", "right"}[i%3]
		ticket := calibration(fmt.Sprintf(`{"op":"arm","button":"%s","index":%d}`, button, i), 200)
		expect(fmt.Sprintf("press %d", 1<<bits[button]), false)
		body := fmt.Sprintf(`{"op":"sample","ticket":"%s"}`, ticket)
		calibration(body, 200)
		exact(fmt.Sprintf("km.move(%d,%d)\r\n", delta[0], delta[1]))
		calibration(body, 409)
		expect("release", false)
	}
}

func TestFollowCaptureGate(t *testing.T) {
	const now int64 = 2_000_000_000
	ack := now - 40_000_000
	after := ack + (time.Second / 60).Nanoseconds()
	for _, stamp := range []int64{0, ack - 1, ack, after - 1, after, now + 1} {
		if usableCapture(stamp, now, after) {
			t.Fatalf("accepted invalid frame timestamp %d", stamp)
		}
	}
	if usableCapture(now-maxFollowAge.Nanoseconds()-1, now, 0) || !usableCapture(after+1, now, after) {
		t.Fatal("stale frame or first eligible frame handled incorrectly")
	}
}

func TestFollowGroupIsolation(t *testing.T) {
	follow := testAutoRule()
	follow.Action = "follow_target"
	event := testAutoRule()
	event.Action = "event"
	if regularRules.includes(follow) || followRules.includes(event) || !regularRules.includes(event) || !followRules.includes(follow) {
		t.Fatal("sampling groups overlap")
	}
	a := newAutomation(t.TempDir() + "/rules.json")
	a.rules = []rule{event}
	a.states = []ruleState{{active: true}}
	a.leased = true
	a.sample(&Server{}, followRules)
	if !a.leased || !a.states[0].active {
		t.Fatal("fast tick modified other rules")
	}
}

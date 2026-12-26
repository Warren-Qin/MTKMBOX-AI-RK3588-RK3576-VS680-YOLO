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
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFollowFaultRecovery(t *testing.T) {
	if captureClockNS() == 0 {
		t.Skip("requires Linux capture clock")
	}
	var mask, writes atomic.Uint32
	var pressed, frame atomic.Uint64
	var stamp atomic.Int64
	serial, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "BUTTONS" {
			return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int{0, 0, 0, 0, 1}, "pressed_at_us": []uint64{0, 0, 0, 0, pressed.Load()}}
		}
		if strings.HasPrefix(cmd, "AUTO_POINT_UNTIL ") {
			switch writes.Add(1) {
			case 1, 4:
				return map[string]any{"ok": false}
			case 2:
				time.Sleep(80 * time.Millisecond)
			}
		}
		return map[string]any{"ok": true}
	})
	defer stop()
	vision, finish := startMockUnixIPC(t, func(string) map[string]any {
		ts := stamp.Load()
		if ts == 0 {
			ts = captureClockNS()
		}
		return map[string]any{"frame_id": frame.Load(), "monotonic_ts_ns": ts, "source_width": 320, "source_height": 320,
			"boxes": []autoBox{{Track: 28, Class: 3, Score: .9, X1: 200, X2: 220, Y1: 150, Y2: 170}}}
	})
	defer finish()
	s := &Server{visionSock: vision, mtkmboxSock: serial}
	a := newAutomation(t.TempDir() + "/rules.json")
	r := testAutoRule()
	r.Action, r.Frames, r.Cooldown = "follow_target", 1, 60000
	a.rules = []rule{r}
	if err := a.chooseMode(s, "live"); err != nil {
		t.Fatal(err)
	}
	check := func(id uint64, want uint32) {
		t.Helper()
		frame.Store(id)
		a.sample(s, followRules)
		persisted, err := os.ReadFile(a.path + ".mode")
		if err != nil || string(persisted) != "live\n" || a.preference != "live" || a.mode != "live" || writes.Load() != want {
			t.Fatalf("frame %d: writes=%d want=%d mode=%s disk=%q err=%v", id, writes.Load(), want, a.mode, persisted, err)
		}
	}
	check(1, 0)
	check(2, 0)
	mask.Store(16)
	pressed.Store(110)
	check(3, 1) // rejected
	check(3, 1) // same frame cannot be replayed
	check(4, 2) // lost reply
	if a.followStats.Rejected != 1 || a.followStats.Unconfirmed != 1 {
		t.Fatal(a.followStats)
	}
	stamp.Store(a.history[followRules].prev.CapturedNS + 1)
	check(5, 2) // newer ID captured inside the previous write window
	stamp.Store(0)
	time.Sleep(time.Duration(a.followAfterNS-captureClockNS()) + time.Millisecond)
	check(6, 3)        // same hold, no extra 60s cooldown
	check(7, 4)        // rejected again
	pressed.Store(220) // reconnect with repeated press counter
	check(8, 4)
	mask.Store(0)
	check(9, 4)
	mask.Store(16)
	pressed.Store(330)
	check(10, 4) // configured cooldown applies to a new press
	if err := a.chooseMode(s, "off"); err != nil || a.mode != "off" || a.preference != "off" {
		t.Fatal("manual pause failed", err)
	}
}

func TestAutomationFaultIsolation(t *testing.T) {
	var mask, circles, stops, resumes atomic.Uint32
	sock, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		switch {
		case cmd == "BUTTONS":
			return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int{0, 0, 0, 0, 1}}
		case strings.HasPrefix(cmd, "AUTO_CIRCLE "):
			circles.Add(1)
		case cmd == "AUTO_STOP":
			stops.Add(1)
		case cmd == "RESUME":
			resumes.Add(1)
		}
		return map[string]any{"ok": false}
	})
	defer stop()
	s := &Server{visionSock: sock, mtkmboxSock: sock}
	a := newAutomation(t.TempDir() + "/rules.json")
	circle := testAutoRule()
	circle.When = "button"
	start, event := circle, circle
	start.Name, start.Button, start.Action = "启动", "side1", "start_detection"
	event.Name, event.Action = "日志", "event"
	a.rules = []rule{circle, start, event}
	if err := a.chooseMode(s, "live"); err != nil {
		t.Fatal(err)
	}
	a.sample(s, regularRules)
	mask.Store(24)
	a.sample(s, regularRules)
	a.sample(s, regularRules)
	if a.mode != "live" || a.preference != "live" || a.leased || circles.Load() != 1 || stops.Load() != 1 || resumes.Load() != 1 || !a.states[2].active {
		t.Fatalf("mode=%s lease=%t circles=%d stops=%d resumes=%d event=%t", a.mode, a.leased, circles.Load(), stops.Load(), resumes.Load(), a.states[2].active)
	}
}

func TestOversizeFollowSkipsOnlyBadFrame(t *testing.T) {
	if captureClockNS() == 0 {
		t.Skip("requires Linux capture clock")
	}
	var frame atomic.Uint64
	var mask atomic.Uint32
	vision, finish := startMockUnixIPC(t, func(string) map[string]any {
		id := frame.Load()
		x := 7100.
		if id > 3 {
			x = 3900
		}
		return map[string]any{"frame_id": id, "monotonic_ts_ns": captureClockNS(), "source_width": 7680, "source_height": 4320,
			"boxes": []autoBox{{Track: 28, Class: 3, Score: .9, X1: x, X2: x + 20, Y1: 2150, Y2: 2170}}}
	})
	defer finish()
	serial, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd != "BUTTONS" {
			t.Errorf("unexpected command during dry run: %s", cmd)
		}
		return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int{0, 0, 0, 0, 1}}
	})
	defer stop()
	s := &Server{visionSock: vision, mtkmboxSock: serial}
	a := newAutomation(t.TempDir() + "/rules.json")
	r := testAutoRule()
	scale := 4.
	r.Action, r.Frames, r.ROI, r.ScaleX = "follow_target", 1, 0, &scale
	a.rules = []rule{r}
	if err := a.chooseMode(s, "dry"); err != nil {
		t.Fatal(err)
	}
	for id := uint64(1); id <= 4; id++ {
		if id == 3 {
			mask.Store(16)
		}
		frame.Store(id)
		a.sample(s, followRules)
		if a.mode != "dry" || a.preference != "dry" || a.states[0].active != (id == 4) {
			t.Fatalf("frame %d mode=%s active=%t", id, a.mode, a.states[0].active)
		}
	}
}

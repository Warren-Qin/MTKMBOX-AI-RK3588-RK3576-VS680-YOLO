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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInputCadence(t *testing.T) {
	for _, hz := range []int64{60, 120, 144, 165, 240} {
		period := time.Second / time.Duration(hz)
		h := sampleHistory{prev: autoFrame{ID: 7, CapturedNS: 1_000_000_000}}
		f := autoFrame{ID: 10, CapturedNS: h.prev.CapturedNS + 3*period.Nanoseconds()}
		h.observePeriod(f)
		if h.framePeriod() != period || h.pollInterval() > period/2 {
			t.Fatalf("%d Hz: %v, poll %v", hz, h.framePeriod(), h.pollInterval())
		}
		h.prev = f
		h.observePeriod(f)
		if h.framePeriod() != period {
			t.Fatal("duplicate changed cadence")
		}
	}
}

func TestPendingFeedback(t *testing.T) {
	p := pendingMove{ackNS: 100, x: 42}
	f := autoFrame{CapturedNS: 200, ChangedNS: 90}
	if p.observed(f, 20, 0, rule{}) {
		t.Fatal("change preceded ack")
	}
	p.afterNS = 120
	f.ChangedNS = 115
	if p.observed(f, 20, 0, rule{}) {
		t.Fatal("stale scene change carried into a newer capture")
	}
	f.ChangedNS = 201
	if p.observed(f, 20, 0, rule{}) {
		t.Fatal("change from future")
	}
	f.ChangedNS = 155
	if p.observed(f, 42, 0, rule{}) || p.observed(f, 41, 0, rule{}) || p.observed(f, 48, 0, rule{}) || p.observed(f, 42, 22, rule{}) {
		t.Fatal("no directional feedback")
	}
	if !p.observed(f, 14, 0, rule{}) || !p.observed(f, 1, 1, rule{}) || !p.observed(f, -10, 0, rule{}) {
		t.Fatal("missed response")
	}
}

func TestCenterTolerance(t *testing.T) {
	f := autoFrame{W: 3840, H: 2160, Crop: frameROI{1760, 920, 320, 320}}
	tr := pointTracker{goalX: 1918, goalY: 1082}
	if dx, dy := tr.movement(rule{}, f); dx != 0 || dy != 0 {
		t.Fatal("jitter")
	}
	tr.goalY = 1077
	if dx, dy := tr.movement(rule{}, f); dx != 0 || dy != -3 {
		t.Fatal("axis tolerance")
	}
}

func TestHeldTargetDrift(t *testing.T) {
	p := pendingMove{ackNS: 1, afterNS: 10, x: 5, track: 28}
	sample := func(stamp int64, x, y int) bool {
		return p.observed(autoFrame{CapturedNS: stamp, ChangedNS: stamp}, x, y, rule{})
	}
	if sample(9, 20, 0) || sample(11, 20, 0) || sample(11, 20, 0) || sample(12, 5, 0) {
		t.Fatal("stale, single or duplicate observation accepted")
	}
	if sample(13, 10, 0) || sample(14, 5, 15) || !sample(15, 5, 16) {
		t.Fatal("require consistent new displacement for lateral drift")
	}
	p = pendingMove{ackNS: 1, afterNS: 10, x: 5}
	if sample(16, 20, 0) || sample(17, 20, 0) {
		t.Fatal("unidentified target was allowed to override pending motion")
	}
}

func TestHeldTargetRecoversWithoutRepress(t *testing.T) {
	if captureClockNS() == 0 {
		t.Skip("requires Linux capture clock")
	}
	var mask, writes atomic.Uint32
	var track, offset atomic.Int64
	mask.Store(16)
	track.Store(28)
	offset.Store(5)
	serial, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "BUTTONS" {
			return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int{0, 0, 0, 0, 1}}
		}
		writes.Add(1)
		return map[string]any{"ok": true}
	})
	defer stop()
	var frame atomic.Uint64
	vision, stopVision := startMockUnixIPC(t, func(cmd string) map[string]any {
		x := float64(offset.Load())
		now := captureClockNS()
		return map[string]any{"frame_id": frame.Add(1), "monotonic_ts_ns": now, "roi_changed_ns": now,
			"source_width": 320, "source_height": 320,
			"boxes": []autoBox{{Track: track.Load(), Class: 3, Score: .9, X1: 150 + x, X2: 170 + x, Y1: 150, Y2: 170}}}
	})
	defer stopVision()
	s := &Server{mtkmboxSock: serial, visionSock: vision}
	r := testAutoRule()
	r.Action, r.Frames, r.Cooldown = "follow_target", 1, 0
	r.AntiOvershoot = true
	a := newAutomation(t.TempDir() + "/rules.json")
	a.rules = []rule{r}
	a.setMode(s, "live")
	a.history[followRules].prev = autoFrame{W: 320, H: 320}
	a.history[followRules].changed = time.Now()
	past := captureClockNS() - int64(10*time.Second)
	a.states[0] = ruleState{press: 1, active: true, ready: true, target: pointTracker{
		id: 28, class: 3, acquired: true, confirmed: true, pending: pendingMove{ackNS: past, x: 5, track: 28}}}
	check := func(x int64, want uint32) {
		t.Helper()
		offset.Store(x)
		a.sample(s, followRules)
		if got := writes.Load(); got != want || !a.states[0].ready {
			t.Fatalf("offset %d: writes=%d want=%d ready=%v", x, got, want, a.states[0].ready)
		}
	}
	check(5, 0)
	check(5, 0)
	check(15, 0)
	// A frame without an eligible box cannot supply drift evidence.
	check(500, 0)
	check(15, 0)
	check(16, 1)
	time.Sleep(30 * time.Millisecond)
	check(16, 1)
	for until := time.Now().Add(600 * time.Millisecond); time.Now().Before(until); {
		check(0, 1)
		time.Sleep(10 * time.Millisecond)
	}
	check(-12, 2)
	time.Sleep(30 * time.Millisecond)
	track.Store(30)
	check(-12, 3)
	if a.states[0].target.id != 30 || a.states[0].target.pending.track != 30 {
		t.Fatal("pending feedback from previous target prevented replacement")
	}
	mask.Store(0)
	check(23, 3)
	if a.states[0].active || a.states[0].target.acquired {
		t.Fatal("release failed to stop tracking")
	}
}

func TestFollowInputGaps(t *testing.T) {
	if captureClockNS() == 0 {
		t.Skip("requires Linux capture clock")
	}
	var mask, writes atomic.Uint32
	var pressed, frame atomic.Uint64
	var pauseButton, pauseVision, disconnected atomic.Bool
	serial, stop := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "BUTTONS" {
			if pauseButton.Swap(false) {
				time.Sleep(90 * time.Millisecond)
			}
			return map[string]any{"connected": !disconnected.Load(), "mask": mask.Load(),
				"presses": []int{0, 0, 0, 0, 1}, "pressed_at_us": []uint64{0, 0, 0, 0, pressed.Load()}}
		}
		if strings.HasPrefix(cmd, "AUTO_POINT_UNTIL ") {
			writes.Add(1)
		}
		return map[string]any{"ok": true}
	})
	defer stop()
	vision, closeVision := startMockUnixIPC(t, func(string) map[string]any {
		if pauseVision.Swap(false) {
			time.Sleep(80 * time.Millisecond)
		}
		return map[string]any{"frame_id": frame.Load(), "monotonic_ts_ns": captureClockNS(),
			"source_width": 320, "source_height": 320,
			"boxes": []autoBox{{Track: 28, Class: 3, Score: .9, X1: 200, X2: 220, Y1: 150, Y2: 170}}}
	})
	defer closeVision()
	s := &Server{visionSock: vision, mtkmboxSock: serial}
	a := newAutomation(t.TempDir() + "/rules.json")
	r := testAutoRule()
	r.Action, r.Frames, r.Cooldown = "follow_target", 1, 0
	a.rules = []rule{r}
	a.setMode(s, "live")
	check := func(id uint64, want uint32) {
		t.Helper()
		frame.Store(id)
		a.sample(s, followRules)
		if writes.Load() != want || a.mode != "live" {
			t.Fatalf("frame %d: writes=%d want=%d mode=%s", id, writes.Load(), want, a.mode)
		}
	}
	check(1, 0)
	check(2, 0)
	mask.Store(16)
	pressed.Store(100)
	check(3, 1)
	pauseVision.Store(true)
	check(4, 1)
	check(5, 2)
	a.history[followRules].changed = time.Now().Add(-time.Second)
	check(5, 2)
	check(6, 3)
	pauseButton.Store(true)
	check(7, 3)
	check(8, 4)
	pauseButton.Store(true)
	check(9, 4)
	pressed.Store(200) // Same counter after a reconnect, different physical hold.
	check(10, 4)
	mask.Store(0)
	check(11, 4)
	mask.Store(16)
	check(12, 5)
	disconnected.Store(true)
	check(13, 5)
	disconnected.Store(false)
	check(14, 5)
	mask.Store(0)
	check(15, 5)
	mask.Store(16)
	pressed.Store(300)
	check(16, 6)
	pauseButton.Store(true)
	check(17, 6)
	mask.Store(0)
	check(18, 6)
	check(19, 6)
}

func TestCaptureWriteBudget(t *testing.T) {
	const stamp = int64(9_007_199_254_740_993)
	for _, tc := range []struct{ period, want time.Duration }{
		{time.Second / 120, 3 * (time.Second / 120)},
		{time.Second / 60, 3 * (time.Second / 60)},
		{time.Second / 240, 20 * time.Millisecond},
		{time.Second / 20, maxFollowAge},
	} {
		h := sampleHistory{period: tc.period}
		if got := time.Duration(h.deadlineNS(stamp) - stamp); got != tc.want {
			t.Fatalf("period %s: got %s, want %s", tc.period, got, tc.want)
		}
	}
}

func TestExpiredWriteWaitsForNewFrame(t *testing.T) {
	if captureClockNS() == 0 {
		t.Skip("requires Linux capture clock")
	}
	var writes atomic.Uint32
	var frameID atomic.Uint64
	var mask atomic.Uint32
	serial, stopSerial := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "BUTTONS" {
			return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int{0, 0, 0, 0, 1}}
		}
		if writes.Add(1) == 1 {
			return map[string]any{"ok": false, "expired": true}
		}
		return map[string]any{"ok": true}
	})
	defer stopSerial()
	vision, stopVision := startMockUnixIPC(t, func(cmd string) map[string]any {
		return map[string]any{"frame_id": frameID.Load(), "monotonic_ts_ns": captureClockNS(),
			"source_width": 320, "source_height": 320,
			"boxes": []autoBox{{Class: 3, Score: .9, X1: 200, X2: 220, Y1: 150, Y2: 170}}}
	})
	defer stopVision()
	s := &Server{visionSock: vision, mtkmboxSock: serial}
	a := newAutomation(t.TempDir() + "/rules.json")
	r := testAutoRule()
	r.Action, r.Frames, r.Cooldown = "follow_target", 1, 60000
	a.rules = []rule{r}
	a.setMode(s, "live")
	for _, id := range []uint64{1, 2, 3, 3, 4} {
		frameID.Store(id)
		if id == 3 {
			mask.Store(16)
		}
		a.sample(s, followRules)
		if id == 3 && (writes.Load() != 1 || a.states[0].active || !a.states[0].last.IsZero() || a.followAfterNS != 0) {
			t.Fatal("expired write retried, acknowledged or charged cooldown")
		}
	}
	if writes.Load() != 2 || a.followAfterNS == 0 || a.mode != "live" {
		t.Fatal("fresh frame did not recover after explicit expiry")
	}
}

func TestSlowDriftBeforeVisibleCorrection(t *testing.T) {
	p := pendingMove{ackNS: 100, afterNS: 110, track: 1, x: 55, y: -5, sentX: 55, sentY: -5}
	for i, x := range []int{54, 54, 53, 53, 52, 51, 50, 50, 49, 48, 48, 47, 46, 46, 45, 44, 43, 32, -59} {
		ns := int64(120 + i)
		if p.observed(autoFrame{CapturedNS: ns, ChangedNS: ns}, x, -5, rule{}) != (x == -59) {
			t.Fatalf("unexpected eligibility at offset %d", x)
		}
	}
	// A modest but real movement stops short of the threshold.
	p = pendingMove{ackNS: 100, x: 60, sentX: 60, track: 2}
	for i, ns := range []int64{120, 120, 121, 122} {
		if p.observed(autoFrame{CapturedNS: ns, ChangedNS: 120}, 48, 0, rule{}) != (i == 3) {
			t.Fatal("partial motion or duplicate frame")
		}
	}
	p = pendingMove{ackNS: 100, x: 60, sentX: 6, track: 2}
	if !p.observed(autoFrame{CapturedNS: 120, ChangedNS: 120}, 57, 0, rule{}) {
		t.Fatal("small multiplier stalled")
	}
}

func TestBrakePerAxisAndRecovery(t *testing.T) {
	period := time.Second / 120
	var x, y axisBrake
	move := func(in, ms int) int {
		out, b := x.apply(in, int64(ms)*1e6, period)
		x = b
		return out
	}
	if move(55, 1) != 55 || move(0, 21) != 0 || move(-60, 46) != -27 || move(60, 87) != 15 {
		t.Fatal("crossing or repeated overshoot not damped")
	}
	if dy, _ := y.apply(-40, 90e6, period); dy != -40 {
		t.Fatal("cross-axis braking")
	}
	if move(60, 110) != 24 || move(-30, 500) != -30 {
		t.Fatal("gain did not recover")
	}
	if move(1, 511) != 1 {
		t.Fatal("nonzero correction rounded away")
	}
	x = axisBrake{}
	if move(-40, 520) != -40 {
		t.Fatal("brake leaked across physical holds")
	}
}

func TestDirectFollowByDefault(t *testing.T) {
	if captureClockNS() == 0 {
		t.Skip("requires Linux capture clock")
	}
	var mask atomic.Uint32
	mask.Store(16)
	commands := make(chan string, 8)
	serial, stopSerial := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "BUTTONS" {
			return map[string]any{"connected": true, "mask": mask.Load(), "presses": []int{0, 0, 0, 0, 1}}
		}
		if strings.HasPrefix(cmd, "AUTO_POINT_UNTIL ") {
			commands <- cmd
		}
		return map[string]any{"ok": true}
	})
	defer stopSerial()
	var id atomic.Uint64
	var stamp, offset atomic.Int64
	vision, stopVision := startMockUnixIPC(t, func(cmd string) map[string]any {
		x := float64(offset.Load())
		return map[string]any{"frame_id": id.Load(), "monotonic_ts_ns": stamp.Load(), "roi_changed_ns": 1,
			"source_width": 320, "source_height": 320, "boxes": []autoBox{{Track: 28, Class: 3, Score: .9, X1: 150 + x, X2: 170 + x, Y1: 150, Y2: 170}}}
	})
	defer stopVision()
	s := &Server{visionSock: vision, mtkmboxSock: serial}
	a := newAutomation(t.TempDir() + "/rules.json")
	r := testAutoRule()
	r.Action, r.Frames, r.Cooldown, r.Radius = "follow_target", 1, 0, 0
	a.rules = []rule{r}
	a.setMode(s, "live")
	a.debug.enabled = true
	a.history[followRules] = sampleHistory{prev: autoFrame{W: 320, H: 320}, changed: time.Now()}
	a.states[0] = ruleState{press: 1, ready: true}
	check := func(frame uint64, ns, x int64, want string) {
		t.Helper()
		id.Store(frame)
		stamp.Store(ns)
		offset.Store(x)
		a.sample(s, followRules)
		select {
		case got := <-commands:
			if want == "" || !strings.Contains(got, want) {
				t.Fatalf("unexpected write %s want %q", got, want)
			}
			tr := a.states[0].target
			if tr.pending.ackNS != 0 || (a.rules[0].SlowdownPX == 0 && tr.brakeX.at != 0) || tr.debugPrev == nil || tr.debugPrev.ack != a.followAfterNS || tr.debugPrev.feedback != 0 {
				t.Fatal("direct mode introduced a feedback wait or brake")
			}
		default:
			if want != "" {
				t.Fatalf("missing command %s", want)
			}
		}
	}
	check(1, captureClockNS(), 42, " 42 0 ")
	check(1, captureClockNS(), 42, "")
	check(2, a.followAfterNS-1, 42, "")
	check(3, captureClockNS(), 42, " 42 0 ")
	check(4, captureClockNS(), -42, " -42 0 ")
	check(5, captureClockNS(), 0, "")
	mask.Store(0)
	check(6, captureClockNS(), 42, "")
	a.rules[0].SlowdownPX = 40
	scale := .5
	a.rules[0].ScaleX = &scale
	mask.Store(16)
	check(7, captureClockNS(), 20, " 5 0 ")
	check(8, captureClockNS(), 20, " 5 0 ")
	check(9, captureClockNS(), 4, "")
	check(10, captureClockNS(), -20, " -4 0 ")
	check(11, captureClockNS(), -42, " -21 0 ")
	mask.Store(0)
	check(12, captureClockNS(), -42, "")
	if a.states[0].target.brakeX.at != 0 {
		t.Fatal("release retained reversal state")
	}
}

func TestCustomCenterFeedback(t *testing.T) {
	stop := 9
	r := rule{SlowdownPX: 40, StopPX: &stop}
	p := pendingMove{ackNS: 1, x: 9, y: 9}
	f := autoFrame{CapturedNS: 100, ChangedNS: 100}
	if !p.observed(f, 9, 9, r) || p.observed(f, 9, 9, rule{}) {
		t.Fatal("feedback did not respect the custom stop zone")
	}
}

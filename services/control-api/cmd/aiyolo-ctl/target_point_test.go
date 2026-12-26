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
	"testing"
	"time"
)

func TestPointSelection(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	r.Radius = 4
	f := autoFrame{ID: 1, W: 1920, H: 1080, Boxes: []autoBox{
		{Track: 7, Class: 3, Score: .9, X1: 1000, X2: 1040, Y1: 520, Y2: 560},
		{Track: 8, Class: 3, Score: .9, X1: 980, X2: 1020, Y1: 520, Y2: 560},
	}}
	seen := map[[2]int]bool{}
	for k := 0; k < 100; k++ {
		tr := pointTracker{}
		if !tr.locate(r, f) || tr.id != 8 {
			t.Fatal("nearest target")
		}
		dx, dy := tr.goalX-1000, tr.goalY-540
		if dx*dx+dy*dy > 16 {
			t.Fatal("radius")
		}
		seen[[2]int{dx, dy}] = true
		moved := f
		moved.Boxes = append([]autoBox{}, f.Boxes...)
		moved.Boxes[1].X1 += 60
		moved.Boxes[1].X2 += 60
		if !tr.locate(r, moved) || tr.goalX != 1060+dx || tr.goalY != 540+dy {
			t.Fatal("changed id or offset")
		}
		moved.Boxes[1].Predicted = true
		if !tr.locate(r, moved) || tr.id != 7 || tr.goalX != 1020+dx || tr.goalY != 540+dy {
			t.Fatal("expected real replacement with the hold's original offset")
		}
		moved.Boxes[0].Predicted = true
		if tr.locate(r, moved) {
			t.Fatal("predictions cannot replace a missing track")
		}
		moved.Boxes[1].Predicted = false
		moved.Boxes[1].X1 = 1100
		moved.Boxes[1].X2 = 1101
		if !tr.locate(r, moved) || tr.goalX < 1100 || tr.goalX > 1101 {
			t.Fatal("narrow box")
		}
	}
	if len(seen) < 2 {
		t.Fatal("all offsets identical")
	}
	r.Radius = 0
	tr := pointTracker{}
	if !tr.locate(r, f) || tr.goalX != 1000 || tr.goalY != 540 {
		t.Fatal("exact center")
	}
	f.Sim = true
	if tr.locate(r, f) {
		t.Fatal("simulated frame")
	}
	f.Sim = false
	f.Boxes = f.Boxes[:1]
	if !tr.locate(r, f) || tr.id != 7 {
		t.Fatal("did not switch to remaining eligible track")
	}
	r.Radius = 33
	if validateRules([]rule{r}) == nil {
		t.Fatal("oversized radius")
	}
	r.Radius = 4
	if validateRules([]rule{r}) != nil {
		t.Fatal("valid rule")
	}
	other := testAutoRule()
	other.Name = "other"
	if validateRules([]rule{r, other}) == nil {
		t.Fatal("concurrent motion")
	}
	r.Button = "none"
	if validateRules([]rule{r}) == nil {
		t.Fatal("no physical button")
	}
	r.Button = "side2"
	r.When = "absent"
	if validateRules([]rule{r}) == nil {
		t.Fatal("on absence")
	}
}

func TestPointState(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	r.Frames = 1
	r.Cooldown = 0
	f := autoFrame{ID: 1, W: 1920, H: 1080, Boxes: []autoBox{{Track: 1, Class: 3, Score: .9, X1: 1000, X2: 1040, Y1: 520, Y2: 560}}}
	var st ruleState
	b := buttonSnapshot{Connected: true}
	st.step(r, b, f, true, true, time.Now())
	b.Mask = 16
	b.Presses[4]++
	if fire, _ := st.step(r, b, f, true, true, time.Now()); !fire {
		t.Fatal("press")
	}
	f.Boxes[0].Track = 2
	if fire, live := st.step(r, b, f, true, true, time.Now()); !fire || !live || st.target.id != 2 {
		t.Fatal("did not follow a replacement while held")
	}
	b.Presses[4]++
	if fire, _ := st.step(r, b, f, true, true, time.Now()); !fire || st.target.id != 2 {
		t.Fatal("new press")
	}
	if _, live := st.step(r, b, autoFrame{}, true, false, time.Now()); live {
		t.Fatal("invalid")
	}
	if _, live := st.step(r, b, f, true, true, time.Now()); live {
		t.Fatal("requires release")
	}
}

func TestFollowReplacementConfirmation(t *testing.T) {
	r := testAutoRule()
	r.Action, r.Frames, r.Cooldown = "follow_target", 2, 10000
	b := buttonSnapshot{Connected: true}
	f := autoFrame{W: 1920, H: 1080, Crop: frameROI{X: 100, Y: 100, Width: 320, Height: 320}}
	var st ruleState
	now := time.Now()
	st.step(r, b, f, true, true, now)
	b.Mask, b.Presses[4] = 16, 1
	box := func(id int64, x float64) autoBox {
		return autoBox{Track: id, Class: 3, Score: .9, X1: x - 5, X2: x + 5, Y1: 250, Y2: 270}
	}
	check := func(wantID int64, live bool, boxes ...autoBox) {
		t.Helper()
		f.Boxes = boxes
		f.ID++
		now = now.Add(10 * time.Millisecond)
		_, got := st.step(r, b, f, true, true, now)
		if got != live || (live && st.target.id != wantID) {
			t.Fatalf("frame %d: live=%v id=%d", f.ID, got, st.target.id)
		}
		if got {
			st.target.confirmed = true
		}
	}
	check(0, false, box(1, 380))
	check(1, true, box(2, 270), box(1, 380))
	st.target.pending = pendingMove{ackNS: 10, track: 1}
	st.target.brakeX, st.target.brakeY = axisBrake{last: 7}, axisBrake{last: -4}
	wrong, low, predicted := box(3, 260), box(4, 260), box(5, 260)
	wrong.Class, low.Score, predicted.Predicted = 6, .1, true
	check(0, false, wrong, low, predicted, box(6, 500))
	check(0, false, box(7, 380), box(8, 280))
	if st.target.id != 8 || st.target.pending.ackNS != 0 || st.target.brakeX.last != 0 || st.target.brakeY.last != 0 {
		t.Fatal("failed to reselect from crop center or retained old feedback")
	}
	check(0, false, box(9, 310))
	check(9, true, box(9, 310))
	r.Class = -1
	check(0, false, wrong)
	check(3, true, wrong)
	b.Mask = 0
	check(0, false, box(9, 310))
	b.Mask, b.Presses[4] = 16, 2
	check(0, false, box(9, 310))
	check(0, false, box(9, 310)) // new physical press is still in cooldown
}

func TestFollowScale(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	for _, w := range []int{1920, 3840} {
		f := autoFrame{W: w, H: w * 9 / 16}
		tr := pointTracker{goalX: w/2 + 100, goalY: f.H/2 - 40}
		if x, y := tr.movement(r, f); x != 100 || y != -40 {
			t.Fatal("legacy scale")
		}
		sx, sy := 0.5, 0.75
		r.ScaleX, r.ScaleY = &sx, &sy
		if x, y := tr.movement(r, f); x != 50 || y != -30 {
			t.Fatal("axis scale")
		}
		r.ScaleX, r.ScaleY = nil, nil
	}
	s := 0.25
	for _, v := range []float64{0, -1, .009, 4.1} {
		r.ScaleY = &v
		if validateRules([]rule{r}) == nil {
			t.Fatal("bad scale accepted")
		}
	}
	r.ScaleY = &s
	if validateRules([]rule{r}) != nil {
		t.Fatal("one axis")
	}
	r.Action = "event"
	if validateRules([]rule{r}) == nil {
		t.Fatal("scale on non-movement rule")
	}
}

func TestFixedCenterSequence(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	scale := 0.2
	r.ScaleX, r.ScaleY = &scale, &scale
	for _, area := range []frameROI{{1760, 920, 320, 320}, {800, 400, 320, 320}} {
		f := autoFrame{W: 3840, H: 2160, Crop: area}
		var tr pointTracker
		for _, tc := range [][4]int{{39, 186, -24, 5}, {39, 186, -24, 5}, {123, 176, -7, 3}, {160, 160, 0, 0}, {166, 153, 1, -1}} {
			x, y := float64(area.X+tc[0]), float64(area.Y+tc[1])
			f.ID++
			f.Boxes = []autoBox{{Class: 3, Score: .95, X1: x - 3, X2: x + 3, Y1: y - 3, Y2: y + 3}}
			if !tr.locate(r, f) {
				t.Fatal("target not found")
			}
			if dx, dy := tr.movement(r, f); dx != tc[2] || dy != tc[3] {
				t.Fatalf("sample %v got (%d,%d)", tc, dx, dy)
			}
		}
	}
}

func TestCenterSlowdown(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	scale := .5
	r.ScaleX, r.ScaleY = &scale, &scale
	for _, n := range []int{-1, 1, 4, 5, 40, 8192, 8193, 0} {
		r.SlowdownPX = n
		if (validateRules([]rule{r}) == nil) != (n == 0 || n >= 5 && n <= 8192) {
			t.Fatalf("invalid ramp validation %d", n)
		}
	}
	r.SlowdownPX = 40
	for _, v := range [][2]int{{0, 0}, {4, 0}, {5, 1}, {10, 1}, {20, 5}, {30, 11}, {40, 20}, {80, 40}} {
		tr := pointTracker{goalX: 160 + v[0], goalY: 160 - v[0]}
		if x, y := tr.movement(r, autoFrame{W: 320, H: 320}); x != v[1] || y != -v[1] {
			t.Fatalf("%v got %d %d", v, x, y)
		}
	}
	for _, threshold := range []int{5, 17, 40, 100, 320} {
		r.SlowdownPX = threshold
		for _, s := range []float64{.01, .2, .5, 1, 4} {
			last := 0
			for x := 0; x < 400; x++ {
				out := r.axisOffset(x, &s, axisBrake{}, 0)
				if out < last || out > scaledOffset(x, &s) || out != -r.axisOffset(-x, &s, axisBrake{}, 0) {
					t.Fatalf("non-monotone or asymmetric gain %v %d %d", s, x, threshold)
				}
				last = out
			}
		}
	}
	r.SlowdownPX = 40
	tr := pointTracker{goalX: 240, goalY: 140, brakeY: axisBrake{at: 1, last: 5}}
	f := autoFrame{W: 320, H: 320, CapturedNS: 16000001}
	if x, y := tr.movement(r, f); x != 40 || y != -4 {
		t.Fatalf("axis isolation or reversal %d %d", x, y)
	}
	f.CapturedNS += 100000000
	if _, y := tr.movement(r, f); y != -5 {
		t.Fatal("stale reversal")
	}
	r.SlowdownPX = 80
	if _, y := tr.movement(r, f); y != -3 {
		t.Fatal("custom threshold")
	}
	r.Action = "event"
	r.ScaleX, r.ScaleY = nil, nil
	if validateRules([]rule{r}) == nil {
		t.Fatal("allowed ramp on non-follow action")
	}
}

func TestCustomSlowdown(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	r.SlowdownPX = 40
	s, power := .5, 1.0
	stop, reverse := 4, 50
	legacy := r
	r.StopPX, r.SlowdownPower, r.ReverseDampingPct = &stop, &power, &reverse
	last := axisBrake{last: -1, at: 10}
	for x := -150; x <= 150; x++ {
		if r.axisOffset(x, &s, last, 20) != legacy.axisOffset(x, &s, last, 20) {
			t.Fatal("defaults changed", x)
		}
	}
	stop = 8
	power = 2
	reverse = 0
	if r.axisOffset(8, &s, last, 20) != 0 || r.axisOffset(20, &s, last, 20) != 3 || r.axisOffset(40, &s, last, 20) != 20 {
		t.Fatal("custom gain")
	}
	reverse = 100
	if r.axisOffset(20, &s, last, 20) != 1 || r.axisOffset(20, &s, last, 200000010) != 3 {
		t.Fatal("reversal window")
	}
	for _, tc := range []struct {
		start, stop, reverse int
		power                float64
		valid                bool
	}{
		{0, 0, 0, 1, false}, {8, 8, 30, 1, false}, {40, 33, 30, 1, false}, {40, -1, 30, 1, false},
		{40, 0, 0, .5, true}, {40, 32, 100, 2, true}, {40, 4, 101, 1, false}, {40, 4, -1, 1, false},
		{40, 4, 50, .49, false}, {40, 4, 50, 2.1, false},
	} {
		r.SlowdownPX, stop, reverse, power = tc.start, tc.stop, tc.reverse, tc.power
		if (validateRules([]rule{r}) == nil) != tc.valid {
			t.Fatal(tc)
		}
	}
}

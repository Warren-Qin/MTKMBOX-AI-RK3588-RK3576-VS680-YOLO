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

func TestMotionLeadLimits(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	r.LeadMS = 20
	if validateRules([]rule{r}) != nil {
		t.Fatal("valid limit")
	}
	for _, bad := range []int{-1, 41} {
		r.LeadMS = bad
		if validateRules([]rule{r}) == nil {
			t.Fatal("invalid limit")
		}
	}
	r.Action = "event"
	r.LeadMS = 1
	if validateRules([]rule{r}) == nil {
		t.Fatal("lead on non-tracking rule")
	}
}

func TestMotionLeadTrajectory(t *testing.T) {
	r := testAutoRule()
	r.Action = "follow_target"
	r.Frames = 1
	r.Cooldown = 0
	r.LeadMS = 20
	b := buttonSnapshot{Connected: true, Mask: 16}
	b.Presses[4] = 1
	b.pressedAt[4] = 42
	st := ruleState{ready: true}
	f := autoFrame{W: 1920, H: 1080, Crop: frameROI{X: 800, Y: 380, Width: 320, Height: 320}, CapturedNS: 1e9}
	frame := func(x, y int, id int64, dt, age int) (int, int) {
		t.Helper()
		f.ID++
		f.CapturedNS += int64(dt) * 1e6
		f.Boxes = []autoBox{{Track: id, Class: 3, Score: .99, X1: float64(920 + x), X2: float64(1000 + x), Y1: float64(500 + y), Y2: float64(580 + y)}}
		_, live := st.step(r, b, f, true, true, time.Now())
		if !live {
			t.Fatal("unexpected interruption")
		}
		st.target.confirmed = true
		return st.target.leadOffset(r, f, f.CapturedNS+int64(age)*1e6)
	}
	check := func(x, y int, id int64, dt, age, dx, dy int) {
		t.Helper()
		if a, b := frame(x, y, id, dt, age); a != dx || b != dy {
			t.Fatalf("x=%d y=%d got (%d,%d) want (%d,%d)", x, y, a, b, dx, dy)
		}
	}
	check(20, -20, 1, 10, 10, 0, 0)
	check(25, -25, 1, 10, 10, 0, 0)
	frame(30, -30, 1, 10, 10)
	frame(35, -35, 1, 10, 10)
	check(40, -40, 1, 10, 10, 5, -5)
	check(50, -50, 1, 20, 15, 8, -8)
	check(55, -55, 1, 10, 32, 10, -10)
	check(55, -55, 1, 10, 10, 0, 0)
	check(50, -50, 1, 10, 10, 0, 0)
	check(46, -46, 2, 10, 10, 0, 0)
	check(50, -50, 2, 10, 10, 0, 0)
	check(54, -54, 2, 80, 10, 0, 0)
	check(60, -60, 0, 10, 10, 0, 0)
	check(64, -64, 0, 10, 10, 0, 0)
	check(68, -68, 0, 10, 10, 0, 0)
	check(72, -72, 0, 10, 10, 0, 0)
	for x := 140; x <= 155; x += 5 {
		frame(x, 0, 4, 10, 20)
	}
	check(159, 0, 4, 10, 20, 0, 0)
	f.Boxes[0].Predicted = true
	if _, live := st.step(r, b, f, true, true, time.Now()); live || st.target.lead.stamp != 0 {
		t.Fatal("coasting drove movement")
	}
	check(24, 0, 4, 10, 10, 0, 0)
	for x := 28; x <= 44; x += 4 {
		frame(x, 0, 4, 10, 10)
	}
	r.LeadMS = 0
	check(48, 0, 4, 10, 10, 0, 0)
	b.Mask = 0
	if _, live := st.step(r, b, f, true, true, time.Now()); live || st.target.lead.stamp != 0 {
		t.Fatal("release retained trend")
	}
}

func TestMotionLeadBraking(t *testing.T) {
	var a leadAxis
	for _, d := range []float64{3, 4, 5, 6} {
		a.observe(d, 10)
	}
	if a.acceleration <= 0 || a.advance(60, 4, 120, 40, 20) <= 10 {
		t.Fatal("acceleration ignored")
	}
	a.observe(2, 10)
	if a.acceleration >= 0 || a.advance(60, 4, 120, 40, 20) >= 4 {
		t.Fatal("braking did not reduce lead")
	}
	a.observe(-3, 10)
	if a.advance(-60, 4, 120, 40, 20) != 0 {
		t.Fatal("reversal inherited trend")
	}
	for _, d := range []float64{1, -1, 1, -1, 1, -1} {
		a.observe(d, 10)
		if a.advance(50, 4, 120, 40, 20) != 0 {
			t.Fatal("jitter projected")
		}
	}
	a = leadAxis{velocity: 6, streak: 4}
	if a.advance(200, 4, 120, 100, 40) != 24 || a.advance(20, 4, 120, 100, 40) != 8 || a.advance(20, 4, 8, 100, 40) != 2 || a.advance(4, 4, 120, 100, 40) != 0 {
		t.Fatal("bounds")
	}
}

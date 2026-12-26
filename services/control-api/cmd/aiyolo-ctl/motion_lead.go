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
	"math"
	"time"
)

// Motion is measured in source pixels per millisecond relative to the fixed
// reticle. A successful write is not evidence of host cursor displacement.
type leadAxis struct {
	velocity, acceleration float64
	streak                 int
}

func (a *leadAxis) observe(delta, dt float64) {
	if math.Abs(delta) < 0.6 {
		*a = leadAxis{}
		return
	}
	v := delta / dt
	if a.streak == 0 || a.velocity*v <= 0 || math.Abs(v) > 3*math.Abs(a.velocity) {
		*a = leadAxis{velocity: v, streak: 1}
		return
	}
	// Drop momentum immediately on braking. Smooth speed increases, since
	// quantization and camera movement can otherwise look like acceleration.
	prev := a.velocity
	a.velocity = 0.55*v + 0.45*prev
	if math.Abs(v) < math.Abs(prev) {
		a.velocity = v
	}
	a.acceleration = 0.5*a.acceleration + 0.5*(a.velocity-prev)/dt
	a.streak = min(4, a.streak+1)
}

func (a leadAxis) advance(error, tolerance, span, room int, horizon float64) int {
	// Never amplify a return toward center, push out of the dead zone, or
	// change the sign of a correction. Gain fades in over successive samples.
	if a.streak < 2 || float64(error)*a.velocity <= 0 || room <= 0 {
		return 0
	}
	capPX := min(24, span/4, (absPixels(error)-tolerance)/2, room)
	if capPX <= 0 {
		return 0
	}
	projected := a.velocity * horizon
	limit := 0.25 * math.Abs(projected)
	projected += max(-limit, min(limit, 0.5*a.acceleration*horizon*horizon))
	projected *= min(1.0, float64(a.streak-1)/3)
	return max(-capPX, min(capPX, int(math.Round(projected))))
}

func absPixels(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

type motionLead struct {
	x, y     leadAxis
	cx, cy   float64
	stamp    int64
	serialNS int64
}

func (p *motionLead) observe(b autoBox, stamp int64) {
	if b.Track <= 0 || b.Predicted || stamp <= 0 {
		*p = motionLead{}
		return
	}
	x, y := (b.X1+b.X2)/2, (b.Y1+b.Y2)/2
	dt := float64(stamp-p.stamp) / 1e6
	if p.stamp == 0 || dt < 1 || dt > 65 || math.Abs(x-p.cx) > max(12, 0.75*(b.X2-b.X1)) || math.Abs(y-p.cy) > max(12, 0.75*(b.Y2-b.Y1)) {
		*p = motionLead{cx: x, cy: y, stamp: stamp}
		return
	}
	p.x.observe(x-p.cx, dt)
	p.y.observe(y-p.cy, dt)
	p.cx, p.cy, p.stamp = x, y, stamp
}

func (p *motionLead) written(ns int64) {
	if ns <= 0 {
		return
	}
	ns = min(ns, int64(5*time.Millisecond))
	if p.serialNS == 0 {
		p.serialNS = ns
	} else {
		p.serialNS = (p.serialNS*3 + ns) / 4
	}
}

func (t *pointTracker) leadOffset(r rule, f autoFrame, now int64) (int, int) {
	p := &t.lead
	if r.LeadMS <= 0 || t.id <= 0 || p.stamp != f.CapturedNS || !usableCapture(f.CapturedNS, now, 0) {
		return 0, 0
	}
	box, ok := t.selected.visible(f)
	if !ok {
		return 0, 0
	}
	area := f.followArea()
	horizon := min(float64(r.LeadMS), float64(now-f.CapturedNS+p.serialNS)/1e6)
	x, y := t.offset(f)
	// Keep the existing random point inside the visible box, crop and rule ROI.
	room := func(err, goal, lo, hi int) int {
		space := hi - goal
		if err < 0 {
			space = goal - lo
		}
		if r.ROI > 0 {
			space = min(space, r.ROI/2-absPixels(err))
		}
		return space
	}
	rx := room(x, t.goalX, max(area.X, box.left), min(area.X+area.Width-1, box.right))
	ry := room(y, t.goalY, max(area.Y, box.top), min(area.Y+area.Height-1, box.bottom))
	return p.x.advance(x, r.tolerance(), box.right-box.left+1, rx, horizon),
		p.y.advance(y, r.tolerance(), box.bottom-box.top+1, ry, horizon)
}

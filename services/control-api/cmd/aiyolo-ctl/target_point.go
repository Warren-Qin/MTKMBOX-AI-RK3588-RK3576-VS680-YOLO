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
	"math/rand"
	"time"
)

type pointTracker struct {
	lead                motionLead
	debugPrev           *moveTiming // scoped to a physical hold, never used for motion
	selected            autoBox
	pending             pendingMove
	brakeX, brakeY      axisBrake
	id                  int64
	class               int
	acquired, confirmed bool
	offsetX, offsetY    int
	goalX, goalY        int
}

type pixelBox struct{ left, top, right, bottom int }

func (p pixelBox) center() (int, int) { return (p.left + p.right + 1) / 2, (p.top + p.bottom + 1) / 2 }
func (b autoBox) visible(f autoFrame) (pixelBox, bool) {
	if b.X2 <= b.X1 || b.Y2 <= b.Y1 || b.X2 < 0 || b.Y2 < 0 || b.X1 >= float64(f.W) || b.Y1 >= float64(f.H) {
		return pixelBox{}, false
	}
	p := pixelBox{int(math.Ceil(max(0.0, b.X1))), int(math.Ceil(max(0.0, b.Y1))),
		int(math.Floor(min(float64(f.W-1), b.X2))), int(math.Floor(min(float64(f.H-1), b.Y2)))}
	return p, p.left <= p.right && p.top <= p.bottom
}

// Sample once per press, uniformly over the visible integer pixels in the disk.
func (p pixelBox) offset(radius int) (int, int) {
	if radius == 0 {
		return 0, 0
	}
	cx, cy := p.center()
	dx, dy, n := 0, 0, 0
	for i := max(p.left-cx, -radius); i <= min(p.right-cx, radius); i++ {
		for j := max(p.top-cy, -radius); j <= min(p.bottom-cy, radius); j++ {
			if i*i+j*j > radius*radius {
				continue
			}
			n++
			if rand.Intn(n) == 0 {
				dx, dy = i, j
			}
		}
	}
	return dx, dy
}

func (t *pointTracker) sameTrack(b autoBox) bool {
	return t.acquired && b.Class == t.class && (t.id <= 0 || t.id == b.Track)
}

// Prefer the current track. If it is gone, select from the same fresh frame
// using the crop center, never the previous goal or a predicted position.
func (t *pointTracker) locate(r rule, f autoFrame) bool {
	if f.Sim || f.W <= 0 || f.H <= 0 || f.W > 8192 || f.H > 8192 {
		return false
	}
	area := f.followArea()
	centerX, centerY := area.X+area.Width/2, area.Y+area.Height/2
	winner, count, best := -1, 0, math.MaxInt
	continuing := false
	var selected pixelBox
	for i, b := range f.Boxes {
		if !r.accepts(f, b) {
			continue
		}
		p, ok := b.visible(f)
		if !ok {
			continue
		}
		count++
		same := t.sameTrack(b)
		if continuing && !same {
			continue
		}
		refX, refY := centerX, centerY
		if same {
			refX, refY = t.goalX, t.goalY
		}
		x, y := p.center()
		dx, dy := x-refX, y-refY
		distance := dx*dx + dy*dy
		if same != continuing || distance < best {
			winner, selected, best, continuing = i, p, distance, same
		}
	}
	if winner < 0 || count < r.Count {
		return false
	}
	if !t.acquired {
		t.offsetX, t.offsetY = selected.offset(r.Radius)
		t.acquired = true
	} else if !continuing {
		// Feedback and reversal damping belong to the old object. The offset
		// and debug interval belong to the physical hold.
		t.pending = pendingMove{}
		t.lead = motionLead{}
		t.brakeX, t.brakeY = axisBrake{}, axisBrake{}
		if t.debugPrev != nil {
			t.debugPrev.missed = true
		}
	}
	t.selected = f.Boxes[winner]
	t.class = t.selected.Class
	t.id = t.selected.Track
	cx, cy := selected.center()
	t.goalX = min(selected.right, max(selected.left, cx+t.offsetX))
	t.goalY = min(selected.bottom, max(selected.top, cy+t.offsetY))
	if r.LeadMS > 0 {
		t.lead.observe(t.selected, f.CapturedNS)
		// Rebuild direction evidence after crossing the reticle.
		if r.inCenter(t.goalX-centerX) || float64(t.goalX-centerX)*t.lead.x.velocity < 0 {
			t.lead.x = leadAxis{}
		}
		if r.inCenter(t.goalY-centerY) || float64(t.goalY-centerY)*t.lead.y.velocity < 0 {
			t.lead.y = leadAxis{}
		}
	}
	return true
}

const (
	minMoveScale = 0.01
	maxMoveScale = 4.0
)

func scaledOffset(offset int, scale *float64) int {
	if scale == nil {
		return offset
	}
	return int(math.Round(float64(offset) * *scale))
}

const slowTolerance = 4

func (r rule) tolerance() int {
	if r.SlowdownPX > 0 {
		if r.StopPX != nil {
			return *r.StopPX
		}
		return slowTolerance
	}
	return centerTolerance
}

func (r rule) inCenter(x int) bool {
	return x >= -r.tolerance() && x <= r.tolerance()
}

// Preserve the last successful direction across zero-output frames, but never
// commit an expired command. A change of physical press resets pointTracker.
func (b axisBrake) remember(cmd int, stamp int64) axisBrake {
	if cmd == 0 {
		return b
	}
	return axisBrake{last: cmd, at: stamp, gain: 1}
}

// A separate ramp for each axis prevents a large horizontal error from
// magnifying small vertical corrections. Round only after applying the gain.
func (r rule) axisOffset(x int, scale *float64, last axisBrake, captured int64) int {
	if r.inCenter(x) {
		return 0
	}
	full := scaledOffset(x, scale)
	d := math.Abs(float64(x))
	if full == 0 || d >= float64(r.SlowdownPX) {
		return full
	}
	fraction := d / float64(r.SlowdownPX)
	gain := fraction
	if r.SlowdownPower != nil && *r.SlowdownPower != 1 {
		gain = math.Pow(fraction, *r.SlowdownPower)
	}
	// Fade reversal damping out at the ramp boundary. The optional feedback
	// mode already applies its own brake; do not brake twice.
	if !r.AntiOvershoot && last.last != 0 && (last.last < 0) != (x < 0) &&
		captured > last.at && captured-last.at <= (100*time.Millisecond).Nanoseconds() {
		percent := 50
		if r.ReverseDampingPct != nil {
			percent = *r.ReverseDampingPct
		}
		if percent == 50 {
			gain *= (1 + fraction) / 2
		} else {
			gain *= 1 - float64(percent)/100*(1-fraction)
		}
	}
	if scale != nil {
		gain *= *scale
	}
	cmd := int(math.Round(float64(x) * gain))
	// One count is the smallest representable correction. Never generate a
	// command if even the user's full multiplier would have rounded to zero.
	if cmd == 0 {
		if x < 0 {
			return -1
		}
		return 1
	}
	return cmd
}

// The 3D view moves under a fixed reticle, even if the last command was nonzero.
func (t *pointTracker) movement(r rule, f autoFrame) (int, int) {
	x, y := t.offset(f)
	return r.axisOffset(x, r.ScaleX, t.brakeX, f.CapturedNS), r.axisOffset(y, r.ScaleY, t.brakeY, f.CapturedNS)
}

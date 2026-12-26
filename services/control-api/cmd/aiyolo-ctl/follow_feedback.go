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

const centerTolerance = 2 // source pixels per axis

// Numeric diagnostics survive pausing a rule but never leave process memory.
type followStats struct {
	LeadFrames     uint64 `json:"lead_frames"`
	VisionErrors   uint64 `json:"vision_errors"`
	ButtonTimeouts uint64 `json:"button_timeouts"`
	Unconfirmed    uint64 `json:"unconfirmed"`
	Rejected       uint64 `json:"rejected"`
}

// Estimate source cadence from the capture clock, including skipped frame IDs.
// A display's EDID describes possible modes, not the current input timing.
func (h *sampleHistory) observePeriod(f autoFrame) {
	p := h.prev
	if p.CapturedNS <= 0 || f.CapturedNS <= p.CapturedNS || f.ID <= p.ID || f.ID-p.ID > 120 {
		return
	}
	sample := time.Duration(f.CapturedNS-p.CapturedNS) / time.Duration(f.ID-p.ID)
	if sample < time.Millisecond || sample > 50*time.Millisecond {
		return
	}
	if h.period == 0 {
		h.period = sample
	} else {
		h.period = (7*h.period + sample) / 8
	}
}

func (h *sampleHistory) framePeriod() time.Duration {
	if h.period == 0 {
		return time.Second / 60
	}
	return h.period
}

func (h *sampleHistory) pollInterval() time.Duration {
	return max(time.Millisecond, min(followInterval, h.framePeriod()/2))
}

// Bound capture-to-write age to three source periods, with a floor for fast
// inputs. The serial worker uses this same absolute CLOCK_MONOTONIC deadline.
func (h *sampleHistory) deadlineNS(captured int64) int64 {
	budget := min(maxFollowAge, max(20*time.Millisecond, 3*h.framePeriod()))
	return captured + budget.Nanoseconds()
}

type pendingMove struct {
	ackNS, afterNS   int64
	x, y             int
	track            int64
	driftX, driftY   int
	driftNS          int64
	sentX, sentY     int
	stableX, stableY int
	stableNS         int64
	stableFrames     int
}

// Scene changes alone can be caused by animation. Require measured progress
// along the previous error vector as well. This is evidence, not a host ACK.
func (p *pendingMove) observed(f autoFrame, x, y int, r rule) bool {
	if p.ackNS == 0 {
		return true
	}
	// A new frame can still carry a change timestamp from the in-flight
	// display refresh. Apply the same cutoff to the change and the capture.
	if f.ChangedNS <= max(p.ackNS, p.afterNS) || f.ChangedNS > f.CapturedNS {
		p.resetEvidence()
		return false
	}
	if r.inCenter(x) && r.inCenter(y) {
		return true
	}
	progress := (p.x-x)*p.x + (p.y-y)*p.y
	length := math.Hypot(float64(p.x), float64(p.y))
	sent := math.Hypot(float64(p.sentX), float64(p.sentY))
	// A moving box can close a few pixels before the last write is visible.
	// Require progress proportional to this correction. Cap it by the sent
	// magnitude so reduced multipliers can still converge in multiple steps.
	required := math.Max(2, 0.5*math.Min(length, sent))
	if float64(progress) >= required*length {
		return true
	}
	if float64(progress) >= 2*length {
		p.driftNS = 0
		// A partial correction that actually settled may be all the host
		// delivered. Repeated IDs and a steadily drifting target do not count.
		if f.CapturedNS <= p.stableNS {
			return false
		}
		if p.stableFrames == 0 || x != p.stableX || y != p.stableY {
			p.stableFrames = 0
		}
		p.stableX, p.stableY, p.stableNS = x, y, f.CapturedNS
		p.stableFrames++
		return p.stableFrames >= 3
	}
	p.stableFrames = 0

	// Panning away or moving sideways need not reduce the original error.
	// locate() already matched the original track. Require two distinct
	// observations of displacement instead of resending on a timer.
	const minDrift = 4
	dx, dy := x-p.x, y-p.y
	if p.track <= 0 || dx*dx+dy*dy < minDrift*minDrift {
		p.driftNS = 0
		return false
	}
	confirmed := p.driftNS > 0 && f.CapturedNS > p.driftNS &&
		dx*p.driftX+dy*p.driftY >= minDrift*minDrift
	p.driftX, p.driftY, p.driftNS = dx, dy, f.CapturedNS
	return confirmed
}

func (p *pendingMove) resetEvidence() {
	p.driftNS, p.stableNS, p.stableFrames = 0, 0, 0
}

// Each axis remembers only successful writes from this physical hold. A
// crossing can pass through a zero-output frame, which clears pendingMove.
type axisBrake struct {
	last int
	at   int64
	gain float64
}

// Dampen a rapid reversal more than a same-direction correction. The window
// changes gain only, never blocks input or resends a command on a timer.
func (b axisBrake) apply(cmd int, captured int64, period time.Duration) (int, axisBrake) {
	if cmd == 0 {
		return 0, b
	}
	window := min(250*time.Millisecond, max(100*time.Millisecond, 18*period))
	gain := 1.0
	if b.last != 0 && captured > b.at && captured-b.at <= window.Nanoseconds() {
		if (cmd < 0) != (b.last < 0) {
			gain = math.Max(0.25, b.gain*0.45)
		} else {
			gain = math.Min(1, b.gain+0.15)
		}
	}
	out := int(math.Round(float64(cmd) * gain))
	if out == 0 {
		out = 1
		if cmd < 0 {
			out = -1
		}
	}
	return out, axisBrake{last: out, at: captured, gain: gain}
}

func (t *pointTracker) offset(f autoFrame) (int, int) {
	c := f.followArea()
	return t.goalX - c.X - c.Width/2, t.goalY - c.Y - c.Height/2
}

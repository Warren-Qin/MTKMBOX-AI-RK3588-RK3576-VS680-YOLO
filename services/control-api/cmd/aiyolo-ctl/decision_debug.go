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
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"image/jpeg"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"aiyolo/control-api/internal/ipc"
)

const maxShots = 12
const maxTimings = 200

// Debug data is local to the management service, never part of rules or the Agent API.
type decisionInfo struct {
	Tolerance int         `json:"tolerance_px"`
	Frame     uint64      `json:"frame"`
	Image     string      `json:"image,omitempty"`
	Size      [2]int      `json:"size"`
	Goal      [2]int      `json:"goal"`
	Box       [4]float64  `json:"box"`
	Class     int         `json:"class_id"`
	Track     int64       `json:"track_id"`
	Score     float64     `json:"score"`
	Infer     float64     `json:"infer_ms"`
	Timing    *moveTiming `json:"timing,omitempty"`
}
type moveTiming struct {
	Serial       float64 `json:"serial_ms"`
	Total        float64 `json:"total_ms"`
	ack          int64
	dx, dy       int
	feedback     float64
	idle, missed bool
	pair         actionPair
}
type debugSession struct {
	enabled bool
	samples []*moveTiming
	peak    int
	count   uint64
}
type debugEvent struct {
	autoEvent
	Decision *decisionInfo `json:"decision,omitempty"`
}

func (d *debugSession) record(captured, start, ack int64) *moveTiming {
	if !d.enabled || captured <= 0 || start < captured || ack < start {
		return nil
	}
	t := moveTiming{Serial: float64(ack-start) / 1e6, Total: float64(ack-captured) / 1e6, ack: ack}
	d.samples = append(d.samples, &t)
	if len(d.samples) > maxTimings {
		d.samples[0] = nil
		d.samples = d.samples[1:]
	}
	d.count++
	d.peak = max(d.peak, d.rate(ack))
	return &t
}
func (d *debugSession) rate(now int64) int {
	n := 0
	for _, s := range d.samples {
		if s.ack <= now && now-s.ack < int64(time.Second) {
			n++
		}
	}
	return n
}

// A pair belongs to the later write. Only adjacent successful commands
// within one physical hold count. A zero component has no direction.
type actionPair struct {
	Interval float64 `json:"interval_ms"`
	Feedback float64 `json:"feedback_ms,omitempty"`
	ReverseX bool    `json:"reverse_x"`
	ReverseY bool    `json:"reverse_y"`
	Idle     bool    `json:"idle"`
	Missed   bool    `json:"missed"`
}

func (t *moveTiming) observe(pendingAck, captured int64) {
	// Record once, even if a later write expires, or the target is now centred.
	if t.ack == pendingAck && captured > t.ack && t.feedback == 0 {
		t.feedback = float64(captured-t.ack) / 1e6
	}
}

func (d *debugSession) recordFollow(t *pointTracker, dx, dy int, captured, start, ack int64) *moveTiming {
	prev := t.debugPrev
	m := d.record(captured, start, ack)
	t.debugPrev = m
	if m == nil {
		return nil
	}
	m.dx, m.dy = dx, dy
	if prev != nil && ack > prev.ack {
		m.pair = actionPair{
			Interval: float64(ack-prev.ack) / 1e6,
			Feedback: prev.feedback,
			ReverseX: dx*prev.dx < 0,
			ReverseY: dy*prev.dy < 0,
			Idle:     prev.idle, Missed: prev.missed,
		}
	}
	return m
}

func (d *debugSession) stats(now int64) map[string]any {
	out := map[string]any{"enabled": d.enabled, "total": d.count, "samples": len(d.samples), "rate": d.rate(now), "peak": d.peak}
	if !d.enabled {
		return out
	}
	var total, serial, gaps, feedback []float64
	var recent []actionPair
	var longest actionPair
	var flipX, flipY, flips, long, idle, missed int
	for i := len(d.samples) - 1; i >= 0; i-- {
		s := d.samples[i]
		total = append(total, s.Total)
		serial = append(serial, s.Serial)
		if s.feedback > 0 {
			feedback = append(feedback, s.feedback)
		}
		p := s.pair
		if p.Interval <= 0 {
			continue
		}
		gaps = append(gaps, p.Interval)
		if len(recent) < 12 {
			recent = append(recent, p)
		}
		if p.Interval > longest.Interval {
			longest = p
		}
		if p.Interval >= 300 {
			long++
		}
		if p.Idle {
			idle++
		}
		if p.Missed {
			missed++
		}
		if p.ReverseX {
			flipX++
		}
		if p.ReverseY {
			flipY++
		}
		if p.ReverseX || p.ReverseY {
			flips++
		}
	}
	for key, data := range map[string][]float64{"serial_ms": serial, "total_ms": total, "interval_ms": gaps, "feedback_ms": feedback} {
		if len(data) == 0 {
			continue
		}
		sort.Float64s(data)
		out[key] = [2]float64{data[(len(data)-1)/2], data[int(math.Ceil(float64(len(data))*0.95))-1]}
	}
	out["interval_count"], out["feedback_count"] = len(gaps), len(feedback)
	out["reverse_x"], out["reverse_y"], out["reversals"] = flipX, flipY, flips
	out["over_300"], out["idle_count"], out["missed_count"] = long, idle, missed
	if len(gaps) > 0 {
		out["longest"], out["recent"] = longest, recent
	}
	return out
}

func (a *automation) setDebug(s *Server, on bool) {
	a.debug = debugSession{enabled: on}
	for i := range a.states {
		a.states[i].target.debugPrev = nil
	}
	for i := range a.events {
		a.events[i].decision = nil
		a.events[i].jpeg = nil
	}
	if !on {
		_ = ipc.SendCommand(s.visionSock, "DECISION_CLEAR", 40*time.Millisecond)
	}
}

func decisionJPEG(s *Server, f autoFrame) []byte {
	raw, err := ipc.QueryJSON(s.visionSock, "DECISION_JPEG", 30*time.Millisecond)
	if err != nil || f.ID == 0 || f.CapturedNS <= 0 || f.Instance == "" ||
		raw["vision_instance_id"] != f.Instance || raw["frame_id"] != float64(f.ID) ||
		raw["signal_generation"] != float64(f.Generation) || raw["monotonic_ts_ns"] != float64(f.CapturedNS) {
		return nil
	}
	text, _ := raw["jpeg_b64"].(string)
	if len(text) > 1024*1024 {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 640 || cfg.Height > 640 {
		return nil
	}
	return data
}

// Called once per logged acquisition, after serial completion; no per-move image stream.
func (a *automation) attachDecision(s *Server, f autoFrame, t *pointTracker, timing *moveTiming, tolerance int) {
	if !a.debug.enabled || len(a.events) == 0 {
		return
	}
	c := f.followArea()
	b := t.selected
	info := &decisionInfo{Tolerance: tolerance, Frame: f.ID, Size: [2]int{c.Width, c.Height}, Goal: [2]int{t.goalX - c.X, t.goalY - c.Y},
		Box:   [4]float64{b.X1 - float64(c.X), b.Y1 - float64(c.Y), b.X2 - float64(c.X), b.Y2 - float64(c.Y)},
		Class: b.Class, Track: b.Track, Score: b.Score, Infer: f.Timings.Infer, Timing: timing}
	a.events[0].decision = info
	data := decisionJPEG(s, f)
	if len(data) == 0 {
		return
	}
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return
	}
	info.Image = hex.EncodeToString(key[:])
	a.events[0].jpeg = data
	n := 0
	for i := range a.events {
		e := &a.events[i]
		if e.jpeg == nil {
			continue
		}
		n++
		if n > maxShots {
			e.jpeg = nil
			e.decision.Image = ""
		}
	}
}

func (s *Server) handleDecisionImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "GET" || s.auto == nil {
		http.NotFound(w, r)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		w.WriteHeader(403)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/api/v1/automation/image/")
	var data []byte
	a := s.auto
	a.mu.Lock()
	if a.debug.enabled && len(key) == 32 {
		for _, e := range a.events {
			if e.decision != nil && e.decision.Image == key {
				data = e.jpeg
				break
			}
		}
	}
	a.mu.Unlock()
	if len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(data)
}

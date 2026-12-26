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
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aiyolo/control-api/internal/config"
	"aiyolo/control-api/internal/ipc"
)

type rule struct {
	Plugin            *pluginMeta `json:"plugin,omitempty"`
	Name              string      `json:"name"`
	Enabled           bool        `json:"enabled"`
	Button            string      `json:"button"`
	When              string      `json:"when"`
	Class             int         `json:"class_id"`
	Score             float64     `json:"score"`
	ROI               int         `json:"roi"`
	Count             int         `json:"count"`
	Frames            int         `json:"frames"`
	Cooldown          int         `json:"cooldown_ms"`
	Action            string      `json:"action"`
	Radius            int         `json:"radius_px,omitempty"`
	SlowdownPX        int         `json:"slowdown_px,omitempty"`
	StopPX            *int        `json:"stop_px,omitempty"`
	SlowdownPower     *float64    `json:"slowdown_power,omitempty"`
	ReverseDampingPct *int        `json:"reverse_damping_pct,omitempty"`
	AntiOvershoot     bool        `json:"anti_overshoot,omitempty"`
	LeadMS            int         `json:"lead_ms,omitempty"`
	ScaleX            *float64    `json:"scale_x,omitempty"`
	ScaleY            *float64    `json:"scale_y,omitempty"`
}

var bits = map[string]uint{"left": 0, "right": 1, "middle": 2, "side1": 3, "side2": 4}

func validateRules(rs []rule) error {
	if err := validateRuleFields(rs); err != nil {
		return err
	}
	return checkBindings(rs, config.MtkmboxConfig{})
}

func validateRuleFields(rs []rule) error {
	if rs == nil || len(rs) > 32 {
		return errors.New("规则列表必须为数组，最多 32 条")
	}
	names := map[string]bool{}
	installed := map[string]pluginMeta{}
	for _, r := range rs {
		if r.Plugin != nil {
			old, exists := installed[r.Plugin.ID]
			if !r.Plugin.valid() || (exists && old != *r.Plugin) {
				return errors.New("无效的插件标识")
			}
			installed[r.Plugin.ID] = *r.Plugin
		}
		if strings.TrimSpace(r.Name) == "" || len([]rune(r.Name)) > 48 || names[r.Name] || strings.ContainsAny(r.Name, "\r\n") {
			return errors.New("名称不能为空或重复，最多 48 字")
		}
		names[r.Name] = true
		if _, ok := bits[r.Button]; !ok && r.Button != "none" {
			return errors.New("未知按键")
		}
		if r.When != "present" && r.When != "absent" && r.When != "button" {
			return errors.New("未知条件")
		}
		if r.When == "button" && r.Button == "none" {
			return errors.New("仅按键模式需要选择按键")
		}
		if r.Class < -1 || r.Class > 65535 || r.Score < 0 || r.Score > 1 || r.ROI < 0 || r.ROI > 8192 || r.Count < 1 || r.Count > 1000 || r.Frames < 1 || r.Frames > 60 || r.Cooldown < 0 || r.Cooldown > 3600000 {
			return errors.New("检测参数或冷却时间超出范围")
		}
		if r.Radius < 0 || r.Radius > 32 || (r.Action != "follow_target" && r.Radius != 0) {
			return errors.New("随机半径仅用于目标跟随，范围为 0 至 32 像素")
		}
		if r.SlowdownPX != 0 && (r.Action != "follow_target" || r.SlowdownPX <= slowTolerance || r.SlowdownPX > 8192) {
			return errors.New("近中心减速仅用于跟踪目标，起始距离为 5 至 8192 像素，0 表示关闭")
		}
		if r.SlowdownPX == 0 && (r.StopPX != nil || r.SlowdownPower != nil || r.ReverseDampingPct != nil) {
			return errors.New("请先开启近中心减速")
		}
		if r.StopPX != nil && (*r.StopPX < 0 || *r.StopPX > 32 || *r.StopPX >= r.SlowdownPX) {
			return errors.New("中心停止范围应为 0 至 32 像素，且小于减速起始距离")
		}
		if r.SlowdownPower != nil && !(*r.SlowdownPower >= 0.5 && *r.SlowdownPower <= 2) {
			return errors.New("减速强度应为 0.5 至 2")
		}
		if r.ReverseDampingPct != nil && (*r.ReverseDampingPct < 0 || *r.ReverseDampingPct > 100) {
			return errors.New("反向减速上限应为 0 至 100%")
		}
		if r.AntiOvershoot && r.Action != "follow_target" {
			return errors.New("防过冲仅用于跟踪目标")
		}
		if r.LeadMS < 0 || r.LeadMS > 40 || (r.LeadMS != 0 && r.Action != "follow_target") {
			return errors.New("预测提前量仅用于跟踪目标，上限为 0 至 40 毫秒，0 表示关闭")
		}
		for _, scale := range []*float64{r.ScaleX, r.ScaleY} {
			if scale != nil && (r.Action != "follow_target" || !(*scale >= minMoveScale && *scale <= maxMoveScale)) {
				return errors.New("移动比例仅适用于目标跟随，X 和 Y 均须在 0.01 至 4.00 之间")
			}
		}
		switch r.Action {
		case "follow_target":
			if r.When != "present" || r.Button == "none" {
				return errors.New("目标跟随需要按住物理按键并选择出现目标")
			}
		case "event":
		case "start_detection", "stop_detection":
			if r.Action == "start_detection" && r.When != "button" {
				return errors.New("启动检测需要按键条件")
			}
		case "circle_test":
			if r.Button == "none" || r.When == "absent" {
				return errors.New("串口转圈需要按住物理按键，不能由目标消失触发")
			}
		default:
			return errors.New("未支持的动作")
		}
	}
	return nil
}

type frameROI struct {
	X, Y, Width, Height int
}

type autoFrame struct {
	Timings struct {
		Infer float64 `json:"infer_ms"`
	} `json:"timings_ms"`
	ChangedNS  int64     `json:"roi_changed_ns"`
	CapturedNS int64     `json:"monotonic_ts_ns"`
	Crop       frameROI  `json:"roi_px"`
	ID         uint64    `json:"frame_id"`
	Generation uint64    `json:"signal_generation"`
	Instance   string    `json:"vision_instance_id"`
	Model      string    `json:"model_sha256"`
	Sim        bool      `json:"simulated"`
	W          int       `json:"source_width"`
	H          int       `json:"source_height"`
	Boxes      []autoBox `json:"boxes"`
}

// Detection boxes use source pixels. Older frames may omit the crop.
func (f autoFrame) followArea() frameROI {
	c := f.Crop
	if c.X < 0 || c.Y < 0 || c.Width <= 0 || c.Height <= 0 || c.Width > f.W-c.X || c.Height > f.H-c.Y {
		return frameROI{Width: f.W, Height: f.H}
	}
	return c
}

type autoBox struct {
	Track          int64   `json:"track_id"`
	Class          int     `json:"class_id"`
	Score          float64 `json:"score"`
	X1, X2, Y1, Y2 float64
	Predicted      bool `json:"is_predicted"`
}

func (r rule) accepts(f autoFrame, b autoBox) bool {
	if b.Predicted || b.Score < r.Score || (r.Class >= 0 && b.Class != r.Class) {
		return false
	}
	x, y := b.X1+b.X2-float64(f.W), b.Y1+b.Y2-float64(f.H)
	if r.Action == "follow_target" {
		c := f.followArea()
		x, y = b.X1+b.X2-2*float64(c.X+c.Width/2), b.Y1+b.Y2-2*float64(c.Y+c.Height/2)
	}
	d := float64(r.ROI)
	return d == 0 || (x >= -d && x <= d && y >= -d && y <= d)
}

func (r rule) matches(f autoFrame) bool {
	n := 0
	for _, b := range f.Boxes {
		if r.accepts(f, b) {
			n++
		}
	}
	return (n >= r.Count) == (r.When == "present")
}

type ruleState struct {
	target              pointTracker
	ready, active, seen bool
	streak              int
	last                time.Time
	press               uint32
	heldSince           uint64
	lastFault           time.Time
}

// A single failed decision must not change the operator's persisted mode.
// Only throttle messages, never input sampling or the next valid decision.
func (a *automation) skipFollow(st *ruleState, name, reason string, last, now time.Time) {
	if now.Sub(st.lastFault) >= time.Second {
		a.log(name, reason)
		st.lastFault = now
	}
	st.active, st.streak, st.last = false, 0, last
	t := &st.target
	t.lead, t.pending, t.debugPrev = motionLead{}, pendingMove{}, nil
	t.brakeX, t.brakeY = axisBrake{}, axisBrake{}
}

func (st *ruleState) step(r rule, b buttonSnapshot, f autoFrame, fresh, valid bool, now time.Time) (fire, live bool) {
	if !r.Enabled {
		return
	}
	if r.Button != "none" {
		bit := bits[r.Button]
		if !b.Connected {
			st.target.lead = motionLead{}
			if !b.timedOut {
				st.heldSince = 0
			}
			st.ready = false
			st.active = false
			st.streak = 0
			st.seen = false
			return
		}
		if b.Mask&(1<<bit) == 0 {
			st.heldSince = 0
			st.target = pointTracker{}
			st.ready = true
			st.active = false
			st.streak = 0
			st.seen = false
			return
		}
		if !st.ready {
			if r.Action != "follow_target" || st.heldSince == 0 || st.heldSince != b.pressedAt[bit] || st.press != b.Presses[bit] {
				st.heldSince = 0
				return
			}
			st.ready = true
		}
		st.heldSince = b.pressedAt[bit]
		if st.press != b.Presses[bit] {
			st.active = false
			st.streak = 0
			st.seen = false
			st.target = pointTracker{}
			st.press = b.Presses[bit]
		}
	}
	if r.When != "button" {
		if !valid {
			st.target.lead = motionLead{}
			st.active = false
			st.streak = 0
			st.seen = false
			// A stalled frame cannot cause motion. A fresh frame from the
			// same source may resume this hold. Source changes reset the state
			// separately in sample, including camera and model restarts.
			if r.Action != "follow_target" || f.Sim || f.ID == 0 || f.W <= 0 || f.H <= 0 {
				st.ready = false
				st.heldSince = 0
			}
			return
		}
		if !fresh {
			return false, st.active
		}
		match := false
		if r.Action == "follow_target" {
			previous := st.target
			match = st.target.locate(r, f)
			if match && previous.acquired && !previous.sameTrack(st.target.selected) {
				st.active = false
				st.streak = 0
			}
			if !match {
				if prev := st.target.debugPrev; prev != nil {
					prev.missed = true
				}
				st.target.pending.resetEvidence()
				st.target.lead = motionLead{}
			}
			if !match && !st.target.confirmed {
				st.target = pointTracker{}
			}
		} else {
			match = r.matches(f)
		}
		if !match {
			st.streak = 0
			st.active = false
			st.seen = true
			return
		}
		if r.When == "absent" && !st.seen {
			return
		}
		if st.streak < r.Frames {
			st.streak++
		}
		if st.streak < r.Frames {
			return
		}
	}
	if st.active {
		return false, true
	}
	// A follow rule triggers once per physical hold. Reacquiring an object
	// still requires consecutive observations, but is not another press.
	resuming := r.Action == "follow_target" && st.target.confirmed
	if !resuming && now.Sub(st.last) < time.Duration(r.Cooldown)*time.Millisecond {
		return
	}
	st.active = true
	if !resuming {
		st.last = now
	}
	return true, true
}

type autoEvent struct {
	decision *decisionInfo
	jpeg     []byte
	At       time.Time `json:"at"`
	Name     string    `json:"name"`
	Message  string    `json:"message"`
}
type sampleGroup int

const (
	regularRules sampleGroup = iota
	followRules
	groupCount
	followInterval = 8 * time.Millisecond
	maxFollowAge   = 100 * time.Millisecond
)

type sampleHistory struct {
	period  time.Duration
	prev    autoFrame
	changed time.Time
}

func usableCapture(captured, now, after int64) bool {
	return captured > 0 && captured > after && captured <= now && now-captured <= maxFollowAge.Nanoseconds()
}

type automation struct {
	followStats       followStats
	debug             debugSession
	calibration       *calibrationStep
	scopes            map[string]bool
	mu                sync.Mutex
	path, mode, token string
	expires           time.Time
	rules, draft      []rule
	revision          uint64
	events            []autoEvent
	states            []ruleState
	history           [groupCount]sampleHistory
	followAfterNS     int64
	leased            bool
	preference        string
	motionBlocked     bool
}

func (a *automation) log(name, msg string) {
	a.events = append([]autoEvent{{At: time.Now(), Name: name, Message: msg}}, a.events...)
	if len(a.events) > 50 {
		a.events = a.events[:50]
	}
}
func newAutomation(path string) *automation {
	a := &automation{path: path, mode: "off", preference: "live", rules: []rule{}, events: []autoEvent{}}
	raw, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return a
	}
	var rules []rule
	if e != nil || json.Unmarshal(raw, &rules) != nil || validateRuleFields(rules) != nil {
		a.log("系统", "配置读取失败，已停止")
		return a
	}
	a.rules = rules
	return a
}
func (a *automation) save(rs []rule) error {
	data, e := json.Marshal(rs)
	if e != nil {
		return e
	}
	return writeAutomationFile(a.path, data)
}

func writeAutomationFile(path string, data []byte) error {
	tmp, e := os.CreateTemp(filepath.Dir(path), ".auto-*")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	_, e = tmp.Write(data)
	if e == nil {
		e = tmp.Sync()
	}
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(tmp.Name(), path)
}
func (a *automation) stopLease(s *Server) {
	if a.leased {
		ipc.SendCommand(s.mtkmboxSock, "AUTO_STOP", 50*time.Millisecond)
		a.leased = false
	}
}
func (a *automation) setMode(s *Server, m string) {
	a.stopLease(s)
	a.calibration = nil
	a.mode = m
	a.motionBlocked = false
	a.states = make([]ruleState, len(a.rules))
	a.history = [groupCount]sampleHistory{}
	a.log("系统", map[string]string{"off": "已停止自动化", "dry": "试运行，不发送动作", "live": "已启动自动化"}[m])
}
func (a *automation) run(s *Server) {
	regular := time.NewTicker(50 * time.Millisecond)
	defer regular.Stop()
	poll := followInterval
	fast := time.NewTicker(poll)
	defer fast.Stop()
	done := s.ensureStopCh()
	for {
		var group sampleGroup
		select {
		case <-done:
			a.mu.Lock()
			a.stopLease(s)
			a.mu.Unlock()
			return
		case <-regular.C:
			group = regularRules
		case <-fast.C:
			group = followRules
		}
		a.mu.Lock()
		if a.mode != "off" {
			a.sample(s, group)
			if group == followRules {
				next := a.history[followRules].pollInterval()
				if next < poll-poll/20 || next > poll+poll/20 {
					fast.Reset(next)
					poll = next
				}
			}
		}
		a.mu.Unlock()
	}
}

func (group sampleGroup) includes(r rule) bool {
	return r.Enabled && (r.Action == "follow_target") == (group == followRules)
}

func (a *automation) sample(s *Server, group sampleGroup) {
	var b buttonSnapshot
	var f autoFrame
	var needButton, needFrame, needMotion bool
	var motionMask uint8
	for _, r := range a.rules {
		if r.Enabled && r.motion() {
			motionMask |= 1 << bits[r.Button]
		}
		if group.includes(r) {
			needMotion = needMotion || r.motion()
			needButton = needButton || r.Button != "none"
			needFrame = needFrame || r.When != "button"
		}
	}
	if !needButton && !needFrame {
		return
	}
	h := &a.history[group]
	if needFrame {
		query := "LATEST_FRAME"
		if group == followRules && a.debug.enabled {
			query = "DECISION_FRAME"
		}
		if err := ipc.QueryInto(s.visionSock, query, 45*time.Millisecond, &f); err != nil {
			if group == followRules {
				a.followStats.VisionErrors++
			}
			f = autoFrame{}
			if group == followRules {
				// A failed read is not a source change. Still read physical keys
				// below, and never pass this frame through the fresh gate.
				f = h.prev
			}
		}
	}
	if needMotion {
		// Do not reuse the slower browser display cache for press/release decisions.
		b = s.readButtons()
		if group == followRules && b.timedOut {
			a.followStats.ButtonTimeouts++
		}
		a.guardMotion(s, b, motionMask)
	} else if needButton {
		b = s.buttonFeed.sample(s.readButtons)
	}
	now := time.Now()
	fresh := f.ID != h.prev.ID
	if group == followRules && f.CapturedNS <= h.prev.CapturedNS {
		fresh = false
	}
	if f.W != h.prev.W || f.H != h.prev.H || f.Crop != h.prev.Crop || f.Instance != h.prev.Instance || f.Generation != h.prev.Generation || f.Model != h.prev.Model || f.ID < h.prev.ID {
		for i, r := range a.rules {
			if group.includes(r) && r.When != "button" {
				a.states[i] = ruleState{last: a.states[i].last}
			}
		}
		h.changed = time.Time{}
		h.period = 0
	} else if fresh && h.prev.ID > 0 {
		h.observePeriod(f)
		h.changed = now
	}
	h.prev = f
	valid := !f.Sim && f.ID > 0 && f.W > 0 && f.H > 0 && now.Sub(h.changed) < 250*time.Millisecond
	if group == followRules && fresh && valid {
		clock := captureClockNS()
		// An unseen ID can still predate a move already acknowledged by the serial daemon.
		// Continue processing physical release and disconnect on skipped frames.
		fresh = usableCapture(f.CapturedNS, clock, a.followAfterNS) && clock < h.deadlineNS(f.CapturedNS)
	}
	keep := false
	for i, r := range a.rules {
		if !group.includes(r) || (a.motionBlocked && r.motion()) {
			continue
		}
		st := &a.states[i]
		last := st.last
		fire, live := st.step(r, b, f, fresh, valid, now)
		if !live {
			continue
		}
		if r.Action == "follow_target" {
			if !fresh || !valid {
				continue
			}
			t := &st.target
			x, y := t.offset(f)
			if r.AntiOvershoot {
				if !t.pending.observed(f, x, y, r) {
					continue
				}
				if t.debugPrev != nil {
					t.debugPrev.observe(t.pending.ackNS, f.CapturedNS)
				}
			}
			// Keep the measured goal for matching, progress and braking. Only
			// the command for this fresh observation may use the projection.
			projected := *t
			if r.LeadMS > 0 {
				lx, ly := t.leadOffset(r, f, captureClockNS())
				projected.goalX += lx
				projected.goalY += ly
				if lx != 0 || ly != 0 {
					a.followStats.LeadFrames++
				}
			}
			dx, dy := projected.movement(r, f)
			if dx < -8192 || dx > 8192 || dy < -8192 || dy > 8192 {
				a.skipFollow(st, r.Name, "位移超出串口范围，已跳过此帧，请调低倍率", last, now)
				continue
			}
			var nextX, nextY axisBrake
			if r.AntiOvershoot {
				dx, nextX = t.brakeX.apply(dx, f.CapturedNS, h.framePeriod())
				dy, nextY = t.brakeY.apply(dy, f.CapturedNS, h.framePeriod())
			} else if r.SlowdownPX > 0 {
				nextX = t.brakeX.remember(dx, f.CapturedNS)
				nextY = t.brakeY.remember(dy, f.CapturedNS)
			}
			var timing *moveTiming
			if a.mode == "live" && (dx != 0 || dy != 0) {
				if a.leased {
					a.stopLease(s)
					continue
				}
				bit := bits[r.Button]
				deadlineUS := h.deadlineNS(f.CapturedNS) / 1000
				cmd := fmt.Sprintf("AUTO_POINT_UNTIL %d %d %d %d %d %d", bit, b.Presses[bit], f.ID, dx, dy, deadlineUS)
				startNS := captureClockNS()
				reply, err := ipc.QueryJSON(s.mtkmboxSock, cmd, 45*time.Millisecond)
				if err == nil && reply["ok"] == false && reply["expired"] == true {
					t.lead = motionLead{}
					// The worker explicitly confirmed no write. Re-evaluate a new
					// frame without charging a cooldown for a missed acquisition.
					if fire {
						st.active, st.last = false, last
					}
					continue
				}
				ack := captureClockNS()
				if err != nil || reply["ok"] != true || ack <= 0 {
					// The worker may still write until the absolute deadline
					// if the reply was lost. Never replay the command or use
					// an observation taken inside that uncertainty window.
					reason := "移动回执异常，未重发，等待核对按键和新画面"
					after := ack
					if err == nil && reply["ok"] == false && ack > 0 {
						a.followStats.Rejected++
						reason = "串口拒绝移动，已跳过此帧，请检查握手和按键"
					} else {
						a.followStats.Unconfirmed++
						after = max(ack, deadlineUS*1000) + h.framePeriod().Nanoseconds()
						if ack <= 0 {
							reason = "无法校验采集时间，等待有效新画面"
						}
					}
					a.followAfterNS = max(a.followAfterNS, after)
					st.ready = false // step must verify the same physical press
					a.skipFollow(st, r.Name, reason, last, now)
					continue
				}
				timing = a.debug.recordFollow(t, dx, dy, f.CapturedNS, startNS, ack)
				if r.LeadMS > 0 {
					t.lead.written(ack - startNS)
				}
				// Even in direct mode discard captures made before the last write.
				a.followAfterNS = ack
				if r.AntiOvershoot || r.SlowdownPX > 0 {
					t.brakeX, t.brakeY = nextX, nextY
				}
				if r.AntiOvershoot {
					a.followAfterNS += h.framePeriod().Nanoseconds()
					t.pending = pendingMove{ackNS: ack, afterNS: a.followAfterNS, x: x, y: y, track: t.id, sentX: dx, sentY: dy}
				}
			} else {
				if t.debugPrev != nil {
					t.debugPrev.idle = true
				}
				t.pending = pendingMove{}
			}
			if fire {
				label := "跟随"
				if a.mode == "dry" {
					label = "试运行 · 跟随"
				}
				c := f.followArea()
				localX, localY := t.goalX-c.X, t.goalY-c.Y
				action := fmt.Sprintf("km.move(%d,%d)", dx, dy)
				if dx == 0 && dy == 0 {
					if r.inCenter(x) && r.inCenter(y) {
						action = fmt.Sprintf("无需移动（两轴偏差均在 %d px 内）", r.tolerance())
					} else {
						action = "无需移动（倍率换算后为零）"
					}
				}
				a.log(r.Name, fmt.Sprintf("%s · 中心 (%d, %d) → 落点 (%d, %d) · 偏差 (%d, %d) px · %s", label, c.Width/2, c.Height/2, localX, localY, x, y, action))
				a.attachDecision(s, f, t, timing, r.tolerance())
			}
			t.confirmed = true
			continue
		}
		if a.mode == "dry" || r.Action == "event" {
			if fire {
				msg := "条件命中"
				if a.mode == "dry" {
					msg = "试运行命中 · " + r.Action
				}
				a.log(r.Name, msg)
			}
			continue
		}
		if !fire && r.Action != "circle_test" {
			continue
		}
		path, cmd := s.visionSock, "PAUSE"
		if r.Action == "start_detection" {
			cmd = "RESUME"
		}
		if r.Action == "circle_test" {
			if now.Sub(a.states[i].last) >= 30*time.Second {
				a.states[i].ready = false
				a.states[i].active = false
				a.log(r.Name, "已到 30 秒上限，请松开按键")
				continue
			}
			bit := bits[r.Button]
			path = s.mtkmboxSock
			cmd = fmt.Sprintf("AUTO_CIRCLE %d %d", bit, b.Presses[bit])
		}
		reply, err := ipc.QueryJSON(path, cmd, 45*time.Millisecond)
		if err != nil || reply["ok"] != true {
			if r.Action == "circle_test" {
				// A lost first reply may still have granted a lease.
				a.leased = true
				a.stopLease(s)
				a.states[i] = ruleState{last: st.last}
				a.log(r.Name, "转圈未确认，已请求停止转圈，请松开重按")
			} else {
				a.log(r.Name, "设备未确认本次动作，未重发")
			}
			continue
		}
		if r.Action == "circle_test" {
			keep = true
			a.leased = true
		}
		if fire {
			a.log(r.Name, "设备已接收 · "+r.Action)
		}
	}
	if group == regularRules && !keep {
		a.stopLease(s)
	}
}

func (s *Server) handleAutomation(w http.ResponseWriter, r *http.Request) {
	a := s.auto
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if a == nil {
		fail(503, "自动化未就绪")
		return
	}
	agent := r.URL.Path == "/api/v1/automation/agent"
	if r.Method == "POST" {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
		defer http.NewResponseController(w).SetReadDeadline(time.Time{})
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 32768))
		if e != nil {
			fail(400, "请求过大或超时")
			return
		}
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !agent && a.token != "" && r.Header.Get("Authorization") == "Bearer "+a.token {
		fail(403, "请使用 Agent 专用接口")
		return
	}
	if agent {
		h := r.Header.Get("Authorization")
		if a.token == "" || !time.Now().Before(a.expires) || subtle.ConstantTimeCompare([]byte(h), []byte("Bearer "+a.token)) != 1 {
			fail(401, "令牌无效或已过期")
			return
		}
	}
	if r.Method == "GET" {
		if agent || r.URL.Query().Get("view") == "events" {
			if agent && !a.scopes["events"] {
				fail(403, "未授权读取事件")
				return
			}
			if !agent {
				events := make([]debugEvent, len(a.events))
				for i, e := range a.events {
					events[i] = debugEvent{autoEvent: e, Decision: e.decision}
				}
				w.Header().Set("Cache-Control", "no-store")
				writeJSON(w, 200, map[string]any{"mode": a.mode, "events": events, "debug": a.debug.stats(captureClockNS())})
				return
			}
			writeJSON(w, 200, map[string]any{"mode": a.mode, "events": a.events})
			return
		}
		hardware := s.hardwareBindings()
		conflict := ""
		if err := checkBindings(a.rules, hardware); err != nil {
			conflict = err.Error()
		}
		blocked := make([]string, len(a.rules))
		candidate := append([]rule(nil), a.rules...)
		for i, r := range a.rules {
			if r.Enabled {
				continue
			}
			candidate[i].Enabled = true
			if err := checkBindings(candidate, hardware); err != nil {
				blocked[i] = err.Error()
			}
			candidate[i].Enabled = false
		}
		writeJSON(w, 200, map[string]any{"revision": a.revision, "mode": a.mode, "preference": a.preference, "conflict": conflict, "blocked": blocked, "motion_blocked": a.motionBlocked, "rules": a.rules, "events": a.events, "draft": a.draft, "expires": a.expires, "leased": a.leased, "scopes": a.scopes, "follow_stats": a.followStats})
		return
	}
	if r.Method != "POST" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(400, "需要 JSON POST")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, e := url.Parse(origin)
		if e != nil || u.Host != r.Host {
			fail(403, "拒绝跨站写入")
			return
		}
	}
	var req struct {
		Scopes   []string `json:"scopes"`
		Op       string   `json:"op"`
		Revision uint64   `json:"revision"`
		Rules    []rule   `json:"rules"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(400, "规则 JSON 无效或包含未知字段")
		return
	}
	if agent && (!a.scopes[req.Op] || (req.Op != "propose" && req.Op != "validate")) {
		fail(403, "Agent 只能校验或提交草稿")
		return
	}
	switch req.Op {
	case "debug_on", "debug_off":
		if a.debug.enabled != (req.Op == "debug_on") {
			a.setDebug(s, req.Op == "debug_on")
		}
	case "propose", "validate", "save":
		if err := validateRules(req.Rules); err != nil {
			fail(400, err.Error())
			return
		}
		if !agent && req.Op != "save" {
			if err := checkBindings(req.Rules, s.hardwareBindings()); err != nil {
				fail(409, err.Error())
				return
			}
		}
		if agent {
			for _, item := range req.Rules {
				if item.Plugin != nil {
					fail(400, "Agent 只能提交普通规则")
					return
				}
			}
		}
		if req.Op == "propose" {
			if len(req.Rules) == 0 {
				fail(400, "草稿为空")
				return
			}
			a.draft = req.Rules
			a.log("Agent", "收到待审草稿")
		}
		if req.Op == "save" {
			if req.Revision != a.revision {
				fail(409, "规则已变化，请刷新页面")
				return
			}
			if err := a.commit(s, req.Rules); err != nil {
				fail(409, err.Error())
				return
			}
		}
	case "dismiss":
		a.draft = nil
	case "token":
		scopes := map[string]bool{}
		if req.Scopes == nil {
			req.Scopes = []string{"validate", "events", "propose"}
		}
		for _, scope := range req.Scopes {
			switch scope {
			case "validate", "events", "propose":
				scopes[scope] = true
			default:
				fail(400, "未知权限")
				return
			}
		}
		if len(scopes) == 0 {
			fail(400, "至少选择一项权限")
			return
		}
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			fail(500, "生成失败")
			return
		}
		a.scopes = scopes
		a.token = "mtagent_" + hex.EncodeToString(key[:])
		a.expires = time.Now().Add(time.Hour)
		writeJSON(w, 200, map[string]string{"token": a.token})
		return
	case "revoke":
		a.token = ""
		a.scopes = nil
		a.expires = time.Time{}
	case "dry", "live":
		if req.Revision != a.revision {
			fail(409, "请刷新后重试")
			return
		}
		if req.Op == "live" {
			if err := checkBindings(a.rules, s.hardwareBindings()); err != nil {
				fail(409, err.Error())
				return
			}
		}
		if err := a.chooseMode(s, req.Op); err != nil {
			fail(500, err.Error())
			return
		}
	case "off":
		if err := a.chooseMode(s, "off"); err != nil {
			fail(500, err.Error())
			return
		}
	default:
		fail(400, "未知操作")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

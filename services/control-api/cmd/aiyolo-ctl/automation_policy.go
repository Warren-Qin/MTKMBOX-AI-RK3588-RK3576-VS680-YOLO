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
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"aiyolo/control-api/internal/config"
)

func (r rule) motion() bool {
	return r.Action == "follow_target" || r.Action == "circle_test"
}

func hasEnabled(rs []rule) bool {
	for _, r := range rs {
		if r.Enabled {
			return true
		}
	}
	return false
}

// Passive loggers do not own buttons. Physical motion must have one writer:
// independent automation buttons are arbitrated together, hardware circles
// have their own scheduler and cannot share that writer.
func checkBindings(rs []rule, hw config.MtkmboxConfig) error {
	owners := map[string]string{}
	for _, r := range rs {
		if !r.Enabled || r.Action == "event" {
			continue
		}
		if r.motion() && hw.Protocol == "ferrum_ascii" {
			return fmt.Errorf("规则「%s」需要 MAKCU 协议", r.Name)
		}
		if r.Button != "none" {
			if first, exists := owners[r.Button]; exists {
				return fmt.Errorf("按键 %s 冲突，「%s」和「%s」请分配不同按键", r.Button, first, r.Name)
			}
			owners[r.Button] = r.Name
		}
		for _, tr := range hw.Triggers {
			if !tr.Enabled || tr.Action == "log_event" {
				continue
			}
			if tr.Button == r.Button || (r.motion() && tr.Action == "circle_test") {
				return fmt.Errorf("规则「%s」与硬件规则「%s」冲突（%s），请换键或停用冲突规则", r.Name, tr.Name, tr.Button)
			}
		}
	}
	return nil
}

func (s *Server) hardwareBindings() config.MtkmboxConfig {
	if s.cfgStore == nil {
		return config.MtkmboxConfig{}
	}
	return s.cfgStore.Get().Mtkmbox
}

// Keep the rule array compatible with older releases. Only explicit overrides
// (pause / trial) need a sidecar. A restart must never promote a trial to live.
func (a *automation) startup(s *Server) {
	data, err := os.ReadFile(a.path + ".mode")
	m := strings.TrimSpace(string(data))
	switch {
	case os.IsNotExist(err):
		a.preference = "live"
	case err == nil && (m == "off" || m == "dry" || m == "live"):
		a.preference = m
	default:
		a.preference = "off"
		a.log("系统", "自动化模式文件无效，已暂停")
	}
	if err := checkBindings(a.rules, s.hardwareBindings()); err != nil {
		a.preference = "off"
		a.log("系统", err.Error())
		return
	}
	if hasEnabled(a.rules) {
		a.setMode(s, a.preference)
	}
}

func (a *automation) chooseMode(s *Server, m string) error {
	// A stop always takes effect, even on a read-only or full disk.
	if m == "off" {
		a.setMode(s, "off")
		a.preference = "off"
	}
	if err := writeAutomationFile(a.path+".mode", []byte(m+"\n")); err != nil {
		return errors.New("模式持久化失败，请检查存储空间")
	}
	a.preference = m
	if m != "off" {
		if hasEnabled(a.rules) {
			a.setMode(s, m)
		} else {
			a.setMode(s, "off")
		}
	}
	return nil
}

// Keep button readiness, in-flight feedback, cooldowns and leases of untouched
// rules. An edited binding must observe release before it can execute.
func (a *automation) commit(s *Server, next []rule) error {
	if err := checkBindings(next, s.hardwareBindings()); err != nil {
		return err
	}
	if err := a.save(next); err != nil {
		return errors.New("规则保存失败")
	}
	old, states := a.rules, a.states
	a.rules = next
	a.revision++
	a.calibration = nil
	mode := a.preference
	if !hasEnabled(next) {
		mode = "off"
	}
	if mode != a.mode {
		a.setMode(s, mode)
		return nil
	}
	a.states = make([]ruleState, len(next))
	keepLease, hasMotion := false, false
	for i, r := range next {
		hasMotion = hasMotion || (r.Enabled && r.motion())
		for j, prior := range old {
			if j < len(states) && reflect.DeepEqual(prior, r) {
				a.states[i] = states[j]
				if r.Action == "circle_test" && states[j].active {
					keepLease = true
				}
				break
			}
		}
	}
	if !hasMotion {
		a.motionBlocked = false
	}
	if !keepLease {
		a.stopLease(s)
	}
	return nil
}

// Multiple motion bindings can be enabled, but never drive the serial output
// together. Once overlapping holds are seen, require all of them to release.
func (a *automation) guardMotion(s *Server, b buttonSnapshot, mask uint8) {
	held := b.Mask & mask
	if !b.Connected {
		a.stopLease(s)
		for i, r := range a.rules {
			if r.motion() {
				if b.timedOut && r.Action == "follow_target" && a.states[i].heldSince != 0 {
					// Preserve proof of this hold only. step requires a fresh
					// matching serial snapshot before any further motion.
					a.states[i].ready = false
					continue
				}
				a.states[i] = ruleState{last: a.states[i].last}
			}
		}
		if !b.timedOut {
			a.motionBlocked = false
		}
		return
	}
	if held == 0 {
		a.motionBlocked = false
		return
	}
	if held&(held-1) == 0 || a.motionBlocked {
		return
	}
	a.motionBlocked = true
	a.stopLease(s)
	for i, r := range a.rules {
		if r.motion() {
			a.states[i] = ruleState{last: a.states[i].last}
		}
	}
	a.log("系统", "同时按下多个移动按键，已暂停移动，请全部松开后再按")
}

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
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"aiyolo/control-api/internal/config"
)

func TestAutoDefaultAndPersistentOverrides(t *testing.T) {
	s := &Server{}
	path := filepath.Join(t.TempDir(), "rules.json")
	boot := func() *automation {
		a := newAutomation(path)
		a.startup(s)
		return a
	}
	a := boot()
	if a.preference != "live" || a.mode != "off" {
		t.Fatal("empty rules should be ready but idle")
	}
	r := testAutoRule()
	if err := a.commit(s, []rule{r}); err != nil || a.mode != "live" || boot().mode != "live" {
		t.Fatalf("save or autostart failed: %v", err)
	}
	if fire, live := a.states[0].step(r, buttonSnapshot{Connected: true, Mask: 16}, autoFrame{}, true, true, a.states[0].last); fire || live || a.states[0].ready {
		t.Fatal("automatically consumed held key at startup")
	}
	for _, mode := range []string{"off", "dry", "live"} {
		if err := a.chooseMode(s, mode); err != nil {
			t.Fatal(err)
		}
		a = boot()
		if err := a.commit(s, []rule{r}); err != nil || a.mode != mode {
			t.Fatalf("mode lost after restart/save: %s %v", a.mode, err)
		}
	}
	r.Enabled = false
	if err := a.commit(s, []rule{r}); err != nil || a.mode != "off" {
		t.Fatal("last rule disabled")
	}
	r.Enabled = true
	if err := a.commit(s, []rule{r}); err != nil || a.mode != "live" {
		t.Fatal("should not need manual resume")
	}
}

func TestIndependentBindingsAndOverlap(t *testing.T) {
	s := &Server{}
	a := newAutomation(filepath.Join(t.TempDir(), "automation.json"))
	first, second := testAutoRule(), testAutoRule()
	first.Action = "follow_target"
	second.Name = "other"
	if err := a.commit(s, []rule{first, second}); err == nil || a.revision != 0 {
		t.Fatal("same button conflict passed")
	}
	second.Button = "side1"
	if err := a.commit(s, []rule{first, second}); err != nil {
		t.Fatal(err)
	}
	a.states[0].active = true
	a.states[0].target.pending.ackNS = 123
	second.Enabled = false
	if err := a.commit(s, []rule{second, first}); err != nil || !a.states[1].active || a.states[1].target.pending.ackNS != 123 {
		t.Fatal("editing a different binding lost pending feedback")
	}
	second.Enabled = true
	if err := a.commit(s, []rule{first, second}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		held    uint8
		blocked bool
	}{{8, false}, {24, true}, {16, true}, {0, false}, {16, false}} {
		a.guardMotion(s, buttonSnapshot{Connected: true, Mask: step.held}, 24)
		if a.motionBlocked != step.blocked {
			t.Fatalf("overlap mask=%d blocked=%v", step.held, a.motionBlocked)
		}
	}
	if a.states[0].active || a.states[1].active || a.states[0].target.pending.ackNS != 0 {
		t.Fatal("continued stale action")
	}
	second.Button, second.Action = first.Button, "event"
	if err := a.commit(s, []rule{first, second}); err != nil {
		t.Fatal("passive logging should be allowed", err)
	}
}

func TestHardwareConflictBothDirections(t *testing.T) {
	s, mux := newTestServer(t, false, "", "", "")
	s.auto = newAutomation(filepath.Join(t.TempDir(), "automation.json"))
	r := testAutoRule()
	r.Action = "follow_target"
	if err := s.auto.commit(s, []rule{r}); err != nil {
		t.Fatal(err)
	}
	cfg := s.cfgStore.Get()
	old := cfg.ConfigVersion
	cfg.Mtkmbox.Triggers = []config.MtkmboxTrigger{{ID: "test", Name: "hardware", Enabled: true, Button: r.Button, Edge: "on_press", Action: "toggle_detection"}}
	payload, _ := json.Marshal(cfg)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/config", bytes.NewReader(payload)))
	if w.Code != 409 || s.cfgStore.Get().ConfigVersion != old || !strings.Contains(w.Body.String(), "hardware") {
		t.Fatalf("hardware overwritten: %d %s", w.Code, w.Body.String())
	}
	cfg.Mtkmbox.Triggers[0].Button = "side1"
	cfg.Mtkmbox.Triggers[0].Action = "circle_test"
	cfg.Mtkmbox.Triggers[0].Edge = "while_held"
	if _, err := s.cfgStore.UpdateAtomic(cfg); err != nil {
		t.Fatal(err)
	}
	a := newAutomation(s.auto.path)
	a.startup(s)
	if a.mode != "off" || len(a.rules) != 1 {
		t.Fatal("startup with conflict must preserve editable rules but not run")
	}
	if err := a.commit(s, []rule{r}); err == nil {
		t.Fatal("hardware circle shares writer")
	}
	cfg.Mtkmbox.Triggers = nil
	if _, err := s.cfgStore.UpdateAtomic(cfg); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.handleConfigRollback(w, httptest.NewRequest("POST", "/api/v1/config/rollback", nil))
	if w.Code == 200 || len(s.cfgStore.Get().Mtkmbox.Triggers) != 0 {
		t.Fatal("rollback reintroduced conflict")
	}
}

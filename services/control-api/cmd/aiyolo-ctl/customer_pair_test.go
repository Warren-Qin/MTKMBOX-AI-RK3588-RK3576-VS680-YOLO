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
	"aiyolo/control-api/internal/auth"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCustomerTicket(t *testing.T) {
	var p customerPair
	now := time.Now()
	ticket, ok := p.acquire(now)
	if !ok || ticket == "" {
		t.Fatal("no ticket")
	}
	if _, ok = p.acquire(now); ok || p.claim("wrong", now) {
		t.Fatal("competing browser")
	}
	if !p.claim(ticket, now) || p.claim(ticket, now) {
		t.Fatal("ticket replay")
	}
	p.release()
	ticket, _ = p.acquire(now)
	if p.claim(ticket, now.Add(31*time.Second)) {
		t.Fatal("expired ticket")
	}
}

func TestCustomerPhysicalGate(t *testing.T) {
	mgr, err := auth.NewManager(filepath.Join(t.TempDir(), "cred"))
	if err != nil {
		t.Fatal(err)
	}
	s := Server{authMgr: mgr, physicalSetup: true, requireAuth: true}
	w := httptest.NewRecorder()
	s.handleSetup(w, httptest.NewRequest("POST", "/api/v1/auth/setup", strings.NewReader(`{"password":"example-test-password"}`)))
	if w.Code != 403 || mgr.IsInitialized() {
		t.Fatal("missing ticket accepted")
	}
	var g pairGesture
	now := time.Now()
	send := func(mask uint8, connected bool) bool {
		now = now.Add(100 * time.Millisecond)
		return g.observe(buttonSnapshot{Connected: connected, Mask: mask}, now)
	}
	for i := 0; i < 25; i++ {
		if send(3, true) {
			t.Fatal("already held")
		}
	}
	send(0, true)
	for i := 0; i < 19; i++ {
		if send(3, true) {
			t.Fatal("early")
		}
	}
	send(0, false)
	for i := 0; i < 22; i++ {
		if send(3, true) {
			t.Fatal("disconnect")
		}
	}
	send(0, true)
	for i := 0; i < 20; i++ {
		if send(3, true) {
			t.Fatal("early")
		}
	}
	if !send(3, true) {
		t.Fatal("not confirmed")
	}
}

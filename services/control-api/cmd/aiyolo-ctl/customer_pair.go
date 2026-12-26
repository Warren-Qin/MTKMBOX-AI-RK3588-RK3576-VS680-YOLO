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
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// Only the browser that acquired this short-lived ticket may prompt for the
// gesture. A competing request cannot borrow the current confirmation.
type customerPair struct {
	mu     sync.Mutex
	ticket string
	expiry time.Time
	busy   bool
}

func (p *customerPair) acquire(now time.Time) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy || now.Before(p.expiry) {
		return "", false
	}
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", false
	}
	p.ticket = hex.EncodeToString(buf[:])
	p.expiry = now.Add(30 * time.Second)
	return p.ticket, true
}

func (p *customerPair) claim(ticket string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy || ticket == "" || p.ticket != ticket || !now.Before(p.expiry) {
		return false
	}
	p.ticket = ""
	p.busy = true
	return true
}

func (p *customerPair) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.busy = false
	p.expiry = time.Time{}
}

func (s *Server) beginPair(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || !s.physicalSetup || s.authMgr.IsInitialized() {
		http.NotFound(w, r)
		return
	}
	if !s.readButtons().Connected {
		writeJSON(w, 409, map[string]string{"error": "请连接 MT 血手盒子和鼠标，等待串口握手后重试"})
		return
	}
	ticket, ok := s.pair.acquire(time.Now())
	if !ok {
		writeJSON(w, 409, map[string]string{"error": "配对正在进行，请勿按键，稍后重试"})
		return
	}
	writeJSON(w, 200, map[string]string{"ticket": ticket})
}

type pairGesture struct {
	ready bool
	held  time.Time
	last  time.Time
}

func (g *pairGesture) observe(b buttonSnapshot, now time.Time) bool {
	if !b.Connected || now.Sub(g.last) > 300*time.Millisecond {
		*g = pairGesture{}
	}
	g.last = now
	if !b.Connected {
		return false
	}
	if b.Mask == 0 {
		g.ready = true
	}
	if !g.ready || b.Mask != 3 {
		g.held = time.Time{}
		return false
	}
	if g.held.IsZero() {
		g.held = now
	}
	return now.Sub(g.held) >= 2*time.Second
}

func (s *Server) waitForGesture(ctx context.Context) bool {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var gesture pairGesture
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			if gesture.observe(s.readButtons(), time.Now()) {
				return ctx.Err() == nil
			}
		}
	}
}

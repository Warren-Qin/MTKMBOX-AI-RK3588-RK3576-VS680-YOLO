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
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"aiyolo/control-api/internal/ipc"
)

const buttonInterval = 20 * time.Millisecond

type buttonSnapshot struct {
	Connected bool      `json:"connected"`
	Mask      uint8     `json:"mask"`
	Presses   [5]uint32 `json:"presses"`
	pressedAt [5]uint64 // Internal only. Press counters alone repeat after reconnect.
	timedOut  bool
}

// Only open hardware panels request samples. Share each IPC read across tabs.
// No serial discovery, action execution or network writes under this lock.
type buttonFeed struct {
	mu    sync.Mutex
	next  time.Time
	value buttonSnapshot
}

func (b *buttonFeed) sample(read func() buttonSnapshot) buttonSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !time.Now().Before(b.next) {
		// Allow for jitter between adjacent display ticks without double-sampling tabs.
		b.next = time.Now().Add(buttonInterval - 3*time.Millisecond)
		b.value = read()
	}
	return b.value
}

func (s *Server) readButtons() buttonSnapshot {
	var wire struct {
		Connected bool      `json:"connected"`
		Mask      *uint8    `json:"mask"`
		Presses   []uint32  `json:"presses"`
		PressedAt [5]uint64 `json:"pressed_at_us"`
	}
	if err := ipc.QueryInto(s.mtkmboxSock, "BUTTONS", 60*time.Millisecond, &wire); err != nil {
		return buttonSnapshot{timedOut: os.IsTimeout(err)}
	}
	if !wire.Connected || wire.Mask == nil || *wire.Mask > 31 || len(wire.Presses) != 5 {
		return buttonSnapshot{}
	}
	return buttonSnapshot{Connected: true, Mask: *wire.Mask, Presses: [5]uint32(wire.Presses), pressedAt: wire.PressedAt}
}

func (s *Server) handleButtonStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ticker := time.NewTicker(buttonInterval)
	defer ticker.Stop()
	stop := s.ensureStopCh()
	var prev buttonSnapshot
	var heartbeat, authCheck time.Time
	token := extractToken(r)
	control := http.NewResponseController(w)
	for {
		now := time.Now()
		if s.requireAuth && !now.Before(authCheck) {
			if !s.authMgr.ValidateToken(token) {
				return
			}
			authCheck = now.Add(time.Second)
		}
		frame := s.buttonFeed.sample(s.readButtons)
		if frame != prev || !now.Before(heartbeat) {
			raw, _ := json.Marshal(frame)
			_ = control.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return
			}
			flusher.Flush()
			_ = control.SetWriteDeadline(time.Time{})
			prev, heartbeat = frame, now.Add(time.Second)
		}
		select {
		case <-r.Context().Done():
			return
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

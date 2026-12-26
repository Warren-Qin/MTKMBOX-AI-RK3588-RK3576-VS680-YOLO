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

package logs

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Message   string `json:"message"`
}

var (
	reSecret = regexp.MustCompile(`(?i)(wifi_password|passphrase|password|secret|token|authorization|cookie|serial|psk)\s*[:=]\s*[^\s,;]+`)
)

func Redact(msg string) string {
	return reSecret.ReplaceAllString(msg, "${1}=[REDACTED]")
}

func levelRank(lvl string) int {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug":
		return 0
	case "info":
		return 1
	case "warn", "warning":
		return 2
	case "error":
		return 3
	default:
		return 1
	}
}

// RingBuffer 保存最近脱敏日志供系统页查看和导出，支持动态日志级别过滤。
type RingBuffer struct {
	mu       sync.Mutex
	maxSize  int
	minLevel int
	entries  []Entry
}

func NewRingBuffer(maxSize int) *RingBuffer {
	if maxSize < 50 {
		maxSize = 50
	}
	return &RingBuffer{maxSize: maxSize, minLevel: 1, entries: make([]Entry, 0, maxSize)}
}

func (r *RingBuffer) SetLevel(level string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.minLevel = levelRank(level)
}

func (r *RingBuffer) Add(level, source, msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if levelRank(level) < r.minLevel {
		return
	}
	r.entries = append(r.entries, Entry{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Level:     strings.ToLower(strings.TrimSpace(level)),
		Source:    source,
		Message:   Redact(msg),
	})
	if len(r.entries) > r.maxSize {
		r.entries = r.entries[len(r.entries)-r.maxSize:]
	}
}

func (r *RingBuffer) List() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Entry, len(r.entries))
	copy(out, r.entries)
	return out
}

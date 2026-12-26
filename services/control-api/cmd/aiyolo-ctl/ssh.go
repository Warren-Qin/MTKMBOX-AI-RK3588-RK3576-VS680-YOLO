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
	"aiyolo/control-api/internal/sshaccess"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type sshEnrollment struct {
	mu      sync.Mutex
	id, key string
	until   time.Time
	busy    bool
	broker  func(sshaccess.Command) (sshaccess.State, error)
	gesture func(context.Context) bool
}
type sshStatus struct {
	sshaccess.State
	Pair      string `json:"pair,omitempty"`
	Pending   string `json:"pending,omitempty"`
	Remaining int    `json:"remaining"`
}

func (p *sshEnrollment) reset() {
	p.id, p.key, p.until = "", "", time.Time{}
}
func (p *sshEnrollment) call(op, key string) (sshaccess.State, error) {
	call := p.broker
	if call == nil {
		call = sshaccess.Call
	}
	return call(sshaccess.Command{Op: op, Key: key})
}
func sshError(w http.ResponseWriter, code int, reason string) {
	writeJSON(w, code, map[string]string{"error": reason})
}
func sshBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Method != http.MethodPost || strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
		sshError(w, 400, "需要 JSON 请求")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1536))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(&struct{}{}) != io.EOF {
		sshError(w, 400, "请求格式错误")
		return false
	}
	return true
}

// The agent can offer a single public key but cannot approve it, read admin state
// or request a shell. Its ticket expires even if the admin leaves the page.
func (s *Server) handleSSHOffer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.physicalSetup || !s.requireAuth || !s.authMgr.IsInitialized() || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	var offer struct {
		Pair   string `json:"pair"`
		Public string `json:"public_key"`
	}
	if !sshBody(w, r, &offer) {
		return
	}
	key, fp := sshaccess.Public(offer.Public)
	p := &s.ssh
	p.mu.Lock()
	defer p.mu.Unlock()
	if key == "" || p.busy || p.id == "" || offer.Pair != p.id || p.key != "" || !time.Now().Before(p.until) {
		sshError(w, 409, "公钥无效、配对已使用或已过期")
		return
	}
	p.key = key
	writeJSON(w, 202, map[string]string{"fingerprint": fp, "status": "awaiting_physical_confirmation"})
}

func (s *Server) handleSSH(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.physicalSetup || !s.requireAuth || !s.authMgr.ValidateToken(extractToken(r)) {
		sshError(w, 403, "仅支持已登录的设备管理员")
		return
	}
	var action struct {
		Op          string `json:"op"`
		Pair        string `json:"pair"`
		Fingerprint string `json:"fingerprint"`
	}
	if r.Method == http.MethodGet {
		action.Op = "status"
	} else {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
			sshError(w, 403, "请在设备管理页操作")
			return
		}
		if !sshBody(w, r, &action) {
			return
		}
	}
	p := &s.ssh
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if !now.Before(p.until) {
		p.reset()
	}
	if p.busy && action.Op != "cancel" {
		sshError(w, 409, "正在等待实体按键确认")
		return
	}
	op, key := "status", ""
	switch action.Op {
	case "status":
	case "begin":
		if p.id != "" {
			sshError(w, 409, "已有配对请求，请先取消")
			return
		}
	case "cancel":
		if action.Pair == "" || action.Pair != p.id {
			sshError(w, 409, "配对已结束")
			return
		}
		p.reset()
	case "disable":
		p.reset()
		op = "disable"
	case "approve":
		_, fp := sshaccess.Public(p.key)
		if p.id == "" || p.id != action.Pair || fp == "" || fp != action.Fingerprint {
			sshError(w, 409, "指纹不一致或配对已过期")
			return
		}
		wait := p.gesture
		if wait == nil {
			wait = s.waitForGesture
		}
		p.busy = true
		ctx, cancel := context.WithDeadline(r.Context(), p.until)
		p.mu.Unlock()
		ok := wait(ctx)
		p.mu.Lock()
		p.busy = false
		valid := ok && ctx.Err() == nil && p.id == action.Pair && time.Now().Before(p.until) && s.authMgr.ValidateToken(extractToken(r))
		cancel()
		key = p.key
		p.reset()
		if !valid {
			sshError(w, 409, "未完成实体确认，配对已取消")
			return
		}
		op = "enable"
	default:
		sshError(w, 400, "未知 SSH 操作")
		return
	}
	state, err := p.call(op, key)
	if err != nil {
		sshError(w, 503, "SSH 管理服务不可用，请刷新检查授权状态")
		return
	}
	if action.Op == "begin" {
		if state.Fingerprint != "" || state.Enabled {
			sshError(w, 409, "请先关闭并撤销已有授权")
			return
		}
		var b [24]byte
		if _, err = rand.Read(b[:]); err != nil {
			sshError(w, 500, "无法创建配对")
			return
		}
		p.id = hex.EncodeToString(b[:])
		p.until = time.Now().Add(3 * time.Minute)
	}
	result := sshStatus{State: state}
	if remaining := time.Until(p.until); remaining > 0 {
		result.Pair = p.id
		result.Remaining = int(remaining/time.Second) + 1
		_, result.Pending = sshaccess.Public(p.key)
	}
	writeJSON(w, 200, result)
}

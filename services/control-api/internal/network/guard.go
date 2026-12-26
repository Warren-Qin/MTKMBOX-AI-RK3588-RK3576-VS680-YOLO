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

package network

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrMissingTxID   = errors.New("网络确认缺少事务编号 tx_id，已拒绝")
	ErrNoPendingTx   = errors.New("当前没有待确认的网络变更事务")
	ErrTxExpired     = errors.New("该网络变更事务已超时过期，禁止确认")
	ErrTxMismatch    = errors.New("网络确认事务 ID 与当前待确认变更不匹配")
	ErrPersistFailed = errors.New("持久化已确认网络基线失败")
)

type PendingState struct {
	Pending           bool   `json:"pending"`
	TxID              string `json:"tx_id,omitempty"`
	ExpiresAtUnix     int64  `json:"expires_at_unix,omitempty"`
	RemainingSec      int    `json:"remaining_sec"`
	LastMessage       string `json:"last_message"`
	LastRollbackCfgOK *bool  `json:"last_rollback_cfg_ok,omitempty"`
	LastRollbackNICOK *bool  `json:"last_rollback_nic_ok,omitempty"`
	LastRollbackError string `json:"last_rollback_error,omitempty"`
}

// RollbackGuard 管理改网后的“超时未确认自动回滚”事务状态机（R09/T10/F08）：
// 严格绑定单次已下发的网络快照与跨重启全局唯一非空事务 ID，持久化与确认在同一受保护状态内完成，且超时回滚绝不串到下一笔事务。
type RollbackGuard struct {
	mu            sync.Mutex
	bootID        string
	seq           uint64
	pending       bool
	txID          string
	lastExpiredTx string
	snapshot      any
	expiresAt     time.Time
	lastMsg       string
	rbCfgOK       *bool
	rbNICOK       *bool
	rbError       string
	timer         *time.Timer
	onRollbackTx  func(txID string)
}

func makeGuardBootID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func NewRollbackGuard(onRollback func()) *RollbackGuard {
	return NewRollbackGuardWithTx(func(_ string) {
		if onRollback != nil {
			onRollback()
		}
	})
}

func NewRollbackGuardWithTx(onRollbackTx func(txID string)) *RollbackGuard {
	return &RollbackGuard{bootID: makeGuardBootID(), onRollbackTx: onRollbackTx}
}

func (g *RollbackGuard) Begin(timeoutSec int) PendingState {
	return g.BeginWithSnapshot(timeoutSec, nil)
}

func (g *RollbackGuard) BeginWithSnapshot(timeoutSec int, snapshot any) PendingState {
	if timeoutSec < 30 {
		timeoutSec = 30
	}
	if timeoutSec > 300 {
		timeoutSec = 300
	}
	return g.BeginWithSnapshotDuration(time.Duration(timeoutSec)*time.Second, snapshot)
}

// BeginWithSnapshotDuration 允许单测传入短超时以确定性验证并发超时与两笔连续事务隔离（T10）。
func (g *RollbackGuard) BeginWithSnapshotDuration(timeout time.Duration, snapshot any) PendingState {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.timer != nil {
		g.timer.Stop()
	}
	g.seq++
	if g.bootID == "" {
		g.bootID = makeGuardBootID()
	}
	curTx := fmt.Sprintf("net-%s-%d", g.bootID, g.seq)
	g.pending = true
	g.txID = curTx
	g.lastExpiredTx = ""
	g.snapshot = snapshot
	g.expiresAt = time.Now().Add(timeout)
	g.lastMsg = "新网络配置已下发，请在倒计时结束前点击确认，否则自动回滚"
	g.rbCfgOK = nil
	g.rbNICOK = nil
	g.rbError = ""
	g.timer = time.AfterFunc(timeout, func() {
		g.mu.Lock()
		if !g.pending || g.txID != curTx {
			g.mu.Unlock()
			return
		}
		g.pending = false
		g.txID = ""
		g.lastExpiredTx = curTx
		g.snapshot = nil
		g.timer = nil
		g.lastMsg = "超时未确认，正在回滚至上一已确认网络基线..."
		cb := g.onRollbackTx
		g.mu.Unlock()
		if cb != nil {
			cb(curTx)
		}
	})
	return g.statusLocked()
}

func (g *RollbackGuard) PendingSnapshot() (string, any, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.pending || time.Now().After(g.expiresAt) {
		return "", nil, false
	}
	return g.txID, g.snapshot, true
}

// IsLatestExpiredTx 判断传入 txID 是否仍是最近一次超时且尚未被新事务取代的事务（T10）。
func (g *RollbackGuard) IsLatestExpiredTx(txID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending {
		return false
	}
	return txID != "" && g.lastExpiredTx == txID
}

// ConfirmTxWithPersist 在同一受保护临界区内校验非空 tx_id、未过期、持久化已下发快照并结束保护（T10）。
// 持久化失败时保留待确认状态与回滚守卫；空编号、旧编号、已过期一律拒绝。
func (g *RollbackGuard) ConfirmTxWithPersist(expectedTxID string, persistFn func(snapshot any) error) (PendingState, error) {
	cleanTx := strings.TrimSpace(expectedTxID)
	g.mu.Lock()
	defer g.mu.Unlock()
	if cleanTx == "" {
		return g.statusLocked(), ErrMissingTxID
	}
	if !g.pending {
		if g.lastExpiredTx == cleanTx {
			return g.statusLocked(), ErrTxExpired
		}
		return g.statusLocked(), ErrNoPendingTx
	}
	if time.Now().After(g.expiresAt) {
		return g.statusLocked(), ErrTxExpired
	}
	if cleanTx != g.txID {
		return g.statusLocked(), ErrTxMismatch
	}
	if persistFn != nil {
		if err := persistFn(g.snapshot); err != nil {
			return g.statusLocked(), fmt.Errorf("%w: %v", ErrPersistFailed, err)
		}
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.pending = false
	g.txID = ""
	g.snapshot = nil
	g.lastMsg = "新网络配置已确认生效并写入独立基线"
	return g.statusLocked(), nil
}

func (g *RollbackGuard) ConfirmTx(expectedTxID string) (PendingState, error) {
	return g.ConfirmTxWithPersist(expectedTxID, nil)
}

func (g *RollbackGuard) Confirm() PendingState {
	g.mu.Lock()
	cur := g.txID
	g.mu.Unlock()
	st, _ := g.ConfirmTx(cur)
	return st
}

// RecordRollbackResultForTx 仅当该 txID 尚未被新事务取代时更新回滚结果，防止迟到超时回调覆盖新事务状态（T10）。
func (g *RollbackGuard) RecordRollbackResultForTx(txID string, cfgOK, nicOK bool, errMsg string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending {
		return false
	}
	if txID != "" && g.lastExpiredTx != txID {
		return false
	}
	c := cfgOK
	n := nicOK
	g.rbCfgOK = &c
	g.rbNICOK = &n
	g.rbError = errMsg
	if cfgOK && nicOK {
		g.lastMsg = "超时未确认，已自动回滚配置文件与有线网卡至上一已确认基线"
	} else if cfgOK && !nicOK {
		g.lastMsg = "超时未确认：配置文件已回滚，但下发网卡恢复失败（请检查网络连接）"
	} else {
		g.lastMsg = "超时未确认：自动回滚配置文件失败，请检查板端网络状态"
	}
	return true
}

func (g *RollbackGuard) RecordRollbackResult(cfgOK, nicOK bool, errMsg string) {
	_ = g.RecordRollbackResultForTx("", cfgOK, nicOK, errMsg)
}

func (g *RollbackGuard) Status() PendingState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statusLocked()
}

func (g *RollbackGuard) statusLocked() PendingState {
	rem := 0
	exp := int64(0)
	if g.pending {
		rem = int(time.Until(g.expiresAt).Seconds())
		if rem < 0 {
			rem = 0
		}
		exp = g.expiresAt.Unix()
	}
	var cCopy, nCopy *bool
	if g.rbCfgOK != nil {
		v := *g.rbCfgOK
		cCopy = &v
	}
	if g.rbNICOK != nil {
		v := *g.rbNICOK
		nCopy = &v
	}
	return PendingState{
		Pending:           g.pending,
		TxID:              g.txID,
		ExpiresAtUnix:     exp,
		RemainingSec:      rem,
		LastMessage:       g.lastMsg,
		LastRollbackCfgOK: cCopy,
		LastRollbackNICOK: nCopy,
		LastRollbackError: g.rbError,
	}
}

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
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRollbackGuardStrictTxIDConcurrencyAndNoCrossTxPollution_T10(t *testing.T) {
	var mu sync.Mutex
	expiredTxs := []string{}
	g := NewRollbackGuardWithTx(func(txID string) {
		mu.Lock()
		expiredTxs = append(expiredTxs, txID)
		mu.Unlock()
	})

	// 1. 连续应用两笔事务 A、B：空编号与旧编号 A 一律拒绝，仅允许 B
	stA := g.BeginWithSnapshotDuration(5*time.Second, "snap-A")
	stB := g.BeginWithSnapshotDuration(5*time.Second, "snap-B")
	if stA.TxID == "" || stB.TxID == "" || stA.TxID == stB.TxID {
		t.Fatalf("expected distinct tx ids, got A=%q B=%q", stA.TxID, stB.TxID)
	}
	if _, err := g.ConfirmTxWithPersist("", nil); !errors.Is(err, ErrMissingTxID) {
		t.Fatalf("expected ErrMissingTxID for empty tx_id, got %v", err)
	}
	if _, err := g.ConfirmTxWithPersist(stA.TxID, nil); !errors.Is(err, ErrTxMismatch) {
		t.Fatalf("expected ErrTxMismatch for old tx A, got %v", err)
	}

	// 2. 持久化失败时保留待确认状态与回滚守卫，随后修复持久化再确认 B 必须成功
	if _, err := g.ConfirmTxWithPersist(stB.TxID, func(_ any) error {
		return errors.New("disk full")
	}); !errors.Is(err, ErrPersistFailed) {
		t.Fatalf("expected ErrPersistFailed, got %v", err)
	}
	if !g.Status().Pending || g.Status().TxID != stB.TxID {
		t.Fatalf("expected guard to remain pending on tx B after persist failure")
	}
	gotSnap := ""
	stDone, err := g.ConfirmTxWithPersist(stB.TxID, func(s any) error {
		gotSnap, _ = s.(string)
		return nil
	})
	if err != nil || stDone.Pending || gotSnap != "snap-B" {
		t.Fatalf("expected clean confirm of snap-B, got err=%v pending=%v snap=%q", err, stDone.Pending, gotSnap)
	}

	// 3. 超时事务 C 过期后不可确认，且迟到的 C 回滚结果不得污染随后开启的新事务 D
	stC := g.BeginWithSnapshotDuration(35*time.Millisecond, "snap-C")
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	gotExpired := append([]string(nil), expiredTxs...)
	mu.Unlock()
	if len(gotExpired) != 1 || gotExpired[0] != stC.TxID {
		t.Fatalf("expected rollback callback once for %s, got %v", stC.TxID, gotExpired)
	}
	if _, err := g.ConfirmTxWithPersist(stC.TxID, nil); !errors.Is(err, ErrTxExpired) {
		t.Fatalf("expected ErrTxExpired for expired tx C, got %v", err)
	}
	stD := g.BeginWithSnapshotDuration(5*time.Second, "snap-D")
	if g.IsLatestExpiredTx(stC.TxID) {
		t.Fatalf("stale expired tx C must not be treated as latest expired once tx D began")
	}
	if g.RecordRollbackResultForTx(stC.TxID, true, false, "late error from C") {
		t.Fatalf("stale rollback result from C must not overwrite active tx D")
	}
	if !g.Status().Pending || g.Status().TxID != stD.TxID {
		t.Fatalf("tx D was polluted by stale tx C")
	}
	_, _ = g.ConfirmTxWithPersist(stD.TxID, nil)
}

func TestCrossRestartUniqueTxIDRejectsOldInstance_F08(t *testing.T) {
	g1 := NewRollbackGuardWithTx(func(_ string) {})
	g2 := NewRollbackGuardWithTx(func(_ string) {})

	st1 := g1.BeginWithSnapshotDuration(10*time.Second, "host-old-instance")
	st2 := g2.BeginWithSnapshotDuration(10*time.Second, "host-new-instance")
	if st1.TxID == "" || st2.TxID == "" {
		t.Fatalf("expected non-empty tx_ids: %q / %q", st1.TxID, st2.TxID)
	}
	if st1.TxID == st2.TxID {
		t.Fatalf("F08 failed: two independent guard instances reused same first tx_id %q", st1.TxID)
	}
	// 将旧实例的 tx_id 提交给新实例必须返回 ErrTxMismatch，且新实例仍保持 pending
	if _, err := g2.ConfirmTxWithPersist(st1.TxID, nil); !errors.Is(err, ErrTxMismatch) {
		t.Fatalf("F08 failed: old instance tx_id %q should fail on new instance with ErrTxMismatch, got %v", st1.TxID, err)
	}
	if !g2.Status().Pending || g2.Status().TxID != st2.TxID {
		t.Fatalf("F08 failed: new instance pending state corrupted after rejecting old tx_id")
	}
	_, _ = g1.ConfirmTxWithPersist(st1.TxID, nil)
	_, _ = g2.ConfirmTxWithPersist(st2.TxID, nil)
}

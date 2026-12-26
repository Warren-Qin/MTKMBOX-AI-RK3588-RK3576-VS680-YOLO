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

import type { NetworkGuardState } from '../types'

export interface PageNetworkConfirmState {
  pinnedTxId: string
  pinnedSummary: string
  latestGuard: NetworkGuardState | null
  externalTxChanged: boolean
}

export function createEmptyPageNetworkState(): PageNetworkConfirmState {
  return {
    pinnedTxId: '',
    pinnedSummary: '',
    latestGuard: null,
    externalTxChanged: false,
  }
}

/**
 * F08: 本页面发起「试应用」时，立即将返回的 tx_id 钉住为本页用户确认的目标事务。
 */
export function pinAppliedNetworkTx(
  guard: NetworkGuardState | null | undefined,
  summary = '',
): PageNetworkConfirmState {
  const txId = (guard?.pending ? guard.tx_id || '' : '').trim()
  return {
    pinnedTxId: txId,
    pinnedSummary: summary || guard?.last_message || '',
    latestGuard: guard ? { ...guard } : null,
    externalTxChanged: false,
  }
}

/**
 * F08: 后台轮询刷新 network_guard 状态时调用。
 * 若本页已钉住待确认的 tx1，而另一会话或服务重启后产生了新事务 tx2：
 * - 绝不静默把确认按钮的 pinnedTxId 替换为 tx2；
 * - 保持 pinnedTxId === tx1，并标记 externalTxChanged = true 提示用户显式查看再决定。
 */
export function reconcileNetworkGuardPoll(
  prev: PageNetworkConfirmState,
  polled: NetworkGuardState | null | undefined,
): PageNetworkConfirmState {
  const nextGuard = polled ? { ...polled } : null
  const nextTx = (nextGuard?.pending ? nextGuard.tx_id || '' : '').trim()
  if (!nextGuard?.pending || !nextTx) {
    return {
      pinnedTxId: '',
      pinnedSummary: '',
      latestGuard: nextGuard,
      externalTxChanged: false,
    }
  }
  if (!prev.pinnedTxId) {
    return {
      pinnedTxId: nextTx,
      pinnedSummary: nextGuard.last_message || '',
      latestGuard: nextGuard,
      externalTxChanged: false,
    }
  }
  if (prev.pinnedTxId === nextTx) {
    return {
      pinnedTxId: prev.pinnedTxId,
      pinnedSummary: prev.pinnedSummary || nextGuard.last_message || '',
      latestGuard: nextGuard,
      externalTxChanged: false,
    }
  }
  return {
    pinnedTxId: prev.pinnedTxId,
    pinnedSummary: prev.pinnedSummary,
    latestGuard: nextGuard,
    externalTxChanged: true,
  }
}

export function adoptLatestNetworkTx(prev: PageNetworkConfirmState): PageNetworkConfirmState {
  const nextTx = (prev.latestGuard?.pending ? prev.latestGuard.tx_id || '' : '').trim()
  return {
    pinnedTxId: nextTx,
    pinnedSummary: prev.latestGuard?.last_message || '',
    latestGuard: prev.latestGuard,
    externalTxChanged: false,
  }
}

export function resolveConfirmTxId(state: PageNetworkConfirmState): string {
  return state.pinnedTxId.trim()
}

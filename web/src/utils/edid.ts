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

import type { EdidApplyRequest, EdidCandidateSnapshot, EdidStatusPayload } from '../types'

export interface PageEdidCandidateState {
  pinnedCandidate: EdidCandidateSnapshot | null
  latestGlobalCandidate: EdidCandidateSnapshot | null
  externalCandidateChanged: boolean
}

export function createEmptyPageEdidState(): PageEdidCandidateState {
  return {
    pinnedCandidate: null,
    latestGlobalCandidate: null,
    externalCandidateChanged: false,
  }
}

export function sameCandidateIdentity(
  a: EdidCandidateSnapshot | null | undefined,
  b: EdidCandidateSnapshot | null | undefined,
): boolean {
  if (!a && !b) return true
  if (!a || !b) return false
  return (
    (a.candidate_id || '') === (b.candidate_id || '') &&
    (a.sha256 || '').toLowerCase() === (b.sha256 || '').toLowerCase()
  )
}

function normalizeCandidate(cand: EdidCandidateSnapshot | null | undefined): EdidCandidateSnapshot | null {
  if (!cand?.candidate_id || !cand?.sha256) return null
  return { ...cand }
}

/**
 * F02: 本页面主动点击只读采集成功后，立即把本次采集的具体候选快照钉住在本页提交状态中，
 * 后续硬件状态轮询绝不可静默替换本页确认对象。
 */
export function pinCapturedCandidate(
  captured: EdidCandidateSnapshot | null | undefined,
  latestStatus?: EdidStatusPayload | null,
): PageEdidCandidateState {
  const chosen = normalizeCandidate(captured) ?? normalizeCandidate(latestStatus?.candidate)
  const globalCand = normalizeCandidate(latestStatus?.candidate) ?? chosen
  return {
    pinnedCandidate: chosen,
    latestGlobalCandidate: globalCand,
    externalCandidateChanged: Boolean(chosen && globalCand && !sameCandidateIdentity(chosen, globalCand)),
  }
}

/**
 * F02: 定时轮询或刷新硬件状态时调用。
 * 轮询只更新硬件/绑定信息与 latestGlobalCandidate，绝不覆写本页已钉住的 pinnedCandidate。
 * 若其他页面产生了新的全局候选，仅标记 externalCandidateChanged=true 提示人工决定是否切换。
 */
export function reconcilePolledEdidStatus(
  prev: PageEdidCandidateState,
  polled: EdidStatusPayload | null,
): PageEdidCandidateState {
  const globalCand = normalizeCandidate(polled?.candidate)
  if (!prev.pinnedCandidate) {
    return {
      pinnedCandidate: null,
      latestGlobalCandidate: globalCand,
      externalCandidateChanged: Boolean(globalCand),
    }
  }
  return {
    pinnedCandidate: prev.pinnedCandidate,
    latestGlobalCandidate: globalCand,
    externalCandidateChanged: !sameCandidateIdentity(prev.pinnedCandidate, globalCand),
  }
}

/**
 * F02: 仅当用户显式点击「采用最新外部候选」时，才把本页提交对象切换为外部最新候选。
 */
export function adoptExternalCandidate(prev: PageEdidCandidateState): PageEdidCandidateState {
  const next = normalizeCandidate(prev.latestGlobalCandidate)
  if (!next) return prev
  return {
    pinnedCandidate: next,
    latestGlobalCandidate: next,
    externalCandidateChanged: false,
  }
}

export function clearPinnedCandidate(latestStatus?: EdidStatusPayload | null): PageEdidCandidateState {
  const globalCand = normalizeCandidate(latestStatus?.candidate)
  return {
    pinnedCandidate: null,
    latestGlobalCandidate: globalCand,
    externalCandidateChanged: Boolean(globalCand),
  }
}

/**
 * F02: 构造写入请求严格仅读取本页钉住的 pinnedCandidate，绝不临时从轮询刷新的全局状态对象取值。
 */
export function buildApplyEdidPayload(state: PageEdidCandidateState): EdidApplyRequest | null {
  const cand = state.pinnedCandidate
  if (!cand?.candidate_id || !cand?.sha256) return null
  return {
    candidate_id: cand.candidate_id,
    sha256: cand.sha256,
    connector: cand.connector || cand.source_origin || undefined,
    mode: cand.clone_mode || undefined,
    byte_length: cand.byte_length || undefined,
  }
}

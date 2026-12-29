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

type EdidStatus = EdidStatusPayload | null | undefined

// 只有当前驱动显式报告 4 块时才扩容。旧候选的采集报告不能代表当前驱动。
export function edidCapacity(status: EdidStatus) {
  const reported = status?.driver_capacity_reported === true &&
    (status.max_driver_blocks === 2 || status.max_driver_blocks === 4)
  const blocks = reported && status?.max_driver_blocks === 4 ? 4 : 2
  return { blocks, bytes: blocks * 128, reported }
}

// 磁盘绑定与本次启动核验各自独立。降级后即使采集未放行，也不能引导用户重新首绑。
export function edidBindingState(status: EdidStatus, vision?: Pick<EdidStatusPayload, 'edid_bound_on_disk' | 'edid_gate_state'>) {
  const bound = Boolean(status?.active_binding || status?.has_confirmed_binding || status?.edid_bound_on_disk ||
    status?.edid_provisioned || status?.store_state === 'bound' || status?.store_state === 'bound_non_first_boot' ||
    vision?.edid_bound_on_disk)
  const gateExceeded = (vision?.edid_gate_state || status?.edid_gate_state) === 'capacity_exceeded'
  const bytes = status?.active_binding?.byte_length
  const limit = edidCapacity(status).bytes
  const overLimit = bound && (validLength(bytes) ? bytes > limit : gateExceeded)
  const label = overLimit ? '已确认绑定超过当前驱动容量'
    : !bound && gateExceeded ? '首次绑定的显示器 EDID 超过驱动容量' : ''
  const canRestore = !factoryRestoreWarning(status)
  const guidance = overLimit
    ? `原始绑定${bytes ? `（${bytes} B）` : ''}已保留，当前 HDMI IN 驱动容量不足。请恢复支持 4 块的内核驱动并重启核验。${canRestore ? '如需解除绑定，也可在硬件页手动恢复有效的原厂备份。' : ''}`
    : bound ? '已有确认绑定，请在硬件页核对驱动回读。换屏请先只读采集，再手动确认写入。' : ''
  return { bound, overLimit, label, guidance }
}

function validLength(bytes: number | undefined): bytes is number {
  return typeof bytes === 'number' && Number.isInteger(bytes) && bytes > 0 && bytes % 128 === 0
}

function capacityWarning(bytes: number, status: EdidStatus) {
  const limit = edidCapacity(status).bytes
  return bytes > limit
    ? `${bytes} B 超过 HDMI IN 的 ${limit} B 写入上限。可完整只读采集，不会截断。请使用支持完整长度的 HDMI IN 驱动后重新扫描。`
    : ''
}

export function edidSource(status: EdidStatus, connector = '') {
  const outputs = (status?.hdmi_outputs ?? []).filter(o =>
    o.status === 'connected' && o.connected !== false && o.edid_present &&
    o.stable_read !== false && o.edid_valid !== false && o.eligible_for_first_boot !== false &&
    validLength(o.edid_bytes) && (o.edid_blocks == null || o.edid_blocks * 128 === o.edid_bytes))
  const source = connector ? outputs.find(o => o.connector === connector) : outputs.length === 1 ? outputs[0] : undefined
  const warning = source ? capacityWarning(source.edid_bytes, status)
    : !connector && outputs.length > 1 ? '检测到多台显示器，请在硬件页指定 HDMI OUT 连接器。'
    : '未读到稳定有效的显示器 EDID，请检查 HDMI OUT 接线并重新扫描。'
  return { source, warning, multiple: !connector && outputs.length > 1 }
}

export function factoryRestoreWarning(status: EdidStatus) {
  const bytes = status?.factory_backup?.byte_length
  if (!status?.factory_backup_valid || !validLength(bytes)) return '暂无经过核验的原厂 EDID 备份。'
  return bytes > edidCapacity(status).bytes ? '原厂备份超过当前驱动容量，无法完整恢复。' : ''
}

export function candidateWriteWarning(status: EdidStatus, candidate?: EdidCandidateSnapshot | null) {
  if (!candidate) return ''
  if (!status) return '未获取当前驱动状态，请重新扫描。'
  const binding = edidBindingState(status)
  if (binding.overLimit) return '当前驱动无法在换屏失败时恢复原始绑定。' + binding.guidance
  const bytes = candidate.byte_length
  if (!validLength(bytes)) return '候选长度无效，请重新采集。'
  if (candidate.clone_mode === 'safe_clamp') {
    if (bytes > 256 || status.require_first_boot_edid !== false || status.active_binding?.first_boot_bound) {
      return '兼容裁剪仅限 1 或 2 块，不能用于真实首绑或替换已确认的 1:1 绑定。'
    }
    return ''
  }
  const sourceBytes = candidate.source_byte_length ?? bytes
  if (!validLength(sourceBytes) || sourceBytes !== bytes || candidate.byte_exact_match === false) {
    return '候选与源 EDID 不一致，请重新进行 1:1 只读采集。'
  }
  return capacityWarning(bytes, status) ||
    (candidate.exceeds_driver_capacity || candidate.report?.exceeds_driver_capacity
      ? '采集时驱动容量不足，请按当前驱动能力重新采集。' : '')
}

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

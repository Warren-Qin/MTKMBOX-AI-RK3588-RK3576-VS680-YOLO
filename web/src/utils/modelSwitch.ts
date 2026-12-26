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

import type { ModelItem, ModelSwitchTarget, RuntimeConfig } from '../types'

export interface ModelSwitchResponse {
  ok: boolean
  status?: string
  switch_op_id?: string
  active_model_id: string
  active_model_sha256?: string
  active_model_manifest_sha256?: string
  config_version?: number
  sha256?: string
}

export interface ModelSwitchSyncResult {
  cfg: RuntimeConfig | null
  cfgSnapshot: string
  activeModelId: string
  activeModelSha256: string
  activeModelManifestSha256: string
}

export interface ActiveModelVersion {
  id: string
  sha256?: string
  manifest_sha256?: string
}

/**
 * G01: 按完整 3 元组 (id, sha256, manifest_sha256) 判断候选行是否为当前已确认生效版本，
 * 杜绝同 ID 新候选（无论尺寸/色序变化，还是同权重同尺寸仅改类别表）被误标为“当前使用”而禁用切换。
 */
export function isModelVersionActive(item: ModelItem, activeVer: ActiveModelVersion): boolean {
  const actId = (activeVer.id || '').trim()
  if (!actId || item.id !== actId) return false
  if (item.is_active_version === false) return false
  const actSha = (activeVer.sha256 || '').trim().toLowerCase()
  const actMsha = (activeVer.manifest_sha256 || '').trim().toLowerCase()
  const itemSha = (item.sha256 || '').trim().toLowerCase()
  const itemMsha = (item.manifest_sha256 || '').trim().toLowerCase()
  if (actSha) {
    if (!itemSha || actSha !== itemSha) return false
  }
  if (actMsha) {
    if (!itemMsha || actMsha !== itemMsha) return false
  }
  return true
}

/**
 * G01: 严格解析“当前已确认生效模型”，优先使用后端明确返回的 `active_model`（已确认快照），
 * 绝不把同 ID 但版本不匹配的未确认候选 B 当作已确认模型展示或喂给检测页类别表。
 */
export function resolveActiveModel(
  models: ModelItem[],
  activeModelFromApi: ModelItem | null | undefined,
  activeVer: ActiveModelVersion,
): ModelItem | null {
  const actId = (activeVer.id || '').trim()
  if (activeModelFromApi && (!actId || activeModelFromApi.id === actId)) {
    return activeModelFromApi
  }
  if (!actId) return null
  return models.find((m) => isModelVersionActive(m, activeVer)) ?? null
}

/**
 * G01: 构造带完整 3 元组版本标识的切换载荷，避免另一会话并发上传 C 时误把 B 的确认操作切到 C。
 */
export function buildModelSwitchPayload(item: ModelItem): ModelSwitchTarget {
  const payload: ModelSwitchTarget = { model_id: item.id }
  const sha = (item.sha256 || '').trim()
  const msha = (item.manifest_sha256 || '').trim()
  if (sha && msha) {
    payload.sha256 = sha
    payload.manifest_sha256 = msha
  }
  return payload
}

/**
 * F03: 模型切换成功后，同时同步草稿 cfg、撤销快照 cfgSnapshot 与生效模型版本字段，
 * 绝不丢弃草稿中其他未保存编辑（例如阈值、320×320 ROI 预设、跟踪参数），
 * 也不放宽后端保护策略。
 */
export function applyModelSwitchSuccess(
  currentCfg: RuntimeConfig | null,
  currentSnapshot: string,
  resp: ModelSwitchResponse,
  fallbackModelId: string,
): ModelSwitchSyncResult {
  const nextId = (resp.active_model_id || fallbackModelId || '').trim()
  const nextSha = (resp.active_model_sha256 || resp.sha256 || '').trim()
  const nextManifestSha = (resp.active_model_manifest_sha256 || '').trim()
  const nextVersion =
    typeof resp.config_version === 'number' && Number.isFinite(resp.config_version) && resp.config_version > 0
      ? resp.config_version
      : undefined

  const syncProtected = (target: RuntimeConfig): RuntimeConfig => {
    const nextDet: RuntimeConfig['detection'] = {
      ...target.detection,
      active_model_id: nextId,
    }
    if (nextSha) {
      nextDet.active_model_sha256 = nextSha
    }
    if (nextManifestSha) {
      nextDet.active_model_manifest_sha256 = nextManifestSha
    }
    return {
      ...target,
      config_version: nextVersion ?? target.config_version,
      detection: nextDet,
    }
  }

  const nextCfg = currentCfg ? syncProtected(currentCfg) : null

  let nextSnapshot = currentSnapshot
  if (currentSnapshot) {
    try {
      const parsedSnap = JSON.parse(currentSnapshot) as RuntimeConfig
      nextSnapshot = JSON.stringify(syncProtected(parsedSnap))
    } catch {
      if (nextCfg) {
        nextSnapshot = JSON.stringify(nextCfg)
      }
    }
  } else if (nextCfg) {
    nextSnapshot = JSON.stringify(nextCfg)
  }

  return {
    cfg: nextCfg,
    cfgSnapshot: nextSnapshot,
    activeModelId: nextId,
    activeModelSha256: nextSha,
    activeModelManifestSha256: nextManifestSha,
  }
}

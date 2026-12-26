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

import type { DetectionFrame, RoiConfig, StatusPayload } from '../types'

export interface RoiRectPx {
  x: number
  y: number
  width: number
  height: number
}

export interface EffectiveFrameMetrics {
  hasValidFrame: boolean
  paused: boolean
  reason: string
  frameId: number | null
  modelId: string | null
  sourceW: number | null
  sourceH: number | null
  roiPx: RoiRectPx | null
  tensorW: number | null
  tensorH: number | null
  scale: number | null
  padX: number | null
  padY: number | null
  exact1to1Hit: boolean | null
  draftRoiPx: RoiRectPx | null
  draftDiffersFromEffective: boolean
}

export function makeFullRoi(): RoiConfig {
  return {
    mode: 'full',
    x: 0,
    y: 0,
    width: 1,
    height: 1,
  }
}

export function makeCenterPx320Roi(): RoiConfig {
  return {
    mode: 'center_px',
    x: 0,
    y: 0,
    width: 1,
    height: 1,
    pixel_width: 320,
    pixel_height: 320,
  }
}

export function makeCenter50RectRoi(): RoiConfig {
  return {
    mode: 'rect',
    x: 0.25,
    y: 0.2,
    width: 0.5,
    height: 0.6,
  }
}

/**
 * T09: 统一「总览」与「检测」页的 ROI 预设构造逻辑。
 * 切换到 `center_px`（320×320 居中像素裁剪预设）时，强制写入 pixel_width=320、pixel_height=320，
 * 无论此前字段缺失（如 resetQuick 后）或保留了旧的非 320 数值（如 416）。
 */
export function applyRoiModePreset(current: RoiConfig | null | undefined, mode: RoiConfig['mode']): RoiConfig {
  if (mode === 'center_px') {
    return makeCenterPx320Roi()
  }
  if (mode === 'full') {
    return makeFullRoi()
  }
  if (
    current &&
    current.mode === 'rect' &&
    Number.isFinite(current.x) &&
    Number.isFinite(current.y) &&
    Number.isFinite(current.width) &&
    Number.isFinite(current.height) &&
    current.width > 0 &&
    current.height > 0
  ) {
    return {
      mode: 'rect',
      x: current.x,
      y: current.y,
      width: current.width,
      height: current.height,
    }
  }
  return makeCenter50RectRoi()
}

/**
 * 仅用于「当前草稿预估（未保存/待生效）」展示，绝不用于冒充正在运行的生效帧实测。
 */
export function computeDraftRoiPreview(roi: RoiConfig, sourceW: number, sourceH: number): RoiRectPx {
  const sw = Math.max(1, Math.round(sourceW || 1920))
  const sh = Math.max(1, Math.round(sourceH || 1080))
  if (roi.mode === 'full') {
    return { x: 0, y: 0, width: sw, height: sh }
  }
  if (roi.mode === 'center_px') {
    const rw = Math.max(1, Math.min(sw, Math.round(roi.pixel_width || 320)))
    const rh = Math.max(1, Math.min(sh, Math.round(roi.pixel_height || 320)))
    return {
      x: Math.floor((sw - rw) / 2),
      y: Math.floor((sh - rh) / 2),
      width: rw,
      height: rh,
    }
  }
  const rx = Math.max(0, Math.min(sw - 1, Math.round((roi.x || 0) * sw)))
  const ry = Math.max(0, Math.min(sh - 1, Math.round((roi.y || 0) * sh)))
  const rw = Math.max(1, Math.min(sw - rx, Math.round((roi.width || 1) * sw)))
  const rh = Math.max(1, Math.min(sh - ry, Math.round((roi.height || 1) * sh)))
  return { x: rx, y: ry, width: rw, height: rh }
}

/**
 * T09: 严格仅从同一个有效运行帧的 `roi_px` 与 `letterbox` 计算生效裁剪与 1:1 直裁命中状态。
 * 无有效帧、视觉未运行/未锁信号或模型版本与当前运行帧不一致时，一律返回待核验（exact1to1Hit = null），
 * 严禁把未保存草稿或候选模型张量与旧帧混拼成“1:1 像素直裁命中”。
 */
export function computeEffectiveFrameMetrics(
  frame: DetectionFrame | null,
  status: StatusPayload | null,
  draftRoi?: RoiConfig | null,
): EffectiveFrameMetrics {
  const fallbackSourceW = frame?.source_width && frame.source_width > 0 ? frame.source_width : 1920
  const fallbackSourceH = frame?.source_height && frame.source_height > 0 ? frame.source_height : 1080
  const draftPreview = draftRoi ? computeDraftRoiPreview(draftRoi, fallbackSourceW, fallbackSourceH) : null

  const unverified = (reason: string, paused = false): EffectiveFrameMetrics => ({
    hasValidFrame: false,
    paused,
    reason,
    frameId: null,
    modelId: null,
    sourceW: null,
    sourceH: null,
    roiPx: null,
    tensorW: null,
    tensorH: null,
    scale: null,
    padX: null,
    padY: null,
    exact1to1Hit: null,
    draftRoiPx: draftPreview,
    draftDiffersFromEffective: false,
  })

  if (status?.vision) {
    if (!status.vision.running) {
      return unverified('视觉服务未运行，暂无有效运行帧')
    }
    if (!status.vision.signal_locked) {
      return unverified('HDMI IN 尚未锁定信号，暂无有效运行帧')
    }
    // G05: 暂停检测（detection_enabled=false）后立即失效旧帧，严禁继续显示暂停前的 1:1 像素直裁命中！
    if (status.vision.detection_enabled === false) {
      return unverified('检测已暂停（detection_enabled=false），待恢复后核验新帧', true)
    }
    // G05: 视觉端切换模型期间禁止沿用切换前旧帧
    if (status.vision.switch_in_progress === true) {
      return unverified('视觉端模型切换进行中（switch_in_progress=true），待下一帧核验')
    }
    // F07: 模型未加载或生效 ID 为空时，绝不把旧帧沿用为当前 1:1 直裁命中
    if (status.vision.model_loaded === false) {
      return unverified('视觉端当前未加载模型（model_loaded=false），旧帧待核验')
    }
    if (!status.vision.active_model_id || !status.vision.active_model_id.trim()) {
      return unverified('当前生效模型 ID 为空，旧帧不代表当前 1:1 直裁状态')
    }
  }

  if (
    status?.model_switch &&
    (status.model_switch.status === 'switching' ||
      status.model_switch.status === 'unconfirmed_reconciling' ||
      status.model_switch.status === 'drift_detected')
  ) {
    return unverified(`模型切换/对账进行中 (${status.model_switch.status})，待下一帧核验`)
  }

  if (!frame || !Number.isFinite(frame.frame_id) || frame.frame_id <= 0) {
    return unverified('尚未收到有效检测帧')
  }
  if (
    !Number.isFinite(frame.source_width) ||
    frame.source_width <= 0 ||
    !Number.isFinite(frame.source_height) ||
    frame.source_height <= 0
  ) {
    return unverified('运行帧缺少有效源分辨率')
  }
  if (
    !frame.roi_px ||
    !Number.isFinite(frame.roi_px.width) ||
    frame.roi_px.width <= 0 ||
    !Number.isFinite(frame.roi_px.height) ||
    frame.roi_px.height <= 0
  ) {
    return unverified('运行帧缺少有效 roi_px 实测字段')
  }
  if (
    !frame.letterbox ||
    !Number.isFinite(frame.letterbox.input_width) ||
    frame.letterbox.input_width <= 0 ||
    !Number.isFinite(frame.letterbox.input_height) ||
    frame.letterbox.input_height <= 0 ||
    !Number.isFinite(frame.letterbox.scale) ||
    frame.letterbox.scale <= 0
  ) {
    return unverified('运行帧缺少有效 letterbox 张量字段')
  }

  // F07/G05: 严格核对视觉实例、信号代次、模型 ID、权重摘要、清单元数据摘要与加载张量尺寸，任何一项失配均显示待核验
  if (status?.vision) {
    const wantInst = (status.vision.vision_instance_id || '').trim()
    if (wantInst && (frame.vision_instance_id || '').trim() !== wantInst) {
      return unverified(
        `运行帧视觉实例 (${frame.vision_instance_id || '缺失'}) 与当前运行实例 (${wantInst}) 不一致（服务可能已重启），待下一帧核验`,
      )
    }
    if (
      typeof status.vision.signal_generation === 'number' &&
      status.vision.signal_generation > 0 &&
      frame.signal_generation !== status.vision.signal_generation
    ) {
      return unverified(
        `运行帧信号代次 (#${frame.signal_generation ?? 0}) 与当前实时信号代次 (#${status.vision.signal_generation}) 不一致，旧帧待核验`,
      )
    }
    if (!frame.model_id || !frame.model_id.trim() || status.vision.active_model_id !== frame.model_id) {
      return unverified(
        `运行帧模型 (${frame.model_id || '空'}) 与当前生效模型 (${status.vision.active_model_id}) 尚未对齐，待下一帧核验`,
      )
    }
    const wantSha = (status.vision.active_model_sha256 || '').trim().toLowerCase()
    if (wantSha && (frame.model_sha256 || '').trim().toLowerCase() !== wantSha) {
      return unverified('运行帧权重摘要与当前运行模型版本不一致，旧帧待核验')
    }
    const wantMsha = (status.vision.active_model_manifest_sha256 || '').trim().toLowerCase()
    if (wantMsha && (frame.model_manifest_sha256 || '').trim().toLowerCase() !== wantMsha) {
      return unverified('运行帧清单元数据摘要与当前运行模型不一致（同尺寸类别/色序可能已变更），待下一帧核验')
    }
    const visW = status.vision.model_input_width
    const visH = status.vision.model_input_height
    if (
      (typeof visW === 'number' && visW > 0 && frame.letterbox.input_width !== visW) ||
      (typeof visH === 'number' && visH > 0 && frame.letterbox.input_height !== visH)
    ) {
      return unverified(
        `运行帧张量 (${frame.letterbox.input_width}×${frame.letterbox.input_height}) 与当前加载模型输入 (${visW ?? '?'}×${visH ?? '?'}) 不一致，待下一帧核验`,
      )
    }
  }

  const roiPx: RoiRectPx = {
    x: frame.roi_px.x,
    y: frame.roi_px.y,
    width: frame.roi_px.width,
    height: frame.roi_px.height,
  }
  const tensorW = frame.letterbox.input_width
  const tensorH = frame.letterbox.input_height
  const scale = frame.letterbox.scale
  const padX = frame.letterbox.pad_x
  const padY = frame.letterbox.pad_y

  const exact1to1Hit =
    roiPx.width === tensorW &&
    roiPx.height === tensorH &&
    Math.abs(scale - 1) < 1e-3 &&
    padX === 0 &&
    padY === 0

  const effectiveDraft = draftRoi ? computeDraftRoiPreview(draftRoi, frame.source_width, frame.source_height) : null
  const draftDiffersFromEffective = Boolean(
    effectiveDraft &&
      (effectiveDraft.x !== roiPx.x ||
        effectiveDraft.y !== roiPx.y ||
        effectiveDraft.width !== roiPx.width ||
        effectiveDraft.height !== roiPx.height),
  )

  return {
    hasValidFrame: true,
    paused: false,
    reason: '',
    frameId: frame.frame_id,
    modelId: frame.model_id || null,
    sourceW: frame.source_width,
    sourceH: frame.source_height,
    roiPx,
    tensorW,
    tensorH,
    scale,
    padX,
    padY,
    exact1to1Hit,
    draftRoiPx: effectiveDraft,
    draftDiffersFromEffective,
  }
}

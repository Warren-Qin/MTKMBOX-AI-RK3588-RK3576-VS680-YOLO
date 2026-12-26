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

import assert from 'node:assert/strict'
import {
  applyRoiModePreset,
  computeDraftRoiPreview,
  computeEffectiveFrameMetrics,
  makeCenter50RectRoi,
  makeCenterPx320Roi,
  makeFullRoi,
} from '../web/src/utils/roi.ts'

// 1. T09: resetQuick (makeFullRoi) 后切换到 center_px，必须立即写入 pixel_width=320, pixel_height=320
{
  const afterReset = makeFullRoi()
  assert.equal(afterReset.mode, 'full')
  assert.equal(afterReset.pixel_width, undefined)
  assert.equal(afterReset.pixel_height, undefined)

  const switched = applyRoiModePreset(afterReset, 'center_px')
  assert.equal(switched.mode, 'center_px')
  assert.equal(switched.pixel_width, 320)
  assert.equal(switched.pixel_height, 320)
  assert.deepEqual(switched, makeCenterPx320Roi())
}

// 2. T09: 旧配置含 416x416 时切换到 320x320 预设，必须把残留 416 覆写为 320x320
{
  const stale416 = { mode: 'center_px', x: 0, y: 0, width: 1, height: 1, pixel_width: 416, pixel_height: 416 }
  const switched = applyRoiModePreset(stale416, 'center_px')
  assert.equal(switched.mode, 'center_px')
  assert.equal(switched.pixel_width, 320)
  assert.equal(switched.pixel_height, 320)

  const toRect = applyRoiModePreset(switched, 'rect')
  assert.deepEqual(toRect, makeCenter50RectRoi())
}

// 3. T09: 未保存草稿改成 320x320，而运行帧仍为 1920x1080 + 640x640 模型 -> 绝不误报 1:1 命中！
{
  const runningFrame = {
    frame_id: 42,
    signal_generation: 3,
    monotonic_ts_ns: 1000000,
    simulated: false,
    source_width: 1920,
    source_height: 1080,
    model_id: 'yolov8n_640_rknn',
    preprocess_path: 'rga_dmabuf',
    roi_px: { x: 0, y: 0, width: 1920, height: 1080 },
    letterbox: { input_width: 640, input_height: 640, scale: 0.333333, pad_x: 0, pad_y: 140 },
    boxes: [],
    timings_ms: { capture_wait_ms: 1, preprocess_ms: 1, infer_ms: 4, postprocess_ms: 1, board_total_ms: 6 },
  }
  const status = {
    vision: {
      running: true,
      signal_locked: true,
      active_model_id: 'yolov8n_640_rknn',
    },
  }
  const unsavedDraft320 = makeCenterPx320Roi()
  const m = computeEffectiveFrameMetrics(runningFrame, status, unsavedDraft320)
  assert.equal(m.hasValidFrame, true)
  assert.equal(m.exact1to1Hit, false)
  assert.deepEqual(m.roiPx, { x: 0, y: 0, width: 1920, height: 1080 })
  assert.equal(m.tensorW, 640)
  assert.equal(m.tensorH, 640)
  assert.equal(m.padX, 0)
  assert.equal(m.padY, 140)
  assert.deepEqual(m.draftRoiPx, { x: 800, y: 380, width: 320, height: 320 })
  assert.equal(m.draftDiffersFromEffective, true)
}

// 4. T09: 无有效运行帧 / 视觉未运行 / 未锁信号 / 帧模型与当前模型未对齐 -> 一律待核验 (exact1to1Hit === null)
{
  const draft320 = makeCenterPx320Roi()
  const mNull = computeEffectiveFrameMetrics(null, { vision: { running: true, signal_locked: true, active_model_id: 'm320' } }, draft320)
  assert.equal(mNull.hasValidFrame, false)
  assert.equal(mNull.exact1to1Hit, null)

  const mZeroId = computeEffectiveFrameMetrics(
    {
      frame_id: 0,
      source_width: 1920,
      source_height: 1080,
      model_id: 'm320',
      roi_px: { x: 800, y: 380, width: 320, height: 320 },
      letterbox: { input_width: 320, input_height: 320, scale: 1, pad_x: 0, pad_y: 0 },
    },
    { vision: { running: true, signal_locked: true, active_model_id: 'm320' } },
    draft320,
  )
  assert.equal(mZeroId.hasValidFrame, false)
  assert.equal(mZeroId.exact1to1Hit, null)

  const mStopped = computeEffectiveFrameMetrics(
    {
      frame_id: 99,
      source_width: 1920,
      source_height: 1080,
      model_id: 'm320',
      roi_px: { x: 800, y: 380, width: 320, height: 320 },
      letterbox: { input_width: 320, input_height: 320, scale: 1, pad_x: 0, pad_y: 0 },
    },
    { vision: { running: false, signal_locked: true, active_model_id: 'm320' } },
    draft320,
  )
  assert.equal(mStopped.hasValidFrame, false)
  assert.equal(mStopped.exact1to1Hit, null)

  const mModelDrift = computeEffectiveFrameMetrics(
    {
      frame_id: 99,
      source_width: 1920,
      source_height: 1080,
      model_id: 'old_640',
      roi_px: { x: 800, y: 380, width: 320, height: 320 },
      letterbox: { input_width: 320, input_height: 320, scale: 1, pad_x: 0, pad_y: 0 },
    },
    { vision: { running: true, signal_locked: true, active_model_id: 'new_320' } },
    draft320,
  )
  assert.equal(mModelDrift.hasValidFrame, false)
  assert.equal(mModelDrift.exact1to1Hit, null)
}

// 5. T09: 同帧真实 320x320 直裁 + 320x320 张量 + scale=1 + pad=0,0 才判定 exact1to1Hit === true
{
  const real320Frame = {
    frame_id: 108,
    signal_generation: 3,
    monotonic_ts_ns: 2000000,
    simulated: false,
    source_width: 1920,
    source_height: 1080,
    model_id: 'yolo26n_320_int8',
    preprocess_path: 'rga_dmabuf',
    roi_px: { x: 800, y: 380, width: 320, height: 320 },
    letterbox: { input_width: 320, input_height: 320, scale: 1.0, pad_x: 0, pad_y: 0 },
    boxes: [],
    timings_ms: { capture_wait_ms: 1, preprocess_ms: 0.5, infer_ms: 2.1, postprocess_ms: 0.4, board_total_ms: 3.0 },
  }
  const status = { vision: { running: true, signal_locked: true, active_model_id: 'yolo26n_320_int8' } }
  const mHit = computeEffectiveFrameMetrics(real320Frame, status, makeCenterPx320Roi())
  assert.equal(mHit.hasValidFrame, true)
  assert.equal(mHit.exact1to1Hit, true)
  assert.equal(mHit.draftDiffersFromEffective, false)

  // 同尺寸但存在缩放或 padding 时仍必须为 false
  const paddedFrame = { ...real320Frame, letterbox: { input_width: 320, input_height: 320, scale: 0.9, pad_x: 16, pad_y: 0 } }
  const mPad = computeEffectiveFrameMetrics(paddedFrame, status, makeCenterPx320Roi())
  assert.equal(mPad.hasValidFrame, true)
  assert.equal(mPad.exact1to1Hit, false)

  // 草稿预估边界计算校验
  const draft = computeDraftRoiPreview(makeCenterPx320Roi(), 1920, 1080)
  assert.deepEqual(draft, { x: 800, y: 380, width: 320, height: 320 })
}

console.log('[test_web_roi_t09] all assertions passed')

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
  adoptExternalCandidate,
  buildApplyEdidPayload,
  clearPinnedCandidate,
  createEmptyPageEdidState,
  pinCapturedCandidate,
  reconcilePolledEdidStatus,
} from '../web/src/utils/edid.ts'
import { applyModelSwitchSuccess } from '../web/src/utils/modelSwitch.ts'
import {
  adoptLatestNetworkTx,
  createEmptyPageNetworkState,
  pinAppliedNetworkTx,
  reconcileNetworkGuardPoll,
  resolveConfirmTxId,
} from '../web/src/utils/networkGuard.ts'
import { computeEffectiveFrameMetrics, makeCenterPx320Roi } from '../web/src/utils/roi.ts'

// =========================================================================
// F02: 区分本页面确认的候选与全局最新候选（多页面并发 + 3 轮硬件轮询不替换提交对象）
// =========================================================================
{
  const shaA = 'a'.repeat(64)
  const shaB = 'b'.repeat(64)
  const candA = {
    candidate_id: 'cand_a',
    sha256: shaA,
    source_sha256: shaA,
    connector: 'card0-HDMI-A-1',
    clone_mode: 'exact',
    byte_length: 256,
    byte_exact_match: true,
  }
  const candB = {
    candidate_id: 'cand_b',
    sha256: shaB,
    source_sha256: shaB,
    connector: 'card0-HDMI-A-1',
    clone_mode: 'exact',
    byte_length: 256,
    byte_exact_match: true,
  }

  // 页面甲采集 A，立即钉住 cand_a
  let pageA = createEmptyPageEdidState()
  pageA = pinCapturedCandidate(candA, {
    has_captured_source: true,
    has_cloned_edid: true,
    has_default_backup: true,
    applied_to_hdmirx: false,
    active_profile: 'exact_passthrough',
    active_blocks: 2,
    candidate: candA,
  })
  assert.equal(pageA.pinnedCandidate?.candidate_id, 'cand_a')
  assert.equal(pageA.externalCandidateChanged, false)

  // 页面乙采集 B，硬件页经历三轮轮询均返回全局最新 cand_b
  for (let round = 1; round <= 3; round += 1) {
    pageA = reconcilePolledEdidStatus(pageA, {
      has_captured_source: true,
      has_cloned_edid: true,
      has_default_backup: true,
      applied_to_hdmirx: false,
      active_profile: 'exact_passthrough',
      active_blocks: 2,
      candidate: candB,
    })
  }
  // 三轮轮询后页面甲点击写入，必须仍然提交 cand_a（绝不悄悄替换成 cand_b！），并明确标出外部候选变化
  assert.equal(pageA.externalCandidateChanged, true)
  assert.equal(pageA.latestGlobalCandidate?.candidate_id, 'cand_b')
  const applyPayload = buildApplyEdidPayload(pageA)
  assert.ok(applyPayload)
  assert.equal(applyPayload.candidate_id, 'cand_a')
  assert.equal(applyPayload.sha256, shaA)
  assert.equal(applyPayload.byte_length, 256)

  // 仅当用户显式选择采用外部候选后，才切换提交对象为 cand_b
  pageA = adoptExternalCandidate(pageA)
  assert.equal(pageA.externalCandidateChanged, false)
  assert.equal(buildApplyEdidPayload(pageA)?.candidate_id, 'cand_b')

  // 写入或恢复后清理本页钉住候选
  pageA = clearPinnedCandidate(null)
  assert.equal(buildApplyEdidPayload(pageA), null)
}

// =========================================================================
// F03: 网页切换模型成功后同步 cfg、撤销快照与生效版本，且不丢弃其他未保存编辑
// =========================================================================
{
  const shaA = '1'.repeat(64)
  const mshaA = '2'.repeat(64)
  const shaB = '3'.repeat(64)
  const mshaB = '4'.repeat(64)

  const baseCfg = {
    schema_version: '1.0',
    config_version: 5,
    vision: {
      autostart: true,
      device_discovery: 'by_capability',
      driver_match: 'rk_hdmirx',
      pixel_format_preference: ['NV12'],
      use_rga: true,
      use_dmabuf: true,
      buffer_count: 4,
    },
    detection: {
      enabled: true,
      active_model_id: '',
      active_model_sha256: '',
      active_model_manifest_sha256: '',
      confidence_threshold: 0.25,
      nms_iou_threshold: 0.45,
      max_detections: 50,
      roi: { mode: 'full', x: 0, y: 0, width: 1, height: 1 },
      enabled_class_ids: [0],
      active_preset: 'default',
      presets: [],
    },
    preview: {
      enabled: true,
      protocol: 'mjpeg',
      width: 640,
      height: 360,
      max_fps: 15,
      jpeg_quality: 75,
      idle_stop_when_no_viewer: true,
    },
    mtkmbox: {
      autostart: true,
      enabled: true,
      protocol: 'auto',
      port_path: '',
      baud_rate: 115200,
      poll_interval_ms: 50,
      debounce_ms: 15,
      triggers: [],
    },
    network: {
      interface: 'eth0',
      hostname: 'aiyolo',
      mode: 'dhcp',
      bind_control_port: 80,
      rollback_timeout_sec: 60,
    },
    system: {
      theme: 'dark',
      log_level: 'info',
      record_video: false,
      upload_cloud: false,
      edid_write_enabled: false,
      require_first_boot_edid: true,
    },
  }

  const initialSnapshot = JSON.stringify(baseCfg)
  // 用户在首次切换 A 之前就先在草稿中修改了阈值 0.58 和 320x320 预设（未保存）
  const draftBeforeSwitch = JSON.parse(initialSnapshot)
  draftBeforeSwitch.detection.confidence_threshold = 0.58
  draftBeforeSwitch.detection.roi = makeCenterPx320Roi()

  const afterFirstSwitch = applyModelSwitchSuccess(
    draftBeforeSwitch,
    initialSnapshot,
    {
      ok: true,
      active_model_id: 'demo320',
      active_model_sha256: shaA,
      active_model_manifest_sha256: mshaA,
      config_version: 6,
    },
    'demo320',
  )
  assert.equal(afterFirstSwitch.activeModelId, 'demo320')
  assert.equal(afterFirstSwitch.cfg?.detection.active_model_id, 'demo320')
  assert.equal(afterFirstSwitch.cfg?.detection.active_model_sha256, shaA)
  assert.equal(afterFirstSwitch.cfg?.detection.active_model_manifest_sha256, mshaA)
  assert.equal(afterFirstSwitch.cfg?.config_version, 6)
  // 未保存编辑必须保留
  assert.equal(afterFirstSwitch.cfg?.detection.confidence_threshold, 0.58)
  assert.equal(afterFirstSwitch.cfg?.detection.roi.mode, 'center_px')
  assert.equal(afterFirstSwitch.cfg?.detection.roi.pixel_width, 320)
  // 撤销快照也必须同步了新模型摘要，且保持原 0.25 阈值
  const parsedSnapA = JSON.parse(afterFirstSwitch.cfgSnapshot)
  assert.equal(parsedSnapA.detection.active_model_id, 'demo320')
  assert.equal(parsedSnapA.detection.active_model_sha256, shaA)
  assert.equal(parsedSnapA.detection.active_model_manifest_sha256, mshaA)
  assert.equal(parsedSnapA.detection.confidence_threshold, 0.25)

  // 同 ID 升级到 B：继续保留草稿中的 0.58 与 320x320，并把 cfg 与撤销快照同步到 B
  const afterUpgradeB = applyModelSwitchSuccess(
    afterFirstSwitch.cfg,
    afterFirstSwitch.cfgSnapshot,
    {
      ok: true,
      active_model_id: 'demo320',
      active_model_sha256: shaB,
      active_model_manifest_sha256: mshaB,
      config_version: 7,
    },
    'demo320',
  )
  assert.equal(afterUpgradeB.cfg?.detection.active_model_sha256, shaB)
  assert.equal(afterUpgradeB.cfg?.detection.active_model_manifest_sha256, mshaB)
  assert.equal(afterUpgradeB.cfg?.detection.confidence_threshold, 0.58)
  const parsedSnapB = JSON.parse(afterUpgradeB.cfgSnapshot)
  assert.equal(parsedSnapB.detection.active_model_sha256, shaB)
  assert.equal(parsedSnapB.detection.active_model_manifest_sha256, mshaB)
}

// =========================================================================
// F07: 信号代次漂移、同名张量 320->640、model_loaded=false、active_model_id="" 均不得沿用旧帧 1:1 直裁命中
// =========================================================================
{
  const stale320Frame = {
    frame_id: 205,
    signal_generation: 3,
    monotonic_ts_ns: 999000,
    simulated: false,
    source_width: 1920,
    source_height: 1080,
    model_id: 'demo320',
    preprocess_path: 'rga_dmabuf',
    roi_px: { x: 800, y: 380, width: 320, height: 320 },
    letterbox: { input_width: 320, input_height: 320, scale: 1.0, pad_x: 0, pad_y: 0 },
    boxes: [],
    timings_ms: { capture_wait_ms: 1, preprocess_ms: 0.4, infer_ms: 2.0, postprocess_ms: 0.3, board_total_ms: 3.7 },
  }
  const draft320 = makeCenterPx320Roi()

  // 1. 信号代次 3 vs 当前 4 -> 待核验
  const mGenMismatch = computeEffectiveFrameMetrics(
    stale320Frame,
    {
      vision: {
        running: true,
        signal_locked: true,
        signal_generation: 4,
        model_loaded: true,
        active_model_id: 'demo320',
        model_input_width: 320,
        model_input_height: 320,
      },
    },
    draft320,
  )
  assert.equal(mGenMismatch.hasValidFrame, false)
  assert.equal(mGenMismatch.exact1to1Hit, null)

  // 2. 同名模型实际输入张量由 320 变 640 -> 待核验
  const mTensorChanged = computeEffectiveFrameMetrics(
    stale320Frame,
    {
      vision: {
        running: true,
        signal_locked: true,
        signal_generation: 3,
        model_loaded: true,
        active_model_id: 'demo320',
        model_input_width: 640,
        model_input_height: 640,
      },
    },
    draft320,
  )
  assert.equal(mTensorChanged.hasValidFrame, false)
  assert.equal(mTensorChanged.exact1to1Hit, null)

  // 3. model_loaded === false -> 待核验
  const mUnloaded = computeEffectiveFrameMetrics(
    stale320Frame,
    {
      vision: {
        running: true,
        signal_locked: true,
        signal_generation: 3,
        model_loaded: false,
        active_model_id: 'demo320',
        model_input_width: 320,
        model_input_height: 320,
      },
    },
    draft320,
  )
  assert.equal(mUnloaded.hasValidFrame, false)
  assert.equal(mUnloaded.exact1to1Hit, null)

  // 4. active_model_id 为空 -> 待核验
  const mEmptyId = computeEffectiveFrameMetrics(
    stale320Frame,
    {
      vision: {
        running: true,
        signal_locked: true,
        signal_generation: 3,
        model_loaded: true,
        active_model_id: '',
        model_input_width: 320,
        model_input_height: 320,
      },
    },
    draft320,
  )
  assert.equal(mEmptyId.hasValidFrame, false)
  assert.equal(mEmptyId.exact1to1Hit, null)

  // 5. 模型切换/对账进行中 -> 待核验
  const mSwitching = computeEffectiveFrameMetrics(
    stale320Frame,
    {
      model_switch: { status: 'unconfirmed_reconciling' },
      vision: {
        running: true,
        signal_locked: true,
        signal_generation: 3,
        model_loaded: true,
        active_model_id: 'demo320',
        model_input_width: 320,
        model_input_height: 320,
      },
    },
    draft320,
  )
  assert.equal(mSwitching.hasValidFrame, false)
  assert.equal(mSwitching.exact1to1Hit, null)

  // 6. 全部一致的新帧 -> 正常点亮 1:1 命中
  const mFreshMatch = computeEffectiveFrameMetrics(
    { ...stale320Frame, signal_generation: 4 },
    {
      model_switch: { status: 'idle' },
      vision: {
        running: true,
        signal_locked: true,
        signal_generation: 4,
        model_loaded: true,
        active_model_id: 'demo320',
        model_input_width: 320,
        model_input_height: 320,
      },
    },
    draft320,
  )
  assert.equal(mFreshMatch.hasValidFrame, true)
  assert.equal(mFreshMatch.exact1to1Hit, true)
}

// =========================================================================
// F08: 网页只确认用户实际看到的那笔网络事务，轮询刷新到外部新事务时不静默替换按钮 tx_id
// =========================================================================
{
  let netState = createEmptyPageNetworkState()
  netState = pinAppliedNetworkTx({
    pending: true,
    tx_id: 'net-bootA1111-1',
    remaining_sec: 55,
    last_message: '变更 A (host-old)',
  })
  assert.equal(resolveConfirmTxId(netState), 'net-bootA1111-1')
  assert.equal(netState.externalTxChanged, false)

  // 服务重启或另一会话产生新事务 net-bootB2222-1 后，本页轮询收到新状态
  netState = reconcileNetworkGuardPoll(netState, {
    pending: true,
    tx_id: 'net-bootB2222-1',
    remaining_sec: 58,
    last_message: '变更 B (host-new)',
  })
  // 确认按钮必须仍提交用户刚才看到的 net-bootA1111-1（交由后端 409 拒绝），绝不静默确认 B！
  assert.equal(resolveConfirmTxId(netState), 'net-bootA1111-1')
  assert.equal(netState.externalTxChanged, true)

  // 显式点击「切换查看新事务」后，才切换至 net-bootB2222-1
  netState = adoptLatestNetworkTx(netState)
  assert.equal(resolveConfirmTxId(netState), 'net-bootB2222-1')
  assert.equal(netState.externalTxChanged, false)
}

console.log('[test_web_r4_f02_f03_f07_f08] all assertions passed')

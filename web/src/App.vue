<!--
SPDX-License-Identifier: CPAL-1.0
The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
“License”); you may not use this file except in compliance with the License. You may obtain a copy
of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
computer network and provide for limited attribution for the Original Developer. In addition,
Exhibit A has been modified to be consistent with Exhibit B.
Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
KIND, either express or implied. See the License for the specific language governing rights and
limitations under the License.
The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.
-->

<script setup lang="ts">
import { computed, watch, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from './api'
import {
  adoptExternalCandidate,
  candidateWriteWarning,
  factoryRestoreWarning,
  edidSource,
  edidBindingState,
  clearPinnedCandidate,
  createEmptyPageEdidState,
  pinCapturedCandidate,
  reconcilePolledEdidStatus,
  sameCandidateIdentity,
  type PageEdidCandidateState,
} from './utils/edid'
import { applyModelSwitchSuccess, resolveActiveModel } from './utils/modelSwitch'
import {
  adoptLatestNetworkTx,
  createEmptyPageNetworkState,
  pinAppliedNetworkTx,
  reconcileNetworkGuardPoll,
  resolveConfirmTxId,
  type PageNetworkConfirmState,
} from './utils/networkGuard'
import OfficialNotice from './components/OfficialNotice.vue'
import AppNavigation from './components/AppNavigation.vue'
import BrandMark from './components/BrandMark.vue'
import DetectionView from './components/DetectionView.vue'
import FeedbackView from './components/FeedbackView.vue'
import CircleTest from './components/CircleTest.vue'
import { circleMask } from './utils/circleRule'
import PluginView from './components/PluginView.vue'
import AutomationView from './components/AutomationView.vue'
import HardwareView from './components/HardwareView.vue'
import ModelsView from './components/ModelsView.vue'
import OverviewView from './components/OverviewView.vue'
import SystemView from './components/SystemView.vue'
import type {
  CalibrationUploadResult,
  ConvertJob,
  ConvertUploadParams,
  DebugCaptureStatus,
  DetectionFrame,
  EdidApplyRequest,
  EdidStatusPayload,
  FeedbackListPayload,
  FeedbackReport,
  FeedbackSubmitInput,
  HardwareDiagnostics,
  LogEntry,
  ModelItem,
  ModelRuntimeSnapshot,
  ModelSwitchTarget,
  NavTab,
  OtaState,
  RuntimeConfig,
  SelfCheckReport,
  StaticTestImageResult,
  StatusPayload,
  WifiNetwork,
  WifiStatus,
} from './types'

const tab = ref<NavTab>('overview')
const hardwarePage = ref<'mtkmbox' | 'hdmi' | 'curve'>('mtkmbox')
function navigate(id: NavTab, section: typeof hardwarePage.value = 'mtkmbox') {
  hardwarePage.value = section
  tab.value = id
}
watch(tab, () => window.scrollTo(0, 0), { flush: 'post' })
const theme = ref<'dark' | 'light'>('dark')
const authChecked = ref(false)
const authRequired = ref(false)
const protectWrites = ref(false)
const writeUnlocked = ref(false)
const showWriteAuthModal = ref(false)
const initialized = ref(false)
const physicalSetup = ref(false)
const pairing = ref(false)
const authBusy = ref(false)
const authed = ref(false)
const password = ref('')
const authError = ref('')

const status = ref<StatusPayload | null>(null)
const frame = ref<DetectionFrame | null>(null)
const cfg = ref<RuntimeConfig | null>(null)
const cfgSnapshot = ref('')
// Only committed rules should run, even when a draft save fails.
const enabledCircleMask = computed(() => {
  if (!cfgSnapshot.value) return 0
  const { mtkmbox } = JSON.parse(cfgSnapshot.value) as RuntimeConfig
  return mtkmbox?.enabled ? circleMask(mtkmbox.triggers ?? []) : 0
})
const models = ref<ModelItem[]>([])
const activeModelFromApi = ref<ModelItem | null>(null)
const runtimeModel = ref<ModelRuntimeSnapshot | null>(null)
const activeModelId = ref('')
const activeModelSha256 = ref('')
const activeModelManifestSha256 = ref('')
const convertJobs = ref<ConvertJob[]>([])
const convertRunning = ref(false)
const uploadingModel = ref(false)
const calUploading = ref(false)
const calResult = ref<CalibrationUploadResult | null>(null)
const testImgBusy = ref(false)
const testImgResult = ref<StaticTestImageResult | null>(null)
const selfCheck = ref<SelfCheckReport | null>(null)
const selfCheckBusy = ref(false)
const hardware = ref<HardwareDiagnostics | null>(null)
const edidStatus = ref<EdidStatusPayload | null>(null)
const pageEdidState = ref<PageEdidCandidateState>(createEmptyPageEdidState())
const pageNetState = ref<PageNetworkConfirmState>(createEmptyPageNetworkState())
const edidBusy = ref(false)
const logs = ref<LogEntry[]>([])
const otaState = ref<OtaState | null>(null)
const otaBusy = ref(false)
const wifiStatus = ref<WifiStatus | null>(null)
const wifiNetworks = ref<WifiNetwork[]>([])
const wifiBusy = ref(false)
const feedbackData = ref<FeedbackListPayload | null>(null)
const feedbackBusy = ref(false)
const debugCap = ref<DebugCaptureStatus | null>(null)
const debugCapBusy = ref(false)
const saving = ref(false)
const toast = ref<{ msg: string; err?: boolean } | null>(null)

let pollTimer: number | null = null
let sseSource: EventSource | null = null

const activeModel = computed(() =>
  resolveActiveModel(models.value, activeModelFromApi.value, {
    id: activeModelId.value,
    sha256: activeModelSha256.value,
    manifest_sha256: activeModelManifestSha256.value,
  }),
)

function applyModelsPayload(m: {
  models: ModelItem[]
  active_model?: ModelItem | null
  runtime_model?: ModelRuntimeSnapshot | null
  active_model_id: string
  active_model_sha256?: string
  active_model_manifest_sha256?: string
}) {
  models.value = m.models
  activeModelFromApi.value = m.active_model ?? null
  runtimeModel.value = m.runtime_model ?? null
  activeModelId.value = m.active_model_id
  activeModelSha256.value = m.active_model_sha256 || m.active_model?.sha256 || ''
  activeModelManifestSha256.value = m.active_model_manifest_sha256 || m.active_model?.manifest_sha256 || ''
}

function showToast(msg: string, err = false) {
  toast.value = { msg, err }
  window.setTimeout(() => {
    if (toast.value?.msg === msg) toast.value = null
  }, 3200)
}

function applyTheme(t: 'dark' | 'light') {
  theme.value = t
  document.documentElement.setAttribute('data-theme', t)
}

function toggleTheme() {
  applyTheme(theme.value === 'dark' ? 'light' : 'dark')
  try { localStorage.setItem('mtkmbox.appearance', theme.value) } catch { /* 临时会话 */ }
}

async function checkAuth() {
  try {
    const res = await api.authStatus()
    initialized.value = res.initialized
    physicalSetup.value = Boolean(res.physical_setup)
    authRequired.value = res.auth_required !== false
    protectWrites.value = Boolean(res.protect_writes)
    writeUnlocked.value = Boolean(res.authenticated)
    if (!authRequired.value) {
      await loadAll()
      authed.value = true
    } else if (res.initialized) {
      try {
        await loadAll()
        authed.value = true
        writeUnlocked.value = true
      } catch {
        authed.value = false
      }
    }
  } catch (e) {
    authError.value = e instanceof Error ? e.message : '无法连接管理服务'
  } finally {
    authChecked.value = true
  }
}

async function submitAuth() {
  if (authBusy.value) return
  authBusy.value = true
  authError.value = ''
  try {
    if (!initialized.value) {
      const ticket = physicalSetup.value ? (await api.beginPair()).ticket : undefined
      pairing.value = Boolean(ticket)
      await api.setupPassword(password.value, ticket)
      pairing.value = false
      initialized.value = true
    }
    await api.login(password.value)
    password.value = ''
    authed.value = true
    writeUnlocked.value = true
    showWriteAuthModal.value = false
    await loadAll()
    startPolling()
    showToast('管理员管理权限已解锁')
  } catch (e) {
    authError.value = e instanceof Error ? e.message : '鉴权失败'
  } finally {
    pairing.value = false
    authBusy.value = false
  }
}

async function loadAll() {
  const [st, c, m, jobsRes, hw, edidSt, lg, ota, wifi, fb, dcap] = await Promise.all([
    api.getStatus(),
    api.getConfig(),
    api.listModels(),
    api.listModelJobs(),
    api.getHardware(),
    api.getEdidStatus().catch(() => null),
    api.getLogs(),
    api.getOtaStatus(),
    api.getWifiStatus(),
    api.listFeedback(),
    api.getDebugCaptureStatus(),
  ])
  status.value = st
  if (!c.vision.inference_mode) c.vision.inference_mode = 'single_core'
  if (!c.vision.worker_threads) c.vision.worker_threads = 1
  if (!c.vision.npu_core_mask) c.vision.npu_core_mask = 'core0'
  if (!c.vision.out_of_order_policy) c.vision.out_of_order_policy = 'drop_stale'
  if (c.vision.native_int8_postprocess === undefined) c.vision.native_int8_postprocess = true
  if (c.vision.target_fps_limit === undefined) c.vision.target_fps_limit = 0
  if (c.detection.roi.pixel_width === undefined) c.detection.roi.pixel_width = 320
  if (c.detection.roi.pixel_height === undefined) c.detection.roi.pixel_height = 320
  if (!c.tracker) {
    c.tracker = {
      enabled: true,
      high_conf_threshold: 0.5,
      low_conf_threshold: 0.12,
      appearance_weight: 0.42,
      gmc_enabled: true,
      max_coast_frames: 18,
      coast_velocity_decay: 0.95,
      reacquire_iou_min: 0.15,
    }
  }
  if (!c.ota) {
    c.ota = {
      manifest_url: 'https://mtkmbox-mtbloody.github.io/aiyolo-ota/opi5plus/v2/stable/update-manifest.json',
      channel: 'stable',
      auto_check: false,
      allow_downgrade: false,
    }
  }
  cfg.value = c
  cfgSnapshot.value = JSON.stringify(c)
  applyModelsPayload(m)
  convertJobs.value = jobsRes.jobs
  convertRunning.value = jobsRes.running
  hardware.value = hw
  edidStatus.value = edidSt
  pageEdidState.value = reconcilePolledEdidStatus(pageEdidState.value, edidSt)
  pageNetState.value = reconcileNetworkGuardPoll(pageNetState.value, st.network_guard)
  logs.value = lg.entries
  otaState.value = ota
  wifiStatus.value = wifi
  feedbackData.value = fb
  debugCap.value = dcap
  let appearance = c.system.theme
  try {
    const saved = localStorage.getItem('mtkmbox.appearance')
    if (saved === 'dark' || saved === 'light') appearance = saved
  } catch { /* 使用设备主题 */ }
  if (appearance === 'dark' || appearance === 'light') applyTheme(appearance)
  frame.value = await api.getLatestFrame()
}

function startPolling() {
  stopPolling()
  try {
    sseSource = new EventSource('/api/v1/detections/stream', { withCredentials: true })
    sseSource.onmessage = (ev) => {
      try {
        frame.value = JSON.parse(ev.data) as DetectionFrame
      } catch {
        // ignore bad chunk
      }
    }
    sseSource.onerror = () => {
      sseSource?.close()
      sseSource = null
    }
  } catch {
    sseSource = null
  }
  let pollTicks = 0
  let lastEdidGate = ''
  let lastEdidRev = ''
  pollTimer = window.setInterval(async () => {
    if (!authed.value) return
    pollTicks += 1
    try {
      const nextSt = await api.getStatus().catch(error => {
        // 状态轮询失败时，不继续展示上次的环出成功状态。
        if (status.value?.vision) delete status.value.vision.hdmi_loopout
        throw error
      })
      status.value = nextSt
      pageNetState.value = reconcileNetworkGuardPoll(pageNetState.value, nextSt.network_guard)
      if (!sseSource) {
        frame.value = await api.getLatestFrame()
      }
      // E07/F02: 实时同步 EDID 硬件与绑定状态，但严禁静默覆盖本页钉住确认的候选提交对象
      const curGate = nextSt.vision.edid_gate_state || ''
      const curRev = nextSt.vision.edid_active_rev_id || ''
      const needEdidSync =
        !edidStatus.value ||
        !edidStatus.value.capture_allowed ||
        curGate !== lastEdidGate ||
        curRev !== lastEdidRev ||
        (tab.value === 'hardware' && pollTicks % 3 === 0)
      if (needEdidSync) {
        lastEdidGate = curGate
        lastEdidRev = curRev
        const freshEdid = await api.getEdidStatus().catch(() => edidStatus.value)
        edidStatus.value = freshEdid
        pageEdidState.value = reconcilePolledEdidStatus(pageEdidState.value, freshEdid)
      }
      if (convertRunning.value) {
        const wasRunning = convertRunning.value
        const jr = await api.listModelJobs()
        convertJobs.value = jr.jobs
        convertRunning.value = jr.running
        if (wasRunning && !jr.running) {
          const [m, lg] = await Promise.all([api.listModels(), api.getLogs()])
          applyModelsPayload(m)
          logs.value = lg.entries
          const latest = jr.jobs[0]
          if (latest?.status === 'succeeded') {
            showToast(`模型 ${latest.model_id} 转换完成并已入库`)
          } else if (latest?.status === 'failed') {
            showToast(`模型转换失败：${latest.message}`, true)
          }
        }
      }
      if (otaState.value?.running) {
        const nextOta = await api.getOtaStatus()
        otaState.value = nextOta
        if (!nextOta.running) {
          logs.value = (await api.getLogs()).entries
          if (nextOta.status === 'succeeded') {
            showToast(nextOta.message)
          } else if (nextOta.status === 'failed') {
            showToast(nextOta.message, true)
          }
        }
      }
      if (debugCap.value?.recording) {
        const nextCap = await api.getDebugCaptureStatus()
        debugCap.value = nextCap
        if (!nextCap.recording) {
          logs.value = (await api.getLogs()).entries
          const latest = nextCap.sessions[0]
          if (latest) {
            showToast(`异常抓拍完成：${latest.session_id}（保留 ${latest.keyframe_pairs_saved} 组双图，可下载 .zip）`)
          }
        }
      }
    } catch {
      // ignore transient poll error
    }
  }, 1000)
}

function stopPolling() {
  if (sseSource !== null) {
    sseSource.close()
    sseSource = null
  }
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

async function setHdmiLoopout(enabled: boolean) {
  if (!cfg.value || saving.value) return
  saving.value = true
  try {
    const saved = await api.setHdmiLoopout(enabled)
    if (!saved?.vision || (saved.vision.hdmi_loopout ?? false) !== enabled || !Number.isFinite(saved.config_version)) {
      throw new Error('未确认环出设置，请刷新后核对')
    }
    // 只接收本次写入的字段。等待响应期间可能继续编辑、撤销，或已收到更新的配置。
    const snapshot = cfgSnapshot.value ? JSON.parse(cfgSnapshot.value) as RuntimeConfig : saved
    if (!cfg.value || saved.config_version < Math.max(cfg.value.config_version, snapshot.config_version)) {
      showToast('配置版本已更新，请核对环出状态', true)
      return
    }
    for (const target of [cfg.value, snapshot]) {
      target.vision.hdmi_loopout = enabled
      target.config_version = saved.config_version
      target.updated_at = saved.updated_at
    }
    cfgSnapshot.value = JSON.stringify(snapshot)
    showToast(enabled ? '已保存环出设置，请查看输出状态' : '已关闭环出设置，请将主屏接回电脑')
  } catch (e) {
    const msg = e instanceof Error ? e.message : '环出设置保存失败'
    if (protectWrites.value && (msg.includes('unauthorized') || msg.includes('admin_setup_required'))) {
      showWriteAuthModal.value = true
    }
    showToast(msg, true)
  } finally {
    saving.value = false
  }
}

async function saveCfg(): Promise<boolean> {
  if (!cfg.value || saving.value) return false
  saving.value = true
  try {
    const saved = await api.saveConfig(cfg.value)
    cfg.value = saved
    cfgSnapshot.value = JSON.stringify(saved)
    showToast(`配置已原子保存 (v${saved.config_version})`)
    return true
  } catch (e) {
    const msg = e instanceof Error ? e.message : '保存失败'
    if (protectWrites.value && (msg.includes('unauthorized') || msg.includes('admin_setup_required'))) {
      showWriteAuthModal.value = true
    }
    showToast(msg, true)
    return false
  } finally {
    saving.value = false
  }
}

function undoCfg() {
  if (!cfgSnapshot.value) return
  cfg.value = JSON.parse(cfgSnapshot.value) as RuntimeConfig
  showToast('已恢复到上次保存的参数')
}

async function rollbackCfg() {
  try {
    const prev = await api.rollbackConfig()
    cfg.value = prev
    cfgSnapshot.value = JSON.stringify(prev)
    showToast(`已回滚至上一备份版本 (v${prev.config_version})`)
    const lg = await api.getLogs()
    logs.value = lg.entries
  } catch (e) {
    showToast(e instanceof Error ? e.message : '回滚失败', true)
  }
}

async function toggleVision() {
  if (!status.value) return
  try {
    await api.setVisionService(status.value.vision.running ? 'stop' : 'start')
    status.value = await api.getStatus()
    showToast(status.value.vision.running ? '视觉检测已启动' : '视觉检测已停止（独立鼠标不受影响）')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '操作失败', true)
  }
}

async function toggleMtkmbox() {
  if (!status.value) return
  try {
    const running = Boolean(status.value.mtkmbox?.running)
    await api.setMtkmboxService(running ? 'stop' : 'start')
    status.value = await api.getStatus()
    showToast(status.value.mtkmbox?.running ? 'CH343 串口监控已启动' : 'CH343 串口监控已停止')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '操作失败', true)
  }
}

async function simMtkmboxBtn(btn: 'left' | 'right' | 'middle' | 'side1' | 'side2', pressed: boolean) {
  try {
    const res = await api.simMtkmboxButton(btn, pressed)
    status.value = await api.getStatus()
    if (res.fired_events.length > 0) {
      cfg.value = await api.getConfig()
      logs.value = (await api.getLogs()).entries
      showToast(`已触发动作：${res.fired_events.map((e) => e.rule_name).join('、')}`)
    }
  } catch (e) {
    showToast(e instanceof Error ? e.message : '模拟按键失败', true)
  }
}

async function toggleSimHdmi() {
  if (!status.value) return
  try {
    const nextLocked = !status.value.vision.signal_locked
    await api.setSimHdmiLock(nextLocked)
    status.value = await api.getStatus()
    frame.value = await api.getLatestFrame()
    showToast(nextLocked ? '已模拟 HDMI 重连并恢复出帧' : '已模拟 HDMI 拔线（旧框已清空，独立鼠标不受影响）')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '操作失败', true)
  }
}

async function lockTrack(trackId: number) {
  try {
    const res = await api.lockTrack(trackId)
    showToast(res.locked_track_id > 0 ? `已锁定跟踪目标 #${res.locked_track_id}` : '已解除目标锁定')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '锁定操作失败', true)
  }
}

async function deleteModel(id: string) {
  try {
    await api.deleteModel(id)
    const m = await api.listModels()
    applyModelsPayload(m)
    showToast(`已移除模型清单：${id}`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '移除失败', true)
  }
}

async function refreshModelJobs() {
  try {
    const [jr, m] = await Promise.all([api.listModelJobs(), api.listModels()])
    convertJobs.value = jr.jobs
    convertRunning.value = jr.running
    applyModelsPayload(m)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '刷新转换任务失败', true)
  }
}

async function submitConvertUpload(params?: ConvertUploadParams) {
  uploadingModel.value = true
  try {
    const res = params ? await api.convertUploadModel(params) : await api.downloadOfficialYOLOv8n()
    convertJobs.value = [res.job, ...convertJobs.value.filter(job => job.job_id !== res.job.job_id)]
    convertRunning.value = true
    const jr = await api.listModelJobs()
    convertJobs.value = jr.jobs
    convertRunning.value = jr.running
    if (!jr.running) {
      const m = await api.listModels()
      applyModelsPayload(m)
    }
    const latest = jr.jobs.find(job => job.job_id === res.job.job_id)
    if (latest?.status === 'failed') showToast(latest.message, true)
    else showToast(params ? `已提交模型转换任务：${res.job.model_id}` : '已开始下载官方模型，可离开本页，转换期间请保持盒子通电')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '上传转换失败', true)
  } finally {
    uploadingModel.value = false
  }
}

async function uploadUsbReport(_jsonText: string) {
  showToast('已改用外接 mtkmbox CH343 串口，不再导入旧 OTG 对照报告')
}
void uploadUsbReport

async function importCfg(jsonText: string) {
  try {
    const parsed = JSON.parse(jsonText) as RuntimeConfig
    const saved = await api.saveConfig(parsed)
    cfg.value = saved
    cfgSnapshot.value = JSON.stringify(saved)
    showToast(`配置已导入并原子保存 (v${saved.config_version})`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '导入配置校验失败', true)
  }
}

async function applyNetwork() {
  try {
    // R09/F08: 若配置保存校验失败，严禁继续调用 /api/v1/network/apply 下发网卡变更；成功后立即钉住本页看到的 tx_id
    const ok = await saveCfg()
    if (!ok) return
    const g = await api.applyNetwork()
    if (status.value) status.value.network_guard = g
    pageNetState.value = pinAppliedNetworkTx(g)
    showToast(g.last_message)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '试应用失败', true)
  }
}

function adoptExternalNetworkTx() {
  pageNetState.value = adoptLatestNetworkTx(pageNetState.value)
  showToast(`已切换查看最新网络事务：${pageNetState.value.pinnedTxId || '--'}`)
}

async function confirmNetwork(explicitTxId?: string) {
  // F08: 仅确认用户实际看到并钉住的那笔事务，严禁静默改用轮询刷新后的外部新事务号
  const txId = (explicitTxId || resolveConfirmTxId(pageNetState.value)).trim()
  if (!txId) {
    showToast('缺少有效的网络事务编号 (tx_id)，请刷新状态后确认', true)
    return
  }
  try {
    const g = await api.confirmNetwork(txId)
    if (status.value) status.value.network_guard = g
    pageNetState.value = reconcileNetworkGuardPoll(createEmptyPageNetworkState(), g)
    showToast('已确认新网络配置生效并写入独立基线')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '确认失败', true)
  }
}

async function changePassword(oldPw: string, newPw: string) {
  try {
    await api.changePassword(oldPw, newPw)
    authed.value = false
    stopPolling()
    showToast('密码已更新，请使用新密码重新登录')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '改密失败', true)
  }
}

async function switchModel(target: ModelSwitchTarget | string) {
  const reqTarget: ModelSwitchTarget = typeof target === 'string' ? { model_id: target } : target
  try {
    const res = await api.switchModel(reqTarget)
    // F03/G01: 同步更新草稿 cfg、撤销快照 cfgSnapshot 与完整生效模型 3 元组版本字段，保留其他未保存编辑
    const synced = applyModelSwitchSuccess(cfg.value, cfgSnapshot.value, res, reqTarget.model_id)
    cfg.value = synced.cfg
    cfgSnapshot.value = synced.cfgSnapshot
    activeModelId.value = synced.activeModelId
    if (synced.activeModelSha256) activeModelSha256.value = synced.activeModelSha256
    if (synced.activeModelManifestSha256) activeModelManifestSha256.value = synced.activeModelManifestSha256
    const [m, st] = await Promise.all([api.listModels().catch(() => null), api.getStatus().catch(() => null)])
    if (m) {
      applyModelsPayload(m)
    }
    if (st) status.value = st
    showToast(`已切换当前模型：${synced.activeModelId}`)
  } catch (e) {
    // G01: 候选版本冲突 (409) 或切换失败时主动刷新模型库与状态，让用户看到最新候选版本
    const m = await api.listModels().catch(() => null)
    if (m) applyModelsPayload(m)
    showToast(e instanceof Error ? e.message : '切换失败，保留原模型', true)
  }
}

async function validateManifest(jsonText: string) {
  try {
    const parsed = JSON.parse(jsonText) as Record<string, unknown>
    await api.validateModel(parsed)
    const m = await api.listModels()
    applyModelsPayload(m)
    showToast('模型清单校验通过并已登记')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '清单校验失败', true)
  }
}

async function refreshHardware() {
  const [hw, est] = await Promise.all([api.getHardware(), api.getEdidStatus().catch(() => null)])
  hardware.value = hw
  edidStatus.value = est
  pageEdidState.value = reconcilePolledEdidStatus(pageEdidState.value, est)
  showToast('已刷新硬件诊断与 EDID 状态')
}

function adoptExternalEdidCandidate() {
  pageEdidState.value = adoptExternalCandidate(pageEdidState.value)
  const cid = pageEdidState.value.pinnedCandidate?.candidate_id || '--'
  showToast(`已显式切换本页写入候选为：${cid}`)
}

const edidBinding = computed(() => edidBindingState(edidStatus.value, status.value?.vision))
const autoEdidSource = computed(() => edidSource(edidStatus.value))
const edidWriteBusy = computed(() => edidBusy.value || edidStatus.value?.edid_busy ||
  edidStatus.value?.edid_subprocess_stuck || edidStatus.value?.edid_gate_state === 'subprocess_stuck_busy')

async function provisionFirstBootEdid(connector = '') {
  if (edidWriteBusy.value) return
  if (edidBinding.value.bound) {
    showToast(edidBinding.value.guidance, true)
    return
  }
  const { warning } = edidSource(edidStatus.value, connector)
  if (warning) {
    showToast(warning, true)
    return
  }
  edidBusy.value = true
  try {
    await api.provisionFirstBootEdid(connector)
    // T06: 严禁直接轻信接口返回文案，必须立即重新查询实测状态核对本次放行与回读一致后再提示解锁
    const [freshEdid, st, hw, lg] = await Promise.all([
      api.getEdidStatus().catch(() => null),
      api.getStatus(),
      api.getHardware(),
      api.getLogs(),
    ])
    if (freshEdid) {
      edidStatus.value = freshEdid
      pageEdidState.value = clearPinnedCandidate(freshEdid)
    }
    status.value = st
    hardware.value = hw
    logs.value = lg.entries
    if (
      freshEdid?.capture_allowed &&
      freshEdid?.edid_verified_this_boot &&
      freshEdid?.runtime_readback?.verified
    ) {
      showToast('已完成首次启动真实显示器 1:1 EDID 采集写入并通过驱动回读核验（HDMI IN 采集已解锁）')
    } else {
      showToast('已提交首次 EDID 绑定，但当前实时状态尚未确认驱动回读通过，请在硬件页核对', true)
    }
  } catch (e) {
    const freshEdid = await api.getEdidStatus().catch(() => edidStatus.value)
    edidStatus.value = freshEdid
    pageEdidState.value = reconcilePolledEdidStatus(pageEdidState.value, freshEdid)
    showToast(e instanceof Error ? e.message : '首次 EDID 采集写入失败（请先将显示器插入 HDMI OUT）', true)
  } finally {
    edidBusy.value = false
  }
}

async function captureEdid(mode: 'exact' | 'safe_clamp', profile: '1080p60' | '1080p120', blocks: 1 | 2, connector: string) {
  edidBusy.value = true
  try {
    const res = await api.captureEdid(mode, profile, blocks, connector)
    edidStatus.value = res.state
    pageEdidState.value = pinCapturedCandidate(res.candidate, res.state)
    logs.value = (await api.getLogs()).entries
    showToast(
      mode === 'exact'
        ? `已从 HDMI OUT 1:1 采集只读候选 ${pageEdidState.value.pinnedCandidate?.candidate_id || ''} 并锁定于本页（尚未写入 HDMI IN）`
        : `已采集并按兼容裁剪模式生成只读候选 EDID（${profile} / ${blocks * 128}B，已偏离 1:1）`,
    )
  } catch (e) {
    showToast(e instanceof Error ? e.message : '采集 EDID 失败', true)
  } finally {
    edidBusy.value = false
  }
}

async function applyEdid(payload: EdidApplyRequest) {
  if (edidWriteBusy.value) return
  const pinned = pageEdidState.value.pinnedCandidate
  const warning = candidateWriteWarning(edidStatus.value, pinned)
  if (warning) {
    showToast(warning, true)
    return
  }
  if (!payload?.candidate_id || !payload?.sha256 || !sameCandidateIdentity(pinned, payload) || payload.byte_length !== pinned?.byte_length) {
    showToast('请先在硬件页完成只读候选采集以获取候选编号与摘要，再执行写入', true)
    return
  }
  edidBusy.value = true
  try {
    await api.applyEdid(payload)
    const [freshEdid, st, hw, lg] = await Promise.all([
      api.getEdidStatus().catch(() => null),
      api.getStatus(),
      api.getHardware(),
      api.getLogs(),
    ])
    if (freshEdid) {
      edidStatus.value = freshEdid
      pageEdidState.value = clearPinnedCandidate(freshEdid)
    }
    status.value = st
    hardware.value = hw
    logs.value = lg.entries
    if (freshEdid?.runtime_readback?.verified && freshEdid?.edid_verified_this_boot) {
      showToast('已写入指定候选 EDID 至 HDMI IN 并通过驱动回读核验（请重新插拔源电脑 HDMI 线并在源端核对）')
    } else {
      showToast('已提交候选写入，但当前尚未确认实时回读状态，请刷新硬件页核对', true)
    }
  } catch (e) {
    const freshEdid = await api.getEdidStatus().catch(() => edidStatus.value)
    edidStatus.value = freshEdid
    pageEdidState.value = reconcilePolledEdidStatus(pageEdidState.value, freshEdid)
    showToast(e instanceof Error ? e.message : '写入 HDMI IN EDID 失败', true)
  } finally {
    edidBusy.value = false
  }
}

async function restoreEdid() {
  if (edidWriteBusy.value) return
  const warning = factoryRestoreWarning(edidStatus.value)
  if (warning) {
    showToast(warning, true)
    return
  }
  edidBusy.value = true
  try {
    const res = await api.restoreEdid()
    const [freshEdid, st, hw, lg] = await Promise.all([
      api.getEdidStatus().catch(() => res.state),
      api.getStatus(),
      api.getHardware(),
      api.getLogs(),
    ])
    edidStatus.value = freshEdid
    pageEdidState.value = clearPinnedCandidate(freshEdid)
    status.value = st
    hardware.value = hw
    logs.value = lg.entries
    showToast(res.message || '已恢复 HDMI IN 原厂默认 EDID 并暂停自动重绑')
  } catch (e) {
    const freshEdid = await api.getEdidStatus().catch(() => edidStatus.value)
    edidStatus.value = freshEdid
    pageEdidState.value = reconcilePolledEdidStatus(pageEdidState.value, freshEdid)
    showToast(e instanceof Error ? e.message : '恢复默认 EDID 失败', true)
  } finally {
    edidBusy.value = false
  }
}

async function refreshLogs() {
  const lg = await api.getLogs()
  logs.value = lg.entries
}

async function checkOtaUpdate() {
  otaBusy.value = true
  try {
    const res = await api.checkOta(cfg.value?.ota?.manifest_url)
    otaState.value = { ...res, pubkey_enabled: res.pubkey_enabled ?? otaState.value?.pubkey_enabled }
    logs.value = (await api.getLogs()).entries
    showToast(res.message)
  } catch (e) {
    if (otaState.value) otaState.value.plan = null
    showToast(e instanceof Error ? e.message : '检查更新失败', true)
  } finally {
    otaBusy.value = false
  }
}

async function applyOtaUpdate() {
  if (!window.confirm('安装已检查的版本？更新期间部分服务可能短暂停止，请保持供电。完成后请刷新页面。')) return
  otaBusy.value = true
  try {
    const res = await api.applyOta(cfg.value?.ota?.manifest_url)
    otaState.value = res
    showToast('已开始执行省流增量更新…')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '启动增量更新失败', true)
  } finally {
    otaBusy.value = false
  }
}

async function rollbackOtaUpdate(snapshot?: string) {
  if (!window.confirm('回滚到上一个应用版本？仅恢复程序文件，当前模型和设置将保留。请保持供电。')) return
  otaBusy.value = true
  try {
    const res = await api.rollbackOta(snapshot)
    otaState.value = res
    showToast('已开始回滚至上一版本快照…')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '版本回滚失败', true)
  } finally {
    otaBusy.value = false
  }
}

async function scanWifi() {
  wifiBusy.value = true
  try {
    const res = await api.scanWifi()
    wifiNetworks.value = res.networks
    wifiStatus.value = await api.getWifiStatus()
    showToast(`扫描完成，发现 ${res.networks.length} 个 Wi-Fi 热点`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '扫描 Wi-Fi 失败', true)
  } finally {
    wifiBusy.value = false
  }
}

async function connectWifi(ssid: string, password: string, hidden: boolean) {
  wifiBusy.value = true
  try {
    const res = await api.connectWifi(ssid, password, hidden)
    wifiStatus.value = await api.getWifiStatus()
    const scanRes = await api.scanWifi().catch(() => null)
    if (scanRes) wifiNetworks.value = scanRes.networks
    logs.value = (await api.getLogs()).entries
    showToast(res.message || `已连接 Wi-Fi「${res.ssid}」`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '连接 Wi-Fi 失败', true)
  } finally {
    wifiBusy.value = false
  }
}

async function forgetWifi(name: string) {
  wifiBusy.value = true
  try {
    await api.forgetWifi(name)
    wifiStatus.value = await api.getWifiStatus()
    logs.value = (await api.getLogs()).entries
    showToast(`已移除已保存 Wi-Fi：${name}`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '忘记 Wi-Fi 失败', true)
  } finally {
    wifiBusy.value = false
  }
}

async function copyText(text: string, successMsg?: string) {
  try {
    await navigator.clipboard.writeText(text)
    showToast(successMsg || '已复制到剪贴板')
  } catch {
    showToast('当前环境不支持自动复制，请展开文本手动复制', true)
  }
}

async function refreshFeedback() {
  const [fb, dcap] = await Promise.all([api.listFeedback(), api.getDebugCaptureStatus()])
  feedbackData.value = fb
  debugCap.value = dcap
}

async function startDebugCapture(mode: 'single' | 'window_10s') {
  debugCapBusy.value = true
  try {
    const res = await api.startDebugCapture(mode, 10)
    debugCap.value = res
    logs.value = (await api.getLogs()).entries
    if (mode === 'single') {
      showToast('单帧双图（原图 + 诊断叠加图）已抓拍并打包完成')
    } else {
      showToast('已开始 10 秒异常抓拍（自动筛选临界漏检与跟踪异常关键帧）')
    }
  } catch (e) {
    showToast(e instanceof Error ? e.message : '启动异常抓拍失败', true)
  } finally {
    debugCapBusy.value = false
  }
}

async function stopDebugCapture() {
  debugCapBusy.value = true
  try {
    debugCap.value = await api.stopDebugCapture()
    showToast('已请求提前结束抓拍，正在打包双图诊断包…')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '停止抓拍失败', true)
  } finally {
    debugCapBusy.value = false
  }
}

async function deleteDebugCapture(sessionId: string) {
  debugCapBusy.value = true
  try {
    await api.deleteDebugCapture(sessionId)
    debugCap.value = await api.getDebugCaptureStatus()
    showToast(`已清理诊断会话：${sessionId}`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '删除诊断会话失败', true)
  } finally {
    debugCapBusy.value = false
  }
}

async function submitFeedback(input: FeedbackSubmitInput, saved: (report: FeedbackReport) => void) {
  feedbackBusy.value = true
  try {
    const res = await api.submitFeedback(input)
    saved(res.report)
    if (feedbackData.value) {
      const fb = feedbackData.value
      fb.reports = [res.report, ...fb.reports].slice(0, 50)
      if (res.report.quarantined) fb.quarantined_count++
      else fb.inbox_count++
    }
    if (res.report.quarantined) {
      showToast(`工单 ${res.report.report_id} 检测到高危命令/注入特征，已自动去活并移入隔离区`, true)
    } else {
      showToast(`反馈工单 ${res.report.report_id} 已保存到本机，尚未发送`)
    }
  } catch (e) {
    showToast(e instanceof Error ? e.message : '提交反馈失败', true)
  } finally {
    feedbackBusy.value = false
  }
}

async function copyDiagSnapshot() {
  feedbackBusy.value = true
  try {
    const res = await api.getDiagnosticCopyBundle()
    await copyText(res.copyable_text, '已复制当前脱敏诊断参数与最近 20 条调试日志')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '获取诊断快照失败', true)
  } finally {
    feedbackBusy.value = false
  }
}

async function exportFeedbackAiSafe() {
  feedbackBusy.value = true
  try {
    const bundle = await api.exportFeedbackAiSafe()
    const blob = new Blob([JSON.stringify(bundle, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = 'mtkmbox-feedback-statistics.json'
    a.click()
    URL.revokeObjectURL(url)
    const excl = Number(bundle.excluded_quarantined_count ?? 0)
    showToast(`已导出 AI 安全隔离包（包含 ${bundle.included_count ?? 0} 条正常工单，自动剔除 ${excl} 条隔离工单）`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '导出失败', true)
  } finally {
    feedbackBusy.value = false
  }
}

async function uploadCalibrationZip(file: File, label: string) {
  calUploading.value = true
  try {
    const res = await api.uploadCalibrationZip(file, label)
    calResult.value = res
    showToast(`已安全解压 ${res.image_count} 张 INT8 校准图，点击「填入刚上传」即可使用`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '校准压缩包上传失败', true)
  } finally {
    calUploading.value = false
  }
}

async function runStaticTestImage(file: File) {
  testImgBusy.value = true
  try {
    testImgResult.value = await api.runStaticTestImage(file)
    showToast(`静态测试图核验完成：${testImgResult.value.image_width}×${testImgResult.value.image_height}`)
  } catch (e) {
    showToast(e instanceof Error ? e.message : '静态图测试失败', true)
  } finally {
    testImgBusy.value = false
  }
}

async function runSelfCheck() {
  selfCheckBusy.value = true
  try {
    selfCheck.value = await api.runSelfCheck()
    showToast('板端环境与核心服务一键自检已完成')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '一键自检失败', true)
  } finally {
    selfCheckBusy.value = false
  }
}

async function requestReboot() {
  try {
    const res = await api.requestReboot()
    showToast(res.message || '已触发安全软重启')
  } catch (e) {
    showToast(e instanceof Error ? e.message : '软重启请求失败', true)
  }
}

async function copyIp(ip: string) {
  try {
    await navigator.clipboard.writeText(ip)
    showToast(`已复制地址: ${ip}`)
  } catch {
    showToast('当前环境不支持自动复制', true)
  }
}

async function logout() {
  await api.logout().catch(() => undefined)
  writeUnlocked.value = false
  if (authRequired.value) {
    authed.value = false
    stopPolling()
  } else {
    showToast('已退出管理员修改会话（只读预览仍可用）')
  }
}

onMounted(async () => {
  try {
    const saved = localStorage.getItem('mtkmbox.appearance')
    if (saved === 'dark' || saved === 'light') applyTheme(saved)
  } catch { /* 浏览器未开放本地存储 */ }
  await checkAuth()
  if (authed.value) startPolling()
})

onBeforeUnmount(stopPolling)
</script>

<template>
  <div v-if="!authChecked" class="login-shell">
    <div class="card login-card">正在连接 MTKMBOX…</div>
  </div>

  <!-- 首次配对 / 管理员登录 -->
  <div v-else-if="!authed" class="login-shell">
    <form class="card login-card" @submit.prevent="submitAuth">
      <BrandMark />
      <a class="origin-credit" href="https://www.mtkmbox.com" target="_blank" rel="noopener noreferrer">© MT血手哥 · www.mtkmbox.com</a>
      <p class="usage-note">本系统是开放式边缘算力盒子系统。请勿用于任何违法违规行为或破坏性场景。请确保个人使用合法合规。</p>
      <h2 class="card-title" style="margin-bottom: 6px">
        {{ initialized ? '管理员登录' : '首次配对 · 设置管理员密码' }}
      </h2>
      <p style="margin: 0 0 14px; font-size: 12px; color: var(--text-muted)">
        登录后即可在局域网内查看画面、设置检测和管理设备。
      </p>
      <div class="field" style="margin-bottom: 12px">
        <label for="login-password"><span>{{ initialized ? '管理员密码' : '新密码（至少 8 位）' }}</span></label>
        <input id="login-password" type="password" v-model="password" :disabled="authBusy" minlength="8" required :autocomplete="initialized ? 'current-password' : 'new-password'" />
      </div>
      <p v-if="physicalSetup && !initialized" role="status" style="font-size: 14px; line-height: 1.7; margin-bottom:16px">
        {{ pairing ? '请先松开所有按键，再同时按住盒子上鼠标的左键和右键 2 秒。请在 25 秒内完成。' : '连接盒子和鼠标，设置管理密码。等本页提示后再按键确认。' }}
      </p>
      <div v-if="authError" style="color: var(--danger); font-size: 12px; margin-bottom: 10px">{{ authError }}</div>
      <button type="submit" :disabled="authBusy" class="btn primary" style="width: 100%; padding: 10px">
        {{ pairing ? '等待鼠标确认…' : initialized ? '登录控制台' : physicalSetup ? '开始配对' : '初始化并进入控制台' }}
      </button>
    </form>
  </div>

  <!-- 主界面 -->
  <div v-else class="app-shell">
    <main class="main-area">
      <AppNavigation :tab="tab" :status="status" :dark="theme === 'dark'" @navigate="navigate" @theme="toggleTheme">
        <OfficialNotice v-if="cfg && authRequired" :busy="!!(status?.network_guard?.pending || otaState?.running || otaBusy || showWriteAuthModal)" />
        <button v-if="protectWrites && !authRequired" class="btn" @click="writeUnlocked ? logout() : (showWriteAuthModal = true)">
          {{ writeUnlocked ? '锁定' : '解锁管理' }}
        </button>
      </AppNavigation>

      <div v-if="status?.simulated" class="sim-banner">
        {{ status.banner || '当前为开发机离线模拟模式，画面、框与指标均为模拟占位数据，非香橙派实板实测。' }}
      </div>

      <div
        v-if="
          edidBinding.overLimit || (cfg?.system?.require_first_boot_edid !== false &&
          ((status?.vision && status.vision.capture_allowed === false) ||
            (edidStatus && !edidStatus.capture_allowed && !edidStatus.edid_provisioned)))
        "
        class="sim-banner"
        style="border-color: var(--accent); background: var(--accent-dim); color: var(--text); display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap"
      >
        <span v-if="edidBinding.bound">
          <strong>{{ edidBinding.label || '已绑定显示器，等待本次核验' }}。</strong>{{ edidBinding.guidance }}
        </span>
        <span v-else>
          <strong v-if="edidBinding.label">{{ edidBinding.label }}。</strong>
          <strong v-else>
            {{
              (status?.vision.edid_gate_state || edidStatus?.edid_gate_state) === 'corrupt_binding'
                ? 'EDID 绑定状态损坏（已阻断采集并禁止自动换绑）：'
                : (status?.vision.edid_gate_state || edidStatus?.edid_gate_state) === 'legacy_migration_required'
                  ? '检测到旧版 EDID 痕迹（需人工核对后重新绑定）：'
                  : (status?.vision.edid_gate_state || edidStatus?.edid_gate_state) === 'restored_waiting_manual_rebind'
                    ? '已恢复原厂 EDID（自动重绑已暂停）：'
                    : (status?.vision.edid_gate_state || edidStatus?.edid_gate_state) === 'write_failed'
                      ? 'EDID 写入或驱动回读失败（采集已暂停）：'
                      : '首次连接显示器。'
            }}
          </strong>
          先断开 <strong>HDMI IN</strong>，只接一台显示器到 <strong>HDMI OUT</strong>。核验通过并放行采集后，再把电脑接到 IN。使用软件环出可保留 OUT 接线，使用复制显示则将主屏接回电脑。
          <strong v-if="autoEdidSource.warning">{{ autoEdidSource.warning }}</strong>
        </span>
        <div class="chips">
          <button v-if="!edidBinding.bound" class="btn primary" :disabled="edidWriteBusy || !!autoEdidSource.warning" @click="provisionFirstBootEdid('')">
            {{ edidBusy ? '采集中…' : '读取并写入显示器信息' }}
          </button>
          <button class="btn" @click="navigate('hardware','hdmi')">查看详情</button>
        </div>
      </div>

      <div v-if="status?.network_guard?.pending" class="sim-banner" style="border-color: var(--accent); background: var(--accent-dim); color: var(--accent); display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap">
        <span>
          网络配置待确认（本页锁定事务 {{ pageNetState.pinnedTxId || status.network_guard.tx_id || '--' }}）：
          {{ pageNetState.pinnedSummary || status.network_guard.last_message }}（剩余 {{ status.network_guard.remaining_sec }}s）
          <strong v-if="pageNetState.externalTxChanged" style="color: var(--danger); margin-left: 6px">
            [检测到外部新事务 {{ status.network_guard.tx_id }}，按钮仍锁定本页旧事务]
          </strong>
        </span>
        <div class="chips">
          <button v-if="pageNetState.externalTxChanged" class="btn" @click="adoptExternalNetworkTx">切换查看新事务</button>
          <button class="btn primary" @click="confirmNetwork(pageNetState.pinnedTxId)">立即确认生效</button>
        </div>
      </div>

      <div class="content" v-if="cfg">
        <OverviewView
          v-if="tab === 'overview'"
          :status="status"
          :frame="frame"
          :cfg="cfg"
          :saving="saving"
          :active-model="activeModel"
          @toggle-vision="toggleVision"
          @toggle-mtkmbox="toggleMtkmbox"
          @toggle-sim-hdmi="toggleSimHdmi"
          @sim-mtk-btn="simMtkmboxBtn"
          @save-cfg="saveCfg"
          @copy-ip="copyIp"
          @navigate="navigate"
        />
        <DetectionView
          v-else-if="tab === 'detection'"
          :cfg="cfg"
          :frame="frame"
          :status="status"
          :active-model="activeModel"
          :saving="saving"
          @save-cfg="saveCfg"
          @undo-cfg="undoCfg"
          @lock-track="lockTrack"
        />
        <ModelsView
          v-else-if="tab === 'models'"
          :models="models"
          :active-model-id="activeModelId"
          :active-model="activeModel"
          :active-model-sha256="activeModelSha256"
          :active-model-manifest-sha256="activeModelManifestSha256"
          :runtime-model="runtimeModel"
          :capabilities="status?.capabilities"
          :jobs="convertJobs"
          :convert-running="convertRunning"
          :uploading="uploadingModel"
          :cal-uploading="calUploading"
          :cal-result="calResult"
          :test-img-busy="testImgBusy"
          :test-img-result="testImgResult"
          :enabled-class-ids="cfg.detection.enabled_class_ids"
          @switch-model="switchModel"
          @delete-model="deleteModel"
          @validate-manifest="validateManifest"
          @update-enabled-classes="
            (ids) => {
              if (cfg) {
                cfg.detection.enabled_class_ids = ids
                void saveCfg()
              }
            }
          "
          @convert-upload="submitConvertUpload"
          @download-official="submitConvertUpload()"
          @upload-calibration="uploadCalibrationZip"
          @run-test-image="runStaticTestImage"
          @refresh-jobs="refreshModelJobs"
        />
        <PluginView v-else-if="tab === 'plugins'" @open-rules="tab = 'automation'" />
        <AutomationView @open-curve="navigate('hardware','curve')" v-else-if="tab === 'automation'" :status="status" :frame="frame" :cfg="cfg" />
        <HardwareView
          :initial-page="hardwarePage"
          v-else-if="tab === 'hardware'"
          :hardware="hardware"
          :edid-status="edidStatus"
          :page-edid-state="pageEdidState"
          :edid-busy="edidBusy"
          :status="status"
          :cfg="cfg"
          :saving="saving"
          @set-hdmi-loopout="setHdmiLoopout"
          @refresh="refreshHardware"
          @save-cfg="saveCfg"
          @sim-mtk-btn="simMtkmboxBtn"
          @provision-edid="provisionFirstBootEdid"
          @capture-edid="captureEdid"
          @apply-edid="applyEdid"
          @adopt-external-candidate="adoptExternalEdidCandidate"
          @restore-edid="restoreEdid"
        />
        <SystemView
          v-else-if="tab === 'system'"
          :cfg="cfg"
          :logs="logs"
          :saving="saving"
          :auth-required="authRequired"
          :ota-state="otaState"
          :ota-busy="otaBusy"
          :wifi-status="wifiStatus"
          :wifi-networks="wifiNetworks"
          :wifi-busy="wifiBusy"
          :net-guard="status?.network_guard"
          :page-net-state="pageNetState"
          :self-check="selfCheck"
          :self-check-busy="selfCheckBusy"
          @save-cfg="saveCfg"
          @import-cfg="importCfg"
          @rollback-cfg="rollbackCfg"
          @apply-network="applyNetwork"
          @confirm-network="confirmNetwork"
          @adopt-external-net-tx="adoptExternalNetworkTx"
          @change-password="changePassword"
          @refresh-logs="refreshLogs"
          @check-ota="checkOtaUpdate"
          @apply-ota="applyOtaUpdate"
          @rollback-ota="rollbackOtaUpdate"
          @scan-wifi="scanWifi"
          @connect-wifi="connectWifi"
          @forget-wifi="forgetWifi"
          @copy-url="copyIp"
          @run-selfcheck="runSelfCheck"
          @request-reboot="requestReboot"
          @logout="logout"
        />
        <FeedbackView
          v-else-if="tab === 'feedback'"
          :cfg="cfg"
          :capabilities="status?.capabilities"
          :feedback-data="feedbackData"
          :debug-cap="debugCap"
          :debug-cap-busy="debugCapBusy"
          :busy="feedbackBusy"
          :saving="saving"
          @submit-feedback="submitFeedback"
          @copy-diag-snapshot="copyDiagSnapshot"
          @export-ai-safe="exportFeedbackAiSafe"
          @copy-text="copyText"
          @save-cfg="saveCfg"
          @refresh="refreshFeedback"
          @start-capture="startDebugCapture"
          @stop-capture="stopDebugCapture"
          @delete-capture="deleteDebugCapture"
        />
      </div>
    </main>
    <CircleTest v-if="cfg && enabledCircleMask" :enabled-mask="enabledCircleMask" />

    <!-- R08: 只读直连下的写操作管理员解锁弹窗 -->
    <div
      v-if="showWriteAuthModal"
      style="position: fixed; inset: 0; background: rgba(0, 0, 0, 0.65); z-index: 90; display: flex; align-items: center; justify-content: center; padding: 16px"
      @click.self="showWriteAuthModal = false"
    >
      <form class="card login-card" @submit.prevent="submitAuth">
        <h2 class="card-title" style="margin-bottom: 6px">
          {{ initialized ? '解锁管理员修改权限' : '首次设置管理员密码（保护写操作）' }}
        </h2>
        <p style="margin: 0 0 14px; font-size: 12px; color: var(--text-muted)">
          局域网只读监控免密可用；修改配置、切换模型、改网、在线更新与重启需要管理员会话验证。
        </p>
        <div class="field" style="margin-bottom: 12px">
          <label><span>{{ initialized ? '管理员密码' : '新密码（至少 8 位）' }}</span></label>
          <input type="password" v-model="password" minlength="8" required autocomplete="current-password" />
        </div>
        <div v-if="authError" style="color: var(--danger); font-size: 12px; margin-bottom: 10px">{{ authError }}</div>
        <div style="display: flex; gap: 8px; justify-content: flex-end">
          <button type="button" class="btn" @click="showWriteAuthModal = false">取消</button>
          <button type="submit" class="btn primary">{{ initialized ? '验证并解锁' : '初始化并解锁' }}</button>
        </div>
      </form>
    </div>

    <div v-if="toast" class="toast" :class="{ err: toast.err }">{{ toast.msg }}</div>
  </div>
</template>

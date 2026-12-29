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

import type {
  CalibrationUploadResult,
  ConvertJob,
  ConvertUploadParams,
  DebugCaptureStatus,
  DetectionFrame,
  EdidApplyRequest,
  EdidCandidateSnapshot,
  EdidStatusPayload,
  FeedbackListPayload,
  FeedbackPreview,
  FeedbackReport,
  FeedbackSubmitInput,
  HardwareDiagnostics,
  LogEntry,
  ModelItem,
  ModelRuntimeSnapshot,
  ModelSwitchStatePayload,
  ModelSwitchTarget,
  OtaState,
  RuntimeConfig,
  SelfCheckReport,
  StaticTestImageResult,
  StatusPayload,
  WifiNetwork,
  WifiStatus,
  YoloArch,
} from './types'

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error((data as { error?: string }).error || `请求失败 (${res.status})`)
  }
  return data as T
}

export type ActionPair = {
  interval_ms: number; feedback_ms?: number
  reverse_x: boolean; reverse_y: boolean; idle: boolean; missed: boolean
}

export type DecisionInfo = {
  frame: number; image?: string; tolerance_px?: number; size: [number, number]; goal: [number, number]
  box: [number, number, number, number]; class_id: number; track_id: number; score: number
  infer_ms: number; timing?: { serial_ms: number; total_ms: number }
}
export type AutomationEvent = { at: string; name: string; message: string; decision?: DecisionInfo }

export type SSHStatus = {
  paired_sudo?: boolean
  enabled: boolean
  host_key: string
  fingerprint?: string
  pair?: string
  pending?: string
  remaining: number
}
export type SSHAction = 'begin' | 'approve' | 'disable' | 'cancel'

export const api = {
  ssh: (op?: SSHAction, pair?: string, fingerprint?: string) =>
    req<SSHStatus>('/api/v1/ssh', op
      ? { method: 'POST', body: JSON.stringify({ op, pair, fingerprint }) }
      : { cache: 'no-store' }),
  toggleDecisionDebug: (enabled: boolean) =>
    req<{ ok: boolean }>('/api/v1/automation', {
      method: 'POST', body: JSON.stringify({ op: enabled ? 'debug_on' : 'debug_off' }),
    }),
  automationEvents: (signal: AbortSignal) =>
    req<{
      mode: 'off' | 'dry' | 'live'
      events: AutomationEvent[]
      debug?: {
        enabled: boolean; total: number; samples: number; rate: number; peak: number
        serial_ms?: [number, number]; total_ms?: [number, number]
        interval_ms?: [number, number]; feedback_ms?: [number, number]
        interval_count?: number; feedback_count?: number; over_300?: number
        reversals?: number; reverse_x?: number; reverse_y?: number
        longest?: ActionPair; recent?: ActionPair[]
      }
    }>('/api/v1/automation?view=events', { signal, cache: 'no-store' }),
  authStatus: () =>
    req<{
      initialized: boolean
      physical_setup?: boolean
      auth_required?: boolean
      protect_writes?: boolean
      authenticated?: boolean
      simulated?: boolean
    }>('/api/v1/auth/status'),
  beginPair: () => req<{ ticket: string }>('/api/v1/auth/pair', { method: 'POST' }),
  setupPassword: (password: string, ticket?: string) =>
    req<{ ok: boolean }>('/api/v1/auth/setup', { method: 'POST', body: JSON.stringify({ password, ticket }) }),
  login: (password: string) =>
    req<{ token: string }>('/api/v1/auth/login', { method: 'POST', body: JSON.stringify({ password }) }),
  changePassword: (old_password: string, new_password: string) =>
    req<{ ok: boolean }>('/api/v1/auth/change-password', {
      method: 'POST',
      body: JSON.stringify({ old_password, new_password }),
    }),
  logout: () => req<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),
  getStatus: () => req<StatusPayload>('/api/v1/status'),
  getLatestFrame: () => req<DetectionFrame>('/api/v1/detections/latest'),
  getConfig: () => req<RuntimeConfig>('/api/v1/config'),
  saveConfig: (cfg: RuntimeConfig) =>
    req<RuntimeConfig>('/api/v1/config', { method: 'PUT', body: JSON.stringify(cfg) }),
  setHdmiLoopout: (enabled: boolean) =>
    req<RuntimeConfig>('/api/v1/hardware/hdmi/loopout', { method: 'PUT', body: JSON.stringify({ enabled }) }),
  rollbackConfig: () => req<RuntimeConfig>('/api/v1/config/rollback', { method: 'POST' }),
  setVisionService: (action: 'start' | 'stop' | 'restart') =>
    req<{ ok: boolean; vision_running: boolean }>('/api/v1/services/vision', {
      method: 'POST',
      body: JSON.stringify({ action }),
    }),
  setMtkmboxService: (action: 'start' | 'stop') =>
    req<{ ok: boolean; mtkmbox_running: boolean }>('/api/v1/services/mtkmbox', {
      method: 'POST',
      body: JSON.stringify({ action }),
    }),
  simMtkmboxButton: (button: 'left' | 'right' | 'middle' | 'side1' | 'side2', pressed: boolean) =>
    req<{
      ok: boolean
      fired_events: Array<{ rule_name: string; action: string; button: string; edge: string }>
      last_trigger: string
      detection_enabled: boolean
      preview_enabled: boolean
      active_preset: string
    }>('/api/v1/sim/mtkmbox-button', {
      method: 'POST',
      body: JSON.stringify({ button, pressed }),
    }),
  setMouseService: (action: 'start' | 'stop') =>
    req<{ ok: boolean; mouse_running: boolean }>('/api/v1/services/mouse', {
      method: 'POST',
      body: JSON.stringify({ action }),
    }),
  listModels: () =>
    req<{
      simulated?: boolean
      models: ModelItem[]
      active_model?: ModelItem | null
      runtime_model?: ModelRuntimeSnapshot | null
      active_model_id: string
      active_model_sha256?: string
      active_model_manifest_sha256?: string
      model_switch?: ModelSwitchStatePayload
    }>('/api/v1/models'),
  listModelJobs: () => req<{ simulated?: boolean; running: boolean; jobs: ConvertJob[] }>('/api/v1/models/jobs'),
  inspectModel: async (
    file: File,
    arch = 'yolov8',
  ): Promise<{
    ok: boolean
    format?: string
    classes: string[]
    num_classes: number
    source?: string
    input_size?: number | null
    output_layout?: string | null
    arch?: YoloArch
    precision?: 'int8' | 'fp16'
    note?: string
    error?: string
  }> => {
    const qs = new URLSearchParams({ filename: file.name, arch })
    const res = await fetch(`/api/v1/models/inspect?${qs.toString()}`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/octet-stream' },
      body: file,
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      throw new Error((data as { error?: string }).error || `模型类别识别失败 (${res.status})`)
    }
    return data as {
      ok: boolean
      format?: string
      classes: string[]
      num_classes: number
      source?: string
      input_size?: number | null
      output_layout?: string | null
      note?: string
    }
  },
  downloadOfficialYOLOv8n: () =>
    req<{ ok: boolean; job: ConvertJob }>('/api/v1/models/official-yolov8n', { method: 'POST' }),
  convertUploadModel: async (params: ConvertUploadParams): Promise<{ ok: boolean; simulated?: boolean; job: ConvertJob }> => {
    const qs = new URLSearchParams({
      filename: params.file.name,
      arch: params.arch,
      precision: params.precision,
      size: String(params.size),
      color_order: params.color_order,
      layout: params.layout,
      classes: params.classes,
      end2end: params.end2end ? '1' : '0',
    })
    if (params.id?.trim()) qs.set('id', params.id.trim())
    if (params.name?.trim()) qs.set('name', params.name.trim())
    if (params.calibration_dir?.trim()) qs.set('calibration_dir', params.calibration_dir.trim())
    if (params.calibration_label?.trim()) qs.set('calibration_label', params.calibration_label.trim())
    const res = await fetch(`/api/v1/models/convert-upload?${qs.toString()}`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/octet-stream' },
      body: params.file,
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      throw new Error((data as { error?: string }).error || `模型上传转换失败 (${res.status})`)
    }
    return data as { ok: boolean; simulated?: boolean; job: ConvertJob }
  },
  validateModel: (manifest: Record<string, unknown>) =>
    req<{ valid: boolean; errors: string[] }>('/api/v1/models/validate', {
      method: 'POST',
      body: JSON.stringify(manifest),
    }),
  switchModel: (target: string | ModelSwitchTarget) => {
    const body: ModelSwitchTarget = typeof target === 'string' ? { model_id: target } : target
    return req<{
      ok: boolean
      status?: string
      switch_op_id?: string
      active_model_id: string
      active_model_sha256?: string
      active_model_manifest_sha256?: string
      config_version?: number
      sha256?: string
    }>('/api/v1/models/switch', {
      method: 'POST',
      body: JSON.stringify(body),
    })
  },
  deleteModel: (model_id: string) =>
    req<{ ok: boolean }>('/api/v1/models/delete', {
      method: 'POST',
      body: JSON.stringify({ model_id }),
    }),
  applyNetwork: () =>
    req<{ pending: boolean; tx_id?: string; remaining_sec: number; last_message: string }>('/api/v1/network/apply', {
      method: 'POST',
    }),
  confirmNetwork: (tx_id: string) => {
    const cleanTx = (tx_id || '').trim()
    if (!cleanTx) {
      return Promise.reject(new Error('缺少有效的网络事务编号 tx_id，拒绝确认'))
    }
    return req<{ pending: boolean; remaining_sec: number; last_message: string }>('/api/v1/network/confirm', {
      method: 'POST',
      body: JSON.stringify({ tx_id: cleanTx }),
    })
  },
  getWifiStatus: () => req<WifiStatus>('/api/v1/network/wifi/status'),
  scanWifi: () => req<{ simulated?: boolean; wifi_iface: string; networks: WifiNetwork[] }>('/api/v1/network/wifi/scan', { method: 'POST' }),
  connectWifi: (ssid: string, password: string, hidden = false) =>
    req<{ ok: boolean; ssid: string; fixed_url: string; message: string }>('/api/v1/network/wifi/connect', {
      method: 'POST',
      body: JSON.stringify({ ssid, password, hidden }),
    }),
  forgetWifi: (name: string) =>
    req<{ ok: boolean; deleted: string }>('/api/v1/network/wifi/forget', {
      method: 'POST',
      body: JSON.stringify({ name }),
    }),
  uploadUsbReport: (report: Record<string, unknown>) =>
    req<{ ok: boolean }>('/api/v1/hardware/usb-report', { method: 'POST', body: JSON.stringify(report) }),
  setSimHdmiLock: (locked: boolean) =>
    req<{ ok: boolean; hdmi_locked: boolean; signal_generation: number }>('/api/v1/sim/hdmi-lock', {
      method: 'POST',
      body: JSON.stringify({ locked }),
    }),
  lockTrack: (track_id: number) =>
    req<{ ok: boolean; locked_track_id: number; lock_state: string }>('/api/v1/tracker/lock', {
      method: 'POST',
      body: JSON.stringify({ track_id }),
    }),
  getHardware: () => req<HardwareDiagnostics>('/api/v1/hardware/diagnostics'),
  getEdidStatus: () => req<EdidStatusPayload>('/api/v1/hardware/edid/status'),
  provisionFirstBootEdid: (connector = '') =>
    req<{ ok: boolean; gate_state?: string; readback_verified?: boolean; state: EdidStatusPayload }>('/api/v1/hardware/edid/provision', {
      method: 'POST',
      body: JSON.stringify(connector ? { connector } : {}),
    }),
  captureEdid: (mode: 'exact' | 'safe_clamp', profile: '1080p60' | '1080p120', blocks: 1 | 2, connector = '') =>
    req<{ ok: boolean; candidate_id?: string; candidate?: EdidCandidateSnapshot; state: EdidStatusPayload }>(
      '/api/v1/hardware/edid/capture',
      {
        method: 'POST',
        body: JSON.stringify(mode === 'exact' ? { mode, connector } : { mode, profile, blocks, connector }),
      },
    ),
  applyEdid: (payload: EdidApplyRequest) =>
    req<{ ok: boolean; state?: EdidStatusPayload }>('/api/v1/hardware/edid/apply', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  restoreEdid: () => req<{ ok: boolean; message?: string; state: EdidStatusPayload }>('/api/v1/hardware/edid/restore', { method: 'POST' }),
  getLogs: () => req<{ simulated?: boolean; entries: LogEntry[] }>('/api/v1/logs'),
  getOtaStatus: () => req<OtaState>('/api/v1/ota/status'),
  checkOta: (manifest_url?: string) =>
    req<OtaState>('/api/v1/ota/check', {
      method: 'POST',
      body: JSON.stringify({ manifest_url: manifest_url ?? '' }),
    }),
  applyOta: (manifest_url?: string) =>
    req<OtaState>('/api/v1/ota/apply', {
      method: 'POST',
      body: JSON.stringify({ manifest_url: manifest_url ?? '' }),
    }),
  rollbackOta: (snapshot?: string) =>
    req<OtaState>('/api/v1/ota/rollback', {
      method: 'POST',
      body: JSON.stringify({ snapshot: snapshot ?? '' }),
    }),
  listFeedback: () => req<FeedbackListPayload>('/api/v1/feedback'),
  submitFeedback: (input: FeedbackSubmitInput) =>
    req<{ ok: boolean; simulated?: boolean; report: FeedbackReport }>('/api/v1/feedback', {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  previewFeedback: (report_id: string, diagnostics: boolean) =>
    req<FeedbackPreview>('/api/v1/feedback/email-preview', {
      method: 'POST', body: JSON.stringify({ report_id, diagnostics }),
    }),
  exportFeedbackAiSafe: () => req<Record<string, unknown>>('/api/v1/feedback/export-ai-safe'),
  getDiagnosticCopyBundle: () =>
    req<{ simulated?: boolean; diagnostics: Record<string, unknown>; recent_logs: LogEntry[]; copyable_text: string }>(
      '/api/v1/feedback/diagnostic-bundle',
    ),
  getDebugCaptureStatus: () => req<DebugCaptureStatus>('/api/v1/debug-capture/status'),
  startDebugCapture: (mode: 'single' | 'window_10s', duration_sec = 10) =>
    req<DebugCaptureStatus & { ok: boolean }>('/api/v1/debug-capture/start', {
      method: 'POST',
      body: JSON.stringify({ mode, duration_sec }),
    }),
  stopDebugCapture: () => req<DebugCaptureStatus>('/api/v1/debug-capture/stop', { method: 'POST' }),
  deleteDebugCapture: (session_id: string) =>
    req<{ ok: boolean }>('/api/v1/debug-capture/delete', {
      method: 'POST',
      body: JSON.stringify({ session_id }),
    }),
  uploadCalibrationZip: async (file: File, label?: string): Promise<CalibrationUploadResult> => {
    const qs = new URLSearchParams()
    if (label?.trim()) qs.set('label', label.trim())
    const res = await fetch(`/api/v1/models/calibration-upload?${qs.toString()}`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/zip' },
      body: file,
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      throw new Error((data as { error?: string }).error || `校准图压缩包上传失败 (${res.status})`)
    }
    return data as CalibrationUploadResult
  },
  runStaticTestImage: async (file: File): Promise<StaticTestImageResult> => {
    const res = await fetch('/api/v1/models/test-image', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': file.type || 'application/octet-stream' },
      body: file,
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      throw new Error((data as { error?: string }).error || `静态图测试失败 (${res.status})`)
    }
    return data as StaticTestImageResult
  },
  runSelfCheck: () => req<SelfCheckReport>('/api/v1/system/selfcheck'),
  requestReboot: () =>
    req<{ ok: boolean; simulated?: boolean; message: string }>('/api/v1/system/power', {
      method: 'POST',
      body: JSON.stringify({ action: 'reboot', confirm: 'REBOOT' }),
    }),
}

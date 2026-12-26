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
import { computed, ref, watch } from 'vue'
import { api } from '../api'
import { buildFeedbackMail, type FeedbackMailInput, categoryLabels, severityLabels, FEEDBACK_EMAIL } from '../utils/feedbackMail'
import type {
  FeedbackReport,
  BoardCapabilities,
  DebugCaptureSessionSummary,
  DebugCaptureStatus,
  FeedbackCategory,
  FeedbackListPayload,
  FeedbackSeverity,
  FeedbackSubmitInput,
  RuntimeConfig,
} from '../types'

const props = defineProps<{
  cfg: RuntimeConfig
  capabilities?: BoardCapabilities
  feedbackData: FeedbackListPayload | null
  debugCap: DebugCaptureStatus | null
  debugCapBusy: boolean
  busy: boolean
  saving: boolean
}>()

const emit = defineEmits<{
  (e: 'submit-feedback', input: FeedbackSubmitInput, saved: (report: FeedbackReport) => void): void
  (e: 'copy-diag-snapshot'): void
  (e: 'export-ai-safe'): void
  (e: 'copy-text', text: string, label?: string): void
  (e: 'save-cfg'): void
  (e: 'refresh'): void
  (e: 'start-capture', mode: 'single' | 'window_10s'): void
  (e: 'stop-capture'): void
  (e: 'delete-capture', sessionId: string): void
}>()

const selectedSessionId = ref('')
const imageLayer = ref<'overlay' | 'raw'>('overlay')

const activeSession = computed<DebugCaptureSessionSummary | null>(() => {
  const list = props.debugCap?.sessions ?? []
  if (!list.length) return null
  return list.find((s) => s.session_id === selectedSessionId.value) ?? list[0]
})

watch(
  () => props.debugCap?.sessions,
  (list) => {
    if (list?.length && !list.some((s) => s.session_id === selectedSessionId.value)) {
      selectedSessionId.value = list[0].session_id
    }
  },
  { immediate: true },
)

function fmtBytes(n: number | undefined): string {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

function frameImgUrl(sessionId: string, filename: string): string {
  return `/api/v1/debug-capture/frame?session_id=${encodeURIComponent(sessionId)}&file=${encodeURIComponent(filename)}`
}

function downloadZipUrl(sessionId: string): string {
  return `/api/v1/debug-capture/download?session_id=${encodeURIComponent(sessionId)}`
}

function fillTicketFromSession(sess: DebugCaptureSessionSummary) {
  category.value =
    (sess.anomaly_counts.TRACK_COASTING || 0) + (sess.anomaly_counts.TRACK_ID_SWITCH_SUSPECT || 0) > 0
      ? 'tracking'
      : 'yolo_model'
  title.value = `异常抓拍 ${sess.session_id}：${sess.anomaly_counts.NEAR_MISS_BELOW_CONF ? '临界漏检' : '识别/跟踪异常'}`
  actual.value = `${sess.root_cause_hints[0] || '已附带异常抓拍双图会话统计。'}（关联会话：${sess.session_id}，分析 ${sess.frames_analyzed} 帧，双图 ${sess.keyframe_pairs_saved} 组）`.slice(
    0,
    400,
  )
}

const category = ref<FeedbackCategory>('yolo_model')
const severity = ref<FeedbackSeverity>('medium')
const title = ref('')
const actual = ref('')
const steps = ref('')
const expected = ref('')
const contact = ref('')
const includeDiagnostics = ref(props.cfg.feedback?.include_diagnostics_default === true)
const includeLogs = ref(props.cfg.feedback?.include_logs_default === true)

const mailAvailable = computed(() => props.feedbackData?.email_preview === true)
const legacyForwarding = computed(() => !mailAvailable.value && !!props.cfg.feedback?.endpoint_url?.trim())
const cannotSave = computed(() => legacyForwarding.value || props.busy || title.value.trim().length < 2 || actual.value.trim().length < 2)

const formMail = computed<FeedbackMailInput>(() => ({
  category: category.value,
  severity: severity.value,
  title: title.value,
  actual: actual.value,
  steps: steps.value,
  expected: expected.value,
}))
const hasDescription = computed(() => [title, actual, steps, expected].some(field => field.value.trim()))
const directMail = computed(() => hasDescription.value ? buildFeedbackMail(formMail.value) : undefined)

function saveLocal() {
  if (cannotSave.value) return
  emit('submit-feedback', {
    category: category.value,
    severity: severity.value,
    title: title.value.trim(),
    actual: actual.value.trim(),
    steps: steps.value.trim(),
    expected: expected.value.trim(),
    contact: contact.value.trim(),
    include_diagnostics: includeDiagnostics.value,
    include_logs: includeLogs.value,
  }, () => {
    title.value = actual.value = steps.value = expected.value = contact.value = ''
  })
}

const modal = ref<HTMLDialogElement>()
const shareDiagnostics = ref(false)
const current = ref<FeedbackReport>()
const preview = ref<FeedbackMailInput>()
const reviewError = ref('')
const loading = ref(false)
const draft = computed(() => preview.value && buildFeedbackMail(preview.value))
const mailText = ref<HTMLTextAreaElement>()
const copyHint = ref('')
let sequence = 0

function previewForm() {
  if (!hasDescription.value) return
  sequence++
  current.value = undefined
  shareDiagnostics.value = false
  loading.value = false
  copyHint.value = reviewError.value = ''
  preview.value = formMail.value
  modal.value?.showModal()
}

function openPreview(report: FeedbackReport) {
  if (!mailAvailable.value || report.quarantined) return
  current.value = report
  shareDiagnostics.value = false
  modal.value?.showModal()
  void refreshPreview()
}

async function refreshPreview() {
  const id = current.value?.report_id
  if (!id) return
  const request = ++sequence
  preview.value = undefined
  copyHint.value = ''
  loading.value = true
  reviewError.value = ''
  try {
    const p = await api.previewFeedback(id, shareDiagnostics.value)
    if (request !== sequence) return
    if (p.report_id !== id || !/^fb-[0-9a-f]{12}$/.test(id)) throw new Error('工单编号不匹配，请重新预览。')
    if (!shareDiagnostics.value) delete p.diagnostics
    preview.value = p
  } catch (e) {
    if (request === sequence) reviewError.value = (e as Error).message
  } finally {
    if (request === sequence) loading.value = false
  }
}

async function copyBody() {
  const field = mailText.value
  if (!field || !draft.value) return
  const request = sequence
  try {
    await navigator.clipboard.writeText(draft.value.body)
  } catch {
    if (request !== sequence) return
    field.focus()
    field.select()
    let copied = false
    try { copied = document.execCommand('copy') } catch { /* 已选中，可手动复制 */ }
    if (!copied) {
      copyHint.value = '正文已选中，请手动复制。'
      return
    }
  }
  if (request === sequence) copyHint.value = '正文已复制，可粘贴到邮件中。'
}

const sections = ['反馈工单', '调试日志', '异常抓拍']
const section = ref(0)
const ticket = ref<HTMLElement>()
</script>

<template>
  <div class="tabs" role="group" aria-label="切换内容">
    <button v-for="(label,i) in sections" :key="label" class="tab-btn" :class="{active: section === i}" :aria-pressed="section === i" @click="section=i">{{label}}</button>
  </div>
  <!-- 安全隔离与调试日志快捷工具条 -->
  <section v-show="section === 0" class="card">
    <div class="card-head">
      <h2 class="card-title">{{ FEEDBACK_EMAIL }}</h2>
      <a class="btn primary mail-link" :href="directMail?.href ?? ('mailto:' + FEEDBACK_EMAIL)" rel="noreferrer">{{ directMail ? '带入问题写邮件' : '直接写邮件' }}</a>
    </div>
    <p class="hint">可以直接写邮件，也可以先填下方表单。问题描述会按原文带入邮件，不会自动脱敏。发送前请检查隐私信息。</p>
    <p v-if="directMail?.longBody" class="hint">正文较长，请核对是否完整。如有缺失，请在预览中复制全文。</p>
    <details><summary>本地诊断与统计</summary>
    <p class="hint">供 AI 分析的统计仅含编号、分类、严重程度及可用的连接状态，不含客户原文和日志。</p>
    <div class="chips">
      <button class="btn" :disabled="busy" @click="emit('copy-diag-snapshot')">
        复制诊断与日志
      </button>
      <button class="btn" :disabled="busy" @click="emit('export-ai-safe')">
        导出 AI 统计
      </button>
    </div>
    </details>
  </section>

  <!-- 调试日志级别设置 + 脱敏诊断快照预览 -->
  <section v-show="section === 1" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">调试日志与脱敏诊断</h2>
      </div>
      <div class="chips">
        <select
          v-model="cfg.system.log_level"
          style="padding: 6px 10px; border-radius: 8px; border: 1px solid var(--border); background: var(--card-2)"
          @change="emit('save-cfg')"
        >
          <option value="debug">调试模式 (debug · 详细日志)</option>
          <option value="info">标准模式 (info · 推荐)</option>
          <option value="warn">仅告警 (warn)</option>
          <option value="error">仅错误 (error)</option>
        </select>
        <button class="btn" :disabled="saving" @click="emit('refresh')">刷新快照</button>
      </div>
    </div>

    <div class="ctrl-grid" v-if="feedbackData?.diagnostics_preview">
      <div class="stat-box">
        <div class="stat-label">当前模型与架构</div>
        <div class="stat-val" style="font-size: 13px">
          {{ feedbackData.diagnostics_preview.active_model_id || '--' }}
        </div>
        <div class="stat-sub">
          {{ String(feedbackData.diagnostics_preview.active_model_arch || '--').toUpperCase() }} ·
          {{ feedbackData.diagnostics_preview.model_input || '--' }}
        </div>
      </div>
      <div class="stat-box">
        <div class="stat-label">量化 / 输出布局 / 解码器</div>
        <div class="stat-val" style="font-size: 12px">{{ feedbackData.diagnostics_preview.model_layout || '--' }}</div>
        <div class="stat-sub">
          {{ feedbackData.diagnostics_preview.model_quant || '--' }} · {{ feedbackData.diagnostics_preview.model_decoder || '--' }}
        </div>
      </div>
      <div class="stat-box">
        <div class="stat-label">阈值与 ROI（识别不良重点核查）</div>
        <div class="stat-val" style="font-size: 13px">
          conf {{ feedbackData.diagnostics_preview.confidence_threshold }} · iou {{ feedbackData.diagnostics_preview.nms_iou_threshold }}
        </div>
        <div class="stat-sub">{{ feedbackData.diagnostics_preview.roi_summary || '--' }}</div>
      </div>
      <div class="stat-box">
        <div class="stat-label">HDMI / 串口 / 调试日志</div>
        <div class="stat-val" style="font-size: 12px">{{ feedbackData.diagnostics_preview.hdmi_timing || '--' }}</div>
        <div class="stat-sub">
          串口 {{ feedbackData.diagnostics_preview.mtkmbox_protocol || '--' }} · 已缓存 {{ feedbackData.recent_logs_count }} 条脱敏日志
        </div>
      </div>
    </div>
  </section>

  <!-- 异常抓拍诊断会话（原图 + 诊断叠加图，自动归因漏检与跟踪跑偏） -->
  <section v-if="section === 2" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">异常抓拍 · 最多 16 组关键帧</h2>
      </div>
      <div class="chips">
        <span v-if="capabilities && !capabilities.debug_capture" class="chip warn">板端暂未接入新建抓拍</span>
        <button
          class="btn"
          :disabled="debugCapBusy || Boolean(debugCap?.recording) || Boolean(capabilities && !capabilities.debug_capture)"
          @click="emit('start-capture', 'single')"
        >
          单帧双图瞬抓
        </button>
        <button
          v-if="!debugCap?.recording"
          class="btn primary"
          :disabled="debugCapBusy || Boolean(capabilities && !capabilities.debug_capture)"
          @click="emit('start-capture', 'window_10s')"
        >
          开始 10 秒异常抓拍
        </button>
        <button
          v-else
          class="btn danger"
          :disabled="debugCapBusy"
          @click="emit('stop-capture')"
        >
          提前结束并打包 ({{ debugCap.elapsed_sec.toFixed(1) }}s / {{ debugCap.duration_sec }}s)
        </button>
      </div>
    </div>

    <div
      v-if="capabilities && !capabilities.debug_capture"
      style="margin-bottom: 12px; padding: 8px 10px; border-radius: 8px; font-size: 12px; color: var(--warn); background: rgba(245, 158, 11, 0.12)"
    >
      {{ capabilities.debug_capture_reason || '板端双图抓拍编码落盘通道尚未接入，下方仅可浏览和下载已落盘的历史诊断会话。' }}
    </div>

    <!-- 抓拍进行中实时进度条 -->
    <div
      v-if="debugCap?.recording"
      style="margin-bottom: 12px; padding: 10px 12px; border-radius: 10px; border: 1px solid var(--accent); background: var(--accent-dim)"
    >
      <div style="display: flex; justify-content: space-between; font-size: 12px; margin-bottom: 6px">
        <strong>正在实时抓拍并分析漏检 / 跟踪跑偏异常… 请立即复现问题画面</strong>
        <span style="font-family: var(--mono)">
          已分析 {{ debugCap.frames_analyzed }} 帧 · 双图 {{ debugCap.keyframes_saved }}/{{ debugCap.max_keyframes }} 组
        </span>
      </div>
      <div style="height: 6px; background: var(--border); border-radius: 999px; overflow: hidden">
        <div
          :style="{
            width: `${Math.min(100, (debugCap.elapsed_sec / Math.max(1, debugCap.duration_sec)) * 100)}%`,
            height: '100%',
            background: 'var(--accent)',
            transition: 'width 0.25s ease',
          }"
        />
      </div>
    </div>

    <!-- 已保存会话切换条（滚动保留最近 3 次） -->
    <div v-if="debugCap?.sessions?.length" style="display: flex; flex-direction: column; gap: 12px">
      <div style="display: flex; gap: 8px; flex-wrap: wrap; align-items: center">
        <button
          v-for="s in debugCap.sessions"
          :key="s.session_id"
          type="button"
          class="btn"
          :class="{ primary: activeSession?.session_id === s.session_id }"
          style="font-size: 12px; padding: 5px 10px"
          @click="selectedSessionId = s.session_id"
        >
          {{ s.session_id }} · {{ s.mode === 'single' ? '单帧' : `${s.duration_sec}s` }} · {{ s.keyframe_pairs_saved }} 组双图
        </button>
      </div>

      <div v-if="activeSession" style="display: flex; flex-direction: column; gap: 12px">
        <!-- 7 类异常统计摘要 -->
        <div class="ctrl-grid">
          <div class="stat-box">
            <div class="stat-label">分析帧数 / 双图关键帧</div>
            <div class="stat-val">{{ activeSession.frames_analyzed }} 帧 / {{ activeSession.keyframe_pairs_saved }} 组</div>
            <div class="stat-sub">压缩包 {{ fmtBytes(activeSession.zip_size_bytes) }}（≤ 2 MB 上限）</div>
          </div>
          <div class="stat-box">
            <div class="stat-label">临界阈值漏检 (0.10~conf)</div>
            <div class="stat-val" :style="{ color: activeSession.anomaly_counts.NEAR_MISS_BELOW_CONF ? 'var(--accent-warm)' : 'var(--text)' }">
              {{ activeSession.anomaly_counts.NEAR_MISS_BELOW_CONF ?? 0 }} 帧
            </div>
            <div class="stat-sub">叠加图中灰框标出 NEAR_MISS</div>
          </div>
          <div class="stat-box">
            <div class="stat-label">突降 0 框 / ROI 边缘截断</div>
            <div class="stat-val">
              {{ activeSession.anomaly_counts.SUDDEN_DROP_TO_ZERO ?? 0 }} / {{ activeSession.anomaly_counts.ROI_EDGE_CLIP ?? 0 }}
            </div>
            <div class="stat-sub">排查模糊 / 色序 / ROI 过窄</div>
          </div>
          <div class="stat-box">
            <div class="stat-label">外推 / 丢失 / 疑似串 ID</div>
            <div class="stat-val">
              {{ activeSession.anomaly_counts.TRACK_COASTING ?? 0 }} / {{ activeSession.anomaly_counts.TRACK_LOST ?? 0 }} / {{ activeSession.anomaly_counts.TRACK_ID_SWITCH_SUSPECT ?? 0 }}
            </div>
            <div class="stat-sub">延迟尖峰 {{ activeSession.anomaly_counts.INFER_LATENCY_SPIKE ?? 0 }} · HDMI {{ activeSession.anomaly_counts.HDMI_GEN_CHANGE ?? 0 }}</div>
          </div>
        </div>

        <!-- 自动归因排查建议 -->
        <div class="stat-box" style="background: var(--card-2)">
          <div class="stat-label" style="margin-bottom: 4px">自动归因统计建议（基于本次抓拍实测计数）</div>
          <ul style="margin: 0; padding-left: 18px; font-size: 12px; color: var(--text)">
            <li v-for="(hint, idx) in activeSession.root_cause_hints" :key="idx" style="margin-bottom: 3px">{{ hint }}</li>
          </ul>
        </div>

        <!-- 操作条 -->
        <div style="display: flex; gap: 8px; flex-wrap: wrap; align-items: center; justify-content: space-between">
          <div class="chips">
            <a class="btn primary" :href="downloadZipUrl(activeSession.session_id)" download>
              下载完整双图诊断包 (.zip · {{ fmtBytes(activeSession.zip_size_bytes) }})
            </a>
            <button
              v-if="activeSession.copyable_summary"
              type="button"
              class="btn"
              @click="emit('copy-text', activeSession.copyable_summary!, `已复制会话 ${activeSession.session_id} 的 AI 安全统计摘要`)"
            >
              复制 AI 安全统计摘要（无图防视觉注入）
            </button>
            <button type="button" class="btn" @click="fillTicketFromSession(activeSession); section = 0; $nextTick(() => ticket?.scrollIntoView())">
              填入反馈工单
            </button>
            <button type="button" class="btn danger" @click="emit('delete-capture', activeSession.session_id)">
              删除会话
            </button>
          </div>
          <div class="chips">
            <button
              type="button"
              class="btn"
              :class="{ primary: imageLayer === 'overlay' }"
              style="padding: 4px 10px; font-size: 11px"
              @click="imageLayer = 'overlay'"
            >
              查看诊断叠加图（含灰框）
            </button>
            <button
              type="button"
              class="btn"
              :class="{ primary: imageLayer === 'raw' }"
              style="padding: 4px 10px; font-size: 11px"
              @click="imageLayer = 'raw'"
            >
              查看干净原图（供电脑复现）
            </button>
          </div>
        </div>

        <!-- 关键帧双图画廊 -->
        <div style="display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 10px">
          <div
            v-for="kf in activeSession.keyframes.slice(0, 8)"
            :key="kf.index"
            style="border: 1px solid var(--border); border-radius: 8px; overflow: hidden; background: var(--card-2)"
          >
            <img
              :src="frameImgUrl(activeSession.session_id, imageLayer === 'overlay' ? kf.overlay_file : kf.raw_file)"
              :alt="`${imageLayer} frame ${kf.frame_id}`"
              style="width: 100%; aspect-ratio: 16 / 9; object-fit: cover; display: block; background: #090a0c"
            />
            <div style="padding: 6px 8px; font-size: 11px; display: flex; flex-direction: column; gap: 3px">
              <div style="display: flex; justify-content: space-between; font-family: var(--mono)">
                <strong>#{{ kf.index }} · F{{ kf.frame_id }}</strong>
                <span style="color: var(--text-muted)">{{ kf.elapsed_sec }}s · 框{{ kf.box_count }}/临{{ kf.near_miss_count }}</span>
              </div>
              <div style="display: flex; gap: 4px; flex-wrap: wrap">
                <span v-if="!kf.events.length" class="chip" style="padding: 0 5px; font-size: 10px">常规采样</span>
                <span v-for="ev in kf.events" :key="ev" class="chip warn" style="padding: 0 5px; font-size: 10px">{{ ev }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div v-else style="font-size: 12px; color: var(--text-muted)">
      尚未执行抓拍。遇到「模型漏检 / 误检 / 跟踪跑偏」时，点击右上角 <strong>单帧双图瞬抓</strong> 或 <strong>开始 10 秒异常抓拍</strong>，盒子会自动保存干净原图与含临界低分框的诊断叠加图并统计可能原因，支持本地零源站流量下载 <code>.zip</code> 发给技术支持。
    </div>
  </section>

  <!-- 客户问题反馈提交表单 -->
  <section ref="ticket" v-show="section === 0" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">填写问题（可选）</h2>
      </div>
    </div>

    <form @submit.prevent="previewForm" style="display: flex; flex-direction: column; gap: 12px">
      <fieldset :disabled="busy" class="ticket-fields">
      <div class="form-grid">
        <div class="field">
          <label><span>问题分类</span></label>
          <select v-model="category">
            <option v-for="(label, key) in categoryLabels" :key="key" :value="key">{{ label }}</option>
          </select>
        </div>
        <div class="field">
          <label><span>严重程度</span></label>
          <select v-model="severity">
            <option v-for="(label, key) in severityLabels" :key="key" :value="key">{{ label }}</option>
          </select>
        </div>
        <div class="field">
          <label><span>问题标题</span><span>{{ title.length }}/80</span></label>
          <input
            type="text"
            v-model="title"
            maxlength="80"
            placeholder="例如：导入自定义 YOLOv8n 模型后暗光场景漏检严重"
          />
        </div>
        <div class="field">
          <label><span>实际问题现象</span><span>{{ actual.length }}/400</span></label>
          <textarea
            v-model="actual"
            rows="3"
            maxlength="400"
            placeholder="请描述具体表现，如目标框抖动、漏检类别、延迟变高或串口按键未触发"
          />
        </div>
        <div class="field">
          <label><span>复现步骤（可选，≤600 字）</span><span>{{ steps.length }}/600</span></label>
          <textarea
            v-model="steps"
            rows="3"
            maxlength="600"
            placeholder="例如：1. 上传模型选择 RGB FP16；2. 开启中心 ROI；3. 快速晃动目标时丢失锁定"
          />
        </div>
      </div>

      <div class="field">
        <label><span>期望效果（可选，≤300 字）</span></label>
        <input type="text" v-model="expected" maxlength="300" placeholder="例如：希望快速移动时不跳 ID 且能稳定检出小目标" />
      </div>

      <p class="hint">邮件草稿只在浏览器中生成，包含分类、严重程度和你填写的问题原文。不会自动保存工单或发送邮件。</p>
      <div class="chips">
        <button type="submit" class="btn primary" :disabled="!hasDescription">预览邮件</button>
      </div>
      <details class="local-ticket">
        <summary>另存为本机工单</summary>
        <p class="hint">本机保存会做脱敏和安全检查。标题和实际现象各至少 2 个字，5 分钟内最多保存 5 条。</p>
        <div class="field">
          <label><span>联系方式（选填，仅保存在本机）</span></label>
          <input type="text" v-model="contact" maxlength="64" placeholder="此字段不会附在邮件中" />
        </div>
      <div style="display: flex; gap: 16px; flex-wrap: wrap; font-size: 12px">
        <label style="display: inline-flex; align-items: center; gap: 6px; cursor: pointer">
          <input type="checkbox" v-model="includeDiagnostics" />
          本机工单保留诊断快照
        </label>
        <label style="display: inline-flex; align-items: center; gap: 6px; cursor: pointer">
          <input type="checkbox" v-model="includeLogs" />
          本机工单保留最近 20 条脱敏日志
        </label>
      </div>

        <p v-if="legacyForwarding" class="hint" role="alert">旧版设备配置了外部反馈地址，已暂停保存。请直接使用邮箱联系。</p>
        <button type="button" class="btn" :disabled="cannotSave" @click="saveLocal">仅保存到本机</button>
      </details>
      </fieldset>
    </form>
  </section>

  <!-- 历史工单列表与安全隔离状态 -->
  <section v-show="section === 0" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">历史工单</h2>
      </div>
      <div class="chips">
        <span class="chip ok">正常收件箱：{{ feedbackData?.inbox_count ?? 0 }}</span>
        <span class="chip" :class="(feedbackData?.quarantined_count ?? 0) > 0 ? 'danger' : ''">
          已隔离拦截：{{ feedbackData?.quarantined_count ?? 0 }}
        </span>
      </div>
    </div>

    <div v-if="!feedbackData?.reports?.length" style="font-size: 12px; color: var(--text-muted)">
      暂无工单。保存后可在此查看检查结果。
    </div>

    <div v-else style="display: flex; flex-direction: column; gap: 10px">
      <div
        v-for="r in feedbackData.reports"
        :key="r.report_id"
        style="border: 1px solid var(--border); border-radius: 10px; padding: 12px; background: var(--card-2)"
        :style="r.quarantined ? { borderColor: 'var(--danger)' } : undefined"
      >
        <div style="display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap">
          <div>
            <strong style="font-size: 14px">{{ r.untrusted_user_fields.title }}</strong>
            <span style="font-family: var(--mono); font-size: 11px; color: var(--text-muted); margin-left: 8px">
              {{ r.report_id }} · {{ r.created_at }}
            </span>
          </div>
          <div class="chips">
            <span class="chip">{{ categoryLabels[r.category] || r.category }}</span>
            <span v-if="r.quarantined" class="chip danger">
              已隔离去活 ({{ r.risk_flags.join(', ') }})
            </span>
            <button v-else-if="mailAvailable" type="button" class="btn" @click="openPreview(r)">预览历史工单邮件</button>
            <button
              v-if="!r.quarantined && r.copyable_text"
              type="button"
              class="btn"
              style="padding: 3px 9px; font-size: 11px"
              @click="emit('copy-text', r.copyable_text, `已复制工单 ${r.report_id} 完整排查文本`)"
            >
              复制本机详情
            </button>
          </div>
        </div>

        <div style="margin-top: 6px; font-size: 12px; color: var(--text)">
          {{ r.untrusted_user_fields.actual }}
        </div>

        <details v-if="!r.quarantined && r.copyable_text" style="margin-top: 8px">
          <summary style="font-size: 11px; color: var(--text-muted); cursor: pointer">
            查看本机工单详情
          </summary>
          <pre
            style="
              margin: 6px 0 0;
              padding: 8px;
              border-radius: 6px;
              background: var(--card);
              border: 1px solid var(--border);
              font-size: 11px;
              max-height: 220px;
              overflow: auto;
              white-space: pre-wrap;
            "
          >{{ r.copyable_text }}</pre>
        </details>
      </div>
    </div>
  </section>
  <dialog ref="modal" class="feedback-review" aria-labelledby="review-title" @close="sequence++; preview = undefined; current = undefined">
    <h2 id="review-title">预览邮件</h2>
    <p>收件人 <strong>{{ FEEDBACK_EMAIL }}</strong></p>
    <p class="hint">{{ current ? '历史工单使用本机已保存的内容。' : '问题描述将按原文带入邮件，请检查隐私信息。' }}不会自动附加日志或截图。</p>
    <label v-if="current?.diagnostics"><input type="checkbox" v-model="shareDiagnostics" :disabled="loading" @change="refreshPreview"> 附带 HDMI 锁定状态和串口速率</label>
    <p v-if="loading">正在检查内容…</p>
    <template v-if="draft">
      <p class="mail-subject">{{ draft.subject }}</p>
      <textarea ref="mailText" :value="draft.body" readonly aria-label="邮件正文" rows="9" />
      <p class="hint">{{ draft.longBody ? '正文较长，部分邮件应用可能截断内容。请核对全文，必要时复制正文粘贴。' : '打开邮件应用后请核对正文，再点击发送。未能带入时可复制正文。' }}</p>
      <p v-if="copyHint" role="status">{{ copyHint }}</p>
    </template>
    <p v-if="reviewError" role="alert">{{reviewError}}</p>
    <footer class="chips">
      <button class="btn" type="button" autofocus @click="modal?.close()">关闭</button>
      <button v-if="draft" class="btn" type="button" @click="copyBody">复制正文</button>
      <a v-if="draft" class="btn primary" :href="draft.href" rel="noreferrer">打开邮件应用</a>
    </footer>
  </dialog>
</template>

<style scoped>
.ticket-fields { display:flex; flex-direction:column; gap:12px; min-width:0; padding:0; margin:0; border:0 }
.local-ticket[open] { display:grid; gap:12px }
.feedback-review { width:min(92vw,490px); max-height:88dvh; padding:22px; border:none; border-radius:20px; color:var(--text); background:var(--card); overflow-wrap:anywhere }
.feedback-review::backdrop { background:#0008 }
.feedback-review h2 { margin-bottom:12px; font-size:20px }
.feedback-review .mail-subject { font-weight:600; margin:16px 0 8px }
.feedback-review textarea { width:100%; box-sizing:border-box; line-height:1.5; resize:vertical }
.mail-link, .feedback-review a { text-decoration:none }
.feedback-review .hint { margin:10px 0 }
.feedback-review footer { margin-top:16px; justify-content:flex-end }
.feedback-review [role=alert] { color:var(--danger); margin-top:12px }
</style>

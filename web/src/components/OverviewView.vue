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
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { DetectionFrame, ModelItem, MouseButtonName, NavTab, RuntimeConfig, StatusPayload } from '../types'
import UiIcon from './UiIcon.vue'
import OverviewMotion from './OverviewMotion.vue'
import ExecutionLog from './ExecutionLog.vue'
import PreviewCanvas from './PreviewCanvas.vue'

const props = defineProps<{
  status: StatusPayload | null
  frame: DetectionFrame | null
  cfg: RuntimeConfig
  saving: boolean
  activeModel?: ModelItem | null
}>()

const emit = defineEmits<{
  (e: 'toggle-vision'): void
  (e: 'toggle-mtkmbox'): void
  (e: 'toggle-sim-hdmi'): void
  (e: 'sim-mtk-btn', btn: 'left' | 'right' | 'middle' | 'side1' | 'side2', pressed: boolean): void
  (e: 'save-cfg'): void
  (e: 'copy-ip', ip: string): void
  (e: 'navigate', page: NavTab, section?: 'hdmi'): void
}>()

const useMjpeg = ref(true)

// 将当前画面检测出的目标按 class_id 去重汇总，编号与模型类别表 1:1 对应，点击即可一键绑定/解绑只识别该目标类别
const detectedClassSummary = computed(() => {
  const boxes = props.frame?.boxes ?? []
  const best = new Map<number, { class_id: number; class_name: string; score: number }>()
  for (const b of boxes) {
    const prev = best.get(b.class_id)
    if (!prev || b.score > prev.score) {
      best.set(b.class_id, {
        class_id: b.class_id,
        class_name: b.class_name || props.activeModel?.classes?.[b.class_id] || `class_${b.class_id}`,
        score: b.score,
      })
    }
  }
  return Array.from(best.values()).sort((a, b) => b.score - a.score)
})

function classNameById(cid: number): string {
  return props.activeModel?.classes?.[cid] || detectedClassSummary.value.find((x) => x.class_id === cid)?.class_name || `class_${cid}`
}

function toggleBindClass(cid: number) {
  const cur = props.cfg.detection.enabled_class_ids ?? []
  if (cur.length === 1 && cur[0] === cid) {
    props.cfg.detection.enabled_class_ids = []
  } else {
    props.cfg.detection.enabled_class_ids = [cid]
  }
  emit('save-cfg')
}

function clearBoundClasses() {
  props.cfg.detection.enabled_class_ids = []
  emit('save-cfg')
}

// 实时订阅 /api/v1/mtkmbox/buttons/stream，避免受 1.5s 状态轮询拖慢按键指示灯响应
const buttonOrder: MouseButtonName[] = ['left', 'right', 'middle', 'side1', 'side2']
const liveBtnMask = ref<number | null>(null)
const recentBtn = ref<Partial<Record<MouseButtonName, boolean>>>({})
let btnStream: EventSource | null = null
let btnWatchdog: number | null = null
const btnTimers = new Map<MouseButtonName, number>()

function isBtnActive(b: MouseButtonName): boolean {
  const bit = buttonOrder.indexOf(b)
  if (liveBtnMask.value !== null && bit >= 0) {
    return Boolean((liveBtnMask.value & (1 << bit)) || recentBtn.value[b])
  }
  return Boolean(props.status?.mtkmbox?.buttons[b])
}

onMounted(() => {
  if (typeof EventSource === 'undefined') return
  const stream = new EventSource('/api/v1/mtkmbox/buttons/stream', { withCredentials: true })
  btnStream = stream
  let previous: number[] | null = null
  let lastSeen = Date.now()
  const clearLive = () => {
    previous = null
    liveBtnMask.value = null
    btnTimers.forEach((id) => window.clearTimeout(id))
    btnTimers.clear()
    recentBtn.value = {}
  }
  stream.onmessage = (e) => {
    let data: { connected?: boolean; mask?: number; presses?: number[] }
    try {
      data = JSON.parse(e.data)
    } catch {
      clearLive()
      return
    }
    if (
      !data ||
      !Number.isInteger(data.mask) ||
      (data.mask as number) < 0 ||
      (data.mask as number) > 31 ||
      !Array.isArray(data.presses) ||
      data.presses.length !== 5
    ) {
      clearLive()
      return
    }
    lastSeen = Date.now()
    if (data.connected !== true) {
      clearLive()
      liveBtnMask.value = 0
      return
    }
    liveBtnMask.value = data.mask as number
    buttonOrder.forEach((b, bit) => {
      if (!previous || data.presses![bit] <= previous[bit]) return
      recentBtn.value[b] = true
      window.clearTimeout(btnTimers.get(b))
      btnTimers.set(
        b,
        window.setTimeout(() => {
          recentBtn.value[b] = false
        }, 160),
      )
    })
    previous = data.presses
  }
  stream.onerror = clearLive
  btnWatchdog = window.setInterval(() => {
    if (Date.now() - lastSeen > 2500 && liveBtnMask.value !== null) clearLive()
  }, 1000)
})

onBeforeUnmount(() => {
  btnStream?.close()
  btnStream = null
  if (btnWatchdog !== null) window.clearInterval(btnWatchdog)
  btnTimers.forEach((id) => window.clearTimeout(id))
  btnTimers.clear()
})

function fmtMaybe(v: number | null | undefined, unit: string): string {
  return v === null || v === undefined ? '待采样' : `${v} ${unit}`
}

const classScores = computed(() => new Map(detectedClassSummary.value.map(item =>
  [item.class_id, Math.round(item.score * 100)]
)))
const keyNames = ['左键', '右键', '中键', '侧键 1', '侧键 2']
const live = computed(() => props.status?.vision.running && props.status.vision.signal_locked)
const mjpeg = computed(() => props.status?.capabilities?.mjpeg_preview !== false)
const roi = computed(() => props.cfg.detection.roi)
</script>

<template>
  <div class="dashboard">
    <section class="card monitor">
      <div class="card-head">
        <h2 class="card-title">实时预览</h2>
        <div class="chips">
          <div class="tabs compact" v-if="cfg.preview.enabled && mjpeg">
            <button class="tab-btn" :class="{active:useMjpeg}" :aria-pressed="useMjpeg" @click="useMjpeg = true">实景</button>
            <button class="tab-btn" :class="{active:!useMjpeg}" :aria-pressed="!useMjpeg" @click="useMjpeg = false">框图</button>
          </div>
          <input class="switch" type="checkbox" role="switch" aria-label="开启预览" v-model="cfg.preview.enabled" :disabled="saving" @change="emit('save-cfg')" />
        </div>
      </div>
      <p class="hint" v-if="cfg.preview.enabled && !mjpeg">实景暂不可用，已显示框图。{{ status?.capabilities?.mjpeg_preview_reason }}</p>
      <PreviewCanvas v-if="cfg.preview.enabled && live"
        :frame="frame" :roi="roi" :preview-enabled="cfg.preview.enabled"
        :signal-locked="!!status?.vision.signal_locked" :show-mjpeg-stream="useMjpeg && mjpeg" />
      <div v-else class="preview-box preview-off">
        <UiIcon name="video" />
        <strong>{{ !cfg.preview.enabled ? '预览已关闭' : !status?.vision.running ? '视觉检测已停止' : '等待 HDMI 输入' }}</strong>
        <span v-if="!cfg.preview.enabled">打开右上角的开关查看画面</span>
        <button v-else-if="status?.vision.running || status?.vision.capture_allowed === false" class="btn" @click="emit('navigate','hardware','hdmi')">检查 HDMI 输入</button>
        <span v-else>请先开启视觉检测</span>
      </div>
      <div class="preview-note">
        <span>{{ roi.mode === 'center_px' ? '居中 ' + (roi.pixel_width || 320) + ' × ' + (roi.pixel_height || 320) : roi.mode === 'full' ? '全画面' : '自定义区域' }}</span>
        <span v-if="live && cfg.preview.enabled">预览 {{status?.vision.preview_fps?.toFixed(1) ?? '—'}} FPS</span>
      </div>
      <div v-if="cfg.detection.enabled_class_ids?.length || (live && detectedClassSummary.length)" class="chips class-links">
        <template v-if="cfg.detection.enabled_class_ids?.length">
          <span>仅识别</span>
          <span class="chip" v-for="cid in cfg.detection.enabled_class_ids" :key="cid">{{ classNameById(cid) }}<template v-if="live && classScores.has(cid)"> {{ classScores.get(cid) }}%</template></span>
          <button class="text-btn" :disabled="saving" @click="clearBoundClasses">识别全部</button>
        </template>
        <template v-else>
          <span>点选只识别此类</span>
          <button class="chip" v-for="item in detectedClassSummary.slice(0,8)" :key="item.class_id" :disabled="saving" @click="toggleBindClass(item.class_id)">
            {{ item.class_name }} {{ (item.score * 100).toFixed(0) }}%
          </button>
        </template>
      </div>
      <ExecutionLog :vision="status?.vision" :timings="frame?.timings_ms" />
    </section>

    <div class="controls">
      <section class="card">
        <h2 class="card-title">设备控制</h2>
        <button class="control-row" role="switch" :aria-checked="!!status?.vision.running" :disabled="!status" @click="emit('toggle-vision')">
          <span class="tile detection"><UiIcon name="detection" /></span>
          <span>视觉检测<small>{{ !status?.vision.running ? '已停止' : live ? 'HDMI 信号正常' : '等待 HDMI 输入' }}</small></span>
          <span class="switch" />
        </button>
        <button class="control-row" role="switch" :aria-checked="!!status?.mtkmbox?.running" :disabled="!status" @click="emit('toggle-mtkmbox')">
          <span class="tile hardware"><UiIcon name="hardware" /></span>
          <span>串口监控<small>{{ !status?.mtkmbox?.running ? '已停止' : status.mtkmbox.handshake_ok ? '透传盒子已连接' : '等待透传盒子握手' }}</small></span>
          <span class="switch" />
        </button>
        <div class="key-strip" aria-label="鼠标按键状态">
          <span v-for="(b,i) in buttonOrder" :key="b" :class="{pressed:isBtnActive(b)}">{{keyNames[i]}}</span>
        </div>
        <button v-if="status?.simulated" class="text-btn" @click="emit('toggle-sim-hdmi')">{{live ? '模拟 HDMI 断开' : '模拟 HDMI 重连'}}</button>
        <details class="boot">
          <summary>开机自动启动</summary>
          <label>视觉检测<input class="switch" role="switch" type="checkbox" v-model="cfg.vision.autostart" :disabled="saving" @change="emit('save-cfg')" /></label>
          <label>串口监控<input class="switch" role="switch" type="checkbox" v-model="cfg.mtkmbox.autostart" :disabled="saving" @change="emit('save-cfg')" /></label>
        </details>
      </section>
      <section class="card">
        <h2 class="card-title">运行状态</h2>
        <div class="readings">
          <span><b>{{ live ? status?.vision.infer_fps?.toFixed(1) ?? '—' : '—' }}</b>推理 FPS</span>
          <span><b>{{ live ? frame?.timings_ms?.board_total_ms?.toFixed(1) ?? '—' : '—' }}</b>推理 ms</span>
          <span><b>{{ live ? frame?.boxes?.length ?? '—' : '—' }}</b>目标数</span>
        </div>
        <button class="nav-row" @click="emit('navigate','models')"><span class="tile models"><UiIcon name="models"/></span>模型<small>{{ status?.vision.active_model_id || '选择模型' }}</small><UiIcon name="next"/></button>
        <button class="nav-row" @click="emit('navigate','detection')"><span class="tile detection"><UiIcon name="detection"/></span>检测区域与类别<UiIcon name="next"/></button>
        <button class="nav-row" @click="emit('navigate','hardware','hdmi')"><span class="tile video"><UiIcon name="video"/></span>HDMI 输入<small>{{status?.vision.signal_locked ? '已锁定' : '检查信号'}}</small><UiIcon name="next"/></button>
      </section>
    </div>
  </div>

  <OverviewMotion :frame="frame" @manage="emit('navigate','automation')" />

  <details class="card diagnostics">
    <summary><UiIcon name="pulse"/>性能与设备详情</summary>
    <div class="stats-grid">
        <div class="stat-box">
          <div class="stat-label">排队 / 推理 / 端到端 P95 · 信号代次 {{status?.vision.signal_generation ?? '—'}}</div>
          <div class="stat-val" style="font-size: 13px">
            {{ frame?.timings_ms?.queue_wait_ms != null ? frame.timings_ms.queue_wait_ms.toFixed(1) : '--' }} /
            {{ frame?.timings_ms?.board_total_ms != null ? frame.timings_ms.board_total_ms.toFixed(1) : '--' }} /
            {{ status?.vision.e2e_latency_p95_ms ?? '--' }} ms
          </div>
          <div class="stat-sub">
            推理耗时包括预处理、NPU 和后处理。端到端延迟需另行实测。
          </div>
        </div>
        <div class="stat-box">
          <div class="stat-label">采集 / 推理 / 预览 FPS</div>
          <div class="stat-val">
            {{ status?.vision.capture_fps.toFixed(1) ?? '0.0' }} /
            {{ status?.vision.infer_fps.toFixed(1) ?? '0.0' }} /
            {{ status?.vision.preview_fps.toFixed(1) ?? '0.0' }}
          </div>
          <div class="stat-sub">预览帧率受网络和预览设置影响</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">丢帧（驱动 / 推理跳过 / 预览）</div>
          <div class="stat-val">
            {{ status?.vision.driver_dropped_frames ?? 0 }} /
            {{ status?.vision.infer_skipped_frames ?? 0 }} /
            {{ status?.vision.preview_dropped_frames ?? 0 }}
          </div>

        </div>
        <div class="stat-box">
          <div class="stat-label">当前模型与 NPU 模式（期望 / 实效）</div>
          <div class="stat-val" style="font-size: 13px">{{ status?.vision.active_model_id || '未选择模型' }}</div>
          <div class="stat-sub">
            {{
              status?.vision.inference_mode === 'multi_core'
                ? `多核并发 (期望 ${status?.vision.desired_worker_threads ?? status?.vision.worker_threads ?? 2} / 实效 ${status?.vision.actual_worker_threads ?? '--'} 线程)`
                : `单核顺序 (期望 ${(status?.vision.desired_npu_core_mask || status?.vision.npu_core_mask || 'core0').toUpperCase()} / 实效 ${(status?.vision.actual_npu_core_mask || '--').toUpperCase()})`
            }}
            · {{ status?.vision.preprocess_path ?? '--' }}
          </div>
        </div>
        <div class="stat-box">
          <div class="stat-label">透传盒子串口（CH343）</div>
          <div class="stat-val" style="font-size: 13px">{{ status?.mtkmbox?.detected_protocol ?? '待连接串口' }}</div>
          <div class="stat-sub">最近触发：{{ status?.mtkmbox?.last_trigger ?? '无' }}</div>
        </div>
        <div class="stat-box span-2">
          <div class="stat-label">最近一次错误</div>
          <div class="stat-val" style="font-size: 13px; font-weight: 500">{{ status?.vision.last_error || '无' }}</div>
        </div>
      </div>
    <div class="res-grid">
      <div class="stat-box">
        <div class="stat-label">CPU 占用</div>
        <div class="stat-val" style="font-size: 13px">{{ fmtMaybe(status?.resources.cpu_pct, '%') }}</div>
      </div>
      <div class="stat-box">
        <div class="stat-label">内存占用</div>
        <div class="stat-val" style="font-size: 13px">
          {{ status?.resources.mem_used_mb != null ? `${status.resources.mem_used_mb}/${status.resources.mem_total_mb} MB` : '待采样' }}
        </div>
      </div>
      <div class="stat-box">
        <div class="stat-label">SoC / NPU 温度</div>
        <div class="stat-val" style="font-size: 13px">
          {{ status?.resources.soc_temp_c != null ? `${status.resources.soc_temp_c} / ${status.resources.npu_temp_c ?? '--'} °C` : '待采样' }}
        </div>
      </div>
      <div class="stat-box">
        <div class="stat-label">存储空间</div>
        <div class="stat-val" style="font-size: 13px">
          {{ status?.resources.disk_used_gb != null ? `${status.resources.disk_used_gb}/${status.resources.disk_total_gb} GB` : '待采样' }}
        </div>
      </div>
      <div class="stat-box">
        <div class="stat-label">固定访问网址 / 局域网 IP</div>
        <div class="stat-val" style="font-size: 13px; display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 6px">
          <span style="min-width: 0; word-break: break-word; font-family: var(--mono)">http://{{ cfg.network.hostname || 'mtbox' }}.local</span>
          <button class="btn" style="padding: 2px 8px; font-size: 11px" @click="emit('copy-ip', `http://${cfg.network.hostname || 'mtbox'}.local`)">复制</button>
        </div>
        <div class="stat-sub">{{ status?.resources.lan_ip ?? '--' }}</div>
      </div>
      <div class="stat-box">
        <div class="stat-label">运行时间</div>
        <div class="stat-val" style="font-size: 13px">{{ Math.floor((status?.uptime_sec ?? 0) / 60) }} 分 {{ (status?.uptime_sec ?? 0) % 60 }} 秒</div>
      </div>
    </div>
  </details>
</template>

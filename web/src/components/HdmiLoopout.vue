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
import { computed } from 'vue'
import type { HdmiLoopoutStatus, StatusPayload } from '../types'

const props = defineProps<{
  enabled: boolean
  saving?: boolean
  verified: boolean
  status: StatusPayload | null
}>()
const emit = defineEmits<{ (e: 'change', enabled: boolean): void }>()
function onChange(event: Event) {
  const input = event.target as HTMLInputElement
  const requested = input.checked
  // 仅在板端保存成功后切换开关，失败时保留之前的设置。
  input.checked = props.enabled
  emit('change', requested)
}
const vision = computed(() => props.status?.vision)
const output = computed(() => vision.value?.hdmi_loopout)
const labels: Record<HdmiLoopoutStatus['state'], string> = {
  off: '已关闭', starting: '正在启动', waiting_input: '等待 HDMI 输入',
  waiting_display: '等待显示器', active: '正在输出', unsupported: '当前版本不支持', error: '输出异常',
}
const unavailable = computed(() => {
  if (props.status?.simulated) return '模拟环境，无法验证环出'
  if (!vision.value?.running) return '等待视觉服务'
  if (!output.value || typeof output.value.supported !== 'boolean') return '未收到环出状态，请检查服务版本或连接'
  if (!output.value.supported || output.value.state === 'unsupported') return labels.unsupported
  if (!props.verified || vision.value.capture_allowed === false || vision.value.edid_verified_this_boot === false)
    return '等待 EDID 核验与采集放行'
  return ''
})
const state = computed(() => {
  const out = output.value
  if (unavailable.value || !out) return unavailable.value
  if (props.enabled !== out.enabled) return '等待服务同步配置'
  if (out.state === 'active' && (!out.enabled || !vision.value?.signal_locked)) return '等待有效输入与输出状态'
  if (props.enabled && out.state === 'off') return '已启用，尚未输出'
  return labels[out.state] || '未知环出状态'
})
const active = computed(() => state.value === labels.active)
const pathNames: Record<string, string> = { dmabuf: 'DMA-BUF 直出', rga: 'RGA 转换', cpu: 'CPU 转换' }
</script>

<template>
  <section class="loopout" aria-label="HDMI 软件环出">
    <div class="card-head">
      <h3 class="card-title">HDMI 软件环出 <small>实验性</small></h3>
      <input type="checkbox" role="switch" class="switch" aria-label="启用 HDMI 软件环出"
        :checked="enabled" :disabled="saving || (!enabled && !!unavailable)"
        @change="onChange" />
    </div>
    <span role="status" class="chip" :class="{ ok: active, warn: !active && (enabled || !!unavailable) }">{{ state }}</span>
    <div v-if="active && output" class="output-metrics">
      <div>输出模式<strong>{{ output.mode || '待确认' }}</strong></div>
      <div>环出帧率<strong>{{ Number.isFinite(output.fps) ? output.fps.toFixed(1) : '—' }} FPS</strong></div>
      <div>输出接口<strong>{{ output.connector || '待确认' }}</strong></div>
      <div>传输方式<strong :title="output.path">{{ pathNames[output.path] || output.path || '待确认' }}</strong></div>
      <span>本次环出　已显示 {{ output.displayed_frames }} 帧 · 丢帧 {{ output.dropped_frames }}</span>
    </div>
    <p v-if="output?.last_error && !status?.simulated" :class="{ error: output.state === 'error' }">{{ output.last_error }}</p>
    <p v-if="enabled && !unavailable && output?.state === 'error'">
      {{ output.last_error?.includes('缓冲不足') ? '关闭环出后再开启即可重试。' : '问题解决后会自动重试，采集仍可独立运行。' }}
    </p>
    <p v-if="!active">首绑通过后，显示器留在 <strong>HDMI OUT</strong>，电脑接 <strong>HDMI IN</strong>。只接一台显示器。</p>
    <p>仅传视频，不转发音频。切换会短暂重启采集。<strong v-if="enabled">关闭后请将主屏接回电脑。</strong></p>
    <details>
      <summary>接线与刷新率说明</summary>
      <p>显示器看到完整原画，不叠加检测框，不等待 YOLO。软件环出仍有延迟。换屏前请先关闭环出，确认画面停止后再换线，并重新核验 EDID。</p>
      <p>按输入分辨率匹配显示器支持的最接近刷新率。输出模式的 Hz 和实际显示帧率 FPS 可能不同。丢帧仅统计本次采集中环出跳过或未能显示的帧。</p>
      <p>使用复制显示时，将主屏接回电脑，再将电脑另一路 HDMI 输出接到盒子 HDMI IN。</p>
    </details>
  </section>
</template>

<style scoped>
.loopout { min-width:0; border:1px solid var(--border); border-radius:12px; padding:14px; background:var(--card-2); font-size:13px; color:var(--text-muted); line-height:1.6; overflow-wrap:anywhere }
.card-head { margin-bottom:8px }
small { font-weight:500; color:var(--warn) }
.card-title, strong { color:var(--text) }
.output-metrics { display:flex; flex-wrap:wrap; gap:10px clamp(16px,5vw,80px); margin:12px 0; font-variant-numeric:tabular-nums }
.output-metrics strong { display:block; font-size:14px; font-weight:600 }
.output-metrics span { flex-basis:100%; border-top:1px solid var(--border); padding-top:8px }
details { margin-top:10px }
summary { cursor:pointer; color:var(--accent); font-weight:600 }
p { margin:6px 0 0 }
.error { color:var(--danger) }
@media (max-width:540px) {
  .loopout { padding:12px }
  .card-head { flex-wrap:nowrap; min-height:44px }
  .output-metrics { display:grid; grid-template-columns:minmax(0,1fr); gap:6px }
  .output-metrics div { display:flex; justify-content:space-between; flex-wrap:wrap; gap:2px 8px; align-items:baseline }
}
</style>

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
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, type ActionPair, type AutomationEvent } from '../api'
import type { StatusPayload, DetectionFrame } from '../types'
defineProps<{ vision?: StatusPayload['vision']; timings?: DetectionFrame['timings_ms'] }>()
const modes = { off: '已停止', dry: '试运行', live: '执行中' }
const state = ref<Awaited<ReturnType<typeof api.automationEvents>>>()
const debug = computed(() => state.value?.debug)
const failed = ref(false)
const busy = ref(false)
const error = ref('')
const selected = ref<AutomationEvent>()
const shot = computed(() => selected.value?.decision)
const dialog = ref<HTMLDialogElement>()
const marked = ref(true)
const imageError = ref(false)
const missing = ref(new Set<string>())
const url = (key: string) => '/api/v1/automation/image/' + encodeURIComponent(key)
const ms = (n?: number) => n == null ? '—' : n.toFixed(2)
const pair = (p?: number[]) => p ? p.map(ms).join(' / ') : '暂无样本'
function pairNote(p: ActionPair) {
  const notes = []
  if (p.idle) notes.push('曾无需移动')
  if (p.missed) notes.push('曾丢失目标')
  if (p.reverse_x || p.reverse_y) notes.push((p.reverse_x && p.reverse_y ? '双轴' : p.reverse_x ? 'X' : 'Y') + ' 反向')
  return notes.join(' · ') || '—'
}
function time(at: string) {
  const d = new Date(at)
  return d.toLocaleTimeString('zh-CN', { hour12: false }) + '.' + String(d.getMilliseconds()).padStart(3,'0')
}
async function open(e: AutomationEvent) {
  selected.value = e
  imageError.value = false
  marked.value = true
  await nextTick()
  dialog.value?.showModal()
}
let timer: number | undefined
let pending: AbortController | undefined
let disposed = false
async function refresh() {
  if (disposed) return
  window.clearTimeout(timer)
  if (!document.hidden) {
    pending?.abort()
    const request = new AbortController()
    pending = request
    const timeout = window.setTimeout(() => request.abort(), 4500)
    try {
      const data = await api.automationEvents(request.signal)
      if (request !== pending || disposed) return
      state.value = data
      failed.value = false
      const active = new Set(data.events.map(e => e.decision?.image))
      for (const key of missing.value) if (!active.has(key)) missing.value.delete(key)
      if (shot.value && !active.has(shot.value.image)) dialog.value?.close()
    } catch {
      if (pending === request) failed.value = true
    } finally {
      window.clearTimeout(timeout)
    }
    if (request !== pending) return
    pending = undefined
  }
  if (!disposed) timer = window.setTimeout(refresh, 1500)
}
async function toggle() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.toggleDecisionDebug(!debug.value?.enabled)
    await refresh()
  } catch (e) { error.value = (e as Error).message }
  finally { busy.value = false }
}
onMounted(refresh)
onBeforeUnmount(() => {
  disposed = true
  window.clearTimeout(timer)
  pending?.abort()
})
</script>

<template>
  <section class="execution-log" aria-label="执行日志">
    <header>
      <h3 class="card-title">执行日志</h3>
      <span v-if="failed" class="error">更新失败，正在重试</span>
      <span v-else-if="state" class="chip" :class="{ ok: state.mode === 'live' }">{{ modes[state.mode] }}</span>
      <button v-if="debug" type="button" class="btn toggle" :disabled="busy" :aria-pressed="debug.enabled" @click="toggle">{{ debug.enabled ? '关闭调试并清空' : '开启截图调试' }}</button>
    </header>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <details v-if="debug?.enabled" class="metrics">
      <summary>调试统计 · 最近 {{debug.samples}} 次写入</summary>
      <div>采集 / 推理 FPS <b>{{ vision?.capture_fps?.toFixed(1) ?? '—' }} / {{ vision?.infer_fps?.toFixed(1) ?? '—' }}</b></div>
      <div>当前帧 NPU 推理 <b>{{ ms(timings?.infer_ms) }} ms</b></div>
      <div>动作次数 / 秒 · 当前 / 峰值 <b>{{ debug.rate }} / {{ debug.peak }}</b></div>
      <div>采集至写入确认 <b>{{ pair(debug.total_ms) }}</b></div>
      <div>串口请求至确认 <b>{{ pair(debug.serial_ms) }}</b></div>
      <template v-if="debug.interval_count != null">
        <div class="split">连续动作间隔 · {{ debug.interval_count }} 次 <b>{{ pair(debug.interval_ms) }}</b></div>
        <div>防过冲画面反馈耗时 · {{ debug.feedback_count }} 次 <b>{{ pair(debug.feedback_ms) }}</b></div>
        <div>最长间隔 / ≥ 300 ms <b :class="{warn:debug.over_300}">{{ ms(debug.longest?.interval_ms) }} ms / {{ debug.over_300 }} 次</b></div>
        <div>反向修正 · {{ debug.reversals }} 次 <b>X {{ debug.reverse_x }} 次 / Y {{ debug.reverse_y }} 次</b></div>
        <details v-if="debug.longest && debug.recent?.length">
          <summary>最近 {{ debug.recent.length }} 组连续动作</summary>
          <small>最长间隔 {{ ms(debug.longest.interval_ms) }} ms · 反馈 {{ ms(debug.longest.feedback_ms) }} ms · {{ pairNote(debug.longest) }}</small>
          <table>
            <thead><tr><th>间隔 ms</th><th>反馈 ms</th><th>期间状态</th></tr></thead>
            <tbody>
              <tr v-for="(item,i) in debug.recent" :key="i">
                <td :class="{warn:item.interval_ms >= 300}">{{ ms(item.interval_ms) }}</td>
                <td>{{ ms(item.feedback_ms) }}</td><td>{{ pairNote(item) }}</td>
              </tr>
            </tbody>
          </table>
          <small>最新在上。间隔从上次写入确认算到下次确认，松开重按另计。仅开启防过冲时统计反馈，从上次确认算到首次符合条件的画面采集，无法据此判断盒子动作何时完成。两轴同时反向只计一次。</small>
        </details>
      </template>
      <small>成对耗时为中位数 / P95（ms）。最近 {{ debug.samples }} 次成功写入。下方仅在首次命中或重新命中时记录跟踪截图，连续移动看上方间隔。板端内存最多 12 张，关闭或重启清空。</small>
    </details>
    <ol v-if="state?.events.length" tabindex="0" aria-label="最近的执行记录">
      <li v-for="e in state.events" :key="e.at + e.name + e.message">
        <div>
          <time :datetime="e.at">{{ time(e.at) }}</time>
          <strong>{{ e.name }}</strong> · {{ e.message }}
          <small v-if="e.decision">帧 #{{ e.decision.frame }} · 推理 {{ ms(e.decision.infer_ms) }} ms
            <template v-if="e.decision.timing"> · 采集至确认 {{ ms(e.decision.timing.total_ms) }} ms</template>
            <template v-if="!e.decision.image || missing.has(e.decision.image)"> · 同帧截图不可用</template>
          </small>
        </div>
        <button v-if="e.decision?.image && !missing.has(e.decision.image)" type="button" class="thumb" :aria-label="'查看计算截图 ' + time(e.at)" @click="open(e)">
          <img :src="url(e.decision.image)" alt="计算截图" @error="missing.add(e.decision!.image!)">
        </button>
      </li>
    </ol>
    <p v-else-if="!failed">{{ state ? '暂无记录' : '正在读取日志…' }}</p>
    <dialog ref="dialog" aria-label="计算截图" @close="selected = undefined">
      <template v-if="shot?.image && selected">
        <header>
          <h3 class="card-title">计算截图 · #{{ shot.frame }}</h3>
          <button type="button" class="btn toggle" @click="marked = !marked">{{ marked ? '隐藏标记' : '显示标记' }}</button>
          <button type="button" class="btn" @click="dialog?.close()">关闭</button>
        </header>
        <div class="image-wrap" :style="{ aspectRatio: shot.size.join('/') }">
          <img :src="url(shot.image)" alt="该次计算的原始裁剪画面" @error="imageError = true">
          <svg v-if="marked && !imageError" :viewBox="'0 0 ' + shot.size.join(' ')" preserveAspectRatio="none" fill="none" stroke-width="1.5">
            <rect :x="shot.box[0]" :y="shot.box[1]" :width="shot.box[2]-shot.box[0]" :height="shot.box[3]-shot.box[1]" stroke="#36e5ff"/>
            <g :transform="'translate('+Math.floor(shot.size[0]/2)+' '+Math.floor(shot.size[1]/2)+')'">
              <line :x2="shot.goal[0]-Math.floor(shot.size[0]/2)" :y2="shot.goal[1]-Math.floor(shot.size[1]/2)" stroke="#ffe26b"/>
              <rect :x="-(shot.tolerance_px??2)" :y="-(shot.tolerance_px??2)" :width="2*(shot.tolerance_px??2)" :height="2*(shot.tolerance_px??2)" stroke="white" stroke-width=".6"/>
              <path d="M-12 0h9 M3 0h9 M0 -12v9 M0 3v9" stroke="white"/>
            </g>
            <circle :cx="shot.goal[0]" :cy="shot.goal[1]" r="2.2" fill="#ff3e47" stroke="#290608" stroke-width=".5"/>
          </svg>
        </div>
        <p v-if="imageError" class="error">截图已清空或无法载入</p>
        <small v-else>青框为选中目标，白十字为中心，白色小框为每轴 ±{{shot.tolerance_px??2}} px 容差，红点为计算落点。</small>
        <p>{{ time(selected.at) }} · 类别 {{ shot.class_id }} · 跟踪 ID {{ shot.track_id > 0 ? shot.track_id : '无' }} · 置信度 {{ (shot.score*100).toFixed(1) }}%</p>
        <div>{{ selected.message }}</div>
        <p>模型推理 {{ ms(shot.infer_ms) }} ms<template v-if="shot.timing"> · 串口 {{ ms(shot.timing.serial_ms) }} ms · 采集至确认 {{ ms(shot.timing.total_ms) }} ms</template></p>
      </template>
    </dialog>
  </section>
</template>

<style scoped>
.execution-log { margin-top:16px; padding-top:14px; border-top:1px solid var(--border); font-size:13px; font-variant-numeric:tabular-nums }
header,.metrics div,li { display:flex; align-items:center; gap:8px }
header { flex-wrap:wrap }
.toggle { margin-left:auto }
.metrics { margin:12px 0; padding:10px; background:var(--card-2); border-radius:10px; line-height:1.7 }
.metrics div { justify-content:space-between; flex-wrap:wrap }
.metrics b { white-space:nowrap }
.split { border-top:1px solid var(--border); padding-top:6px; margin-top:6px }
.metrics .warn { color:var(--danger); font-weight:600 }
.metrics summary { cursor:pointer; padding:6px 0 2px; font-weight:600 }
.metrics table { width:100%; font-size:12px; margin-top:6px; border-collapse:collapse }
.metrics th,.metrics td { text-align:right; padding:3px 5px; border-bottom:1px solid var(--border) }
.metrics th:last-child,.metrics td:last-child { text-align:left; white-space:normal }
ol { margin:8px 0 0; padding:0; list-style:none; max-height:300px; overflow-y:auto }
li { justify-content:space-between; padding:10px 0; line-height:1.55; overflow-wrap:anywhere }
li + li { border-top:1px solid var(--border) }
time,p,small { color:var(--text-muted) }
time { margin-right:8px }
small { display:block; font-size:12px; line-height:1.55; margin-top:4px }
.error { color:var(--danger) }
.thumb { flex:none; border:1px solid var(--border); border-radius:7px; cursor:zoom-in; overflow:hidden; padding:0; background:#101113 }
.thumb:hover { border-color:var(--brand) }
.thumb img { display:block; width:64px; height:64px; object-fit:contain }
dialog { background:var(--bg-elev); color:inherit; width:min(94vw,600px); max-height:94vh; overflow:auto; border:1px solid var(--border); border-radius:14px; padding:16px; line-height:1.6; margin:auto }
dialog::backdrop { background:#000a }
.image-wrap { position:relative; margin:12px auto; max-height:58vh; max-width:100%; background:#101113 }
.image-wrap img,.image-wrap svg { position:absolute; inset:0; width:100%; height:100% }
</style>

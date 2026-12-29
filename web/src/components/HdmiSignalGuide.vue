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
import type { EdidTiming, StatusPayload } from '../types'

const props = defineProps<{ status: StatusPayload | null; timings?: EdidTiming[] }>()
const vision = computed(() => props.status?.vision)
const live = computed(() => !props.status?.simulated && vision.value?.running && vision.value.signal_locked)
const input = computed(() => {
  if (props.status?.simulated) return '模拟数据'
  if (!vision.value?.running) return '等待视觉服务'
  if (!live.value) return '等待 HDMI 信号'
  return vision.value.input_timing || '时序待读取'
})
const highRefresh = computed(() => {
  const rates = (props.timings ?? []).filter(t => !t.interlaced && t.width === 1920 &&
    t.height === 1080 && t.refresh_hz > 60.5).map(t => t.refresh_hz)
  return [...new Set(rates)].sort((a,b) => a-b).join(' / ')
})
function fps(value?: number) {
  return live.value && value != null && Number.isFinite(value) ? value.toFixed(1) : '—'
}
</script>

<template>
  <section class="signal-guide" aria-label="HDMI 输入与刷新率">
    <div class="readings">
      <div>HDMI 实际输入<strong>{{ input }}</strong></div>
      <div>采集 FPS<strong>{{ fps(vision?.capture_fps) }}</strong></div>
      <div>推理 FPS<strong>{{ live && vision?.detection_enabled === false ? '已暂停' : fps(vision?.infer_fps) }}</strong></div>
    </div>
    <details>
      <summary>Windows 已设 1080p，为什么仍显示 4K？如何开启 120 Hz？</summary>
      <p>复制屏幕时，显卡可能把 1080p 桌面放大后按 4K 60 Hz 输出。请核对接入盒子的那一路 HDMI 信号。</p>
      <ol>
        <li>在源电脑打开 <strong>设置 → 系统 → 屏幕 → 高级显示器</strong>，选中连接盒子的显示设备。</li>
        <li>对照「桌面模式」和<strong>「活动信号模式」</strong>。要测试 1080p120，请在「选择刷新率」中选 120 Hz，并确认活动信号为 1920 × 1080、120 Hz。</li>
        <li>若仍显示 4K 或没有 120 Hz，打开「显示适配器属性 → 列出所有模式」。如果有 1920 × 1080、120 Hz，选中后应用。若没有，检查复制屏幕的共同模式、显卡缩放、接口和线材，也可以临时切换到扩展模式，单独测试盒子这一路。</li>
        <li>回到这里核对「HDMI 实际输入」。Hz 表示输入信号刷新率，采集和推理 FPS 分别表示每秒实际处理的帧数。更改 320 × 320 裁剪区域或网页预览上限都不会改变 HDMI 输出。</li>
      </ol>
      <p v-if="highRefresh" class="supported">已核验的 EDID 列出了 1920 × 1080 的高刷模式（{{ highRefresh }} Hz）。电脑实际输出以「HDMI 实际输入」为准，环出模式请另看环出状态。</p>
      <p v-else>可在「硬件 → HDMI 输入」核对显示器 EDID。可选模式取决于设备能力，切换刷新率通常无需重写 EDID。</p>
    </details>
  </section>
</template>

<style scoped>
.signal-guide { min-width:0; border:1px solid var(--border); border-radius:12px; background:var(--card-2); font-size:13px; line-height:1.6; color:var(--text-muted) }
.readings { display:flex; flex-wrap:wrap; align-items:baseline; gap:8px 24px; padding:12px 14px; font-variant-numeric:tabular-nums }
.readings div { display:flex; flex-wrap:wrap; align-items:baseline; gap:2px 8px }
strong { color:var(--text) }
details { border-top:1px solid var(--border); padding:0 14px }
summary { color:var(--accent); font-weight:650; padding:10px 0; cursor:pointer }
summary:focus-visible { outline:2px solid var(--accent); outline-offset:2px }
p,ol { margin:0 0 12px }
ol { padding-left:20px }
li + li { margin-top:7px }
.supported { color:var(--ok) }
</style>

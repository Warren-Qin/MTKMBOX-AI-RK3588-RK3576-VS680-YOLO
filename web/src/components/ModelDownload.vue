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
import type { ConvertJob } from '../types'

const props = defineProps<{ job: ConvertJob }>()
const transfer = computed(() => props.job.download)
const progress = computed(() => {
  const d = transfer.value
  return d ? Math.floor(d.received * 100 / d.total) : props.job.progress
})

function bytes(n: number) {
  if (n >= 1e6) return (n / 1e6).toFixed(2) + ' MB'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB'
  return n + ' B'
}
function time(seconds: number) {
  const m = Math.floor(seconds / 60)
  return m ? m + ' 分 ' + seconds % 60 + ' 秒' : seconds + ' 秒'
}
const estimate = computed(() => {
  const d = transfer.value
  if (!d) return ''
  if (d.file_bytes_left === 0) return '正在校验文件'
  if (d.idle_seconds >= 3) {
    return '已 ' + time(d.idle_seconds) + ' 未收到数据，本文件将在 ' + time(d.file_seconds_left) + ' 后超时'
  }
  if (!d.bytes_per_second) return '正在测速…'
  if (d.file_bytes_left > d.bytes_per_second * d.file_seconds_left) {
    return '网速较慢，本文件可能超时（剩余 ' + time(d.file_seconds_left) + '）'
  }
  const remaining = Math.ceil((d.total - d.received) / d.bytes_per_second)
  return '下载预计还需 ' + time(remaining)
})
</script>

<template>
  <div class="transfer" :class="{ failed: job.status === 'failed' }">
    <div class="line">
      <strong v-if="transfer">下载 · {{ transfer.file }}</strong>
      <strong v-else-if="job.stage === 'download'">正在连接下载源…</strong>
      <strong v-else-if="job.stage === 'unpack'">下载完成 · 正在解压</strong>
      <strong v-else>本机转换 · RKNN</strong>
      <b v-if="transfer || job.stage !== 'download' && job.stage !== 'unpack'">{{ progress }}%</b>
    </div>
    <progress v-if="transfer || job.stage !== 'unpack'" :aria-label="transfer || job.stage === 'download' ? '模型下载进度' : '模型转换进度'"
      max="100" :value="progress"></progress>
    <div v-if="transfer" class="line numbers">
      <span>{{ bytes(transfer.received) }} / {{ bytes(transfer.total) }}</span>
      <template v-if="job.status === 'running'">
        <span v-if="transfer.bytes_per_second">{{ bytes(transfer.bytes_per_second) }}/s</span>
        <span v-else-if="transfer.idle_seconds >= 3">0 B/s</span>
        <span :class="{ stalled: transfer.idle_seconds >= 3 }">{{ estimate }}</span>
      </template>
      <span v-else>本文件用时 {{ time(transfer.elapsed_seconds) }}</span>
    </div>
    <div v-else class="line">
      <span v-if="job.stage !== 'unpack'">{{ job.message }}</span>
      <span v-if="job.conversion_seconds">已用 {{ time(job.conversion_seconds) }}</span>
    </div>
  </div>
</template>

<style scoped>
.transfer { margin: 12px 0; font-size: 13px; line-height: 1.55; color: var(--text-muted); font-variant-numeric: tabular-nums; }
.line { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 3px 12px; }
strong, b { color: var(--text); }
.numbers span { overflow-wrap: anywhere; }
progress { display: block; width: 100%; height: 9px; margin: 7px 0; accent-color: var(--accent); }
.stalled, .failed b { color: var(--danger, #e05252); }
.failed progress { accent-color: var(--danger, #e05252); }
</style>

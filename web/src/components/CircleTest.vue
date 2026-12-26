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
import { onBeforeUnmount, onMounted, ref } from 'vue'

defineProps<{ enabledMask: number }>()
const mask = ref(0)
let stream: EventSource | undefined
let timeout: number | undefined

function reset() {
  window.clearTimeout(timeout)
  mask.value = 0
}

onMounted(() => {
  stream = new EventSource('/api/v1/mtkmbox/buttons/stream', { withCredentials: true })
  stream.onerror = reset
  stream.onmessage = event => {
    let data
    try { data = JSON.parse(event.data) } catch { reset(); return }
    if (data?.connected !== true || !Number.isInteger(data.mask) || data.mask < 0 || data.mask > 31) {
      reset()
      return
    }
    mask.value = data.mask
    window.clearTimeout(timeout)
    // The board also pushes an unchanged button snapshot every second.
    if (mask.value) timeout = window.setTimeout(reset, 2500)
  }
})
onBeforeUnmount(() => {
  stream?.close()
  reset()
})
</script>

<template>
  <aside v-if="mask & enabledMask" class="circle-panel" aria-label="按住转圈测试">
    <svg viewBox="0 0 320 320" aria-label="320 × 320 测试区">
      <path d="M0 160H320 M160 0V320" stroke="currentColor" opacity=".14"/>
      <circle cx="160" cy="160" r="144" fill="none" stroke="currentColor" opacity=".35" stroke-dasharray="4 5"/>
      <text x="160" y="145" fill="currentColor" font-size="15" text-anchor="middle">转圈测试 · 320 × 320</text>
      <text x="160" y="186" fill="currentColor" font-size="12" text-anchor="middle">松开按键即停</text>
      <circle cx="304" cy="160" r="7" fill="#ff882b" class="orbit"/>
    </svg>
  </aside>
</template>

<style scoped>
.circle-panel { position:fixed; right:16px; bottom:16px; z-index:90; width:min(320px,85vw,65vh); pointer-events:none; background:var(--card-2); border:1px solid var(--border); border-radius:14px; box-shadow:0 8px 32px #0003 }
svg { display:block; width:100% }
.orbit { transform-origin:160px 160px; animation:rotate-dot 2s linear infinite }
@keyframes rotate-dot { to { transform:rotate(360deg) } }
</style>

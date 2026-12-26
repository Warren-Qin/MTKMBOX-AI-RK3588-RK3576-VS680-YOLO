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
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import UiIcon from './UiIcon.vue'

type Notice = {
  revision: string
  title: string
  body: string
  website: boolean
  image?: string
  format?: 'jpeg' | 'png'
}

const props = defineProps<{ busy: boolean }>()
const dialog = ref<HTMLDialogElement>()
const notice = ref<Notice>()
const dismiss = ref(false)
const unread = ref(false)
const storageKey = 'mtkmbox.notice.dismissed'
const controller = new AbortController()
let touched = false

function markBusy() { touched = true }
function open() {
  if (!dialog.value || dialog.value.open || document.querySelector('dialog[open]')) return
  dialog.value.showModal()
  dialog.value.scrollTop = 0
  unread.value = false
}
function remember() {
  if (!notice.value) return
  try {
    if (dismiss.value) localStorage.setItem(storageKey, notice.value.revision)
    else localStorage.removeItem(storageKey)
  } catch { /* 禁用存储时只对当前页面生效 */ }
}
watch(() => props.busy, busy => { if (busy) dialog.value?.close() })
onMounted(async () => {
  const signal = controller.signal
  const timeout = window.setTimeout(() => controller.abort(), 7500)
  document.addEventListener('pointerdown', markBusy, { signal, once: true })
  document.addEventListener('keydown', markBusy, { signal, once: true })
  try {
    const response = await fetch('/api/v1/notice', { cache: 'no-store', credentials: 'same-origin', signal })
    if (!response.ok) return
    const data: Notice | null = (await response.json()).notice
    if (!data || !/^[a-f0-9]{64}$/.test(data.revision) || signal.aborted) return
    notice.value = data
    try { dismiss.value = localStorage.getItem(storageKey) === data.revision } catch { /* 临时会话 */ }
    unread.value = !dismiss.value
    await nextTick()
    if (!touched && !props.busy && !dismiss.value && !document.hidden) open()
  } catch { /* 未联网时不打断本地管理 */ }
  finally {
    window.clearTimeout(timeout)
    document.removeEventListener('pointerdown', markBusy)
    document.removeEventListener('keydown', markBusy)
  }
})
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <button v-if="notice" class="circle-btn notice-button" type="button" aria-label="查看官方公告"
    aria-haspopup="dialog" title="官方公告" @click="open">
    <svg class="ui-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true">
      <path d="M5.5 10a6.5 6.5 0 0 1 13 0c0 4 1 5 1.8 6.2.6 1-.1 1.8-1.2 1.8H4.9c-1.1 0-1.8-.8-1.2-1.8C4.5 15 5.5 14 5.5 10ZM10 21q2 1.5 4 0M12 2v1.5"/>
    </svg>
    <i v-if="unread" />
  </button>
  <Teleport to="body">
    <dialog v-if="notice" ref="dialog" aria-labelledby="notice-title" aria-describedby="notice-body"
      class="official-notice" @close="remember" @click.self="dialog?.close()">
      <article>
        <header>
          <span class="mark"><img src="/mt-logo.png" alt=""></span>
          <strong>MTKMBOX</strong><span>官方公告</span>
          <button class="circle-btn" type="button" aria-label="关闭公告" @click="dialog?.close()"><UiIcon name="close" /></button>
        </header>
        <img v-if="notice.image && (notice.format === 'png' || notice.format === 'jpeg')" class="poster"
          :src="'data:image/' + notice.format + ';base64,' + notice.image" alt="公告配图">
        <h2 id="notice-title">{{ notice.title }}</h2>
        <p id="notice-body">{{ notice.body }}</p>
        <label><input v-model="dismiss" type="checkbox">本次公告不再提醒</label>
        <footer>
          <a v-if="notice.website" class="btn" href="https://www.mtkmbox.com/" rel="noopener noreferrer" target="_blank">访问官网 ↗</a>
          <button class="btn primary" autofocus type="button" @click="dialog?.close()">我知道了</button>
        </footer>
      </article>
    </dialog>
  </Teleport>
</template>

<style scoped>
.notice-button { position: relative }
.notice-button i { position: absolute; right: 8px; top: 8px; width: 9px; height: 9px; border-radius: 50%; background: var(--accent); box-shadow: 0 0 0 2px var(--card) }
.official-notice { color: var(--text); background: var(--card); padding: 0; width: min(420px, calc(100% - 32px)); max-height: 85vh; max-height: 85dvh; border: none; border-radius: 26px; box-shadow: 0 20px 90px #0004; overscroll-behavior: contain }
.official-notice::backdrop { background: #080a125c; -webkit-backdrop-filter: blur(7px); backdrop-filter: blur(7px) }
article { padding: clamp(18px, 5vw, 26px); overflow-wrap: anywhere }
header, label, footer { display: flex; align-items: center; gap: 9px }
header, label { color: var(--text-muted); font-size: 14px }
header strong { color: var(--text); font-size: 16px; letter-spacing: -.4px; font-weight: 800 }
header .mark { margin-left: -3px }
header button { margin-left: auto; width: 36px; height: 36px; background: var(--card-2) }
header .ui-icon { width: 17px }
.poster { width: 100%; max-height: 32vh; border-radius: 14px; object-fit: contain; display: block; margin-top: 18px }
h2 { margin: 20px 0 10px; font-size: clamp(21px, 5.6vw, 25px); line-height: 1.34; letter-spacing: -.025em }
p { white-space: pre-wrap; line-height: 1.72; font-size: 15px; color: var(--text-muted) }
label { cursor: pointer; min-height: 44px; margin: 12px 0 }
input { margin: 0; width: 18px; height: 18px; flex: none }
footer .btn { flex: 1; min-height: 46px; border-radius: 14px; display: flex; justify-content: center; align-items: center; font-size: 15px }
footer a { background: var(--card-2); color: var(--text) }
@media (max-width: 430px) {
  :global(.topbar:has(.notice-button) .nav-brand small) { display: none }
  :global(.topbar:has(.notice-button) .guide-btn) { width: 44px; font-size: 0; gap: 0; padding: 0 }
  :global(.topbar:has(.notice-button) .guide-btn .ui-icon) { display: block }
}
</style>

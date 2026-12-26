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
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, type SSHAction, type SSHStatus } from '../api'

const state = ref<SSHStatus>()
const busy = ref(false)
const confirming = ref(false)
const checked = ref(false)
const message = ref('')
const error = ref('')
const copyBox = ref<HTMLTextAreaElement>()
let timer: number | undefined
let closed = false
let request = 0
const host = location.hostname
const addressValid = /^(?:[a-zA-Z0-9-]+\.local|(?:\d{1,3}\.){3}\d{1,3})$/.test(host)
const prompt = computed(() => {
  const s = state.value
  if (!s || !addressValid || !/^ssh-ed25519 [A-Za-z0-9+/]{68}$/.test(s.host_key)) return ''
  const lines = [
    '请通过 OpenSSH 连接我的 MTKMBOX，只访问 ' + host + '，不要扫描网络、使用代理或转发端口。',
    'SSH 地址为 mtagent@' + host + '，端口 22。使用单独的 known_hosts 文件，固定以下设备公钥，严格校验主机身份。若已有记录冲突请停止。',
    host + ' ' + s.host_key,
  ]
  if (s.paired_sudo) lines.push('这台设备配对后具有完整免密 sudo 权限。仅按我明确授权的范围工作，不读取或导出凭据。')
  if (s.pair && /^[a-f0-9]{48}$/.test(s.pair)) {
    lines.push(
      '请在本机创建或复用这台设备专用的 Ed25519 密钥，不覆盖原密钥。私钥仅留本地，勿发送密码或令牌。',
      '用本地 SSH 工具计算公钥 SHA256 指纹给我核对。仅发送一次 HTTP POST 到 ' + location.origin + '/api/v1/ssh/offer，Content-Type 为 application/json，不跟随重定向。',
      JSON.stringify({ pair: s.pair, public_key: '替换为本地 .pub 的单行内容，去掉注释和换行' }),
      '收到 202 后等待我在网页确认授权。配对过期就停止。'
    )
  } else if (s.enabled && s.fingerprint) {
    lines.push('仅使用本机指纹为 ' + s.fingerprint + ' 的已授权密钥。没有对应私钥就停止。')
  } else return ''
  lines.push('授权后指定该密钥连接，启用 IdentitiesOnly 和 StrictHostKeyChecking，仅运行 whoami 验证账号，随后等我指令。')
  return lines.join('\n')
})
async function refresh(op?: SSHAction) {
  if (busy.value || closed) return
  window.clearTimeout(timer)
  const seq = ++request
  busy.value = Boolean(op)
  confirming.value = op === 'approve'
  if (op) message.value = ''
  error.value = ''
  const prev = state.value
  try {
    const data = await api.ssh(op, op === 'approve' || op === 'cancel' ? prev?.pair : undefined,
      op === 'approve' ? prev?.pending : undefined)
    if (closed || seq !== request) return
    if (data.pending !== prev?.pending || data.pair !== prev?.pair) {
      checked.value = false
      message.value = ''
    }
    state.value = data
    if (prev?.pair && !data.pair && !op && !data.enabled) message.value = '配对已结束，需要时请重新初始化。'
  } catch (e) {
    if (seq !== request) return
    error.value = e instanceof Error ? e.message : '无法读取 SSH 状态'
    state.value = undefined
    checked.value = false
  } finally {
    if (seq === request) {
      busy.value = confirming.value = false
      if (state.value?.pair && !closed) timer = window.setTimeout(() => refresh(), 1800)
    }
  }
}
async function copy() {
  const field = copyBox.value
  if (!field) return
  try {
    if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(prompt.value)
    else {
      field.focus()
      field.select()
      if (!document.execCommand('copy')) throw Error()
    }
    message.value = '已复制，请粘贴给本地 AI Agent。'
  } catch {
    field.focus()
    field.select()
    message.value = '已选中文本，请手动复制。'
  }
}
function disable() {
  if (window.confirm('关闭 SSH 会断开当前连接并撤销已授权公钥。继续吗？')) void refresh('disable')
}
onMounted(() => refresh())
onUnmounted(() => { closed = true; window.clearTimeout(timer) })
</script>

<template>
  <section class="card ssh-panel">
    <div class="card-head">
      <h2 class="card-title">SSH 远程访问</h2>
      <span v-if="state" class="chip" :class="{ ok: state.enabled }">
        {{ state.enabled ? '已开启' : state.pair ? '配对中' : '已关闭' }}
      </span>
    </div>
    <p>仅在可信局域网使用。一次只授权一台电脑，以 mtagent 登录，重启后保留授权。</p>
    <p v-if="state?.paired_sudo" class="admin-note"><strong>配对即授予完整管理员权限</strong><br>
      对方可免密使用 sudo，读取网络凭据、修改系统或删除数据。只配对可信电脑。关闭 SSH 会断开连接并撤销本入口的授权，已执行的改动会保留。</p>
    <p v-else-if="state">当前系统只提供普通账户，不能使用 sudo。</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <button v-if="!state" class="btn" :disabled="busy" @click="refresh()">刷新状态</button>
    <template v-else>
      <p v-if="state.fingerprint">已授权公钥<br><code>{{ state.fingerprint }}</code></p>
      <p v-if="!addressValid">请通过设备的局域网 IPv4 地址或 .local 地址访问此页面。</p>
      <p v-if="state.pair && !state.pending">把下面的指引发给本地 AI Agent，等待它提交公钥。还剩 {{ state.remaining }} 秒。</p>
      <template v-if="prompt && !state.pending">
        <textarea ref="copyBox" aria-label="本地 Agent 连接指引" readonly rows="5" :value="prompt" />
        <button class="btn primary" :disabled="busy" @click="copy">复制给本地 AI Agent</button>
      </template>
      <template v-if="state.pending">
        <p>核对 Agent 在本机计算的公钥指纹。还剩 {{ state.remaining }} 秒。</p>
        <code>{{ state.pending }}</code>
        <label><input v-model="checked" type="checkbox" :disabled="busy"> 指纹与本机一致{{ state.paired_sudo ? "，我同意授予完整免密 sudo 权限" : "" }}</label>
        <p v-if="confirming" role="status">请先松开鼠标所有按键，再同时按住左右键 2 秒。请在 25 秒内完成。</p>
        <button class="btn primary" :disabled="busy || !checked" @click="refresh('approve')">{{ state.paired_sudo ? '授权管理员并开启 SSH' : '确认并开启 SSH' }}</button>
      </template>
      <div class="chips">
        <button v-if="state.enabled || state.fingerprint" class="btn danger" :disabled="busy" @click="disable">关闭并撤销授权</button>
        <button v-else-if="state.pair" class="btn" :disabled="busy" @click="refresh('cancel')">取消配对</button>
        <button v-else class="btn primary" :disabled="busy || !addressValid" @click="refresh('begin')">初始化 SSH</button>
      </div>
      <p v-if="message" role="status">{{ message }}</p>
    </template>
  </section>
</template>

<style scoped>
.ssh-panel { display: flex; flex-direction: column; gap: 12px; align-items: flex-start; min-width: 0; }
.ssh-panel .card-head { width: 100%; margin-bottom: 0; }
.ssh-panel p { margin: 0; color: var(--text-muted); line-height: 1.55; }
.ssh-panel .admin-note { padding: 12px; border-radius: 12px; background: var(--card-2); color: var(--text); }
.ssh-panel code { font-size: .9em; overflow-wrap: anywhere; user-select: all; max-width: 100%; }
.ssh-panel textarea { width: 100%; resize: vertical; line-height: 1.5; font: inherit; }
.ssh-panel [role=alert] { color: var(--danger); }
</style>

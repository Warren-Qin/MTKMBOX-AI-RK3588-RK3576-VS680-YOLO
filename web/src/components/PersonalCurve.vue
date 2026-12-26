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
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'

import CurveStudio from './CurveStudio.vue'

type Curve = {
  model_known: boolean
  progress: number
  revision: string
  busy: boolean
  known: boolean
  valid: boolean
  enabled: boolean
  count: number
  trace: number
  value: number
  humanize: number
  version: string
  error: string
}
type Reply = { connected: boolean; curve: Curve; error?: string }
const types=['贝塞尔','跟踪','实时贝塞尔','RM-RT','随机（0～3）','个人克隆']
const levels=['关闭','1 档 · 最大','2 档 · 中等','3 档 · 轻微']
type Op='read'|'on'|'off'|'trace'|'humanize'|'install'|'clear'
const modal=ref<HTMLDialogElement>()
const studio=ref<InstanceType<typeof CurveStudio>>()
const calibration=ref(false), visited=ref(false)
const mode=ref(0), steps=ref(0), level=ref(-1), notice=ref('')
let expected='', formRevision=''
function fill(c:Curve){
  formRevision=c.revision
  mode.value=c.enabled?5:c.trace===5?0:c.trace
  steps.value=c.trace===5?0:c.value
  level.value=c.humanize
}
function open(settings:boolean){
  calibration.value=!settings
  if(!settings) visited.value=true
  if(curve.value && !locked.value) fill(curve.value)
  notice.value=''
  modal.value?.showModal()
}
const endpoint = '/api/v1/mtkmbox/curve'
const root = ref<HTMLElement>()
const curve = ref<Curve>()
const pending = ref(false)
const failure = ref('')
const messages: Record<string,string> = {
  transfer:'传输中断，未提交模型。请松开按键后重新读取。',
  unknown:'未读到曲线信息，请检查连接和固件。',
  busy: '按键占用，请松开后重试',
  changed: '盒子设置已变化，请核对后再切换',
  invalid: '回包格式异常，请重新读取',
  unconfirmed: '写入结果未确认，请重新读取',
  empty: '未找到有效的个人曲线',
  interlock: '请核对强制拟人是否关闭',
}
const locked = computed(() => pending.value || !!curve.value?.busy)
const label = computed(() => {
  const c = curve.value
  if (locked.value) return '读取中…'
  if (!c) return failure.value ? '状态未知' : '等待串口'
  if (!c.known) return '支持情况未知'
  if (!c.model_known) return '模板能力未知'
  if (!c.valid) return '未写入模板'
  return c.enabled ? '已开启' : '已关闭'
})
// Match the local firmware catalogue, never use the version string to authorize a write.
const versionLabel = computed(() => {
  const version = curve.value?.version || ''
  const v = version.toUpperCase()
  if (['V261208','V261209B','V261209C','V261210A'].includes(v)) return '匹配四代固件 · '+version
  if (['V261210C','V261211A','V261214C'].includes(v)) return '匹配三代固件 · '+version
  return ['三代 / 四代兼容', version].filter(Boolean).join(' · ')
})
const detail = computed(() => {
  const c = curve.value
  if (!c) return ''
  if (!c.known) return '请确认串口连接和固件版本。'
  const trace=c.value===0?'已关闭':types[c.trace]+(c.trace===5?'':' · '+c.value+' 步')
  return ['Trace '+trace, '强制拟人 '+(levels[c.humanize]||'未知'), c.model_known?c.count+' 个模板':''].filter(Boolean).join('　')
})
const activeClone=computed(()=>curve.value?.trace===5 && !!curve.value.value)
const blocked=computed(()=>locked.value||!curve.value?.known)
const status=computed(()=>failure.value||messages[curve.value?.error||''])
const validSteps=computed(()=>Number.isInteger(steps.value)&&steps.value>=0&&steps.value<=100)
function applyTrace(off=false){
  if(blocked.value) return
  if(off && curve.value?.enabled){void sync('off');return}
  if(!off && mode.value===5){if(!curve.value?.enabled) toggle();return}
  if(activeClone.value&&!off&&!window.confirm('使用普通曲线会退出个人克隆，保留模板。继续吗？'))return
  void sync('trace',{trace:off?0:mode.value,steps:off?0:steps.value})
}
function install(model:string){
  if(blocked.value||!curve.value?.model_known)return
  const overwrite=curve.value.valid?'这将覆盖原有模板，无法从设备导出旧模板。':''
  if(window.confirm(overwrite+'写入当前模型并启用个人克隆，将替换当前 Trace 并关闭强制拟人。请松开按键，保持连接。继续吗？'))void sync('install',{model})
}
function clearModel(){
  if(curve.value?.valid&&!activeClone.value&&!locked.value&&window.confirm('永久清除盒子里的个人模板？此操作无法撤销。'))void sync('clear')
}
let seq = 0
let timer = 0
let lastError = ''
async function sync(op?: Op, params:Record<string,string|number>={}) {
  clearTimeout(timer)
  const id = ++seq
  if (op) {
    pending.value = true
    lastError = failure.value = notice.value = expected = ''
  }
  try {
    if (!op && (document.hidden || !root.value?.getClientRects().length)) return
    const res = await fetch(endpoint, {
      cache: 'no-store', signal: AbortSignal.timeout(2000),
      ...(op ? {method:'POST', headers:{'Content-Type':'application/json'},
        body:JSON.stringify({op,...params,revision:op==='read'?undefined:formRevision})} : {})
    })
    const data: Reply = await res.json()
    if (seq !== id) return
    if (!res.ok) throw new Error(data.error || '读取失败')
    curve.value = data.connected ? data.curve : undefined
    const c=curve.value
    if(op && c) expected=c.revision
    if(!c){
      expected=formRevision=notice.value=''
    }else if(!c.busy && formRevision!==c.revision){
      if(expected===c.revision && c.known && !c.error)notice.value='已从设备读回并确认'
      else if(expected || (formRevision && modal.value?.open))notice.value='状态已刷新，请核对当前设置'
      expected=''
      fill(c)
    }
    failure.value = lastError
  } catch (e) {
    if (seq !== id) return
    curve.value = undefined
    expected=formRevision=notice.value=''
    if (op) lastError = e instanceof Error ? e.message : '请刷新后重试'
    failure.value = lastError || '串口服务暂不可用'
  } finally {
    if (id === seq) {
      pending.value = false
      timer = window.setTimeout(() => sync(), curve.value?.busy ? 150 : 1800)
    }
  }
}
function toggle() {
  const c = curve.value
  if (!c?.known || !c.valid || locked.value) return
  if (!c.enabled && (c.humanize !== 0 || c.value !== 0) &&
    !window.confirm('开启个人曲线会替换当前轨迹设置，固件会关闭强制拟人。继续开启吗？')) return
  void sync(c.enabled ? 'off' : 'on')
}
onMounted(() => sync())
onBeforeUnmount(() => { ++seq; clearTimeout(timer) })
</script>

<template>
  <div ref="root" class="curve-panel">
    <div class="curve-info">
      <strong>克隆人手</strong>
      <span role="status" :class="{enabled:curve?.enabled && !locked}">{{ label }}</span>
      <span>{{ detail }}</span>
      <div v-if="status" role="alert">{{ status }}</div>
    </div>
    <div class="curve-actions">
      <button type="button" class="refresh" @click="open(true)">曲线设置</button>
      <button type="button" class="refresh" @click="open(false)">个人校准</button>
      <button v-if="curve?.known" type="button" class="toggle" role="switch" aria-label="克隆人手"
        :disabled="locked || !curve.valid" :aria-checked="curve.enabled" @click="toggle"><i></i></button>
    </div>
    <dialog ref="modal" class="editor" :class="{wide:calibration}" aria-label="透传盒子曲线" @close="studio?.pause()">
      <div class="bar"><b>透传盒子曲线</b><button type="button" @click="modal?.close()">关闭</button></div>
      <div class="bar tabs">
        <button type="button" :aria-pressed="!calibration" @click="calibration=false;studio?.pause()">曲线设置</button>
        <button type="button" :aria-pressed="calibration" @click="visited=calibration=true">个人校准</button>
      </div>
      <div class="device">
        <div class="bar"><span>{{ curve?versionLabel:'等待串口连接' }}</span>
          <button type="button" :disabled="locked || !curve" @click="sync('read')">重新读取</button></div>
        <div>{{ detail }}</div>
        <div v-if="status" role="alert">{{ status }}</div>
        <div v-else-if="locked || notice" role="status">{{ locked ? (curve?.progress?'正在同步并核对模型 · '+curve.progress+'%':'正在与盒子通信…'):notice }}</div>
      </div>
      <div v-show="!calibration">
        <div class="fields">
          <label>Trace 曲线
            <select v-model="mode" :disabled="blocked">
              <option v-for="(name,i) in types" :key="i" :value="i" :disabled="i===5&&!curve?.valid">{{ i }} · {{ name }}</option>
            </select>
          </label>
          <label v-if="mode!==5">执行步数（0 关闭）
            <input type="number" v-model.number="steps" min="0" max="100" step="1" :disabled="blocked"/>
          </label>
        </div>
        <div v-if="mode!==5&&!validSteps" role="alert">请输入 0 到 100 的整数。</div>
        <div v-else-if="mode!==5">设置 1 到 100 步启用曲线。步数过多可能增加动作耗时。</div>
        <div class="bar">
          <button type="button" class="primary" :disabled="blocked||(mode===5?!curve?.valid||curve.enabled:!validSteps)" @click="applyTrace()">应用曲线</button>
          <button type="button" :disabled="blocked||!curve?.value" @click="applyTrace(true)">关闭 Trace</button>
        </div>
        <div class="fields">
          <label>强制拟人
            <select v-model="level" :disabled="blocked||(curve?.humanize??-1)<0">
              <option v-for="(name,i) in levels" :key="i" :value="i" :disabled="activeClone&&i>0">{{ name }}</option>
            </select>
          </label>
          <button type="button" :disabled="blocked||level<0||level===curve?.humanize||(activeClone&&level>0)" @click="sync('humanize',{level})">应用档位</button>
        </div>
        <div v-if="activeClone">先关闭 Trace 或改用普通曲线，再开启强制拟人。</div>
        <div v-else-if="!curve?.valid">普通曲线可独立设置。使用克隆人手前，请到「个人校准」生成或导入模板。</div>
        <div class="foot">请先松开鼠标按键。更改作用于当前透传盒子，不会修改算力盒子的跟踪倍率。关闭 Trace 保留模板。</div>
      </div>
      <div v-show="calibration">
        <CurveStudio v-if="visited" ref="studio" :online="!blocked" :locked="locked" :existing="!!curve?.valid"
          :supported="!!curve?.model_known&&!blocked" @install="install"/>
        <div v-if="curve?.valid" class="foot">
          <button v-if="activeClone" type="button" :disabled="locked" @click="applyTrace(true)">切回标准模式并保留模板</button>
          <button v-else type="button" :disabled="blocked" @click="clearModel">清除设备模板</button>
        </div>
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.curve-panel{display:flex;align-items:center;flex-wrap:wrap;gap:10px 20px;border-block:1px solid var(--border,#ffffff24);margin:12px 0;padding:12px 0;font:13px/1.65 system-ui,sans-serif;color:var(--text-muted,#b5c5d6)}
.curve-info{flex:1 1 360px}
.curve-info strong{font:700 15px system-ui;color:var(--text,#f6f8ff);margin-right:12px}
.curve-info [role=status]{margin-right:16px;color:var(--text,#f6f8ff);font-weight:600}
.curve-info .enabled{color:var(--ok,#52e1ab)}
.hint{font-size:12px;margin-top:3px}
.curve-panel a,.curve-panel [role=alert]{color:var(--brand,#ffc454)}
.curve-actions{display:flex;align-items:center;gap:14px;margin-left:auto}
.curve-actions button{margin:0;display:inline-flex;align-items:center;justify-content:center;background:transparent;color:inherit;cursor:pointer;padding:0;letter-spacing:0;font:600 13px system-ui;border:none}
.curve-actions button:disabled{opacity:.45;cursor:default}
.curve-actions .refresh{width:auto;height:34px;padding:0 12px;border:1px solid var(--border,#ffffff30);border-radius:7px}
.curve-actions .toggle{width:44px;height:24px;border-radius:20px;background:#667282;justify-content:flex-start}
.toggle i{display:block;width:18px;height:18px;border-radius:50%;background:white;transform:translateX(3px);transition:transform .16s}
.curve-actions .toggle[aria-checked=true]{background:var(--ok,#149e77)}
.toggle[aria-checked=true] i{transform:translateX(23px)}

.curve-actions{flex-wrap:wrap;gap:8px}
.editor{box-sizing:border-box;margin:auto;width:min(510px,95vw);max-width:95vw;max-height:92dvh;padding:20px;overflow:auto;border-radius:18px;background:var(--card,#132437);color:inherit;border:1px solid var(--border,#ffffff30);box-shadow:0 18px 85px #0006;line-height:1.65}
.editor.wide{width:min(960px,95vw)}
.editor::backdrop{background:#020609b5}
.editor .bar,.editor .fields{display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin:8px 0}
.editor .bar:first-child{justify-content:space-between;margin-top:0}
.editor .bar b{font:700 18px system-ui;color:var(--text,#fff)}
.editor .fields{align-items:flex-end;margin-top:16px}
.editor :deep(label){display:block;min-width:135px;flex:1;color:inherit;font:inherit;white-space:normal}
.editor :deep(button),.editor :deep(select),.editor :deep(input[type=number]){box-sizing:border-box;width:auto;margin:0;display:inline-flex;align-items:center;justify-content:center;height:36px;padding:0 12px;border:1px solid var(--border,#ffffff38);border-radius:8px;color:var(--text,#fff);background:var(--card-2,#20354b);font:600 13px system-ui;letter-spacing:normal;cursor:pointer}
.editor :deep(select),.editor :deep(input[type=number]){display:block;width:100%;margin-top:5px;background:var(--bg,#0e1926)}
.editor :deep(button:hover:enabled){border-color:var(--accent,#ffbf2d)}
.editor :deep(button:disabled),.editor :deep(select:disabled){opacity:.45;cursor:default}
.editor :deep(.primary),.editor [aria-pressed=true]{background:var(--accent,#ffbf2d);color:var(--accent-ink,#111);border-color:transparent}
.editor .device{margin:12px 0;padding:10px 14px;border-radius:10px;background:var(--bg,#0a1624)}
.editor .device button{height:29px;font-size:12px}
.editor [role=status]{color:var(--ok,#52e1ab)}
.editor .foot{margin-top:16px;padding-top:12px;border-top:1px solid var(--border,#ffffff26)}
@media(max-width:520px){.editor{padding:14px}.editor .fields{gap:7px}}
</style>

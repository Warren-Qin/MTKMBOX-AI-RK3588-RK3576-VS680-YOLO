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
import { onMounted, ref } from 'vue'
import example from '../../../sdk/examples/center-event.json'

defineEmits<{(e:'open-rules'):void}>()
type Rule = typeof example.rules[number] & {lead_ms?:number;slowdown_px?:number;stop_px?:number;slowdown_power?:number;reverse_damping_pct?:number;anti_overshoot?:boolean;radius_px?:number;scale_x?:number;scale_y?:number}
type Bundle = typeof example
const installed = ref<Bundle[]>([])
const candidate = ref<Bundle>()
const revision = ref<number>()
const message = ref('')
const error = ref('')
const busy = ref(false)
const actions: Record<string,string> = { event:'记录事件',follow_target:'按住跟随目标 · 移动真实指针',circle_test:'串口转圈 · 移动真实指针',start_detection:'开启检测',stop_detection:'暂停检测' }
const triggers: Record<string,string> = {present:'出现目标',absent:'目标消失',button:'仅按键'}
function describe(rule:Rule) {
  return [rule.button==='none'?'无需按键':'按住 '+rule.button, triggers[rule.when], actions[rule.action]+(rule.action==='follow_target'?' · 随机半径 '+(rule.radius_px??0)+' px · X ×'+(rule.scale_x??1)+' / Y ×'+(rule.scale_y??1)+(rule.lead_ms?' · 自动提前 ≤ '+rule.lead_ms+' ms':'')+' · 防过冲'+(rule.anti_overshoot?'开启':'关闭')+(rule.slowdown_px?' · '+rule.slowdown_px+' px 内减速 · 停止范围 '+(rule.stop_px??4)+' px · 强度 '+(rule.slowdown_power??1)+' · 反向减速上限 '+(rule.reverse_damping_pct??50)+'%':''):'')].join(' → ')
}
async function request(payload?: object) {
  const res=await fetch('/api/v1/plugins',{method:payload?'POST':'GET',headers:{'Content-Type':'application/json'},body:payload?JSON.stringify(payload):undefined})
  const data=await res.json()
  if (!res.ok) throw Error(data.error || '无法连接插件服务')
  return data
}
async function refresh(){
  const data=await request()
  installed.value=Object.values(data.plugins)
  revision.value=data.revision
}
async function perform(task:()=>Promise<void>){
  if (busy.value) return
  message.value=error.value=''
  busy.value=true
  try{await task()}catch(e){error.value=(e as Error).message}finally{busy.value=false}
}
async function inspect(file?:File){
  await perform(async()=>{
    candidate.value=undefined
    if(file && file.size>24000)throw Error('文件过大，请使用不超过 24 KB 的 JSON 插件')
    const plugin=file?JSON.parse(await file.text()):example
    await refresh()
    const checked=await request({op:'inspect',revision:revision.value,plugin})
    const info=checked.rules[0].plugin
    candidate.value={schema:1,...info,rules:checked.rules.map(({plugin:_,...r}:Rule & {plugin:unknown})=>r)}
  })
}
function choose(e:Event){
  const input=e.target as HTMLInputElement
  const file=input.files?.[0]
  input.value=''
  if(file)void inspect(file)
}
function install(){
  void perform(async()=>{
    await request({op:'install',revision:revision.value,plugin:candidate.value})
    candidate.value=undefined
    await refresh()
    message.value='已安装，规则默认停用。可在自动化页单独启用。'
  })
}
function remove(p:Bundle){
  if(!confirm('卸载「'+p.name+'」及其全部规则？其他规则不受影响。'))return
  void perform(async()=>{
    await request({op:'uninstall',revision:revision.value,id:p.id})
    candidate.value=undefined
    await refresh()
    message.value='插件与关联规则已移除'
  })
}
function download(p:Bundle){
  const a=document.createElement('a')
  a.href=URL.createObjectURL(new Blob([JSON.stringify(p,null,2)],{type:'application/json'}))
  a.download=p.id+'.json'
  a.click()
  setTimeout(()=>URL.revokeObjectURL(a.href),1000)
}
onMounted(()=>perform(refresh))
</script>

<template>
 <section class="card plugin">
  <div class="row"><h2 class="card-title">MTKMBOX 规则插件</h2><span class="chip brand">API v1</span></div>
  <p>导入本地 JSON 文件，先查看触发条件和动作。插件只包含规则，无法执行脚本或替换系统页面。</p>
  <div class="chips">
   <button class="btn primary" :disabled="busy" @click="($refs.file as HTMLInputElement).click()">导入插件</button>
   <input ref="file" type="file" hidden accept=".json,application/json" @change="choose">
   <button class="btn" :disabled="busy" @click="inspect()">预览示例</button>
   <button class="btn" @click="download(example)">下载示例 JSON</button>
  </div>
  <p v-if="error||message" role="status" :style="{color:error?'var(--danger)':'var(--ok)'}">{{error||message}}</p>
  <div v-if="candidate" class="review">
   <div class="row"><strong>{{candidate.name}} · v{{candidate.version}}</strong><span class="chip warn">待确认</span></div>
   <p>{{candidate.id}}</p>
   <div v-for="rule in candidate.rules" :key="rule.name" class="entry">
    <strong>{{rule.name}}</strong>
    <p :class="{motion:rule.action==='circle_test'||rule.action==='follow_target'}">{{describe(rule)}}</p>
    <small v-if="rule.when!=='button'">类别 {{rule.class_id<0?'全部':rule.class_id}} · 置信度 ≥ {{rule.score}} · {{rule.roi?'中心边长 '+rule.roi+' px':'完整检测区域'}} · {{rule.count}} 个目标 · 连续 {{rule.frames}} 帧</small>
   </div>
   <p>新增规则默认停用，安装不影响已有规则。</p>
   <div class="chips"><button class="btn primary" :disabled="busy" @click="install()">确认安装</button><button class="btn" @click="candidate=undefined">取消</button></div>
  </div>
 </section>
 <section class="card plugin">
  <div class="row"><h2 class="card-title">已安装 · {{installed.length}}</h2><button class="btn" @click="$emit('open-rules')">管理自动化规则 →</button></div>
  <p v-if="!installed.length">暂无插件。可以先预览「中心区域提醒」，它只记录检测事件。</p>
  <div v-for="p in installed" :key="p.id" class="entry">
   <div class="row">
    <div><strong>{{p.name}}</strong> <span class="chip">v{{p.version}}</span>
     <p>{{p.id}} · {{p.rules.filter(r=>r.enabled).length}} / {{p.rules.length}} 条已启用</p>
    </div>
    <div class="chips"><button class="btn" @click="download(p)">导出</button><button class="btn danger" :disabled="busy" @click="remove(p)">卸载</button></div>
   </div>
   <p v-for="r in p.rules" :key="r.name">{{r.name}} · {{describe(r)}}</p>
  </div>
 </section>
</template>

<style scoped>
.plugin{overflow-wrap:anywhere}
.row{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}
p,small{color:var(--text-muted);line-height:1.65}
.review{background:var(--card-2);padding:16px;border-radius:12px;margin-top:18px;border:1px solid var(--border)}
.entry{border-top:1px solid var(--border);margin-top:12px;padding-top:14px}
.entry p{margin:6px 0}
.motion{color:var(--warn)}
</style>

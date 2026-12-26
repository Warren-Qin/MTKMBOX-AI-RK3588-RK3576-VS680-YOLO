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
defineEmits<{ 'open-curve': [] }>()
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import MotionSettings from './MotionSettings.vue'
import { buttons, actions, conditions, modes, defaults, clearRamp, editRule, request, type Rule, type State } from '../utils/automation'
import { DEFAULT_MOVE_SCALE } from '../utils/moveScale'
import type { DetectionFrame, RuntimeConfig, StatusPayload } from '../types'
defineProps<{status:StatusPayload|null;frame:DetectionFrame|null;cfg:RuntimeConfig}>()
const state=ref<State>()
const initial=():Rule=>({...defaults,name:'',enabled:true,button:'side2',when:'present',action:'follow_target',class_id:-1,score:0.5,roi:320,count:1,frames:1,cooldown_ms:0,anti_overshoot:false,radius_px:4,scale_x:DEFAULT_MOVE_SCALE,scale_y:DEFAULT_MOVE_SCALE})
const form=ref(initial()), editing=ref(-1), revision=ref(0)
const error=ref(''),notice=ref(''),busy=ref(false),token=ref(''),raw=ref('')
const scopes=ref(['validate','propose'])
const enabled=computed(()=>state.value?.rules.filter(r=>r.enabled).length||0)
const preference=computed(()=>state.value?.preference??state.value?.mode??'live')
const conflict=computed(()=>{
 const r=form.value
 if(!r.enabled||r.action==='event')return ''
 const other=state.value?.rules.find((v,i)=>i!==editing.value && v.enabled && v.action!=='event' && r.button!=='none' && v.button===r.button)
 if(other)return buttons[r.button]+' 已分配给「'+other.name+'」，请换键或取消勾选「保存后启用」。'
 return ''
})
const editor=ref<HTMLElement>()
const agent=ref<HTMLDetailsElement>()
const advanced=ref<HTMLDetailsElement>()
const customCooldown=ref(false)
let lastCooldown=1000
function changeCooldown(event:Event){
 const custom=(event.target as HTMLSelectElement).value==='custom'
 if(!custom && form.value.cooldown_ms>0)lastCooldown=form.value.cooldown_ms
 customCooldown.value=custom
 form.value.cooldown_ms=custom?lastCooldown:0
}
function revealInvalid(event:Event){
 if(advanced.value?.contains(event.target as Node))advanced.value.open=true
}
let timer=0, seq=0
async function refresh(){
 const n=++seq
 try{const next:State=await request();if(n===seq){state.value=next;if(error.value==='无法读取自动化服务')error.value=''}}
 catch{if(n===seq)error.value='无法读取自动化服务'}
}
async function send(op:string,rules?:Rule[],rev=state.value?.revision){
 if(busy.value&&op!=='off')return false
 busy.value=true;error.value='';notice.value=''
 try{
  const result=await request({op,revision:rev,rules,scopes:op==='token'?scopes.value:undefined})
  if(op==='token')token.value=result.token
  if(op==='revoke')token.value=''
  if(op==='save')notice.value='规则已保存'
  if(op==='validate')notice.value='格式校验通过'
  await refresh()
  return true
 }catch(e){error.value=String((e as Error).message);return false}
 finally{busy.value=false}
}
function changeAction(){
 if(form.value.action==='start_detection')form.value.when='button'
 if(form.value.action==='circle_test' && form.value.when==='absent')form.value.when='present'
 if((form.value.action==='circle_test'||form.value.when==='button') && form.value.button==='none')form.value.button='side2'
 if(form.value.action==='follow_target'){
  form.value.when='present'
  if(form.value.button==='none')form.value.button='side2'
  form.value.radius_px??=4
  form.value.scale_x??=DEFAULT_MOVE_SCALE
  form.value.scale_y??=DEFAULT_MOVE_SCALE
 }else{
  delete form.value.lead_ms
  delete form.value.anti_overshoot
  delete form.value.radius_px
  delete form.value.scale_x
  delete form.value.scale_y
 }
}
function edit(i=-1){
 editing.value=i;revision.value=state.value?.revision??0
 form.value=i<0?initial():editRule(state.value!.rules[i])
 customCooldown.value=form.value.cooldown_ms>0
 lastCooldown=form.value.cooldown_ms||1000
 if(advanced.value)advanced.value.open=false
 if(i>=0)editor.value?.scrollIntoView({block:'center'})
}
async function save(){
 if(!state.value)return
 const next=state.value.rules.slice(), item={...form.value}
 if(item.action!=='follow_target')clearRamp(item)
 if(editing.value<0)next.push(item);else next[editing.value]=item
 if(await send('save',next,editing.value<0?state.value.revision:revision.value))edit()
}
async function alter(i:number,remove=false){
 if(!state.value)return
 const next=state.value.rules.map(r=>({...r}))
 if(remove){if(!confirm('删除规则「'+next[i].name+'」？'))return;next.splice(i,1)}
 else next[i].enabled=!next[i].enabled
 if(await send('save',next))edit()
}
function review(rs:Rule[]){
 raw.value=JSON.stringify(rs,null,2)
 if(agent.value){agent.value.open=true;agent.value.scrollIntoView({block:'start'})}
}
async function importRules(append:boolean){
 try{
  const list=JSON.parse(raw.value)
  if(!Array.isArray(list)||!list.length||list.some(r=>!r||typeof r!=='object'))throw Error('请填写非空规则数组')
  if(!append){await send('validate',list);return}
  const items=list.map(r=>({...r,enabled:false}))
  if(await send('save',[...(state.value?.rules??[]),...items])){raw.value='';edit()}
 }catch(e){error.value=(e as Error).message}
}
onMounted(()=>{void refresh();timer=window.setInterval(()=>{if(!busy.value)void refresh()},1500)})
onBeforeUnmount(()=>{++seq;clearInterval(timer)})
</script>

<template>
<div class="auto-page">
 <section class="card">
  <div class="row">
   <h2 class="card-title">自动化规则 <span class="chip" :class="preference==='live'?'ok':'brand'">{{ state?modes[preference]:'连接中' }}</span></h2>
   <div class="chips">
    <a class="btn" href="./track.html" target="_blank" rel="noopener">3D 小车跟踪测试 ↗</a>
    <a class="btn" href="./track.html?scene=people" target="_blank" rel="noopener">3D 人物跟拍测试 ↗</a>
    <button v-if="preference!=='dry'" class="btn" :disabled="!state||busy" @click="send('dry')">试运行</button>
    <button v-if="preference!=='live'" class="btn primary" :disabled="!state||busy||!!state.conflict" @click="send('live')">恢复自动执行</button>
    <button v-if="preference!=='off'" class="btn danger" @click="send('off')">全部暂停</button>
   </div>
  </div>
  <p>{{enabled}} / {{state?.rules.length??0}} 条已启用 · <template v-if="preference==='live'">启用即生效，开机自动运行。按键规则需松开后再按。</template><template v-else-if="preference==='dry'">只记录日志，不执行动作。重启后仍为试运行。</template><template v-else>已暂停本页全部规则，保存和重启不会自动恢复。</template></p>
  <p v-if="state?.conflict" class="warn-text" role="alert">{{state.conflict}}</p>
  <p v-if="state?.motion_blocked" class="warn-text" role="status">多个移动按键同时按下，已暂停移动。请全部松开后再按。</p>
  <div class="chips">
   <span class="chip" :class="{ok:status?.mtkmbox?.handshake_ok}">{{ status?.mtkmbox?.handshake_ok?'串口在线':'等待串口' }}<template v-if="status?.mtkmbox?.active_baud_rate"> · {{status.mtkmbox.active_baud_rate===4000000?'400 万':status.mtkmbox.active_baud_rate}} 波特</template></span>
   <span class="chip">{{ frame?.model_id || '等待模型' }} · {{ frame?.boxes?.length??0 }} 个目标</span>
   <span v-if="state?.leased" class="chip brand">转圈许可生效</span>
   <button v-if="state?.draft" class="btn" @click="review(state.draft)">查看 Agent 草稿（{{ state.draft.length }}）</button>
  </div>
  <details v-if="status?.mtkmbox?.follow_link || state?.follow_stats" class="link-diag">
   <summary>跟踪与断触诊断</summary>
   <p>以下计数从对应服务启动时开始累计，重启后清零。无需开启截图调试。</p>
   <template v-if="status?.mtkmbox?.follow_link">
    <p>串口握手 {{status.mtkmbox.follow_link.handshakes}} 次 · 异常断开 {{status.mtkmbox.follow_link.disconnects}} 次 · 侧键 1 / 2 松开报告 {{status.mtkmbox.follow_link.side1_up}} / {{status.mtkmbox.follow_link.side2_up}} 次</p>
    <p>跟踪写入 {{status.mtkmbox.follow_link.writes}} 次 · 写忙跳过 {{status.mtkmbox.follow_link.busy}} 次 · 超时丢弃 {{status.mtkmbox.follow_link.expired}} 次 · 写入失败 {{status.mtkmbox.follow_link.failures}} 次</p>
    <p>单秒写入峰值 {{status.mtkmbox.follow_link.peak_per_second}} 次<template v-if="status.mtkmbox.follow_link.last_gap_us"> · 最近两次连续写入相隔 {{(status.mtkmbox.follow_link.last_gap_us/1000).toFixed(2)}} ms</template></p>
    <p v-if="status.mtkmbox.follow_link.last_fault" class="warn-text">最近异常（{{Math.floor(status.mtkmbox.follow_link.fault_age_ms/1000)}} 秒前） · {{status.mtkmbox.follow_link.last_fault}}</p>
   </template>
   <p v-if="state?.follow_stats">提前补偿 {{state.follow_stats.lead_frames}} 帧 · 取帧异常 {{state.follow_stats.vision_errors}} 次 · 按键读取超时 {{state.follow_stats.button_timeouts}} 次 · 回执未知 {{state.follow_stats.unconfirmed}} 次 · 请求拒绝 {{state.follow_stats.rejected}} 次</p>
   <p>复现前后对比计数。写忙表示该帧未写入，异常断开需检查 USB 和供电。仅凭重连无法判断盒子是否重启。</p>
  </details>
  <button class="text-btn" @click="$emit('open-curve')">曲线与克隆人手设置 ›</button>
  <p v-if="state && !state.rules.length" class="empty">暂无规则。下方可添加规则，也可先选择试运行。</p>
  <div v-for="(r,i) in state?.rules" :key="r.name" class="row entry">
   <div><strong>{{ r.name }}</strong> <span class="chip" v-if="r.plugin">{{r.plugin.name}}</span>
    <p>{{buttons[r.button]}} · {{conditions[r.when]}} <template v-if="r.when!=='button'"> · {{r.class_id<0?'全部类别':'类别 '+r.class_id}} · {{r.roi?'中心 '+r.roi+' × '+r.roi:'全部检测区域'}}</template> → {{actions[r.action]}} · {{r.cooldown_ms?'冷却 '+r.cooldown_ms+' ms':'无冷却'}}<template v-if="r.when!=='button'"> · {{r.frames}} 帧确认</template><template v-if="r.action==='follow_target'"> · 随机半径 {{r.radius_px??0}} px · X ×{{r.scale_x??1}} / Y ×{{r.scale_y??1}}<template v-if="r.slowdown_px"> · {{r.slowdown_px}} px 内减速 · {{r.stop_px??4}} px 内停止 · 强度 {{r.slowdown_power??1}}</template><template v-if="r.lead_ms"> · 自动提前 ≤ {{r.lead_ms}} ms</template> · 防过冲{{r.anti_overshoot?'开启':'关闭'}}</template></p>
    <p v-if="state?.blocked?.[i]" class="warn-text">{{state.blocked[i]}}</p>
   </div>
   <div class="chips">
    <button class="rule-switch" type="button" role="switch" :aria-label="'启用规则 '+r.name" :aria-checked="r.enabled" :disabled="busy||!!state?.blocked?.[i]" @click="alter(i)"><span></span>{{r.enabled?'已启用':'已停用'}}</button>
    <button class="btn" @click="edit(i)">编辑</button>
    <button class="btn danger" :disabled="busy" @click="alter(i,true)">删除</button>
   </div>
  </div>
 </section>
 <div v-if="error||notice" role="status" class="message" :style="{color:error?'var(--danger)':'var(--ok)'}">{{error||notice}}</div>
 <form ref="editor" class="card" @submit.prevent="save" @invalid.capture="revealInvalid">
  <div class="row"><h3 class="card-title">{{editing<0?'新建规则':'编辑规则'}}</h3>
   <label><input type="checkbox" v-model="form.enabled"> 保存后启用</label>
  </div>
  <div class="fields">
   <label>名称<input v-model.trim="form.name" required maxlength="48" placeholder="例如：侧键跟踪"></label>
   <label>执行动作<select v-model="form.action" @change="changeAction"><option v-for="(v,k) in actions" :key="k" :value="k">{{v}}</option></select></label>
   <label>物理按键<select v-model="form.button"><option v-for="(v,k) in buttons" :disabled="k==='none' && (form.action==='follow_target'||form.action==='circle_test'||form.when==='button')" :key="k" :value="k">{{v}}{{k==='none'?'':' · 按住'}}</option></select></label>
   <label v-if="form.action!=='follow_target' && form.action!=='start_detection'">触发条件<select v-model="form.when"><option v-for="(v,k) in conditions" :key="k" :value="k" :disabled="(k==='absent'&&form.action==='circle_test')||(k==='button'&&form.button==='none')">{{v}}</option></select></label>
   <label>重新触发<select :value="customCooldown?'custom':'immediate'" @change="changeCooldown">
    <option value="immediate">立即触发（无冷却）</option><option value="custom">自定义冷却</option>
   </select></label>
   <label v-if="customCooldown">冷却时间（ms）<input type="number" required min="1" max="3600000" v-model.number="form.cooldown_ms"></label>
  </div>
  <p v-if="form.action==='follow_target'">按住优先跟踪当前目标。目标消失后，自动选择离中心最近的符合条件的目标。没有目标时等待，松键即停。{{form.frames===1?'新目标首帧即可跟踪。':'新目标需连续识别 '+form.frames+' 帧。'}}冷却仅影响重新按键。{{form.anti_overshoot?'防过冲已开启，会等待画面反馈。':''}}</p>
  <p v-else>冷却决定两次触发之间的最短间隔。条件持续满足时只触发一次。<template v-if="form.when==='absent'">目标消失前需先观察到目标。</template></p>
  <p v-if="form.action==='circle_test'" class="warn-text">按住物理按键时发送真实 km.move，相对位移半径 160，最多 30 秒。请先松开再按下。</p>
  <p v-if="conflict && form.name" role="alert" class="warn-text">{{conflict}}</p>
  <details v-if="form.when!=='button'" class="advanced" ref="advanced">
   <summary>高级设置 <span>{{form.roi?'中心 '+form.roi+' × '+form.roi:'全部检测区域'}} · {{form.frames}} 帧确认<template v-if="form.action==='follow_target'"> · 移动倍率 X ×{{form.scale_x}} / Y ×{{form.scale_y}}</template></span></summary>
   <div class="fields">
    <label>类别 ID（-1 为全部）<input type="number" required min="-1" max="65535" v-model.number="form.class_id"></label>
    <label>最低置信度<input type="number" required min="0" max="1" step=".01" v-model.number="form.score"></label>
    <label>中心筛选边长（px）<input type="number" required min="0" max="8192" v-model.number="form.roi" aria-describedby="roi-help"></label>
    <label>最少目标数<input type="number" required min="1" max="1000" v-model.number="form.count"></label>
    <label>连续确认帧数<input type="number" required min="1" max="60" v-model.number="form.frames"></label>
   </div>
   <p id="roi-help">以{{form.action==='follow_target'?'检测裁剪区':'输入画面'}}中心为基准，只接收框中心落在正方形内的目标。填 160 表示正中 160 × 160 像素，填 0 表示不过滤。此设置不改变采集范围。</p>
   <p>仅统计不同帧中的真实检测框。1 帧确认响应快，单帧误检也会触发。{{form.action==='follow_target'?'按实际输入帧率调整采样。':'每 50 ms 采样一次。'}}</p>
   <MotionSettings v-if="form.action==='follow_target'" :key="editing" :draft="form" :frame="frame" />
  </details>
  <div class="chips"><button class="btn primary" type="submit" :disabled="busy||!state||!!conflict">{{editing<0?'添加规则':'保存修改'}}</button><button class="btn" type="button" @click="edit()">重置</button></div>
 </form>
 <details class="card" ref="agent">
  <summary>规则 JSON 与 AI Agent</summary>
  <p>Agent 令牌有效期 1 小时，重新生成后旧令牌失效。请仅在可信局域网使用。</p>
  <div class="chips" style="margin-bottom:12px">
   <label><input type="checkbox" value="validate" v-model="scopes"> 校验规则</label>
   <label><input type="checkbox" value="propose" v-model="scopes"> 提交草稿</label>
   <label><input type="checkbox" value="events" v-model="scopes"> 读取日志</label>
  </div>
  <div class="chips"><button class="btn" :disabled="!scopes.length" @click="send('token')">生成临时令牌</button><button class="btn danger" @click="send('revoke')">撤销令牌</button><button class="btn" @click="review(state?.rules??[])">导出规则到编辑框</button></div>
  <input v-if="token" readonly :value="token" @focus="($event.target as HTMLInputElement).select()" aria-label="临时令牌">
  <p v-if="state && Date.parse(state.expires)>Date.now()">有效至 {{new Date(state.expires).toLocaleTimeString()}}</p>
  <p>POST /api/v1/automation/agent · 草稿仅保存在内存。导入会追加为停用规则，保留原有规则。</p>
  <textarea v-model="raw" spellcheck="false" rows="10" aria-label="规则 JSON" placeholder="粘贴 JSON 规则数组"></textarea>
  <div class="chips"><button class="btn" @click="importRules(false)">校验</button><button class="btn primary" @click="importRules(true)">追加为停用规则</button><button class="btn" v-if="state?.draft" @click="send('dismiss')">清除草稿</button></div>
 </details>
</div>
</template>
<style scoped>
.link-diag{margin:12px 0;font-size:14px}
.link-diag summary{cursor:pointer;font-weight:600}
.auto-page{display:grid;gap:16px;min-width:0}
.auto-page .card{min-width:0;overflow-wrap:anywhere}
.row{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap}
.fields{display:grid;gap:12px;grid-template-columns:repeat(auto-fit,minmax(min(180px,100%),1fr));margin:16px 0}
label,p,.entry{font-size:13px;line-height:1.65}
label,p{color:var(--text-muted)}
.fields label{display:grid;gap:5px;min-width:0}
input:not([type=checkbox]),select,textarea{width:100%;min-width:0;background:var(--bg-elev);border:1px solid var(--border);color:var(--text);padding:10px;border-radius:8px;font:inherit}
textarea{font:13px/1.5 var(--mono);resize:vertical;margin-bottom:10px}
.entry{border-top:1px solid var(--border);padding:12px 0;margin-top:10px}
.entry p{margin:4px 0 0}
.rule-switch{display:flex;align-items:center;gap:8px;color:var(--text-muted);background:transparent;border:0;cursor:pointer;font:inherit;padding:8px 4px}
.rule-switch span{display:flex;align-items:center;width:36px;height:21px;border-radius:20px;padding:3px;background:var(--text-muted);box-sizing:border-box}
.rule-switch span::before{content:"";height:15px;width:15px;background:white;border-radius:50%}
.rule-switch[aria-checked=true]{color:var(--ok)}
.rule-switch[aria-checked=true] span{background:var(--ok);justify-content:flex-end}
.rule-switch:disabled{cursor:not-allowed;opacity:.55}
.empty{background:var(--card-2);border-radius:10px;padding:15px;margin-bottom:0}
.warn-text{color:var(--warn)}
summary{cursor:pointer;font-weight:700}
.message{position:sticky;top:8px;z-index:5;padding:12px;border-radius:10px;background:var(--card-2);box-shadow:var(--shadow)}
details.card input{margin-top:10px}
.advanced{border-block:1px solid var(--border);margin:16px 0}
.advanced summary{padding:14px 0;font-size:14px}
.advanced summary::marker{color:var(--accent)}
.advanced summary span{margin-left:8px;font-size:13px;font-weight:400;color:var(--text-muted)}
.advanced[open] .fields{margin-top:0}
@media(max-width:600px){.advanced summary span{display:block;margin:5px 0 0 16px}}
</style>

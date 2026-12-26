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
import { computed, ref, toRef } from 'vue'
import type { DetectionFrame } from '../types'
import { clearRamp, defaults, type Rule } from '../utils/automation'
import MoveScale from './MoveScale.vue'

// The parent owns an editable copy. Never bind these fields to a live rule.
const props = defineProps<{ draft: Rule; frame: DetectionFrame | null; compact?: boolean }>()
const form = toRef(props, 'draft')
const expanded = ref(true)
const slowing = computed({
  get: () => form.value.slowdown_px != null,
  set: on => on ? resetRamp() : clearRamp(form.value),
})
function resetRamp(){
 Object.assign(form.value,defaults)
}
const maxStop=computed(()=>Math.min(32,Math.max(0,(form.value.slowdown_px||40)-1)))
const ramp=computed(()=>{
 const {slowdown_px:start,stop_px:stop,slowdown_power:power,reverse_damping_pct:reverse}=form.value
 if(!slowing.value||!start||!Number.isInteger(start)||start<5||start>8192||
   stop==null||!Number.isInteger(stop)||stop<0||stop>maxStop.value||
   power==null||!Number.isFinite(power)||power<.5||power>2||
   reverse==null||!Number.isInteger(reverse)||reverse<0||reverse>100)return
 const gain=(px:number)=>px<=stop?0:Math.pow(px/start,power)
 const preview=[...new Set([start,Math.round(start/2),Math.round(start/4),stop])].filter(px=>px>=stop).map(px=>{
  const format=(n:number)=>Number((n*gain(px)).toFixed(4))
  return {px,x:format(form.value.scale_x??1),y:format(form.value.scale_y??1)}
 })
 const line=(reversed:boolean)=>{
  const steps=Math.min(120,start-stop)
  const points=['0,100',400*stop/start+',100']
  for(let i=1;i<=steps;i++){
   const px=stop+1+(start-stop-1)*(i-1)/Math.max(1,steps-1)
   const factor=reversed?1-reverse/100*(1-px/start):1
   points.push((400*px/start).toFixed(2)+','+(100-100*gain(px)*factor).toFixed(2))
  }
  return points.join(' ')
 }
 return {preview,normal:line(false),reverse:!form.value.anti_overshoot&&reverse?line(true):'',stopWidth:400*stop/start}
})
</script>
<template>
  <div class="motion-settings">
    <MoveScale v-model:scale-x="form.scale_x" v-model:scale-y="form.scale_y"
     :width="frame?.source_width??0" :height="frame?.source_height??0" />
    <button v-if="compact" type="button" class="more" :aria-expanded="expanded" @click="expanded = !expanded">
      <span>更多移动参数</span>
      <small>{{slowing ? '近中心减速 ' + form.slowdown_px + ' px' : '固定倍率'}} · {{form.lead_ms ? '提前 ≤ ' + form.lead_ms + ' ms' : '提前量关闭'}}</small>
      <span aria-hidden="true">{{expanded ? '−' : '+'}}</span>
    </button>
    <div v-show="expanded" class="extra" @invalid.capture="expanded = true">
    <label class="radius">随机半径（px，0 为框中心）<input type="number" required min="0" max="32" v-model.number="form.radius_px"></label>
    <label class="overshoot"><input type="checkbox" :checked="!!form.lead_ms" @change="form.lead_ms=($event.target as HTMLInputElement).checked?20:0"> 自适应提前量</label>
    <template v-if="form.lead_ms !== undefined && form.lead_ms !== 0">
     <label class="time-limit">提前时间上限（ms）<input type="number" required min="1" max="40" step="1" v-model.number="form.lead_ms"></label>
     <p>建议从 20 ms 开始。按采集到决策的耗时和近期写入耗时自动调整。只有同一目标持续远离中心时才提前，减速时收小，急停、反向或换目标时清零。出现摆动可降至 10 ms。</p>
    </template>
    <p v-else>适合移动中的小车。按真实检测框估算速度和加速度，每个有效帧最多发送一次。</p>
    <label class="overshoot"><input type="checkbox" v-model="form.anti_overshoot"> 防过冲</label>
    <p>{{form.anti_overshoot?'等待画面反馈后再移动，快速反向时降低倍率。反馈较慢时，动作间隔会增大。':'写入确认后按有效新帧跟踪，不额外等待画面变化。'}}</p>
    <section class="ramp">
     <label class="overshoot"><input type="checkbox" v-model="slowing"> 近中心减速</label>
     <p>越靠近中心，移动幅度越小，有助于减少反复越过中心和绕圈。</p>
     <template v-if="slowing">
      <div class="ramp-layout">
       <div class="ramp-controls">
        <label>减速起始距离（px）<input type="number" required min="5" max="8192" step="1" v-model.number="form.slowdown_px"></label>
        <label>中心停止范围（px）<input type="number" required min="0" :max="maxStop" step="1" v-model.number="form.stop_px"></label>
        <p v-if="form.stop_px!=null&&form.stop_px>maxStop" role="alert" class="warn-text">停止范围须小于起始距离，最大可填 {{maxStop}} px。</p>
        <label>减速强度<input type="number" required min="0.5" max="2" step="any" v-model.number="form.slowdown_power"></label>
        <p>范围 0.5～2。设为 1 时按距离等比例减速，数值越大，靠近中心时越慢。</p>
        <label>反向减速上限（%）<input type="number" required min="0" max="100" step="1" :disabled="form.anti_overshoot" v-model.number="form.reverse_damping_pct"></label>
        <p>{{form.anti_overshoot?'防过冲已接管反向修正，此项暂不生效。':'100 ms 内反向时额外减速，越接近中心效果越强。填 0 可取消这项修正。'}}</p>
        <button class="btn" type="button" @click="resetRamp">恢复减速默认值</button>
       </div>
       <div v-if="ramp" class="ramp-plot">
        <div class="legend"><strong>倍率预览</strong><span>常规</span><span v-if="ramp.reverse">快速反向</span></div>
        <div class="plot-frame">
         <svg viewBox="0 0 400 100" preserveAspectRatio="none" role="img" aria-label="距离与倍率关系图">
          <rect :width="ramp.stopWidth" height="100" fill="currentColor" opacity=".12"/>
          <path d="M0 0H400 M0 50H400 M0 100H400 M100 0V100 M200 0V100 M300 0V100" fill="none" stroke="currentColor" stroke-opacity=".27" stroke-dasharray="3 4"/>
          <polyline :points="ramp.normal" fill="none" stroke="var(--accent)" stroke-width="2.5" vector-effect="non-scaling-stroke"/>
          <polyline v-if="ramp.reverse" :points="ramp.reverse" fill="none" stroke="var(--ok)" stroke-dasharray="6 4" stroke-width="2" vector-effect="non-scaling-stroke"/>
         </svg>
         <span>完整倍率</span><span>50%</span><span>0</span>
        </div>
        <div class="plot-axis"><span>中心</span><span>{{form.slowdown_px}} px</span></div>
        <p>超过起始距离使用完整倍率。下方显示常规倍率，实际位移取整。</p>
        <div class="gain-grid">
         <div v-for="g in ramp.preview" :key="g.px"><b>{{g.px}} px</b><span v-if="g.px===(form.stop_px??4)">停止</span><span v-else>X ×{{g.x}}　Y ×{{g.y}}</span></div>
        </div>
       </div>
       <p v-else class="warn-text">请检查距离、强度和百分比的取值范围。</p>
      </div>
     </template>
    </section>
    <p>3D 固定中心模式。320 × 320 的中心为 (160, 160)。每次按住只取一次随机偏移。单轴偏差在 {{slowing?(form.stop_px??4):2}} px 内时该轴不移动，偏离后自动修正。</p>
    </div>
  </div>
</template>
<style scoped>
.more{display:flex;align-items:center;gap:10px;flex-wrap:wrap;width:100%;text-align:left;background:none;border:none;font:inherit;font-size:14px;color:var(--text);cursor:pointer;padding:10px 0}
.more small{color:var(--text-muted);margin-right:auto}
.extra > p{margin:5px 0 12px}
.extra > .overshoot{margin-top:14px;min-height:28px;font-weight:550}
.extra > .overshoot + .time-limit{margin:8px 0}
.radius,.time-limit{display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin:12px 0}
label,p{font-size:13px;line-height:1.65;color:var(--text-muted)}
input[type=number]{width:100px;box-sizing:border-box;background:var(--bg-elev);border:1px solid var(--border);color:var(--text);padding:10px;border-radius:8px;font:inherit}
.warn-text{color:var(--warn)}
.ramp{padding:14px;background:var(--card-2);border-radius:10px;margin-top:14px}
.ramp p{margin:8px 0 0}
.ramp-layout{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(285px,100%),1fr));gap:16px;margin-top:16px}
.ramp-controls{display:grid;gap:12px;align-content:start;min-width:0}
.ramp-controls label,.legend,.plot-axis{display:flex;align-items:center;gap:8px;justify-content:space-between;flex-wrap:wrap}
.ramp-controls input[type=number]{width:96px;box-sizing:border-box}
.ramp-controls p{margin:-6px 0 0;font-size:12px}
.ramp-controls button{justify-self:start}
.ramp-plot{min-width:0;padding:14px 12px 0;border:1px solid var(--border);border-radius:10px}
.legend,.plot-axis,.plot-frame{font-size:12px;color:var(--text-muted)}
.legend strong{margin-right:auto;color:var(--text);font-size:14px}
.legend span:before{content:"";display:inline-block;width:14px;border-top:2px solid var(--accent);vertical-align:middle;margin-right:5px}
.legend span+span:before{border-top:2px dashed var(--ok)}
.plot-frame{position:relative;margin:22px 4px 8px 58px}
.plot-frame svg{width:100%;height:128px;display:block;overflow:visible}
.plot-frame span{position:absolute;right:calc(100% + 8px);top:0;transform:translateY(-50%);white-space:nowrap}
.plot-frame span:nth-of-type(2){top:50%}
.plot-frame span:nth-of-type(3){top:100%}
.plot-axis{margin-left:58px}
.gain-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(155px,100%),1fr));gap:6px;margin:12px 0}
.gain-grid div{display:grid;gap:4px;padding:10px;background:var(--bg-elev);border-radius:7px;font-size:13px;font-variant-numeric:tabular-nums}
.gain-grid b{color:var(--accent-warm)}
.overshoot{display:flex;gap:8px;align-items:center;cursor:pointer;color:var(--text)}
</style>

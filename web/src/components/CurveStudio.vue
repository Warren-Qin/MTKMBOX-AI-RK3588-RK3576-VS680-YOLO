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
import {computed, ref, shallowRef} from 'vue'
import {decode,encode,fit,fromBackup,measure,speedModel,type Point,type Trial} from '../utils/personalCurve'
const props=defineProps<{locked:boolean; supported:boolean; existing:boolean; online:boolean}>()
const emit=defineEmits<{install:[model:string]}>()
const file=ref<HTMLInputElement>()
const arena=ref<HTMLElement>()
const samples=shallowRef<Trial[]>([])
const coverage=computed(()=>new Set(samples.value.map(t=>t.key)).size)
const playing=ref(false), started=ref(false), missed=ref(0), streak=ref(0), best=ref(0)
const hint=ref('先点蓝色起点，再按平时的速度依次点击任意橙色球。')
const ratio=ref(1), speed=ref(1), index=ref(0), preview=ref(120)
const base=shallowRef<Uint8Array>(), error=ref('')
const scaled=computed(()=>base.value && speedModel(base.value,speed.value))
const templates=computed(()=>scaled.value?decode(scaled.value):[])
const current=computed(()=>templates.value[index.value])
const signature=computed(()=>scaled.value && Array.from(scaled.value.slice(-4)).reverse().map(b=>b.toString(16).padStart(2,'0')).join('').toUpperCase())
const total=computed(()=>templates.value.reduce((sum,t)=>sum+t.count,0))
const avg=computed(()=>Math.round(samples.value.reduce((sum,t)=>sum+t.duration,0)/Math.max(1,samples.value.length)))
const accuracy=computed(()=>Math.round(100*samples.value.length/Math.max(1,missed.value+samples.value.length)))
let points:Point[]=[], scale=1
type Ball={x:number;y:number;r:number;small:boolean}
const balls=ref<Ball[]>([])
const testing=ref(false), trialDistance=ref(35), result=ref(''), measured=ref(0)
let testId=0, originX=0, originY=0, delta=0, vertical=0, edge=false
function watchTest(e:PointerEvent){
  if(!testing.value)return
  delta=e.clientX-originX
  vertical=Math.max(vertical,Math.abs(e.clientY-originY))
  if(e.clientX>=window.innerWidth-2)edge=true
}
function endTest(){
  if(!testing.value)return
  ++testId
  testing.value=false
  result.value='测试结束。测量时请保持鼠标静止并按住中键，等待显示结果。'
}
async function sample(e:PointerEvent){
  if(e.button!==1||e.pointerType!=='mouse'||testing.value||!props.online||props.locked)return
  const id=++testId
  const box=e.currentTarget as HTMLElement
  box.setPointerCapture(e.pointerId)
  originX=e.clientX
  originY=e.clientY
  delta=vertical=measured.value=0
  edge=false
  testing.value=true
  result.value='请保持鼠标静止，继续按住中键…'
  try{
    await new Promise(resolve=>setTimeout(resolve,180))
    if(id!==testId||!box.hasPointerCapture(e.pointerId)||!document.hasFocus()||props.locked)return
    const response=await fetch('/api/v1/mtkmbox/curve',{method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({op:trialDistance.value===35?'try_short':'try_long'}),signal:AbortSignal.timeout(1500)})
    const data=await response.json()
    if(!response.ok||!data.ok) throw Error(data.error||'未确认动作，请松开后重试')
    await new Promise(resolve=>setTimeout(resolve,1250))
    if(id!==testId)return
    const value=trialDistance.value/delta
    if(edge||delta<3||vertical>Math.max(8,delta*.2)||value<.2||value>16)
      throw Error('未得到有效位移，请在源电脑上测试，鼠标远离屏幕边缘并保持静止。')
    measured.value=Math.round(value*1000)/1000
    result.value='已向右移动 '+delta.toFixed(1)+' px，估算 '+measured.value+' counts/px。可松开中键。'
  }catch(e){
    if(id===testId) result.value=(e as Error).message
  }finally{
    if(id===testId)testing.value=false
  }
}
function pause(){
  endTest()
  playing.value=started.value=false
  points=[]
  balls.value=[]
}
defineExpose({pause})
function start(){
  if(samples.value.length>=144 && coverage.value>=12) return
  playing.value=true
  hint.value='点击蓝色起点开始，使用连接透传盒子的鼠标。'
}
function reset(){
  if((base.value||samples.value.length) && !window.confirm('将丢弃本页的采样和预览，设备模板保持不变。继续吗？')) return
  pause()
  samples.value=[]
  missed.value=best.value=streak.value=0
  base.value=undefined
  error.value=''
  start()
}
function arrange(origin:Point){
  const {clientWidth:w,clientHeight:h}=arena.value!
  scale=Math.max(.32,Math.min(1,(Math.min(w,h)/2-43)/240))
  const options:Ball[]=[]
  for(let n=0;n<240&&options.length<4;n++){
    const small=options.length%2===1,r=small?16:25
    const a=Math.random()*2*Math.PI,d=scale*[90,160,240][Math.floor(Math.random()*3)]
    const x=origin[0]+d*Math.cos(a),y=origin[1]+d*Math.sin(a)
    if(x<r+4||x>w-r-4||y<r+4||y>h-r-4||options.some(b=>Math.hypot(b.x-x,b.y-y)<b.r+r+10)) continue
    options.push({x,y,r,small})
  }
  balls.value=options
  points=[origin]
}
function point(e:PointerEvent):Point{
  const r=arena.value!.getBoundingClientRect()
  return [e.clientX-r.left,e.clientY-r.top,e.timeStamp]
}
function move(e:PointerEvent){
  if(!started.value||e.pointerType!=='mouse')return
  const raw=e.getCoalescedEvents?.()
  for(const evt of raw?.length?raw:[e]){
    const p=point(evt)
    if(p[2]>points[points.length-1][2] && points.length<4096)points.push(p)
  }
}
function hit(e:PointerEvent){
  if(!playing.value||e.button!==0)return
  if(e.pointerType!=='mouse'){hint.value='请使用鼠标采样，触屏可导入已有模型。';return}
  const p=point(e)
  if(!started.value){
    if(Math.hypot(p[0]-arena.value!.clientWidth/2,p[1]-arena.value!.clientHeight/2)>26)return
    started.value=true
    hint.value='点击任意橙色球，尽量覆盖不同方向和距离。'
    arrange(p)
    return
  }
  const ball=balls.value.find(b=>Math.hypot(b.x-p[0],b.y-p[1])<=b.r)
  const trial=ball&&measure([...points,p],[ball.x,ball.y,0],ball.small,scale)
  if(trial){
    samples.value=[...samples.value,trial]
    best.value=Math.max(best.value,++streak.value)
    hint.value=coverage.value<12?'继续变换方向和距离，覆盖 12 组后可提前生成。':'可提前生成，完成 144 次能提供更多样本。'
  }else{
    missed.value++
    streak.value=0
    hint.value=ball?'本次轨迹点不足或有停顿，请自然移动后点击。':'未命中，本次不计入样本。'
  }
  if(samples.value.length>=144 && coverage.value>=12) generate()
  else arrange(p)
}
function generate(){
  pause()
  try{
    base.value=fit(samples.value,ratio.value)
    speed.value=1
    index.value=0
    error.value=''
  }catch(e){error.value=(e as Error).message}
}
async function importFile(e:Event){
  const input=e.target as HTMLInputElement, f=input.files?.[0]
  input.value=''
  if(!f)return
  try{
    if(f.size>512*1024)throw Error('模型文件过大')
    const imported=f.name.toLowerCase().endsWith('.json')?fromBackup(await f.text()):
      {base:new Uint8Array(await f.arrayBuffer()),speed:1}
    decode(imported.base)
    pause()
    index.value=0
    speed.value=imported.speed
    base.value=imported.base
    samples.value=[]
    missed.value=streak.value=best.value=0
    error.value=''
  }catch(err){error.value=(err as Error).message}
}
function download(json=false){
  if(!scaled.value||!base.value)return
  const data=json?JSON.stringify({format:'mtkmbox-pcurve-v1',version:1,sig:signature.value,
    speedMul:speed.value,token:encode(scaled.value),baseToken:encode(base.value),tplCount:templates.value.length}):new Uint8Array(scaled.value)
  const a=document.createElement('a')
  a.href=URL.createObjectURL(new Blob([data],{type:json?'application/json':'application/octet-stream'}))
  a.download='mtkmbox-'+signature.value+(json?'.json':'.pstr')
  a.click()
  setTimeout(()=>URL.revokeObjectURL(a.href),1000)
}
const chart=computed(()=>{
  const path=current.value?.path||[]
  const steps=path.slice(1).map(([t,u,v],i)=>Math.hypot(u-path[i][1],v-path[i][2])/(t-path[i][0]))
  const peak=Math.max(1,...steps)
  const line=path.map(([,u,v])=>[200+(u-.5)*preview.value,51+v*preview.value].join(','))
  const velocity=steps.flatMap((s,i)=>[path[i][0],path[i+1][0]].map(t=>[30+t*340,155-39*s/peak].join(',')))
  return {line:line.join(' '),velocity:velocity.join(' '),ticks:path.map(p=>p[0]).join(';'),
    animation:line.map(p=>p.replace(',',' ')).join(';')}
})
</script>
<template>
  <section class="studio">
    <div class="row">
      <button v-if="!playing&&!base" class="primary" type="button" @click="start">{{ samples.length?'继续校准':'开始校准' }}</button>
      <button v-if="playing" type="button" @click="pause">暂停</button>
      <button v-if="samples.length&&!base" type="button" :disabled="coverage<12" @click="generate">生成模型</button>
      <button v-if="base||samples.length" type="button" @click="reset">重新校准</button>
      <button type="button" @click="file?.click()">导入模型</button>
      <input ref="file" type="file" accept=".pstr,.json" hidden @change="importFile"/>
    </div>
    <div v-if="error" role="alert">{{ error }}</div>
    <template v-if="!base">
      <div class="row"><b>有效采样 {{ samples.length }} / 144</b><span>覆盖 {{ coverage }} / 48 组</span>
        <span v-if="samples.length">命中 {{ accuracy }}% · 最高连击 {{ best }} · 平均 {{ avg }} ms</span>
      </div>
      <progress :value="samples.length" max="144"></progress>
      <div v-if="playing" ref="arena" class="arena" @pointerdown.prevent="hit" @pointermove="move">
        <i v-if="!started" class="origin"></i>
        <i v-for="(b,i) in balls" :key="i" :style="{left:b.x+'px',top:b.y+'px',width:b.r*2+'px',height:b.r*2+'px'}"></i>
      </div>
      <div v-else class="notice">请在连接透传盒子的电脑上打开本页。采样只在当前浏览器内处理，刷新页面会丢失未导出的模型。已有官网模型可直接导入 .pstr 或 .json。</div>
      <div>{{ hint }}</div>
      <label>位移比例（每像素对应的 counts） <input type="number" v-model.number="ratio" min="0.2" max="16" step="0.1"/></label>
    </template>
    <template v-else-if="current">
      <div class="row"><b>个人曲线图谱</b> {{ templates.length }} 个模板 · {{ total }} 次采样 · {{ signature }}</div>
      <svg viewBox="0 0 400 170" role="img" aria-label="个人轨迹和速度变化预览">
        <text x="12" y="18">轨迹 · {{ preview }} counts</text>
        <path :d="'M'+(200-preview/2)+' 51h'+preview" stroke="#91a0b8" stroke-dasharray="4 3"/>
        <polyline :points="chart.line" stroke="#ff8046" stroke-width="2" fill="none"/>
        <circle :key="chart.animation+current.duration" r="5" fill="#ffb077">
          <animateTransform attributeName="transform" type="translate" :values="chart.animation" :keyTimes="chart.ticks" :dur="Math.max(1.4,current.duration/250)+'s'" repeatCount="indefinite"/>
        </circle>
        <text x="12" y="100">相对速度 · 模板耗时 {{ current.duration }} ms</text>
        <path d="M30 155H370" stroke="#52627c"/>
        <polyline :points="chart.velocity" stroke="#51e2c1" stroke-width="2" fill="none"/>
      </svg>
      <div class="row">
        <button type="button" @click="index=(index+1)%templates.length">换一条 {{ index+1 }}/{{ templates.length }}</button>
        <button type="button" @click="preview=35">短距预览</button><button type="button" @click="preview=240">长距预览</button>
      </div>
      <label class="speed">整体速度 <input type="range" min=".8" max="20" step=".05" v-model.number="speed"/><b>{{ speed.toFixed(2) }}×</b></label>
      <div class="row"><button v-for="v in [1,1.5,2,3,5,10,20]" :key="v" type="button" @click="speed=v">{{ v }}×</button></div>
      <div>预览为慢放，不会移动鼠标。调整速度只改变模板耗时，写入前可导出备份。</div>
      <div class="row">
        <button type="button" class="primary" :disabled="locked||!supported" @click="scaled&&emit('install',encode(scaled))">{{ existing?'覆盖并启用':'写入并启用' }}</button>
        <button type="button" @click="download()">导出 .pstr</button>
        <button type="button" @click="download(true)">备份 .json</button>
      </div>
      <div v-if="!supported">尚未确认盒子支持个人模板，暂时只能导入、校准和导出。</div>
    </template>
    <details v-if="!playing" class="test">
      <summary>实测位移比例与试手感</summary>
      <div>使用接入透传盒子的电脑。测试使用盒子当前已生效的曲线。选好距离，在下方区域左侧按住中键约 2 秒，指针会向右移动一次。请先确认中键没有绑定其他动作。</div>
      <div class="row">
        <button type="button" v-for="d in [35,240]" :key="d" :disabled="testing" :aria-pressed="trialDistance===d"
          @click="trialDistance=d;result='';measured=0">{{ d===35?'短距':'长距' }} · {{ d }} counts</button>
      </div>
      <div class="pad" @pointerdown.prevent="sample" @pointermove="watchTest" @lostpointercapture="endTest"
        @pointerup="endTest" @pointercancel="endTest" @auxclick.prevent @mousedown.prevent>
        {{ !online?'等待串口连接':testing?'测量中…':'在此按住中键　→' }}
      </div>
      <div role="status">{{ result }}</div>
      <button v-if="measured&&!base" type="button" @click="ratio=measured">将实测比例用于本次采样</button>
    </details>
  </section>
</template>
<style scoped>
.test{border-top:1px solid var(--border,#ffffff28);padding:10px 0}
.test summary{cursor:pointer;color:var(--text,#fff);font-weight:600}
.test[open]>div{margin-top:10px}
.pad{padding:22px 12px;background:var(--bg,#08172b);border:1px dashed #7d99af;border-radius:9px;user-select:none;touch-action:none}
.studio{display:grid;gap:10px;min-width:0}
.row,.speed{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.row b,.speed b{color:var(--text,#fff)}
.studio progress{width:100%;height:6px;accent-color:var(--accent,#ffbf2d)}
.studio input[hidden]{display:none}
.studio input[type=number]{display:inline-block;width:82px}
.studio input[type=range]{flex:1;min-width:80px;accent-color:var(--accent,#ffbf2d);padding:0}
.arena,.studio svg{width:100%;border-radius:12px;background:#0a1422}
.arena{height:clamp(220px,45dvh,530px);position:relative;touch-action:none;user-select:none;overflow:hidden;background-image:linear-gradient(#b7dfff0e 1px,transparent 1px),linear-gradient(90deg,#b7dfff0e 1px,transparent 1px);background-size:28px 28px;cursor:crosshair}
.arena i{position:absolute;transform:translate(-50%,-50%);border-radius:50%;background:radial-gradient(circle at 35% 30%,#fff7c8,#ff773b 35%,#ce360e 75%);box-shadow:0 0 18px #ff6c373d;pointer-events:none}
.arena .origin{background:radial-gradient(circle at 35% 30%,#fff,#4cc1ff 38%,#1965db 75%);width:52px;height:52px;left:50%;top:50%}
.studio svg{max-height:245px;font:11px system-ui;fill:#d4e2ef}
.notice{padding:14px;border-radius:10px;background:var(--bg,#ffffff0d)}
</style>

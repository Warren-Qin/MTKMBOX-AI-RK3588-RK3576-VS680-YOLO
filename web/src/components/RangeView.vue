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
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import type { DetectionFrame } from '../types'
import { canvasAligned, fieldCssSize, fieldPixels, pointerPosition, estimate, sphere, steps, validStep, type XY, type Pattern } from '../utils/range'
import { drawHall, drawSphere } from '../utils/rangeScene'

const props=defineProps<{frame:DetectionFrame|null}>()
defineEmits<{(e:'rules'):void}>()
type Rule = {name:string;action:string;button:string;scale_x?:number;scale_y?:number}
type Snapshot = {rules:Rule[];revision:number;mode:string}
type Stage='idle'|'center'|'arming'|'ready'|'holding'|'measure'|'release'|'result'|'game'|'score'
const stage=ref<Stage>('idle')
const board=ref<Snapshot>()
const matches=computed(()=>board.value?.rules.filter(r=>r.action==='follow_target')??[])
const selected=ref('')
const calibrationButtons={
 middle:{label:'中键（按下滚轮）',mask:4},
 left:{label:'左键',mask:1},
 right:{label:'右键',mask:2}
}
const button=ref<keyof typeof calibrationButtons>('middle')
const trigger=computed(()=>calibrationButtons[button.value])
const samples=ref<XY[]>([])
const result=computed(()=>estimate(samples.value))
const message=ref(''),busy=ref(false),saved=ref(false)
const panel=ref<HTMLElement>(), hall=ref<HTMLCanvasElement>(), field=ref<HTMLCanvasElement>()
const pattern=ref<Pattern>('horizontal')
const play=ref(0),hits=ref(0),shots=ref(0),seconds=ref(20)
const active=computed(()=>!['idle','score','result'].includes(stage.value))
const measuring=computed(()=>active.value && stage.value!=='game')
const centerHint=computed(()=>({
 idle:'',score:'',result:'',game:'单击发光小球',center:'松开按键，将指针放到十字中心',arming:'保持静止',
 ready:'按住'+trigger.value.label+'，不要移动鼠标',holding:'保持按住',measure:'正在测量，请勿移动鼠标',release:'松开'+trigger.value.label
}[stage.value]))
const history=computed(()=>samples.value.map(([x,y],i)=>({x,y,step:steps[i]})))
let ownFullscreen=false,run=0,handle=0,ticket='',deadline=0,atCenter=0,pressedAt=0
let stream:EventSource|undefined
let lastBeat=0,mask=-1,startTime=0,until=0,clickX=0,clickY=0,hit=false
let pointer:XY|null=null
let origin:XY=[0,0]
let target=sphere(0,'still',0)
let source=''
const density=ref(window.devicePixelRatio||1)
const fieldSize=computed(()=>fieldCssSize(density.value)+'px')
function viewportMatches(){
 const d=window.devicePixelRatio
 return Math.abs(innerWidth*d-(props.frame?.source_width??0))<=1 &&
   Math.abs(innerHeight*d-(props.frame?.source_height??0))<=1
}
function centeredCrop(f:DetectionFrame){
 const roi=f.roi_px
 return roi?.width===fieldPixels && roi.height===fieldPixels &&
   roi.x===Math.floor((f.source_width-fieldPixels)/2) && roi.y===Math.floor((f.source_height-fieldPixels)/2)
}
function geometryOK(){
 const f=props.frame
 return !!(f?.frame_id&&!f.simulated&&centeredCrop(f)&&field.value&&viewportMatches()&&
   (!window.visualViewport||Math.abs(window.visualViewport.scale-1)<.01)&&
   canvasAligned(field.value.getBoundingClientRect(),density.value,f.source_width,f.source_height))
}
function exitDisplay(){
 if(ownFullscreen&&document.fullscreenElement)void document.exitFullscreen().catch(()=>{})
 ownFullscreen=false
}
async function fitDisplay(){
 if(viewportMatches())return
 const tip='请在 HDMI 源屏幕上使用浏览器全屏（如 F11），将网页缩放恢复为 100% 后重试。'
 if(!document.documentElement.requestFullscreen||document.fullscreenElement)throw Error(tip)
 try{await document.documentElement.requestFullscreen({navigationUI:'hide'})}
 catch{throw Error(tip)}
 ownFullscreen=true
 for(let i=0;i<20&&!viewportMatches();i++)await new Promise(resolve=>setTimeout(resolve,50))
 if(!viewportMatches())throw Error(tip)
}
const resolution=()=>[props.frame?.source_width,props.frame?.source_height].join('×')
const api='/api/v1/automation'
async function request(path:string,body?:object){
 const res=await fetch(api+path,{method:body?'POST':'GET',headers:{'Content-Type':'application/json'},body:body?JSON.stringify(body):undefined,signal:AbortSignal.timeout(3000)})
 const data=await res.json()
 if(!res.ok)throw Error(data.error||'管理服务未响应')
 return data
}
async function refresh(){
 const data:Snapshot=await request('')
 board.value=data
 if(!data.rules.some(r=>r.name===selected.value && r.action==='follow_target'))selected.value=matches.value[0]?.name??''
}
function cancelTicket(){
 if(ticket)void request('/calibration',{op:'cancel',ticket}).catch(()=>{})
 ticket=''
}
function finish(next:Stage='idle',reason=''){
 run++
 stream?.close();stream=undefined
 cancelTicket()
 stage.value=next
 exitDisplay()
 message.value=reason
 pointer=null;atCenter=0;mask=-1
}
function leave(){
 if(active.value)finish('idle','本轮已取消，规则未改变。')
}
function key(e:KeyboardEvent){if(e.key==='Escape')leave()}
function preventBrowserAction(e:MouseEvent){
 if(!active.value)return
 if(e.button===3||e.button===4|| (measuring.value && e.button===1))e.preventDefault()
}
function visibility(){if(document.hidden)leave()}
function size(){
 if(!panel.value||!hall.value||!field.value)return
 const {clientWidth:w,clientHeight:h}=panel.value
 density.value=window.devicePixelRatio||1
 const d=Math.min(2,density.value)
 hall.value.width=Math.round(w*d);hall.value.height=Math.round(h*d)
 const context=hall.value.getContext('2d')!
 context.scale(d,d)
 drawHall(context,w,h)
}
let observer:ResizeObserver
onMounted(()=>{
 observer=new ResizeObserver(size)
 observer.observe(panel.value!)
 window.addEventListener('keydown',key)
 window.addEventListener('mousedown',preventBrowserAction,true);window.addEventListener('mouseup',preventBrowserAction,true)
 window.addEventListener('blur',leave)
 window.addEventListener('resize',leave)
 document.addEventListener('visibilitychange',visibility)
 void refresh().catch(e=>message.value=e.message)
 handle=requestAnimationFrame(draw)
})
onBeforeUnmount(()=>{
 finish()
 cancelAnimationFrame(handle)
 observer.disconnect()
 window.removeEventListener('keydown',key)
 window.removeEventListener('mousedown',preventBrowserAction,true);window.removeEventListener('mouseup',preventBrowserAction,true)
 window.removeEventListener('blur',leave)
 window.removeEventListener('resize',leave)
 document.removeEventListener('visibilitychange',visibility)
})

function receive(e:MessageEvent){
 let b
 try{b=JSON.parse(e.data)}catch{return leave()}
 if(!b.connected||!Number.isInteger(b.mask))return finish('idle','没有收到有效按键状态，请检查盒子。')
 lastBeat=performance.now()
 const prev=mask
 mask=b.mask
 if(stage.value==='ready' && prev===0 && mask===trigger.value.mask){
  pressedAt=lastBeat;stage.value='holding'
 }else if(stage.value==='release' && !mask)afterRelease()
}
function afterRelease(){
 if(samples.value.length===steps.length)finish('result')
 else stage.value='center'
}
function checkDisplay(){
 const f=props.frame
 if(!f?.frame_id||f.simulated||!f.source_width||!f.source_height)throw Error('请先开启检测，等待真实 HDMI 画面。')
 const d=window.devicePixelRatio
 if(!matchMedia('(any-pointer:fine)').matches||Math.abs(screen.width*d-f.source_width)>3||Math.abs(screen.height*d-f.source_height)>3||
  (window.visualViewport && Math.abs(window.visualViewport.scale-1)>.01))
  throw Error('请在输出 HDMI 的电脑上打开本页，将窗口移至对应屏幕并把浏览器缩放恢复到 100%。')
 if(!centeredCrop(f))
  throw Error('当前采集区域不是画面中央的 320 × 320，请先在检测页设置中心裁剪。')
}
async function start(calibrate:boolean){
 if(busy.value||active.value)return
 busy.value=true;message.value='';saved.value=false
 const seq=run
 try{
  if(calibrate){
   checkDisplay()
   await fitDisplay()
  }
  await refresh()
  if(seq!==run){exitDisplay();return}
  if(board.value?.mode!=='off')throw Error('自动化仍在运行，请先到自动化页停止，再开始测试。')
  if(!document.hasFocus())throw Error('请先让当前窗口获得焦点。')
  if(calibrate)checkDisplay()
  density.value=window.devicePixelRatio||1
  pointer=null;atCenter=0;mask=-1
  if(calibrate){
   source=resolution()
   samples.value=[]
   stage.value='center';lastBeat=performance.now()
   await nextTick()
   if(seq!==run)return
   if(!geometryOK())throw Error('靶框与 HDMI 中心未对齐，本次不采样。请在源屏幕全屏重试。')
   stream=new EventSource('/api/v1/mtkmbox/buttons/stream')
   stream.onmessage=receive
   stream.onerror=()=>finish('idle','按键连接中断，校准已取消。')
  }else{
   hits.value=shots.value=play.value=0
   seconds.value=20;startTime=performance.now();stage.value='game'
  }
 }catch(e){finish('idle',(e as Error).message)}
 finally{busy.value=false}
}
function move(e:PointerEvent){
 if(e.pointerType!=='mouse'||!e.isTrusted||!active.value)return
 const rect=field.value!.getBoundingClientRect()
 pointer=pointerPosition(e.clientX,e.clientY,rect,density.value)
}
function shoot(e:PointerEvent){
 if(measuring.value){e.preventDefault();return}
 if(stage.value!=='game'||e.button!==0)return
 move(e)
 if(!pointer)return
 shots.value++
 ;[clickX,clickY]=pointer
 hit=Math.hypot(clickX-target.x,clickY-target.y)<=target.r
 until=performance.now()+240
 if(hit){hits.value++;play.value++}
}
function reCenter(msg:string){
 cancelTicket();message.value=msg;stage.value='center';atCenter=0
}
async function arm(){
 const seq=run,index=samples.value.length
 stage.value='arming'
 try{
  const data=await request('/calibration',{op:'arm',button:button.value,index})
  if(seq!==run)return
  ticket=data.ticket
  if(!ticket||String(data.step)!==String(steps[index]))throw Error('校准版本不匹配')
  if(mask!==0||!pointer||Math.hypot(...pointer)>9)return reCenter('请等待按键提示')
  origin=[...pointer]
  message.value='';deadline=performance.now()+7000;stage.value='ready'
 }catch(e){if(seq===run)finish('idle',(e as Error).message)}
}
async function measure(){
 if(!geometryOK())return finish('idle','画布位置已改变，请重新校准。')
 const seq=run,index=samples.value.length
 stage.value='measure'
 try{
  const start=performance.now()
  const reply=await request('/calibration',{op:'sample',ticket})
  if(seq!==run)return
  ticket=''
  if(String(reply.step)!==String(steps[index]))throw Error('测试点不匹配')
  await new Promise(resolve=>setTimeout(resolve,270))
  if(seq!==run)return
  if(!geometryOK())return finish('idle','采样位置改变，请重新校准。')
  if(!pointer||!document.hasFocus()||performance.now()-start>1250)return reCenter('采样超时，回到中心重试')
  const delta:XY=[pointer[0]-origin[0],pointer[1]-origin[1]]
  if(!validStep(steps[index],delta))return reCenter('未测到有效位移，请使用接在盒子上的鼠标并保持静止。')
  samples.value.push(delta)
  atCenter=0
  if(mask)stage.value='release'
  else afterRelease()
 }catch(e){if(seq===run)finish('idle',(e as Error).message)}
}
function tick(now:number){
 if(now-lastBeat>3000||source!==resolution()||density.value!==window.devicePixelRatio||!geometryOK())
  return finish('idle','按键连接或画面参数已变化，请重新校准。')
 if(stage.value==='center'){
  if(mask!==0||!pointer||Math.hypot(...pointer)>8){atCenter=0;return}
  if(!atCenter)atCenter=now
  if(now-atCenter>420)void arm()
 }else if(stage.value==='ready'||stage.value==='holding'){
  if(now>deadline||!pointer||Math.hypot(pointer[0]-origin[0],pointer[1]-origin[1])>3)
   return reCenter('回到十字中心，保持鼠标静止')
  if(stage.value==='holding'){
   if(mask!==trigger.value.mask)return reCenter('请保持按住'+trigger.value.label)
   if(now-pressedAt>200)void measure()
  }
 }
}
async function apply(){
 const b=board.value,r=result.value,name=selected.value
 if(!r?.stable||!b||!name||busy.value||saved.value)return
 if(!confirm('将「'+name+'」改为 X ×'+r.x+'、Y ×'+r.y+'？其他参数保持不变。'))return
 busy.value=true
 try{
  const rules=[{name,scale_x:r.x,scale_y:r.y}]
  await request('',{op:'apply_scale',revision:b.revision,rules})
  saved.value=true;message.value='比例已保存，启动自动化后生效。'
 }catch(e){message.value=(e as Error).message}
 finally{busy.value=false}
}
let lastPaint=0
function draw(now:number){
 handle=requestAnimationFrame(draw)
 if(!field.value||(!active.value&&now-lastPaint<60))return
 lastPaint=now
 if(!active.value&&density.value!==window.devicePixelRatio)size()
 if(measuring.value)tick(now)
 if(stage.value==='game'){
  seconds.value=Math.max(0,20-Math.floor((now-startTime)/1000))
  if(!seconds.value)finish('score')
 }
 const c=field.value.getContext('2d')!
 const d=field.value.width/320
 c.setTransform(d,0,0,d,160*d,160*d)
 c.clearRect(-160,-160,320,320)
 c.strokeStyle='#9ce9ff6b';c.lineWidth=1
 c.strokeRect(-159,-159,318,318)
 for(const sx of [-1,1])for(const sy of [-1,1]){
  c.strokeStyle='#9ae4fa';c.lineWidth=2;c.beginPath()
  c.moveTo(sx*139,sy*158);c.lineTo(sx*158,sy*158);c.lineTo(sx*158,sy*139);c.stroke()
 }
 if(measuring.value){
  const [x,y]=steps[stage.value==='release'?samples.value.length-1:samples.value.length]??[0,0]
  drawSphere(c,x,y,10)
  c.strokeStyle=stage.value==='ready'?'#51ffc1':'#d6eef2'
  c.beginPath();c.arc(0,0,9,0,2*Math.PI);c.stroke()
 }else{
  target=sphere((now-startTime)/1000,pattern.value,play.value)
  drawSphere(c,target.x,target.y,target.r)
 }
 if(now<until){
  c.strokeStyle=hit?'#5ef6bf':'#ff7666';c.beginPath()
  c.arc(clickX,clickY,7+(240-until+now)/10,0,Math.PI*2);c.stroke()
 }
 const [x,y]=stage.value==='game'&&pointer?pointer:[0,0]
 c.strokeStyle='#fff';c.lineWidth=1.5;c.beginPath()
 for(const s of [-1,1]){c.moveTo(x+4*s,y);c.lineTo(x+12*s,y);c.moveTo(x,y+4*s);c.lineTo(x,y+12*s)}
 c.stroke()
}
</script>

<template>
 <div class="range-grid">
  <div>
   <div ref="panel" class="stage" :class="{active,game:stage==='game'}"
    @pointermove="move" @pointerdown="shoot" @pointerleave="active&&leave()" @contextmenu.prevent @auxclick.prevent>
    <canvas class="hall" ref="hall"></canvas>
    <div class="hud">
     <strong><i></i> MTKMBOX <span>/</span> {{measuring?'八点校准':stage==='game'?'小球测试':'靶场预览'}}</strong>
     <span v-if="measuring">320 × 320 居中　{{Math.min(samples.length+1,steps.length)}} / {{steps.length}}</span>
     <span v-else-if="stage==='game'">{{seconds}} s　命中 {{hits}} / {{shots}}</span>
     <span v-else>{{frame?.source_width?resolution():'等待 HDMI'}}</span>
    </div>
    <canvas class="range-target" ref="field" :width="fieldPixels" :height="fieldPixels" :style="{width:fieldSize,height:fieldSize}"></canvas>
    <div class="bottom">
     <span v-if="measuring" class="points"><b v-for="(_,i) in steps" :key="i" :class="{passed:i<samples.length,current:i===samples.length}"></b></span>
     <strong :class="{go:stage==='ready'}">{{centerHint||'320 × 320 屏幕像素 · 窗口预览'}}</strong>
     <small v-if="active">{{message||'按 Esc 或切换窗口退出'}}</small>
    </div>
    <button v-if="active" class="exit" type="button" @pointerdown.stop @click="leave">退出　Esc</button>
   </div>
   <div v-if="!active && message" class="msg" role="status">{{message}}</div>
   <section v-if="stage==='result'&&result" class="card results">
    <div class="line"><h2 class="card-title">测量结果</h2><span class="chip" :class="result.stable?'ok':'warn'">{{result.stable?'采样一致':'建议重测'}}</span></div>
    <div class="numbers"><span>X　×{{result.x}}</span><span>Y　×{{result.y}}</span></div>
    <p v-if="!result.stable">测量差异较大。请检查指针加速，按键期间不要移动鼠标。</p>
    <details><summary>查看 8 次测量</summary>
     <div v-for="(row,i) in history" :key="i" class="line"><span>第 {{i+1}} 次 · 指令 {{row.step.join(', ')}}</span>
      <span>实际 {{row.x.toFixed(1)}}, {{row.y.toFixed(1)}} px</span>
     </div>
    </details>
    <label v-if="matches.length">目标跟随规则<select v-model="selected" :disabled="saved"><option v-for="r in matches" :key="r.name" :value="r.name">{{r.name}}</option></select></label>
    <p v-else>还没有跟随规则。可以记下这组倍率，在「自动化」新建规则时填写。</p>
    <div class="line">
     <button v-if="matches.length" class="btn primary" :disabled="!result.stable||busy||saved||!selected" @click="apply">{{saved?'已保存':'确认并保存倍率'}}</button>
     <button class="btn" @click="$emit('rules')">管理自动化</button>
    </div>
   </section>
   <section v-if="stage==='score'" class="card results">
    <h2 class="card-title">本轮成绩</h2>
    <div class="numbers"><span>命中 {{hits}} / {{shots}}</span><span>{{shots?Math.round(hits*100/shots):0}}%</span></div>
    <p>成绩只反映本次手动点击，不参与倍率计算。</p>
   </section>
  </div>
  <div class="tools">
   <section class="card">
    <div class="line"><h2 class="card-title">八点自动校准</h2><span class="chip brand">X / Y</span></div>
    <p>在 HDMI 源电脑上打开，网页缩放设为 100%。开始校准会进入全屏，检查靶框与采集区域是否对齐。请保持检测开启并先停止自动化。</p>
    <label>校准按键<select v-model="button" :disabled="busy||active"><option v-for="(item,key) in calibrationButtons" :key="key" :value="key">{{item.label}}</option></select></label>
    <ol><li>将盒子上的鼠标指针移到十字中心。</li><li>等绿色提示，按住{{trigger.label}}，手保持静止。盒子会移动一次真实指针。</li><li>松开后回到中心，共测八次。结果确认后才写入规则。</li></ol>
    <button class="btn primary wide" :disabled="busy||active" @click="start(true)">开始校准</button>
    <button class="btn wide" @click="$emit('rules')">去自动化页停止或调整规则</button>
   </section>
   <section class="card">
    <div class="line"><h2 class="card-title">小球测试</h2><span class="chip">20 秒</span></div>
    <p>用左键点击橙色小球，练习在不同方向上跟踪。此模式不向盒子发送移动指令。</p>
    <div class="choice">
     <button v-for="(label,k) in {still:'静止',horizontal:'水平',vertical:'垂直'}" :key="k" class="btn" :class="{chosen:pattern===k}" @click="pattern=k">{{label}}</button>
    </div>
    <button class="btn wide" :disabled="busy||active" @click="start(false)">开始小球测试</button>
   </section>
  </div>
 </div>
</template>
<style scoped>
.range-grid{display:grid;grid-template-columns:minmax(0,1fr) minmax(300px,340px);gap:16px}
.range-grid>div{min-width:0}
.tools,.results{display:flex;flex-direction:column;gap:14px}
.tools .card{display:grid;gap:13px}
.stage{position:relative;height:clamp(480px,65vh,800px);overflow:hidden;isolation:isolate;border:1px solid #314355;border-radius:16px;color:#f1faff;background:#08121e;user-select:none}
.stage.active{position:fixed;inset:0;z-index:5000;height:auto;border:none;border-radius:0;touch-action:none}
.stage.active.game{cursor:none}
.hall,.range-target,.hud,.bottom{position:absolute;pointer-events:none}
.hall{inset:0;width:100%;height:100%}
.range-target{top:50%;left:50%;transform:translate(-50%,-50%);display:block;background:transparent;border:0;padding:0}
:global(html:has(.range-grid .stage.active)){overflow:hidden}
.hud,.bottom{left:0;right:0;display:flex;align-items:center;gap:10px;text-shadow:0 2px 6px #000}
.hud{top:0;padding:22px;justify-content:space-between;letter-spacing:1px;font:600 13px var(--mono)}
.hud strong{display:flex;align-items:center;gap:9px}
.hud i{display:block;background:#ff652e;width:8px;height:8px;border-radius:50%;box-shadow:0 0 12px #ff632c}
.hud strong span{color:#6892a3}
.bottom{bottom:22px;flex-direction:column;letter-spacing:1px;font-size:14px;text-align:center}
.go{color:#7affc5}
.points{display:flex;gap:5px}
.points b{width:22px;height:4px;background:#52677a;border-radius:2px}
.points .current{background:#ff692f}
.points .passed{background:#5ae4b8}
.exit{position:absolute;right:18px;bottom:18px;background:#101d2c;border:1px solid #476070;border-radius:8px;color:#fff;cursor:pointer;padding:9px}
.line,.choice,.numbers{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}
.choice .btn{flex:1}
.wide{width:100%}
.chosen{color:var(--accent);border-color:var(--accent);background:var(--accent-dim)}
label,p,li,details,.msg{color:var(--text-muted);font-size:13px;line-height:1.65}
ol,p{margin:0}
ol{padding-left:20px}
li+li{margin-top:6px}
select{display:block;width:100%;background:var(--bg-elev);border:1px solid var(--border);color:var(--text);padding:9px;border-radius:8px;margin-top:5px}
.results,.msg{margin-top:12px}
.msg{color:var(--warn);padding:10px 14px;border:1px solid var(--border);border-radius:10px}
.numbers{font:600 22px var(--mono);color:var(--accent)}
summary{cursor:pointer}
@media(max-width:1000px){.range-grid{grid-template-columns:1fr}.stage:not(.active){height:470px}}
</style>

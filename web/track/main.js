// SPDX-License-Identifier: CPAL-1.0
// The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
// “License”); you may not use this file except in compliance with the License. You may obtain a copy
// of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
// Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
// computer network and provide for limited attribution for the Original Developer. In addition,
// Exhibit A has been modified to be consistent with Exhibit B.
// Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
// KIND, either express or implied. See the License for the specific language governing rights and
// limitations under the License.
// The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
// The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
// Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

import {createApp} from 'vue'
import PersonalCurve from '../src/components/PersonalCurve.vue'
import './ui.css'
import {circuit} from './scene.js'
import {pose} from './route.js'

import {openPlaza} from './plaza/index.js'

if(new URLSearchParams(location.search).get('scene')==='people'){
 openPlaza(document.querySelector('.brand img').src)
}else{
 carTest()
}

function carTest(){
const el=id=>document.getElementById(id)
const canvas=el('scene'), begin=el('begin')
const newSession=()=>Array.from(crypto.getRandomValues(new Uint8Array(16)),x=>x.toString(16).padStart(2,'0')).join('')
let session,monitor=0,view, running=false, starting=false, parked=false, ownScreen=false, generation=0
let distance=0,seconds=0,aligned=0,weighted=0,last=0,frames=0,fpsStart=0,uiTime=0,heartbeat=0
let currentError=0
const speed=()=>Number(el('speed').value)
function settings(){
 el('velocity').textContent=speed().toFixed(1)+' m/s'
 el('gain').textContent=Number(el('sens').value).toFixed(2)+' ×'
}
function reset(){
 view.reset();distance=0;seconds=0;aligned=0;weighted=0;last=0;uiTime=0
}
function message(t){el('message').hidden=!t;el('message').textContent=t}
function visible(){
 document.body.classList.toggle('running',running)
 el('roi').hidden=!running||el('guide').value!=='area'
 for(const id of ['dashboard','cross','shortcuts','board'])el(id).hidden=!running
 el('panel').hidden=running
 el('status').textContent=running?(parked?'车辆静止':'仅识别小车'):starting?'连接中':'准备就绪'
 begin.disabled=starting||!view
}
// Read-only telemetry is independent of the render loop and the physical button.
async function sampleBoard(id,carClass){
 if(!running||id!==generation)return
 let label='板端数据暂不可用'
 try{
  const res=await fetch('/api/v1/detections/latest',{cache:'no-store',signal:AbortSignal.timeout(1200)})
  if(res.ok){
   const data=await res.json()
   const score=Math.max(0,...data.boxes.filter(b=>b.class_id===carClass&&!b.is_predicted).map(b=>b.score))
   const {width,height}=data.roi_px
   const mismatch=view.size[0]!==data.source_width||view.size[1]!==data.source_height
   label=(score?'小车置信度 '+Math.round(100*score)+'%':'未检出小车')+
    '　推理 '+data.timings_ms.infer_ms.toFixed(1)+' ms'+
    (mismatch?'　请核对全屏与 HDMI 分辨率':'')+
    (width!==320||height!==320?'　实际裁剪 '+width+' × '+height:'')
  }
 }catch{}
 if(!running||id!==generation)return
 el('board').textContent=label
 monitor=setTimeout(()=>sampleBoard(id,carClass),400)
}
async function lease(op){
 const response=await fetch('/api/v1/test/car',{method:'POST',headers:{'Content-Type':'application/json'},
  body:JSON.stringify({op,id:session}),keepalive:op==='end',signal:AbortSignal.timeout(2300)})
 const data=await response.json()
 if(!response.ok||!data.ok)throw new Error(response.status===401?'请先登录同一地址的管理页。':data.error||'未能开启小车识别。')
 return data
}
async function renew(id){
 try{
  const data=await lease('renew')
  if(generation!==id)return
  if(starting){
   starting=false;running=true;parked=false;reset();visible()
   fpsStart=frames=0;el('fps').textContent='—'
   el('board').textContent='等待板端检测'
   monitor=setTimeout(()=>sampleBoard(id,data.class_id),300)
  }
  heartbeat=setTimeout(()=>renew(id),1000)
 }catch(e){if(generation===id)stop(e.message)}
}
function stop(reason=''){
 if(!running&&!starting)return
 ++generation;clearTimeout(heartbeat);clearTimeout(monitor)
 if(running&&seconds>0)el('summary').textContent='上轮 '+seconds.toFixed(1)+' 秒　跟准时间 '+Math.round(aligned/seconds*100)+'%　平均偏差 '+Math.round(weighted/seconds)+' px'
 running=false;starting=false
 if(session)void lease('end').catch(()=>{}) // The board also expires abandoned sessions.
 if(document.pointerLockElement===canvas)document.exitPointerLock()
 if(ownScreen&&document.fullscreenElement)void document.exitFullscreen().catch(()=>{})
 session=null;ownScreen=false
 visible();message(reason);drawPreview()
}
function start(){
 if(starting||running||!view)return
 message('')
 starting=true;visible()
 const id=++generation
 // Request pointer lock first. Fullscreen may consume the user activation.
 if(!canvas.requestPointerLock){stop('浏览器不支持鼠标锁定，请在电脑上使用 Chrome 或 Edge。');return}
 try{
  const pending=canvas.requestPointerLock()
  pending?.catch(()=>{if(id===generation)stop('无法锁定鼠标，请允许此页面使用鼠标并重试。')})
  if(!document.fullscreenElement&&document.fullscreenEnabled){
   ownScreen=true
   document.documentElement.requestFullscreen({navigationUI:'hide'}).catch(()=>{ownScreen=false})
  }
 }catch{stop('浏览器拒绝了鼠标锁定。请按 F11 全屏后重试。');return}
 setTimeout(()=>{if(starting&&id===generation)stop('连接超时，请检查板端服务和鼠标锁定权限。')},4000)
}
document.addEventListener('pointerlockchange',()=>{
 if(document.pointerLockElement===canvas){
  if(starting&&!session){session=newSession();void renew(generation)}
  else if(!running&&!starting)document.exitPointerLock()
 }else stop()
})
document.addEventListener('pointerlockerror',()=>stop('请允许鼠标锁定，稍后点击开始测试。'))
document.addEventListener('fullscreenchange',()=>{if(ownScreen&&!document.fullscreenElement)stop()})
document.addEventListener('visibilitychange',()=>{if(document.hidden)stop()})
window.addEventListener('pagehide',()=>stop())
window.addEventListener('blur',()=>{if(running)stop()})
document.addEventListener('mousemove',e=>{
 if(running&&document.pointerLockElement===canvas)view.look(e.movementX,e.movementY,Number(el('sens').value))
})
for(const type of ['mousedown','mouseup','auxclick','contextmenu']){
 document.addEventListener(type,e=>{if(running)e.preventDefault()})
}
document.addEventListener('keydown',e=>{
 if(!running)return
 if(e.code==='Escape'){stop();return}
 if(!['KeyR','Space','ArrowUp','ArrowDown'].includes(e.code))return
 e.preventDefault()
 if(e.code==='KeyR')reset()
 if(e.code==='Space'&&!e.repeat){parked=!parked;visible()}
 if(e.code.startsWith('Arrow')){
  el('speed').value=String(speed()+(e.code==='ArrowUp'?.5:-.5));settings()
 }
})
function drawPreview(){
 if(!view)return
 view.resize()
 if(!running)view.render(pose('short',0),true)
}
function frame(t){
 if(!fpsStart)fpsStart=t
 frames++
 if(t-fpsStart>=600){
  el('fps').textContent=running?Math.round(1000*frames/(t-fpsStart)):'—'
  fpsStart=t;frames=0
 }
 if(running){
  const dt=last?Math.max(0,(t-last)*.001):0
  if(dt>.5){stop('画面中断，测试已结束。');requestAnimationFrame(frame);return}
  last=t
  if(!parked)distance+=dt*speed()
  currentError=view.render(pose(el('route').value,distance),false)
  const [w,h]=view.size
  const max=Math.hypot(w,h)/2
  seconds+=dt;weighted+=dt*Math.min(currentError,max)
  if(currentError<=12)aligned+=dt
  if(t-uiTime>=90){
   uiTime=t
   el('elapsed').textContent=seconds.toFixed(1)
   el('error').textContent=currentError>max?'出界':Math.round(currentError)
   el('ratio').textContent=seconds?Math.round(100*aligned/seconds):'—'
   el('avg').textContent=seconds?Math.round(weighted/seconds):'—'
   el('status').textContent=parked?'车辆静止':'仅识别小车 · '+speed().toFixed(1)+' m/s'
  }
 }
 requestAnimationFrame(frame)
}
createApp(PersonalCurve).mount('#personal-curve')
begin.onclick=start
el('speed').oninput=el('sens').oninput=settings
window.addEventListener('resize',drawPreview)
canvas.addEventListener('webglcontextlost',()=>stop('显卡上下文丢失，请重新打开测试页。'))
try{
 view=circuit(canvas,()=>{if(!running)drawPreview()});settings();visible();drawPreview();requestAnimationFrame(frame)
}catch(e){console.error(e);begin.disabled=true;message('场景初始化失败，请启用浏览器硬件加速和 WebGL 2。')}
}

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

import {panel} from './panel.js'
import {training} from './scene.js'
import './ui.css'

export function openPlaza(logo,integrated=true){
 document.title='人物跟拍训练场 · MTKMBOX'
 const root=document.createElement('main')
 root.className='plaza'
 root.innerHTML=panel(logo,integrated)
 document.body.replaceChildren(root)
 const get=s=>root.querySelector(s)
 const canvas=get('#court'),begin=get('.start'),feedback=get('#result')
 const settings=get('.additional'),guides=get('dialog')
 const keys=new Set()
 let view,active=false,paused=false,ownsScreen=false,drag,travel=0,stride=0,elapsed=0,close=0,total=0,then=0,lastUpdate=0,frames=0,startAt=0
 const config={}
 const dot=get('#dot'), hideDot=get('#hideDot')
 try{
  dot.value=localStorage.getItem('plaza.dot')??'60'
  hideDot.checked=localStorage.getItem('plaza.hideDot')==='1'
 }catch{}
 function applyDot(){
  get('.focus').hidden=hideDot.checked||dot.value==='0'
  get('.focus').style.opacity=Number(dot.value)/100
  get('#dotValue').textContent=dot.value+'%'
 }
 function saveDot(){
  applyDot()
  try{
   localStorage.setItem('plaza.dot',dot.value)
   localStorage.setItem('plaza.hideDot',hideDot.checked?'1':'0')
  }catch{}
 }
 dot.oninput=()=>{hideDot.checked=false;saveDot()}
 hideDot.onchange=()=>{if(!hideDot.checked&&dot.value==='0')dot.value='60';saveDot()}
 applyDot()
 function read(){
  for(const k of ['pace','depth','sens'])config[k]=Number(get('#'+k).value)
  config.count=Number(get('#amount').value)
  config.range=get('#range').value
  config.prop=get('#prop').checked
  get('#velocity').textContent=Number(config.pace.toFixed(2))+' m/s'
  get('#gain').textContent=config.sens.toFixed(2)+' ×'
  get('.crop').hidden=!get('#crop').checked
  get('#state').textContent=!active?'场景预览':paused?'人物暂停':config.count+' 人 · '+config.pace+' m/s'
  get('.grab').hidden=!active||!canvas.requestPointerLock||!!document.pointerLockElement||!matchMedia('(pointer:fine)').matches
  get('.leave').hidden=!active||document.pointerLockElement===canvas
 }
 function note(message){feedback.hidden=!message;feedback.textContent=message}
 function layout(){
  root.classList.toggle('active',active)
  get('.console').hidden=active
  get('.metrics').hidden=get('.keys').hidden=!active
  read()
 }
 function reset(){
  travel=stride=elapsed=close=total=lastUpdate=0
  view.reset();keys.clear()
 }
 function exit(){
  if(!active)return
  active=false;paused=false;drag=null
  const message=elapsed?'上次跟拍 '+elapsed.toFixed(1)+' 秒　跟准 '+Math.round(close/elapsed*100)+'%　平均偏差 '+Math.round(total/elapsed)+' px':''
  reset();layout();note(message)
  if(document.pointerLockElement===canvas)document.exitPointerLock()
  if(ownsScreen&&document.fullscreenElement)document.exitFullscreen().catch(()=>{})
  ownsScreen=false
 }
 function grab(){
  if(!active||!canvas.requestPointerLock)return
  try{canvas.requestPointerLock()?.catch(read)}catch{read()}
 }
 get('.grab').onclick=grab
 function start(){
  if(!view||active)return
  active=true;paused=false;reset();layout();note('');canvas.focus()
  if(canvas.requestPointerLock&&matchMedia('(pointer:fine)').matches){
   grab()
  }
  if(document.fullscreenEnabled&&!document.fullscreenElement){
   ownsScreen=true
   document.documentElement.requestFullscreen({navigationUI:'hide'}).then(()=>{
    if(!active&&document.fullscreenElement)document.exitFullscreen().catch(()=>{})
   }).catch(()=>{ownsScreen=false})
  }
 }
 let locked=false
 document.addEventListener('pointerlockchange',()=>{
  const hasLock=document.pointerLockElement===canvas
  if(hasLock&&!active){document.exitPointerLock();return}
  if(locked&&!hasLock)exit()
  locked=hasLock;read()
 })
 document.addEventListener('fullscreenchange',()=>{if(ownsScreen&&!document.fullscreenElement)exit()})
 document.addEventListener('visibilitychange',()=>{if(document.hidden)exit()})
 window.addEventListener('blur',()=>{keys.clear();drag=null;if(active&&!locked)exit()})
 document.addEventListener('mousemove',e=>{
  if(active&&document.pointerLockElement===canvas)view.look(e.movementX,e.movementY,config.sens)
 })
 canvas.addEventListener('pointerdown',e=>{
  if(!active||locked)return
  canvas.setPointerCapture(e.pointerId);drag={x:e.clientX,y:e.clientY}
 })
 canvas.addEventListener('pointermove',e=>{
  if(!drag||!active||locked)return
  view.look(e.clientX-drag.x,e.clientY-drag.y,config.sens*devicePixelRatio)
  drag.x=e.clientX;drag.y=e.clientY
 })
 canvas.onlostpointercapture=()=>{drag=null}
 canvas.oncontextmenu=e=>e.preventDefault()
 window.addEventListener('keydown',e=>{
  if(!active||e.ctrlKey||e.metaKey||e.altKey)return
  const k=e.code
  if(!['Escape','Space','KeyR','KeyV','KeyH','KeyC','ShiftLeft','ShiftRight','KeyW','KeyA','KeyS','KeyD','ArrowUp','ArrowDown'].includes(k))return
  e.preventDefault()
  if(k==='Escape'){exit();return}
  keys.add(k)
  if(k==='Space'&&!e.repeat)paused=!paused
  if(k==='KeyR')reset()
  if(k==='KeyH'&&!e.repeat){if(dot.value==='0'){dot.value='60';hideDot.checked=false;saveDot()}else hideDot.click()}
  if(k==='KeyV'&&!e.repeat)get('#crop').click()
  if(k==='KeyC'&&!e.repeat)get('#prop').click()
  if(k.startsWith('Arrow'))get('#pace').value=String(config.pace+(k==='ArrowUp'?.25:-.25))
  read()
 })
 window.addEventListener('keyup',e=>keys.delete(e.code))
 get('.console').oninput=read
 get('#extra').onclick=()=>{settings.hidden=!settings.hidden;get('#extra').setAttribute('aria-expanded',String(!settings.hidden));if(!settings.hidden)settings.scrollIntoView({block:'nearest'})}
 get('#help').onclick=()=>guides.showModal()
 begin.onclick=start;get('.leave').onclick=exit
 function frame(time){
  const dt=then?Math.min(.25,(time-then)*.001):0;then=time
  if(!startAt)startAt=time
  if(time-startAt>=600){get('#rate').textContent=Math.round(1000*frames/(time-startAt));startAt=time;frames=0}
  frames++
  if(active)view.walk(keys,dt)
  if(!paused){
   const pace=active?config.pace:1.12
   travel+=dt*pace
   stride+=dt*pace*Math.PI/(.74+Math.min(1,Math.max(0,(pace-1.25)/2.6))*.61)
  }
  const error=view.render(config,travel,stride,!active)
  if(active){
   if(!paused){
    elapsed+=dt
    total+=dt*Math.min(error,Math.hypot(canvas.width,canvas.height)/2)
    if(error<=12)close+=dt
   }
   if(time-lastUpdate>=100){
    get('#time').textContent=elapsed.toFixed(1)
    get('#drift').textContent=Number.isFinite(error)?Math.round(error):'出界'
    get('#lock').textContent=elapsed?Math.round(100*close/elapsed)+'%':'—'
    lastUpdate=time
   }
  }
  requestAnimationFrame(frame)
 }
 try{
  view=training(canvas);layout()
  window.addEventListener('resize',view.resize)
  canvas.addEventListener('webglcontextlost',()=>{exit();begin.disabled=true;note('显卡连接已中断，请重新打开本页。')})
  requestAnimationFrame(frame)
 }catch(e){console.error(e);begin.disabled=true;note('无法创建 3D 场景，请开启浏览器硬件加速和 WebGL 2。')}
}

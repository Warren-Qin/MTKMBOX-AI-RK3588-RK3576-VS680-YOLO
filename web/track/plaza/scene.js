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

import * as T from 'three'
import {plaza} from './court.js'
import {runner} from './runner.js'
import {fieldCamera} from './camera.js'
import {framing,wrapError,walkDelta} from './motion.js'

export function training(canvas){
 const renderer=new T.WebGLRenderer({canvas,antialias:true,powerPreference:'high-performance'})
 renderer.shadowMap.enabled=true
 renderer.shadowMap.type=T.PCFShadowMap
 renderer.autoClear=false
 const scene=new T.Scene(),eye=new T.PerspectiveCamera(54,1,.06,180)
 scene.add(new T.HemisphereLight(0xd1e7ff,0xe8c099,1.71))
 const sun=new T.DirectionalLight(0xffedd4,2.19)
 sun.position.set(-12,16,-1)
 sun.target.position.set(0,0,-10)
 sun.castShadow=true
 Object.assign(sun.shadow.camera,{left:-18,right:18,top:14,bottom:-14,near:.5,far:55})
 sun.shadow.camera.updateProjectionMatrix()
 sun.shadow.mapSize.set(2048,2048);sun.shadow.bias=-.00022;sun.shadow.normalBias=.018
 scene.add(sun,sun.target)
 plaza(scene)
 const people=Array.from({length:5},(_,i)=>runner(i))
 for(const p of people)scene.add(p.body)
 const cameraProp=fieldCamera()
 const clamp=T.MathUtils.clamp
 const depths=[0,1.42,2.28,-.91,.83],rates=[1,.85,1.11,.73,.94],offsets=[0,.49,.48,.92,.97]
 const v=new T.Vector3()
 let width,height,yaw=0,pitch=0,x=0,z=0,focal,step=0
 const setSize=()=>{
  const dpr=window.devicePixelRatio||1
  width=Math.round(innerWidth*dpr);height=Math.round(innerHeight*dpr)
  eye.aspect=width/height;eye.updateProjectionMatrix()
  focal=height*.5/Math.tan(eye.fov*Math.PI/360)
  renderer.setSize(width,height,false)
  document.documentElement.style.setProperty('--crop',320/dpr+'px')
 }
 setSize()
 function look(dx,dy,sensitivity){
  yaw+=dx*sensitivity/focal
  pitch=clamp(pitch+dy*sensitivity/focal,-.85,.85)
 }
 function walk(keys,dt){
  const delta=walkDelta(keys,yaw,dt)
  x+=delta.x
  z+=delta.z
  if(delta.x||delta.z)step+=dt*10
 }
 function render(config,travel,stride,preview){
  const {count,depth,pace,range,prop}=config
  const {base,lane,span}=framing(focal,depth,range,preview)
  let best=Infinity
  eye.position.set(x,1.48,z+base-lane)
  eye.rotation.set((-Math.atan((preview?.8:.58)/base))-pitch,-yaw,0,'YXZ')
  eye.updateMatrixWorld()
  for(let i=0;i<people.length;i++){
   const actor=people[i]
   actor.body.visible=i<count
   if(!actor.body.visible)continue
   const side=i%2?-1:1, row=Math.ceil(i/2)
   const laneDepth=lane+depths[i]
   const half=preview?Math.min(1.05,eye.aspect*.64)*base/9:span
   const offset=preview?0:side*half*offsets[i]*(i===1||i===4?-1:1)
   const speed=rates[i]
   const path=travel*speed+offset+(i===1||i===4?half*2:0)
   const pos=actor.update(path,half,preview?1.12:pace,-laneDepth,stride*speed+i)
   if(preview){
    const delta=side*row*Math.min(3.12,eye.aspect*1.78,base*eye.aspect*.15)
    actor.body.position.x+=delta;pos.x+=delta
   }
   v.copy(pos).applyMatrix4(eye.matrixWorldInverse)
   if(v.z>=0)continue
   v.applyMatrix4(eye.projectionMatrix)
   best=Math.min(best,wrapError(v.x,v.y,width,height))
  }
  renderer.clear();renderer.render(scene,eye)
  if(prop && eye.aspect>.98)cameraProp(renderer,eye.aspect,preview,Math.sin(step)*.003)
  return best
 }
 return {render,walk,look,resize:setSize,reset(){x=z=yaw=pitch=step=0}}
}

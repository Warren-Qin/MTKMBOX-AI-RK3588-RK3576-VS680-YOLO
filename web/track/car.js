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

import {loadCar} from './models/assets.js'
import * as T from 'three'

function reflections(){
 const images=Array.from({length:6},(_,i)=>{
  const c=document.createElement('canvas'); c.width=c.height=128
  const g=c.getContext('2d'),grad=g.createLinearGradient(0,0,0,128)
  for (const [at,color] of [[0,'#376597'],[.42,'#daebf5'],[.5,'#fff'],[.51,'#1a2231'],[.7,'#4d5560'],[1,'#1e2129']]) grad.addColorStop(at,color)
  g.fillStyle=i===2?'#96c6f6':i===3?'#282a32':grad; g.fillRect(0,0,128,128)
  if(i!==3){g.fillStyle='#ffffff';g.fillRect(0,24,128,7);g.fillRect(12,37,82,3)}
  return c
 })
 const texture=new T.CubeTexture(images)
 texture.colorSpace=T.SRGBColorSpace; texture.needsUpdate=true
 return texture
}

export function coupe(onReady){
 const car=new T.Group(), wheels=[], envMap=reflections()
 const paint=new T.MeshPhongMaterial({color:0xffa20a,specular:0xffefc9,shininess:65,envMap,combine:T.MixOperation,reflectivity:.13,side:T.DoubleSide})
 const glass=new T.MeshPhongMaterial({color:0x102234,specular:0xc1d6df,shininess:95,envMap,combine:T.MixOperation,reflectivity:.24,side:T.DoubleSide})
 const black=new T.MeshPhongMaterial({color:0x10141b,shininess:33,side:T.DoubleSide})
 const rubber=new T.MeshLambertMaterial({color:0x121519})
 const metal=new T.MeshPhongMaterial({color:0xb7bec6,envMap,reflectivity:.46,shininess:55,combine:T.MixOperation,side:T.DoubleSide})
 const white=new T.MeshBasicMaterial({color:0xf4fdff,side:T.DoubleSide}), red=new T.MeshBasicMaterial({color:0xff2211})
 function part(geo,mat,x=0,y=0,z=0,parent=car){
  const obj=new T.Mesh(geo,mat);obj.position.set(x,y,z);parent.add(obj);return obj
 }
 function box(x,y,z,w,h,d,mat,parent){return part(new T.BoxGeometry(w,h,d),mat,x,y,z,parent)}
 function shell(rings,mat){
  const vertices=[],indices=[],n=rings[0].length
  rings.forEach((ring,i)=>ring.forEach((v,j)=>{
   vertices.push(...v)
   const a=i*n+j,b=i*n+(j+1)%n
   if(i)indices.push(a-n,b-n,a,b-n,b,a)
  }))
  for(let j=1;j<n-1;j++){
   const k=n*(rings.length-1)
   indices.push(0,j+1,j,k,k+j,k+j+1)
  }
  const geo=new T.BufferGeometry()
  geo.setAttribute('position',new T.Float32BufferAttribute(vertices,3))
  geo.setIndex(indices);geo.computeVertexNormals();part(geo,mat)
 }
 // Cross sections run from tail to nose. Local +X is forward.
 shell([[-2.23,.85,.86],[-2.12,.96,.99],[-1.6,1,1.01],[-1.1,.97,.96],[0,.96,.91],[1.25,1,.88],[1.66,.985,.83],[2.12,.91,.74],[2.24,.76,.62]].map(([x,w,h])=>{
  const half=[[x,.17,w*.87],[x,.29,w*.96],[x,h*.68,w*.98],[x,h-.14,w],[x,h-.052,w*.94],[x,h,w*.76]]
  return [...half,...half.map(([x,y,z])=>[x,y,-z]).reverse()]
 }),paint)
 shell([[-1.72,.98,.88,.79],[-1.1,.94,1.28,.73],[-.78,.91,1.41,.70],[-.36,.88,1.46,.69],[.26,.86,1.43,.68],[.5,.84,1.36,.68],[1.17,.81,.88,.80]].map(([x,y,h,w])=>[
  [x,y,.907],[x,h-.05,w+.03],[x,h,w],[x,h+.02,0],[x,h,-w],[x,h-.05,-w-.03],[x,y,-.907]
 ]),glass)
 box(-.24,1.454,0,1.02,.04,1.39,paint).rotation.z=.012
 box(-.03,.163,0,4.35,.09,1.82,black)
 box(2.211,.385,0,.075,.26,1.1,black)
 box(2.249,.541,0,.01,.042,.73,black)
 box(2.252,.255,0,.025,.03,1.09,metal)
 box(-2.221,.67,0,.034,.15,1.67,black)
 box(-2.243,.401,0,.028,.148,.505,white)
 box(-2.128,1.05,0,.24,.055,1.88,black)
 for(const s of [-1,1]){
  function strip(a,b,r,mat){
   const start=new T.Vector3(a[0],a[1],a[2]*s),end=new T.Vector3(b[0],b[1],b[2]*s)
   const mid=start.clone().lerp(end,.5)
   const o=part(new T.CylinderGeometry(r,r,start.distanceTo(end),8),mat,mid.x,mid.y,mid.z)
   o.quaternion.setFromUnitVectors(new T.Vector3(0,1,0),end.sub(start).normalize())
  }
  strip([-.77,1.405,.705],[.29,1.427,.697],.036,paint)
  strip([.28,1.427,.695],[1.13,.882,.826],.042,paint)
  strip([-1.56,.956,.842],[-.77,1.4,.71],.075,paint)
  strip([-.47,.91,.913],[-.48,1.424,.72],.043,black)
  strip([-.78,.925,.924],[.93,.873,.926],.014,metal)
  box(.82,.955,s*.963,.22,.05,.23,black)
  box(.83,1.0,s*1.06,.2,.099,.183,paint)
  box(.724,1.0,s*1.06,.01,.07,.152,glass)
  box(-.32,.798,.972*s,.194,.029,.027,black)
  box(-.02,.209,.946*s,2.13,.09,.084,black)
  strip([-.951,.29,.949],[.9,.355,.949],.016,paint)
  strip([-.555,.865,.965],[-.61,.33,.925],.008,black)
  strip([1.02,.86,.98],[.906,.364,.955],.009,black)
  box(-1.87,1.005,.64*s,.085,.105,.043,black)
  box(-2.245,.69,.576*s,.02,.093,.46,red)
  box(-2.128,.731,.922*s,.185,.09,.063,red)
  box(-2.201,.222,.61*s,.128,.11,.248,metal)
  box(-2.27,.222,.61*s,.01,.082,.212,black)
  const head=box(2.124,.604,.715*s,.137,.124,.398,black)
  head.rotation.y=-s*.43
  box(2.174,.62,.738*s,.08,.054,.377,white).rotation.y=-s*.43
  box(2.139,.352,.719*s,.141,.16,.265,black).rotation.y=-s*.4
  for(const x of [-1.418,1.425]){
   const hub=new T.Group();hub.position.set(x,.371,.929*s);car.add(hub);wheels.push(hub)
   part(new T.CylinderGeometry(.402,.402,.07,40),black,x,.374,.976*s).rotation.x=Math.PI/2
   const tire=part(new T.CylinderGeometry(.369,.369,.235,48),rubber,0,0,0,hub);tire.rotation.x=Math.PI/2
   part(new T.TorusGeometry(.306,.06,10,48),rubber,0,0,s*.101,hub)
   part(new T.TorusGeometry(.266,.012,8,40),metal,0,0,s*.142,hub)
   part(new T.CylinderGeometry(.245,.245,.03,40),black,0,0,.124*s,hub).rotation.x=Math.PI/2
   for(let k=0;k<10;k++){
    const a=k*Math.PI/5
    box(.151*Math.cos(a),.151*Math.sin(a),.153*s,.225,.028,.025,metal,hub).rotation.z=a+.17
   }
   part(new T.CylinderGeometry(.072,.072,.04,16),metal,0,0,.16*s,hub).rotation.x=Math.PI/2
   part(new T.CylinderGeometry(.042,.042,.04,16),black,0,0,.17*s,hub).rotation.x=Math.PI/2
  }
 }
 const c=document.createElement('canvas');c.width=256;c.height=128
 const ctx=c.getContext('2d');ctx.filter='blur(8px)';ctx.fillRect(22,20,212,88)
 const shadow=part(new T.PlaneGeometry(5.6,3),new T.MeshBasicMaterial({map:new T.CanvasTexture(c),transparent:true,opacity:.72,depthWrite:false}),-.05,.018,-.08)
 shadow.rotation.x=-Math.PI/2
 loadCar().then(({scene})=>{
  scene.rotation.y=Math.PI/2
  scene.scale.setScalar(4.5/4.85)
  const hubs=[]
  scene.traverse(n=>{
   if(/^wheel_[FR][LR]$/.test(n.name))hubs.push(n)
   if(!n.isMesh)return
   const m=n.material
   if(m.isMeshStandardMaterial){
    m.envMap=envMap;m.envMapIntensity=1.1
    if(m.transmission){m.transmission=0;m.transparent=true;m.opacity=.65;m.depthWrite=false}
   }
  })
  for(const child of car.children)if(child!==shadow)child.visible=false
  car.add(scene)
  wheels.splice(0,wheels.length,...hubs)
  onReady()
 }).catch(()=>console.warn('轿车模型加载失败，使用简化小车'))
 return {car,wheels}
}

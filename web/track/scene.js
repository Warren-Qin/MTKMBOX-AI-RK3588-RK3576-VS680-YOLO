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

import {carDistance} from './distance.js'
import * as T from 'three'
import { mergeGeometries } from 'three/addons/utils/BufferGeometryUtils.js'
import { coupe } from './car.js'

function track(scene){
 let seed=1925
 function rnd(){seed=(1664525*seed+1013904223)>>>0;return seed/4294967296}
 function texture(w,h,draw){
  const c=document.createElement('canvas');c.width=w;c.height=h
  draw(c.getContext('2d'),w,h)
  const tex=new T.CanvasTexture(c);tex.colorSpace=T.SRGBColorSpace
  return tex
 }
 const sky=texture(2048,1024,(ctx,w,h)=>{
  const g=ctx.createLinearGradient(0,0,0,h/2)
  g.addColorStop(0,'#05468d');g.addColorStop(.65,'#419de7');g.addColorStop(.91,'#a8dafa');g.addColorStop(1,'#f2f4ee')
  ctx.fillStyle=g;ctx.fillRect(0,0,w,h)
  for(let i=0;i<50;i++){
   const x=rnd()*w,y=280+rnd()*200,width=15+rnd()*90
   for(let j=0;j<14;j++){
    const px=x+(rnd()-.5)*width,py=y+rnd()*9
    ctx.fillStyle='rgba(255,255,255,.14)';ctx.filter='blur(4px)'
    ctx.beginPath();ctx.ellipse(px,py,rnd()*30+9,rnd()*9+3,0,0,7);ctx.fill()
   }
  }
 })
 scene.add(new T.Mesh(new T.SphereGeometry(360,48,32),new T.MeshBasicMaterial({map:sky,side:T.BackSide,fog:false})))
 scene.fog=new T.FogExp2(0xd6e8f4,.0068)
 const asphalt=texture(512,512,(ctx,w,h)=>{
  const data=ctx.createImageData(w,h)
  for(let i=0;i<data.data.length;i+=4){
   const v=95+Math.floor(62*(rnd()-.5))
   data.data.set([v,v+2,v+4,255],i)
  }
  ctx.putImageData(data,0,0)
  for(let i=0;i<250;i++){
   ctx.fillStyle='rgba(20,28,36,.04)'
   ctx.fillRect(rnd()*w,rnd()*h,10+rnd()*220,rnd()*6)
  }
 })
 asphalt.wrapS=asphalt.wrapT=T.RepeatWrapping;asphalt.repeat.set(24,24);asphalt.anisotropy=4
 const road=new T.Mesh(new T.PlaneGeometry(170,170),new T.MeshLambertMaterial({map:asphalt}))
 road.rotation.x=-Math.PI/2;scene.add(road)
 const blocks=[]
 function solid(geo,x,y,z,color){
  geo.translate(x,y,z)
  const c=new T.Color(color),count=geo.attributes.position.count,colors=new Float32Array(3*count)
  for(let i=0;i<count;i++) c.toArray(colors,i*3)
  geo.setAttribute('color',new T.BufferAttribute(colors,3));blocks.push(geo)
 }
 function box(x,y,z,w,h,d,color,rot=0){
  solid(new T.BoxGeometry(w,h,d).rotateZ(rot),x,y,z,color)
 }
 function sign(text,x,y,z,w,h,bg='#122842',fg='white',angle=0){
  const map=texture(1024,128,(ctx,W,H)=>{
   ctx.fillStyle=bg;ctx.fillRect(0,0,W,H)
   ctx.fillStyle=fg;ctx.font='italic 1000 85px Arial';ctx.textAlign='center'
   ctx.fillText(text,512,96,945)
  })
  map.anisotropy=4
  const board=new T.Mesh(new T.PlaneGeometry(w,h),new T.MeshBasicMaterial({map}))
  board.position.set(x,y,z);board.rotation.y=angle;scene.add(board)
 }
 for(let i=0;i<2;i++){
  const a=i?-1:1
  for(let j=-22;j<=22;j++){
   box(j*3,.007,10*a,3,.012,.75,j%2?0xe34329:0xf8f7ee)
   box(j*3,.009,12*a,3,.015,3,0x168890)
  }
  box(0,.006,9.47*a,136,.01,.14,0xfafafa)
  box(0,.01,14.85*a,140,.02,2.65,0x90a445)
  for(let j=-11;j<=11;j++) box(j*6,.004,4.9*a,2.65,.006,.125,0xe5e4db)
  if(a>0)continue
  box(0,.52,16.7*a,145,1.04,.45,0xdbdbd6)
  box(0,.08,16.45*a,145,.14,.12,0x394858)
  for(let j=-20;j<=20;j++){
   box(j*3.6,1.82,16.8*a,.06,2.14,.07,0x44576a)
  }
  for(let j=0;j<4;j++)box(0,1.19+j*.51,16.8*a,145,.026,.026,0x637283)
 }
 for(let i=0;i<3;i++){
  for(let j=0;j<50;j++){
   const r=78+54*i+rnd()*18,a=j/50*Math.PI*2
   const height=12+i*17+rnd()*22
   const x=Math.sin(a)*r,z=Math.cos(a)*r
   solid(new T.ConeGeometry(26+rnd()*26,height,7).rotateY(rnd()*3),x,height*.48-1,z,[0x43746c,0x36576e,0x637d95][i])
  }
 }
 for(let i=0;i<320;i++){
  const x=rnd()*174-87,z=-(27+rnd()*40), h=3+rnd()*8
  for(const j of [0,1,2])solid(new T.ConeGeometry(h*(.21-j*.03),h*.56,7),x,h*(.3+j*.2),z,[0x174442,0x1e514a,0x306152][j])
 }
 for(let j=-10;j<=10;j++){
  const x=9*j
  if(j%2===0)sign('///   MTKMBOX',x,.56,-16.45,7,.85)
  else sign('▶  ▶  ▶  ▶  ▶',x,.56,-16.45,6,.85,'#ffbd2e','#132943')
 }
 // Circuit paddock and glass observation tower.
 for(let j=0;j<11;j++){
  const x=-46+j*5
  box(x,2.4,-24,4.94,4.8,8,0x94a3aa)
  box(x,2,-19.95,4.4,4,.1,0x283745)
  box(x,5.75,-24,4.98,2.1,8,0x1f4053)
  box(x,5.75,-19.93,.12,2.1,.14,0x849799)
  box(x,4.56,-23,5,.26,8.5,0xe5e8e3)
 }
 box(-21,7,-23,57,.42,10.3,0x1d3041)
 box(-21,6.83,-17.78,57,.21,.18,0xffb615)
 box(-15,6.9,-25,6.5,13.8,6.3,0xd3d5cf)
 for(let j=0;j<3;j++){
  box(-15,9+j*2.05,-24,8,1.85,7,0x244053)
  box(-15,10+j*2.05,-24,8.9,.2,7.6,0xf8f3e6)
  for(let k=-3;k<=3;k++)box(-15+k,9+j*2.05,-20.46,.08,1.83,.12,0x536670)
 }
 sign('MTKMBOX    /    01',-15,7.65,-19.2,9.4,1.36,'#ffb323','#101c2a')
 for(let j=-4;j<=4;j++){
  const x=j*16+8
  box(x,5.8,-20,.14,11.6,.14,0x394e5e)
  box(x,11.67,-20,2.7,.84,.19,0x314555)
  for(let k=-2;k<=2;k++)box(x+k*.5,11.69,-19.88,.4,.63,.08,0xe1e4df)
 }
 for(let k=0;k<9;k++){
  const x=8+k*4
  box(x,3.25,-19,.099,6.5,.1,0x445769)
  box(x+.65,5.34,-19,1.3,2.27,.085,k%2?0xf5f7f7:0xff9426)
 }
 for(let k=-9;k<10;k++){
  if(!k)continue // Keep the centre of the test lane clear.
  const x=k*7
  for(const z of [-8.3,8.3]){
   box(x,.045,z,.46,.085,.46,0x1e2a33)
   solid(new T.ConeGeometry(.195,.61,14),x,.37,z,0xf8681d)
   solid(new T.CylinderGeometry(.075,.12,.134,14),x,.384,z,0xffffff)
  }
 }
 const geo=mergeGeometries(blocks)
 for(const b of blocks)b.dispose()
 scene.add(new T.Mesh(geo,new T.MeshLambertMaterial({vertexColors:true})))
}

export function circuit(canvas,onReady){
 const renderer=new T.WebGLRenderer({canvas,antialias:true,powerPreference:'high-performance'})
 const scene=new T.Scene(),camera=new T.PerspectiveCamera(50,1,.06,500)
 scene.add(new T.HemisphereLight(0xf1f7ff,0xaca298,1.75))
 const sun=new T.DirectionalLight(0xfff1da,2.04);sun.position.set(5,10,6);scene.add(sun)
 track(scene)
 const {car,wheels}=coupe(onReady);scene.add(car)
 const target=new T.Vector3()
 let width,height,focal,dist,yaw=0,pitch=0
 function resize(){
  width=Math.round(innerWidth*devicePixelRatio);height=Math.round(innerHeight*devicePixelRatio)
  renderer.setSize(width,height,false);camera.aspect=width/height
  focal=height/(2*Math.tan(25*Math.PI/180));dist=carDistance(focal)
  document.documentElement.style.setProperty('--roi',320/devicePixelRatio+'px')
 }
 function reset(){yaw=0;pitch=0}
 function look(dx,dy,gain){
  yaw+=dx*gain/focal
  pitch=Math.max(-.92,Math.min(.89,pitch+dy*gain/focal))
 }
 function render(p,preview){
  car.position.set(p.x,0,p.z); car.rotation.y=-p.heading
  for(const w of wheels){
   if(w.name.startsWith('wheel_'))w.rotation.x=(w.name.endsWith('R')?-1:1)*p.wheel*.37/(.334*4.5/4.85)
   else w.rotation.z=-p.wheel
  }
  if(preview){
   const d=4.8/Math.min(camera.aspect,1.35)+3.45
   camera.position.set(d*.62,1.47,d*.8)
   camera.lookAt(0,innerHeight>770?-.41:-.64,0)
  }else{
   // Keep the same viewing angle and approximate car width in the HDMI crop at 1080p and 4K.
   camera.position.set(0,.72+dist*.17,dist)
   camera.rotation.set(-Math.atan(.17)-pitch,-yaw,0,'YXZ')
  }
  camera.updateProjectionMatrix()
  renderer.render(scene,camera)
  target.set(p.x,.72,p.z)
  if(target.applyMatrix4(camera.matrixWorldInverse).z>=0)return Infinity
  target.applyMatrix4(camera.projectionMatrix)
  if(Math.abs(target.x)>1||Math.abs(target.y)>1)return Infinity
  return Math.hypot(target.x*width,target.y*height)/2
 }
 resize()
 return {resize,render,look,reset,get size(){return [width,height]}}
}

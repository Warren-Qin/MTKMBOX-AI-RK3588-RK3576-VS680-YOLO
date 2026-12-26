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
import {mergeGeometries} from 'three/addons/utils/BufferGeometryUtils.js'

function paint(w,h,fn){
 const canvas=document.createElement('canvas')
 canvas.width=w;canvas.height=h
 fn(canvas.getContext('2d'),w,h)
 const map=new T.CanvasTexture(canvas);map.colorSpace=T.SRGBColorSpace
 map.anisotropy=4;return map
}

export function plaza(scene){
 let seed=1921
 const rand=()=>((seed=Math.imul(seed,1664525)+1013904223>>>0)/4294967296)
 const sky=paint(2048,1024,(c,w,h)=>{
  const g=c.createLinearGradient(0,185,0,530)
  g.addColorStop(0,'#2586cf');g.addColorStop(.61,'#64b8ee');g.addColorStop(1,'#ffe9c9')
  c.fillStyle=g;c.fillRect(0,0,w,h)
  for(let i=0;i<42;i++){
   const x=rand()*w,y=352+rand()*144
   for(let k=0;k<14;k++){
    c.fillStyle='rgba(255,252,246,.11)';c.beginPath()
    c.ellipse(x+rand()*104,y+rand()*6,rand()*40+7,rand()*6+2,-.03,0,7);c.fill()
   }
  }
 })
 // The backdrop must remain visible at every camera position, even beyond the court.
 sky.mapping=T.EquirectangularReflectionMapping
 scene.background=sky
 scene.fog=new T.FogExp2(0xffedd5,.006)
 const batches=[[],[],[]]
 function add(g,x,y,z,color,type=0){
  g.translate(x,y,z)
  const c=new T.Color(color),rgb=new Float32Array(3*g.attributes.position.count)
  for(let i=0;i<rgb.length;i+=3)c.toArray(rgb,i)
  g.setAttribute('color',new T.BufferAttribute(rgb,3))
  batches[type].push(g)
 }
 const box=(x,y,z,w,h,d,col,ry=0,type=0)=>add(new T.BoxGeometry(w,h,d).rotateY(ry),x,y,z,col,type)
 function post(x,y,z,r,h,col,lean=0){
  add(new T.CylinderGeometry(r*.87,r,h,10).rotateZ(lean),x,y,z,col)
 }
 function cable(a,b,c,width=.017,col=0x282726){
  const curve=new T.QuadraticBezierCurve3(...[a,b,c].map(p=>new T.Vector3(...p)))
  add(new T.TubeGeometry(curve,22,width,5),0,0,0,col)
 }
 function label(text,x,y,z,w,h,fg='#fffbe9',bg='',rot=0){
  const map=paint(1024,Math.round(1024*h/w),(c,W,H)=>{
   if(bg){c.fillStyle=bg;c.fillRect(0,0,W,H)}
   c.textAlign='center';c.textBaseline='middle';c.fillStyle=fg
   c.font='900 '+H*.84+'px Arial, sans-serif';c.fillText(text,W/2,H*.54,W*.94)
  })
  const sign=new T.Mesh(new T.PlaneGeometry(w,h),new T.MeshLambertMaterial({map,transparent:true,depthWrite:false}))
  sign.position.set(x,y,z);sign.rotation.y=rot;scene.add(sign)
 }
 const floor=paint(1024,1024,(c,w,h)=>{
  const data=c.createImageData(w,h)
  for(let i=0;i<data.data.length;i+=4){
   const n=rand()*24-12
   data.data.set([189+n,181+n,164+n,255],i)
  }
  c.putImageData(data,0,0)
  for(let i=0;i<12;i++)for(let j=0;j<8;j++){
   const x=(j-(i%2)*.5)*128,y=i*h/12
   c.fillStyle='rgba(85,72,56,'+rand()*.11+')';c.fillRect(x,y,127,h/12-1)
   c.strokeStyle='#766c5e88';c.lineWidth=1.4;c.strokeRect(x,y,128,h/12)
   c.strokeStyle='#fff2df99';c.strokeRect(x+2,y+2,124,h/12-4)
  }
  for(let i=0;i<13000;i++){
   c.fillStyle=i%2?'#55452b10':'#fffde812';c.fillRect(rand()*w,rand()*h,rand()*9,rand()*3)
  }
 })
 floor.wrapS=floor.wrapT=T.RepeatWrapping;floor.repeat.set(24,24)
 const road=new T.Mesh(new T.PlaneGeometry(220,220),new T.MeshLambertMaterial({map:floor}))
 road.rotation.x=-Math.PI/2;road.receiveShadow=true;scene.add(road)
 const wall=paint(256,256,(c,w,h)=>{
  c.fillStyle='white';c.fillRect(0,0,w,h)
  for(let i=0;i<27000;i++){
   c.fillStyle='rgba(69,49,38,'+rand()*.16+')';c.fillRect(rand()*w,rand()*h,rand()*4,rand()*3)
  }
 })
 wall.wrapS=wall.wrapT=T.RepeatWrapping;wall.repeat.set(3,2)
 const sand=0xe7c69d, ivory=0xffefd1,coral=0xd77550,teal=0x286063,dark=0x263b42,wood=0x805335
 function windowAt(x,y,z,w=1.05,h=1.65){
  box(x,y,z,w+.27,h+.25,.14,ivory)
  box(x,y,z+.09,w,h,.13,0x2c3539)
  for(const s of [-1,1]){
   box(x+s*w*.245,y,z+.17,w*.46,h,.075,teal)
   for(let k=-4;k<=4;k++)box(x+s*w*.245,y+k*h*.096,z+.213,w*.36,.041,.035,0x477f7e)
  }
  box(x,y-h*.5-.08,z+.11,w+.47,.13,.42,sand)
 }
 function house(x,z,w,h,c,style=0){
  box(x,h/2,z-3,w,h,6,c,0,1)
  box(x,h-.14,z-2.97,w+.3,.22,6.4,ivory)
  box(x,h+.19,z-3,w,.45,5.95,c,0,1)
  box(x,h+.44,z-3,w+.11,.11,6.08,ivory)
  box(x,.29,z+.035,w,.58,.115,0x9d8067)
  for(let k=0;k<w-1;k+=.92)box(x-w/2+.55+k,h-.45,z+.12,.135,.16,.43,wood)
  if(style===1){
   box(x,1.67,z+.08,w*.74,3.28,.21,dark)
   for(let k=0;k<22;k++)box(x, .1+k*.147,z+.215,w*.72,.13,.19,teal)
   box(x,3.62,z+.68,w*.86,.15,1.46,wood)
   label('STUDIO   02',x,4.39,z+.07,w*.6,.92,'#fff2d9','#254951')
  }else if(style===2){
   label('02',x,3.32,z+.04,3.9,3.74)
   label('MOTION   LAB',x,1.39,z+.04,3.6,.54)
  }else{
   for(let n=0;n<Math.floor(w/2.5);n++)windowAt(x-w/2+1.4+2.5*n,h-1.98,z+.05)
   const y=1.42
   box(x,y,z+.04,2.15,2.9,.14,ivory)
   box(x,y,z+.15,1.88,2.8,.2,teal)
   for(let k=-4;k<=4;k++)box(x+.2*k,y,z+.26,.024,2.78,.03,0x183c43)
   for(let k=-5;k<=5;k++){
    const color=k%2===0?ivory:coral
    add(new T.BoxGeometry(.397,.06,1.48).rotateX(.23),x+k*.395,3.31,z+.67,color)
    box(x+k*.395,3.03,z+1.38,.397,.25,.08,color)
   }
  }
  if(h>6){
   post(x+1,h+1.45,z-2,.03,2.6,dark)
   for(let j=0;j<4;j++)box(x+1,h+2+j*.19,z-2,1.5-j*.21,.024,.027,dark,.26)
  }
 }
 for(let n=0;n<44;n++){
  const a=rand()*6.28,r=115+rand()*15,h=9+rand()*15
  add(new T.ConeGeometry(16+rand()*22,h,8).rotateY(rand()),Math.cos(a)*r,h*.32,Math.sin(a)*r,0x819393,2)
 }
 for(let n=-5;n<=5;n++){
  const h=5+rand()*7,x=n*8
  box(x,h/2,-36-rand()*4,8.1,h,9,n%2?0xecd8bc:0xb49878,0,2)
  box(x+2,h*.5+1,-37,3.7,h,6,0xffefd4,0,2)
  box(x,2,84,8.1,5,4,sand)
 }
 house(-16,-14,8,9,0xe4cda7)
 house(-9,-18,7,6,coral,2)
 house(-1.4,-23,9.2,6.9,ivory)
 house(8.1,-21,7.6,5.55,0xdbaa7c,1)
 house(16,-16.7,7.4,8.3,ivory)
 for(const s of [-1,1]){
  box(s*15,2,-7,1,4,19,0xe5c29c,0,1)
  box(s*15,4,-7,1.22,.15,19,ivory)
  box(s*14.44, .53,-7,.14,1.06,19,teal)
  for(let j=0;j<4;j++)box(s*14.4,2,-j*4,.4,4.4,.4,ivory)
 }
 for(const [x,z] of [[-14,-12.3],[12,-13],[9.7,-16.8],[-4.1,-19.9],[-11.7,-15]]){
  for(let i=0;i<2;i++){
   const bx=x+i*1.4,by=.66
   box(bx,by,z,1.29,1.3,1.29,0xa87c4f)
   for(let k=-2;k<=2;k++)box(bx+k*.243,by,z+.657,.225,1.2,.04,0xcb9b6c)
   for(const s of [-1,1]){
    box(bx+s*.54,by,z+.7,.087,1.29,.09,wood)
    box(bx,by+s*.55,z+.71,1.3,.093,.09,wood)
   }
  }
 }
 // Curved fronds cut into tapered leaflets and a segmented trunk.
 function palm(x,z,h){
  for(let i=0;i<18;i++)add(new T.CylinderGeometry(.16,.217,h/18+.025,10).rotateZ(-.072),x+.072*h*(i+.5)/18,h*(i+.5)/18,z,i%2?0x85603d:0x926b44)
  x+=.072*h
  for(let n=0;n<15;n++){
   const a=2.4*n,r=2.15+rand()*1.4,rise=1.1+rand()*1.55,drop=2+rand()*1.4
   const pt=t=>[x+r*t*Math.cos(a),h+rise*t-drop*t*t,z+r*t*Math.sin(a)]
   cable(pt(0),[x+r*.5*Math.cos(a),h+rise*.5,z+r*.5*Math.sin(a)],pt(1),.033,0x636c2a)
   for(let j=1;j<16;j++)for(const s of [-1,1]){
    const t=j/16,[px,py,pz]=pt(t),len=.8*Math.sin(t*2.8)+.12
    const g=new T.ConeGeometry(.13,len,4).scale(1,1,.21).rotateX(1.13).rotateY(-s*.88).rotateZ(Math.PI).rotateY(Math.PI*.5-a)
    add(g,px+len*.24*Math.cos(a)-s*len*.27*Math.sin(a),py-len*.25,pz+len*.24*Math.sin(a)+s*len*.27*Math.cos(a),[0x607e2f,0x496827,0x759635,0x3b642e][n%4])
   }
  }
 }
 palm(-12.9,-12.2,8.3);palm(10.4,-14.2,8.35);palm(13.6,-13.5,6.7);palm(-4.8,-22,7.7)
 for(const x of [-11,3.47,13]){
  post(x,3.61,-17.3,.11,7.22,wood)
  box(x,6.81,-17.3,1.18,.11,.1,wood)
  for(const s of [-1,1])post(x+s*.47,6.96,-17.3,.048,.21,dark)
 }
 for(const j of [0,.18,.5]){
  cable([-11,6.98+j,-17.3],[-3,4.3+j,-17.2],[3.47,6.94+j,-17.3])
  cable([3.47,6.94+j,-17.3],[9,5.4+j,-16.8],[13,6.98+j,-17.3])
 }
 // Painted test lanes and edge markings.
 for(let k=-4;k<=4;k++){
  const z=-9+k*2.6
  for(let j=-13;j<=13;j++)box(j,.009,z,.46,.008,.044,0xfff9dd)
 }
 for(const x of [-7.8,7.8]){
  box(x,.012,-8,.105,.01,13,0xf9b53b)
  for(let i=0;i<14;i++)box(x+Math.sign(x)*.18,.012,-1.5-i,.32,.01,.05,0xf9b53b)
 }
 for(const [k,gs] of batches.entries()){
  const mesh=new T.Mesh(mergeGeometries(gs),new T.MeshLambertMaterial({vertexColors:true,map:k===1?wall:null}))
  mesh.castShadow=k!==2;mesh.receiveShadow=true;scene.add(mesh)
  gs.forEach(g=>g.dispose())
 }
}

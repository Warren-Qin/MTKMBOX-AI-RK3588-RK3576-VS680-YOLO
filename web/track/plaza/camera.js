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
import {RoundedBoxGeometry} from 'three/addons/geometries/RoundedBoxGeometry.js'
import {mergeGeometries} from 'three/addons/utils/BufferGeometryUtils.js'

// Modelled viewfinder prop. No video input, render capture or browser media access.
export function fieldCamera(){
 const scene=new T.Scene(),camera=new T.PerspectiveCamera(39,1,.01,20)
 const rig=new T.Group();scene.add(rig)
 const graphite=0x282b31,black=0x10141a,slate=0x3d4348,rubber=0x191b20,metal=0x96a0a6,orange=0xfc6927
 const batch=[]
 function add(g,c,x,y,z){
  g.translate(x,y,z)
  const color=new T.Color(c),rgb=new Float32Array(3*g.attributes.position.count)
  for(let i=0;i<rgb.length;i+=3)color.toArray(rgb,i)
  g.setAttribute('color',new T.BufferAttribute(rgb,3))
  batch.push(g.index?g.toNonIndexed():g)
 }
 function box(x,y,z,w,h,d,c,r=.04){
  add(new RoundedBoxGeometry(w,h,d,2,r),c,x,y,z)
 }
 function disk(x,y,z,r,h,c,back=false,n=48){
  add(new T.CylinderGeometry(r,r,h,n).rotateX(back?Math.PI/2:0),c,x,y,z)
 }
 box(0,0,0,2.8,1.62,.65,graphite,.103)
 box(1,.02,-.13,.86,1.69,1.07,rubber,.19)
 box(-.05,.72,0,2.68,.26,.7,slate,.07)
 box(-.08,.9,.01,.86,.49,.71,graphite,.12)
 box(-.08,1.14,0,.46,.038,.41,metal)
 box(-.08,1.16,.007,.32,.025,.38,black)
 box(-.08,.855,.41,.73,.49,.36,black,.105)
 box(-.08,.855,.59,.56,.35,.04,slate)
 box(-.08,.855,.623,.41,.24,.06,0x0f1823)
 box(-.08,.855,.654,.25,.123,.012,0x2a4556)
 disk(-.08,.04,-.61,.75,.68,black,true)
 for(const [z,r,d,c] of [[-.46,.77,.06,orange],[-.69,.8,.24,slate],[-1.21,.82,.76,rubber],[-1.54,.84,.04,orange],[-1.85,.86,.5,graphite],[-2.19,.92,.37,black]]){
  disk(-.08,.04,z,r,d,c,true)
 }
 for(let i=0;i<116;i++){
  const a=i/116*Math.PI*2
  add(new T.BoxGeometry(.018,.016,.56).rotateZ(a),slate,-.08+Math.sin(a)*.82,.04-Math.cos(a)*.82,-1.18)
 }
 for(const x of [-.98,.82]){
  disk(x,.899,0,.317,.16,black)
  disk(x,.985,0,.296,.033,slate)
  disk(x,1.007,0,.229,.024,graphite)
  for(let i=0;i<36;i++){
   const a=i*Math.PI/18
   add(new T.BoxGeometry(.019,.12,.02),slate,x+.317*Math.sin(a),.9,.317*Math.cos(a))
   if(i%3===0)add(new T.BoxGeometry(.016,.013,.057).rotateY(a),i?metal:orange,x+.248*Math.sin(a),1.01,.248*Math.cos(a))
  }
 }
 disk(1.14,.91,-.43,.175,.115,metal);disk(1.14,.983,-.43,.143,.05,black)
 disk(.48,.886,.11,.088,.081,orange)
 box(-.359,-.121,.361,1.809,1.218,.2,black,.065)
 box(-.359,-.12,.468,1.686,1.098,.04,slate)
 box(-.359,-.12,.495,1.63,1.05,.04,0x131b23)
 disk(.924,-.12,.414,.275,.106,black,true)
 disk(.924,-.12,.489,.226,.057,slate,true)
 disk(.924,-.12,.529,.129,.046,black,true)
 for(let i=0;i<4;i++)disk(.924+Math.cos(i*1.57)*.19,-.12+Math.sin(i*1.57)*.19,.521,.019,.014,metal,true)
 for(const [x,y] of [[.68,.31],[1.1,.31],[.68,-.587],[1.1,-.587],[-1.17,.668],[-.83,.668]]){
  disk(x,y,.379,.099,.117,black,true);disk(x,y,.441,.053,.012,slate,true)
 }
 for(let i=0;i<4;i++)disk(.15+i*.065,.573,.362,.014,.055,black,true)
 box(.57,.11,.485,.036,.045,.013,0x82ffa0)
 // Visible hand wrapped around the right grip, with cuff and thumb.
 add(new T.SphereGeometry(1,24,18).scale(.46,.76,.54).rotateZ(.19),0xa66343,1.57,-.374,.14)
 add(new T.SphereGeometry(1,22,16).scale(.22,.494,.21).rotateZ(.47),0xc8875b,1.43,.025,.53)
 add(new T.SphereGeometry(1,16,12).scale(.132,.154,.031).rotateZ(.47),0xdc9e79,1.29,.271,.69)
 add(new T.CylinderGeometry(.462,.64,1.87,24).rotateZ(.34),0x243441,1.98,-1.5,.28)
 add(new T.CylinderGeometry(.48,.51,.36,24).rotateZ(.34),0x172330,1.72,-.825,.21)
 add(new T.SphereGeometry(1,24,16).scale(.57,.39,.89).rotateZ(.7),0xbe7d53,-.94,-.715,-.76)
 add(new T.CylinderGeometry(.389,.62,2.05,24).rotateZ(-.63),0x253742,-1.56,-1.41,-.34)
 const model=new T.Mesh(mergeGeometries(batch),new T.MeshStandardMaterial({vertexColors:true,roughness:.54,metalness:.18}))
 rig.add(model);batch.forEach(g=>g.dispose())
 const panel=document.createElement('canvas');panel.width=512;panel.height=320
 const c=panel.getContext('2d')
 c.fillStyle='#121c25';c.fillRect(0,0,512,320)
 c.fillStyle='#f3f6f7';c.font='bold 29px monospace'
 c.fillText('M    1/500    F2.8',24,47);c.fillText('ISO  200',330,47)
 c.strokeStyle='#4f6371';c.lineWidth=2;c.strokeRect(24,69,464,180)
 c.fillStyle='#668090';c.font='bold 19px monospace';c.fillText('MTKMBOX',208,228)
 c.fillStyle='#f8ac52';c.fillText('AF-C',25,292)
 c.fillStyle='#fff';c.fillText('35 mm',395,292)
 for(let i=-10;i<=10;i++)c.fillRect(250+i*11,270,2,i%5?7:16)
 c.fillStyle='#ff9847';c.fillRect(248,266,6,23)
 c.strokeStyle='#82f0d5';c.lineWidth=4
 for(const s of [-1,1])for(const j of [-1,1]){
  c.beginPath();c.moveTo(256+s*29,151+j*37);c.lineTo(256+s*50,151+j*37);c.lineTo(256+s*50,151+j*18);c.stroke()
 }
 const map=new T.CanvasTexture(panel);map.colorSpace=T.SRGBColorSpace
 const screen=new T.Mesh(new T.PlaneGeometry(1.57,.98),new T.MeshBasicMaterial({map}))
 screen.position.set(-.359,-.12,.521);rig.add(screen)
 scene.add(new T.HemisphereLight(0xe2efff,0xdcb18a,2.3))
 const lamp=new T.DirectionalLight(0xfff1d4,2.3);lamp.position.set(-4,7,-2);scene.add(lamp)
 function render(renderer,aspect,preview,sway){
  camera.aspect=aspect;camera.updateProjectionMatrix()
  const k=Math.min(1,aspect/1.45)*(preview?.132:.107)
  rig.scale.setScalar(k)
  rig.rotation.set(.45,.42,-.096)
  rig.position.set((.25*aspect),-.299-(preview?.004:.04)+sway,-1.24)
  renderer.clearDepth();renderer.render(scene,camera)
 }
 return render
}

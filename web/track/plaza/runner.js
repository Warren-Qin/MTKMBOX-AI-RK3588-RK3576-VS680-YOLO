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

import {clone} from 'three/addons/utils/SkeletonUtils.js'
import {loadWalker} from '../models/assets.js'
import * as T from 'three'
import { mergeGeometries } from 'three/addons/utils/BufferGeometryUtils.js'
import { patrol, gait } from './motion.js'

const uniforms = [
  [0xed4d18,0x172838,0xa96947,0x231c1a,0xffb944],
  [0x12628b,0x202736,0x83412c,0x1b1617,0x85ddf0],
  [0xf2e7cf,0x234052,0xd5986c,0x482920,0x17697a],
  [0xd39629,0x1a2736,0x593123,0x221a18,0xfff8d8],
  [0x197969,0x1e2834,0xcb8957,0x291b1a,0xc6e665]
]
const fabric = new T.MeshStandardMaterial({vertexColors:true,roughness:.88})
const white=0xf6f2e4,sole=0x1b242d
function joint(parent,x,y,z){
 const g = new T.Group();g.position.set(x,y,z);parent.add(g);return g
}
// Each rigid part is batched; local Y is up and the runner faces +Z.
function part(parent,build){
 const list=[]
 const place=(geo,c,x,y,z,rx=0,rz=0)=>{
  geo.rotateX(rx);geo.rotateZ(rz);geo.translate(x,y,z)
  const tint=new T.Color(c), rgb=new Float32Array(geo.attributes.position.count*3)
  for(let i=0;i<rgb.length;i+=3)tint.toArray(rgb,i)
  geo.setAttribute('color',new T.BufferAttribute(rgb,3));list.push(geo)
 }
 function egg(c,x,y,z,w,h,d,rx=0,rz=0){
  place(new T.SphereGeometry(1,14,10).scale(w,h,d),c,x,y,z,rx,rz)
 }
 function taper(c,x,y,z,top,bottom,h,depth=1,rx=0){
  place(new T.CylinderGeometry(top,bottom,h,16).scale(1,1,depth),c,x,y,z,rx)
 }
 build(egg,taper)
 const mesh=new T.Mesh(mergeGeometries(list),fabric)
 mesh.castShadow=true;mesh.receiveShadow=true;parent.add(mesh)
 for(const g of list)g.dispose()
}
export function runner(i){
 const [jersey,pants,skin,hair,trim]=uniforms[i]
 const body=new T.Group(),hip=joint(body,0,.94,0),chest=joint(hip,0,.025,0)
 const head=joint(chest,0,.525,.035)
 const limbs=[]
 part(hip,(egg)=>{
  egg(pants,0,-.022,0,.188,.145,.132)
 })
 part(chest,(egg,taper)=>{
  taper(jersey,0,.233,0,.219,.163,.365,.636)
  egg(jersey,0,.377,.005,.238,.108,.137)
  egg(jersey,0,.068,0,.18,.093,.123)
  taper(jersey,0,.056,0,.18,.19,.09,.72)
  taper(trim,0,.02,0,.19,.188,.019,.725)
  taper(skin,0,.492,.026,.069,.084,.108,1,-.14)
  taper(trim,0,.46,.017,.089,.096,.028,.92)
  for(const s of [-1,1]){
   egg(trim,s*.18,.365,.068,.028,.109,.018,-.1,-s*.18)
   egg(jersey,s*.206,.36,0,.078,.09,.104)
  }
  egg(white,.085,.346,.128,.035,.014,.005)
  egg(white,-.08,.33,-.128,.012,.06,.004)
  egg(white,-.04,.33,-.132,.012,.06,.004)
 })
 part(head,(egg,taper)=>{
  egg(skin,0,.115,.012,.097,.129,.112)
  egg(skin,0,.06,.05,.08,.08,.078)
  egg(skin,0,.092,.127,.019,.024,.019)
  for(const side of [-1,1]){
   egg(skin,.095*side,.093,.005,.018,.035,.019)
   egg(sole,.044*side,.124,.112,.044,.021,.013,0,side*.09)
   egg(sole,.087*side,.129,.05,.009,.009,.067)
  }
  egg(sole,0,.126,.12,.024,.008,.008)
  egg(hair,0,.151,-.028,.107,.113,.113)
  egg(hair,0,.061,-.059,.081,.072,.054)
  if(i%2===0){
   egg(pants,0,.195,0,.114,.083,.137)
   egg(pants,0,.167,.109,.112,.012,.098,.085)
   egg(trim,0,.19,.132,.028,.014,.005)
  }else{
   egg(hair,0,.209,.022,.112,.079,.114,-.22)
   if(i===1)egg(hair,0,.16,-.147,.062,.082,.071)
  }
 })
 for(const side of [-1,1]){
  const thigh=joint(hip,.102*side,-.035,0), shin=joint(thigh,0,-.427,0),foot=joint(shin,0,-.406,0)
  part(thigh,(egg,taper)=>{
   taper(pants,0,-.197,0,.102,.067,.39,1.16)
   egg(pants,0,-.145,0,.102,.198,.119)
   taper(pants,0,-.30,0,.092,.091,.091,1.1)
   egg(trim,side*.094,-.185,0,.008,.145,.018)
   egg(pants,0,-.403,0,.069,.085,.075)
  })
  part(shin,(egg,taper)=>{
   egg(pants,0,-.077,-.012,.068,.14,.081)
   taper(pants,0,-.18,-.006,.067,.038,.327,1.1)
   taper(white,0,-.35,0,.045,.042,.115)
   taper(trim,0,-.321,0,.046,.046,.018)
  })
  part(foot,(egg)=>{
   egg(sole,0,-.047,.065,.061,.026,.151)
   egg(white,0,-.032,.065,.065,.032,.154)
   egg(jersey,0,-.006,.036,.061,.052,.121,.18)
   egg(white,0,-.016,.139,.06,.028,.07)
  })
  const upper=joint(chest,.224*side,.366,0),arm=joint(upper,0,-.3,0)
  upper.rotation.z=side*.104
  part(upper,(egg,taper)=>{
   egg(skin,0,-.196,0,.054,.148,.061)
   taper(jersey,0,-.082,0,.081,.072,.18,1.08)
   taper(trim,0,-.165,0,.073,.074,.02,1.1)
  })
  part(arm,(egg,taper)=>{
   egg(skin,0,-.08,0,.049,.125,.054)
   taper(skin,0,-.163,0,.048,.03,.21)
   if(side===1)taper(pants,0,-.223,0,.043,.04,.032)
   egg(skin,0,-.293,.009,.038,.065,.049,-.17)
   egg(skin,-side*.019,-.28,.039,.023,.043,.023)
  })
  limbs.push({side,thigh,shin,foot,upper,arm})
 }
 let mixer,walk
 loadWalker().then(({scene,animations})=>{
  const model=clone(scene)
  model.scale.setScalar([1,.97,1.035,.95,1.015][i])
  model.traverse(node=>{
   if(!node.isMesh)return
   node.castShadow=node.receiveShadow=true
   node.frustumCulled=false
   // Tint only the neutral fabric, preserving skin tone and jeans.
   const mat=node.material=node.material.clone()
   mat.onBeforeCompile=shader=>{
    shader.uniforms.jacket={value:new T.Color(jersey)}
    shader.fragmentShader='uniform vec3 jacket;\n'+shader.fragmentShader.replace('#include <map_fragment>',`#include <map_fragment>
     vec3 c=diffuseColor.rgb;
     float chroma=max(max(c.r,c.g),c.b)-min(min(c.r,c.g),c.b);
     diffuseColor.rgb=mix(c,c*jacket*1.7,(1.-smoothstep(.015,.06,chroma))*(1.-smoothstep(.52,.76,c.g)));`)
   }
  })
  const clip=animations.find(a=>a.name==='walk')
  const player=new T.AnimationMixer(model)
  player.clipAction(clip).play()
  walk=clip.duration
  mixer=player
  hip.visible=false;body.add(model)
 }).catch(()=>console.warn('人物模型加载失败，使用简化人物'))
 const point=new T.Vector3()
 function update(distance,half,pace,z,stride){
  const p=patrol(distance,half)
  body.position.set(p.x,0,z)
  body.rotation.y=p.angle
  if(mixer){
   mixer.setTime((stride/(2*Math.PI)%1)*walk)
   return point.set(body.position.x,.9,z)
  }
  const run=T.MathUtils.clamp((pace-1.25)/2.6,0,1)
  // Cycle by travelled path length, with a planted stance and a flexed swing knee.
  const phase=stride
  const amplitude=Math.abs(p.speed)
  chest.rotation.x=.07+run*.15
  chest.rotation.y=Math.sin(phase)*.15
  head.rotation.x=-chest.rotation.x*.84
  head.rotation.y=-chest.rotation.y-.24*p.speed
  for(const {side,thigh,shin,foot,upper,arm} of limbs){
   const pose=gait(phase,run,amplitude,side)
   hip.position.y=pose.hip
   const s=side*pose.swing
   thigh.rotation.x=pose.thigh
   shin.rotation.x=pose.knee
   foot.rotation.x=pose.foot
   upper.rotation.x=s*(.41+run*.43)+.18
   arm.rotation.x=-.55-run*.8-.22*s
  }
  point.set(body.position.x,.9,z)
  return point
 }
 return {body,update}
}

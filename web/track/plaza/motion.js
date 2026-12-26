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

import {carDistance} from '../distance.js'
// Distance is integrated in metres, so pausing and changing pace never jump the runner.
export function patrol(distance, half, turn = .38) {
  const cycle = half * 4
  const u = ((distance + half) % cycle + cycle) % cycle
  const direction = u < 2 * half ? 1 : -1
  const x = (u < 2 * half ? u : cycle - u) - half
  const r = Math.min(turn, half / 3)
  const edge = half - Math.abs(x)
  const a = Math.min(1, edge / r)
  const speed = direction * Math.sin(a * Math.PI / 2)
  return {
    x: edge >= r ? x : Math.sign(x) * (half - r + 2 * r / Math.PI * Math.cos(a * Math.PI / 2)),
    angle: direction * a * Math.PI / 2, speed
  }
}
export function framing(focal,depth,range,preview=false){
  // Move the camera back, keeping the runners on the painted lanes.
  const far=depth===-1
  const base=far?Math.max(9,Math.min(72,carDistance(focal))):depth || (preview?9:Math.min(17.5,Math.max(6,focal/128)))
  // Reserve space for the leading foot during a full stride at either edge.
  const half=Math.max(.42,Math.min(2.7,148*base/focal-.6))
  return {base,lane:far||!depth?9:base,span:range==='short'?half:range==='wide'?7.4:4.7}
}

export function wrapError(x,y,w,h) {
  return Math.abs(x)>1 || Math.abs(y)>1 ? Infinity : Math.hypot(x*w,y*h)*.5
}

// Solve an ankle trajectory in the sagittal plane. Both legs use the same
// stride clock, offset by half a gait cycle. A stance foot travels backwards
// relative to the pelvis at the speed of the runner.
export function gait(phase,run,amount,side){
 const cycle=phase/(2*Math.PI)+(side<0?.5:0)
 const t=cycle-Math.floor(cycle)
 const stance=.54-.224*run, reach=(.74+.61*run)*stance
 const u=Math.max(0,(t-stance)/(1-stance))
 const lift=Math.sin(Math.PI*u)
 const footZ=t<=stance ? reach*(1-2*t/stance) : -reach*Math.cos(Math.PI*u)
 const y=.085+amount*lift*(.12+.23*run)*(1.3-.62*u)
 const toe=lift*amount*(.22+run*.61)*(1-u)
 const z=footZ*amount
 const base=.086+.035+Math.sqrt(.826**2-reach**2)
 const hip=.929+amount*(base-.929+(.052+run*.025)*Math.sin(phase)**2)
 const down=Math.max(.1,hip-y-.035)
 const d=Math.min(.8329,Math.hypot(down,z))
 const a=.427,b=.406
 const knee=Math.acos((d*d-a*a-b*b)/(2*a*b))
 const thigh=-Math.atan2(z,down)-Math.acos((a*a+d*d-b*b)/(2*a*d))
 return {hip,thigh,knee,foot:toe-thigh-knee,swing:amount*Math.cos(phase-Math.PI*stance+Math.PI*.5)}
}

// Free camera movement in the ground plane, independent of the start preset.
export function walkDelta(keys,yaw,dt){
 const forward=Number(keys.has('KeyW'))-Number(keys.has('KeyS'))
 const right=Number(keys.has('KeyD'))-Number(keys.has('KeyA'))
 const speed=keys.has('ShiftLeft')||keys.has('ShiftRight')?12:3.7
 const scale=dt*speed/Math.max(1,Math.hypot(forward,right))
 return {
  x:(forward*Math.sin(yaw)+right*Math.cos(yaw))*scale,
  z:(right*Math.sin(yaw)-forward*Math.cos(yaw))*scale
 }
}

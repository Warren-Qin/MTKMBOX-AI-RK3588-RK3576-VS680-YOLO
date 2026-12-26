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

import assert from 'node:assert/strict'
import { patrol, walkDelta, gait, framing, wrapError } from '../web/track/plaza/motion.js'
for(const h of [720,768,1080,1440,2160]){
 const focal=.5*h/Math.tan(27*Math.PI/180)
 const far=framing(focal,-1,'normal')
 assert.equal(far.lane,9)
 assert.equal(far.base,framing(focal,-1,'normal',true).base)
 assert.ok(Math.abs(1.8*focal/far.base-64)<.001)
 assert.ok(far.base-far.lane+5<82)
 const {base,span}=framing(focal,0,'short')
 let last=patrol(0,span)
 assert.ok(Math.abs(last.x)<1e-10)
 for(let i=1;i<5000;i++){
  const p=patrol(i*.01,span)
  assert.ok((Math.abs(p.x)+.6)*focal/base<160)
  assert.ok(Math.abs(p.x-last.x)<=.01001)
  assert.ok(Math.abs(p.angle-last.angle)<.2)
  last=p
 }
 assert.ok(.97*focal/base<160)
}
for(const run of [0,.5,1])for(const side of [-1,1])for(let i=0;i<=500;i++){
 const {hip,thigh,knee,foot}=gait(i*Math.PI/250,run,1,side)
 const ankle=hip-.035-.427*Math.cos(thigh)-.406*Math.cos(thigh+knee)
 assert.ok(ankle>=.084 && ankle<.6)
 assert.ok(Number.isFinite(foot))
}
assert.equal(wrapError(0,0,3840,2160),0)
assert.equal(wrapError(1.1,0,1920,1080),Infinity)
console.log('人物折返、步态、中心偏差和 5 种分辨率取景测试通过')

for(const hz of [30,60,120]){
 let z=0
 for(let i=0;i<hz*5;i++)z+=walkDelta(new Set(['KeyW','ShiftLeft']),0,1/hz).z
 assert.ok(Math.abs(z+60)<1e-8)
 const side=walkDelta(new Set(['KeyW']),Math.PI/2,1)
 assert.ok(Math.abs(side.x-3.7)<1e-8)
 const diagonal=walkDelta(new Set(['KeyW','KeyD']),0,1)
 assert.ok(Math.abs(Math.hypot(diagonal.x,diagonal.z)-3.7)<1e-8)
 assert.equal(walkDelta(new Set(['KeyS','KeyW']),0,1).z,0)
}

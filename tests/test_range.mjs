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
import {estimate, validStep, sphere, steps, canvasAligned, pointerPosition, fieldCssSize} from '../web/src/utils/range.ts'

assert.equal(estimate([]),null)
const measured=steps.map(([x,y])=>[x*1.6,y*2])
assert.deepEqual(estimate(measured),{x:0.625,y:0.5,stable:true})
assert.equal(validStep([48,0],[0,0]),false)
assert.equal(validStep([48,0],[-80,0]),false)
assert.equal(validStep([48,0],[75,13]),false)
assert.equal(validStep([48,0],[Infinity,0]),false)
measured[0][0]=155
assert.equal(estimate(measured).x,0.625)
measured[1][0]=-150
assert.equal(estimate(measured).stable,false)
for (const mode of ['still','horizontal','vertical']) {
 for(let i=0;i<500;i++){
  const {x,y,r}=sphere(i/25,mode,i%15)
  assert.ok(Math.abs(x)+r<160 && Math.abs(y)+r<160)
 }
}
console.log('八点校准、异常输入、轨迹边界检查通过')

for (const dpr of [1, 1.25, 1.5, 1.75, 2, 2.5]) {
 const width=fieldCssSize(dpr)
 const rect={left:1760/dpr,top:920/dpr,width,height:width}
 assert.ok(canvasAligned(rect,dpr,3840,2160))
 assert.equal(canvasAligned({...rect,left:rect.left+5},dpr,3840,2160),false)
 assert.equal(canvasAligned({...rect,height:width-20},dpr,3840,2160),false)
 const [x,y]=pointerPosition(1984/dpr,1032/dpr,rect,dpr)
 assert.ok(Math.abs(x-64)<1e-6 && Math.abs(y+48)<1e-6)
}
assert.equal(canvasAligned({left:1120,top:560,width:320,height:320},1.5,3840,2160),false)
console.log('4K 中心对齐、缩放与物理位移检查通过')

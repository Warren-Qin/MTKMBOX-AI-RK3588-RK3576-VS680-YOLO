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

export type XY = [number,number]
export const steps: XY[] = [[48,0],[-48,0],[0,48],[0,-48],[-64,-64],[64,-64],[64,64],[-64,64]]
export function validStep(step:XY, delta:XY) {
  return step.every((units,i) => {
    const d=delta[i]
    if(!Number.isFinite(d)) return false
    if(!units) return Math.abs(d)<=4
    return Math.abs(d)>=8 && units/d>=0.01 && units/d<=4
  })
}
export function estimate(samples:XY[]) {
  if(samples.length!==steps.length || !samples.every((d,i)=>validStep(steps[i],d)))return null
  function axis(k:number){
    const values=steps.flatMap((s,i)=>s[k]?[s[k]/samples[i][k]]:[]).sort((a,b)=>a-b)
    const mid=(values[2]+values[3])/2
    const spread=(values[4]-values[1])/mid
    return {factor:Math.round(mid*1000)/1000,spread}
  }
  const x=axis(0),y=axis(1)
  return {x:x.factor,y:y.factor,stable:Math.max(x.spread,y.spread)<=0.20}
}
export type Pattern='still'|'horizontal'|'vertical'
export function sphere(t:number, pattern:Pattern, n:number){
  const phase=n*2.4
  const depth=pattern==='still'?5.2+n%3:6+0.6*Math.cos(1.7*t+phase)
  const x=pattern==='horizontal'?2.25*Math.sin(t*2+phase):1.65*Math.cos(phase+.6)
  const y=pattern==='vertical'?2.25*Math.cos(t*2+phase):1.65*Math.sin(phase+.6)
  const f=320/depth
  return {x:x*f,y:y*f,r:.34*f}
}

// The target always spans 320 source pixels, independent of CSS zoom and DPR.
export const fieldPixels = 320
export function fieldCssSize(dpr:number) {return fieldPixels/dpr}
export function canvasAligned(rect:Pick<DOMRect,'left'|'top'|'width'|'height'>, dpr:number, width:number, height:number){
  const matches=(actual:number,expected:number)=>Math.abs(actual*dpr-expected)<=1
  return matches(rect.width,fieldPixels)&&matches(rect.height,fieldPixels)&&
    matches(rect.left+rect.width/2,width/2)&&matches(rect.top+rect.height/2,height/2)
}
export function pointerPosition(x:number,y:number,rect:Pick<DOMRect,'left'|'top'|'width'|'height'>,dpr:number):XY{
  return [(x-rect.left-rect.width/2)*dpr,(y-rect.top-rect.height/2)*dpr]
}

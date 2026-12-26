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

// Parameterize curved routes by arc length so that speed is in scene metres/s.
function loop(eight){
 const points=[], n=1024
 let length=0
 for(let i=0;i<=n;i++){
  const a=2*Math.PI*i/n
  const x=7*Math.sin(a), z=eight?3*Math.sin(2*a):4*(Math.cos(a)-1)
  if(i)length+=Math.hypot(x-points[i-1].x,z-points[i-1].z)
  points.push({x,z,length})
 }
 return distance=>{
  const s=distance%length
  let l=0,r=n
  while(r-l>1){
   const m=(r+l)>>1
   if(points[m].length<=s)l=m;else r=m
  }
  const p=points[l],q=points[r],t=(s-p.length)/(q.length-p.length)
  return {x:p.x+(q.x-p.x)*t,z:p.z+(q.z-p.z)*t,heading:Math.atan2(q.z-p.z,q.x-p.x),wheel:distance/.37}
 }
}
const routes={loop:loop(false),eight:loop(true)}
export function pose(name,distance){
 if(routes[name])return routes[name](distance)
 // A shuttle reverses gear instead of flipping the body at the end of travel.
 const range=name==='long'?6.6:1.70
 const s=(distance+range)%(4*range)
 const x=range-Math.abs(s-range*2)
 return {x,z:0,heading:0,wheel:x/.37}
}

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

// Pinhole projection. Static tunnel geometry is drawn only on resize.
export function drawHall(ctx:CanvasRenderingContext2D,w:number,h:number){
  const cx=w/2,cy=h/2
  const sky=ctx.createRadialGradient(cx,cy,0,cx,cy,Math.hypot(w,h)/2)
  sky.addColorStop(0,'#254051');sky.addColorStop(.52,'#101f2a');sky.addColorStop(1,'#060b12')
  ctx.fillStyle=sky;ctx.fillRect(0,0,w,h)
  const f=Math.max(310,h*.9)
  const project=(x:number,y:number,z:number)=>[cx+x*f/z,cy+y*f/z]
  function line(a:number[],b:number[],color:string,width=1){
    ctx.beginPath();ctx.moveTo(a[0],a[1]);ctx.lineTo(b[0],b[1])
    ctx.strokeStyle=color;ctx.lineWidth=width;ctx.stroke()
  }
  for(let i=-9;i<=9;i++){
    for(const sign of [-1,1]){
      line(project(i,sign*4,1),project(i,sign*4,23),'#9cdcff1c')
      if(Math.abs(i)<4)line(project(sign*9,i,1),project(sign*9,i,23),'#9cdcff1a')
    }
  }
  for(let z=23;z>=2;z--){
    for(const s of [-1,1]){
      const a=project(-9,4*s,z),b=project(9,4*s,z)
      line(a,b,z%4===0?'#bde6ff36':'#bde6ff15')
      line(project(9*s,-4,z),project(9*s,4,z),'#9cdcff25')
      if(z%4===0){
        ctx.shadowColor='#54cbff';ctx.shadowBlur=10
        line(project(5*s,-4,z),project(7*s,-4,z),'#a4eeff',Math.max(1,32/z))
        line(project(6*s,4,z),project(6*s,4,z+1),'#63d5ff',Math.max(1,24/z))
        ctx.shadowBlur=0
        line(project(9*s,2,z),project(9*s,-2,z),'#65c3e7',Math.max(1,26/z))
      }
    }
  }
  for(const s of [-1,1]){
    line(project(3*s,4,2),project(3*s,4,23),'#ff7441b5',1.5)
    line(project(3.1*s,4,2),project(3.1*s,4,23),'#ff74414d',2)
  }
  for(let i=0;i<80;i++){
    ctx.fillStyle=i%3?'#cbecff36':'#cbecff74'
    ctx.fillRect(((i*353)%997)/997*w,((i*71)%151)/151*h,1.4,1.4)
  }
}
export function drawSphere(ctx:CanvasRenderingContext2D,x:number,y:number,r:number){
  ctx.save()
  const g=ctx.createRadialGradient(x-r*.36,y-r*.45,r*.02,x,y,r)
  g.addColorStop(0,'#fff6cf');g.addColorStop(.2,'#ffb25e');g.addColorStop(.57,'#ff5c29')
  g.addColorStop(.9,'#b62311');g.addColorStop(1,'#ff7745')
  ctx.fillStyle=g;ctx.shadowColor='#ff592e99';ctx.shadowBlur=r*.75
  ctx.beginPath();ctx.arc(x,y,r,0,Math.PI*2);ctx.fill()
  ctx.restore()
}

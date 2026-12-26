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

// PSTR v1. All sampling and fitting happens in the current browser tab.
export type Point = [number, number, number] // x, y, time in ms
type Node = [number, number, number] // normalized time, forward, lateral
export type Trial = { key:number; duration:number; distance:number; path:Node[] }
const dist = (a:Point,b:Point) => Math.hypot(a[0]-b[0],a[1]-b[1])
const word = (n:number) => Math.max(1,Math.min(65535,Math.round(n)))

export function measure(points:Point[], target:Point, small:boolean, scale:number):Trial|undefined {
  if (points.length<7 || points.length>4096) return
  const start=points[0], click=points[points.length-1]
  const first=points.findIndex(p=>dist(p,start)>=3)
  if (first<1 || dist(start,click)<20) return
  let last=points.length-1
  while(last>first && dist(points[last-1],click)<=1.5) last--
  const [x,y,t]=points[first-1], onset=Math.max(t,points[first][2]-8)
  const duration=points[last][2]-onset
  const dx=click[0]-x, dy=click[1]-y, d2=dx*dx+dy*dy
  if (duration<30 || last-first<4 || d2<400) return
  const path:Node[]=[[0,0,0]]
  for(let i=first;i<=last;i++){
    const p=points[i], dt=p[2]-points[i-1][2]
    if(i>first && (dt<=0 || dt>500 || (dt>150 && dist(p,points[i-1])>6))) return
    if(i===last || p[2]<=onset) continue
    const u=((p[0]-x)*dx+(p[1]-y)*dy)/d2, v=((p[1]-y)*dx-(p[0]-x)*dy)/d2
    if(Math.max(Math.abs(u),Math.abs(v))>=3.95) return
    path.push([(p[2]-onset)/duration,u,v])
  }
  path.push([1,1,0])
  const distance=dist(target,start)
  const dir=(Math.round(Math.atan2(target[1]-start[1],target[0]-start[0])*4/Math.PI)+8)%8
  const band=distance<125*scale?0:distance<200*scale?1:2
  return {key:dir*6+band*2+Number(small),duration,distance,path}
}

function interpolate(a:Node,b:Node,t:number):Node {
  const f=(t-a[0])/(b[0]-a[0])
  return [t,a[1]+f*(b[1]-a[1]),a[2]+f*(b[2]-a[2])]
}
function features({path,duration}:Trial){
  let peak=-1, peakTime=0, length=0, side=0, over=0, correction=0
  let prev=path[0], j=1
  for(let i=1;i<=100;i++){
    const t=i/100
    while(path[j][0]<t) j++
    const p=interpolate(path[j-1],path[j],t)
    const step=Math.hypot(p[1]-prev[1],p[2]-prev[2])
    if(step>peak){peak=step;peakTime=(i-.5)/100}
    length+=step
    side=Math.max(side,Math.abs(p[2]))
    over=Math.max(over,p[1]-1)
    if(i>65) correction+=Math.max(0,prev[1]-p[1])
    prev=p
  }
  return [duration,peakTime,length,side,over,correction]
}
function representative(group:Trial[]){
  const columns=group.map(features), weights=[100,.2,.15,.06,.05,.1]
  const center=weights.map((_,i)=>{
    const vals=columns.map(row=>row[i]).sort((a,b)=>a-b)
    return (vals[(vals.length-1)>>1]+vals[vals.length>>1])/2
  })
  const errors=columns.map(row=>row.reduce((sum,x,i)=>sum+Math.abs(x-center[i])/weights[i],0))
  return group[errors.indexOf(Math.min(...errors))]
}
function compress(path:Node[]){
  const smooth=path.map(([t,u,v],i):Node=>i===0||i===path.length-1 ? path[i] :
    [t,(path[i-1][1]+2*u+path[i+1][1])/4,(path[i-1][2]+2*v+path[i+1][2])/4])
  const keep=[0,path.length-1]
  while(keep.length<12){
    let worst=.0012, index=0, at=0
    for(let i=1;i<keep.length;i++){
      for(let j=keep[i-1]+1;j<keep[i];j++){
        const [t,u,v]=smooth[j], p=interpolate(smooth[keep[i-1]],smooth[keep[i]],t)
        const error=Math.hypot(u-p[1],v-p[2])
        if(error>worst){worst=error;index=j;at=i}
      }
    }
    if(!index) break
    keep.splice(at,0,index)
  }
  const out:Node[]=[[0,0,0]]
  const quant=(v:number)=>Math.sign(v)*Math.round(Math.abs(v)*8192)
  for(const i of keep){
    const [t,u,v]=smooth[i], tick=Math.round(t*65535)
    if(tick>out[out.length-1][0] && tick<65535) out.push([tick,quant(u),quant(v)])
  }
  out.push([65535,8192,0])
  return out
}
function crc(bytes:Uint8Array){
  let c=0xffffffff
  for(const b of bytes.subarray(0,-4)){
    c^=b
    for(let i=0;i<8;i++) c=(c>>>1)^((c&1)?0xedb88320:0)
  }
  return (~c)>>>0
}
function seal(bytes:Uint8Array){
  const v=new DataView(bytes.buffer,bytes.byteOffset,bytes.length)
  v.setUint16(6,bytes.length,true)
  v.setUint32(bytes.length-4,crc(bytes),true)
  return bytes
}
export function fit(trials:Trial[],ratio:number){
  const groups=Array.from({length:48},()=>[] as Trial[])
  for(const t of trials) groups[t.key].push(t)
  const count=groups.filter(g=>g.length).length
  if(count<12) throw Error('请覆盖至少 12 组方向、距离和球大小组合')
  if(!Number.isFinite(ratio)||ratio<.2||ratio>16) throw Error('位移比例范围为 0.2 到 16')
  const data=[80,83,84,82,1,count,0,0,0,0,0,0]
  function put(n:number){data.push(n&255,(n>>8)&255)}
  groups.forEach((g,key)=>{
    if(!g.length) return
    const t=representative(g), nodes=compress(t.path)
    data.push(key,nodes.length,Math.min(255,g.length),0)
    put(word(t.duration));put(word(t.distance*ratio))
    nodes.flat().forEach(put)
  })
  return seal(new Uint8Array([...data,0,0,0,0]))
}
export function decode(bytes:Uint8Array){
  const v=new DataView(bytes.buffer,bytes.byteOffset,bytes.byteLength), end=bytes.length-4
  const read=(p:number)=>v.getUint16(p,true)
  function check(ok:boolean){if(!ok) throw Error('模型格式或 CRC32 校验失败，请选择完整的 PSTR v1 文件')}
  check(end>=32 && end<=3852 && v.getUint32(0)===0x50535452 && bytes[4]===1 && bytes[5]>0 &&
    bytes[5]<=48 && read(6)===bytes.length && v.getUint32(8)===0 && v.getUint32(end,true)===crc(bytes))
  let p=12
  const templates=[], seen=new Set<number>()
  for(let i=0;i<bytes[5];i++){
    const key=bytes[p], n=bytes[p+1], count=bytes[p+2]
    check(p+8+n*6<=end && key<48 && !seen.has(key) && n>=2 && n<=12 && count>0 && bytes[p+3]===0)
    seen.add(key)
    const offset=p+4,duration=read(offset),distance=read(offset+2)
    check(duration>0&&distance>0)
    p+=8
    const path:Node[]=[]
    for(let j=0;j<n;j++,p+=6){
      const t=read(p)/65535,u=v.getInt16(p+2,true)/8192,w=v.getInt16(p+4,true)/8192
      check(j===0 ? t===0&&u===0&&w===0 : t>path[j-1][0])
      if(j===n-1) check(t===1&&u===1&&w===0)
      path.push([t,u,w])
    }
    templates.push({key,count,duration,distance,offset,path})
  }
  check(p===end)
  return templates
}
export function speedModel(base:Uint8Array,speed:number){
  if(!Number.isFinite(speed)||speed<.8||speed>20) throw Error('速度范围为 0.8 到 20 倍')
  const bytes=new Uint8Array(base), v=new DataView(bytes.buffer)
  for(const t of decode(base)) v.setUint16(t.offset,word(t.duration/speed),true)
  return seal(bytes)
}
export const encode=(b:Uint8Array)=>btoa(String.fromCharCode(...b))
export function fromBackup(json:string){
  const info=JSON.parse(json)
  if(info.format!=='mtkmbox-pcurve-v1'||typeof info.token!=='string') throw Error('请选择 MTKMBOX 的 JSON 模型备份')
  const unpack=(s:string)=>Uint8Array.from(atob(s),c=>c.charCodeAt(0))
  const token=unpack(info.token)
  decode(token)
  const base=info.baseToken?unpack(info.baseToken):token
  decode(base)
  const speed=Number(info.speedMul)
  if(speed>=.8 && speed<=20 && encode(speedModel(base,speed))===info.token) return {base,speed}
  return {base:token,speed:1}
}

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

export const buttons={none:'无需按键',side2:'侧键 2',side1:'侧键 1',middle:'中键',left:'左键',right:'右键'}
export const actions={follow_target:'跟踪目标',event:'记录事件',circle_test:'串口转圈 · km.move',start_detection:'启动检测',stop_detection:'暂停检测'}
export const conditions={present:'出现目标',absent:'目标消失',button:'仅按键'}
export const modes={off:'已暂停',dry:'试运行',live:'自动执行'}
export type Rule={lead_ms?:number;slowdown_px?:number;stop_px?:number;slowdown_power?:number;reverse_damping_pct?:number;anti_overshoot?:boolean;scale_x?:number;scale_y?:number;radius_px?:number;plugin?:{id:string;name:string;version:string};name:string;enabled:boolean;button:keyof typeof buttons;when:keyof typeof conditions;action:keyof typeof actions;class_id:number;score:number;roi:number;count:number;frames:number;cooldown_ms:number}
export type State={follow_stats?:{lead_frames:number;vision_errors:number;button_timeouts:number;unconfirmed:number;rejected:number};revision:number;rules:Rule[];mode:keyof typeof modes;preference?:keyof typeof modes;conflict?:string;blocked?:string[];motion_blocked?:boolean;draft:Rule[]|null;leased:boolean;expires:string}
const endpoint='/api/v1/automation'
export const defaults={slowdown_px:40,stop_px:4,slowdown_power:1,reverse_damping_pct:50}
export function clearRamp(rule:Rule){
 for(const k of Object.keys(defaults) as (keyof typeof defaults)[])delete rule[k]
}
export async function request(body?:object){
 const res=await fetch(endpoint,{cache:'no-store',method:body?'POST':'GET',headers:{'Content-Type':'application/json'},body:body?JSON.stringify(body):undefined,signal:AbortSignal.timeout(4500)})
 const data=await res.json()
 if(!res.ok)throw Error(data.error||'服务请求失败')
 return data
}

// Old rules without explicit scales used unit gain and no random offset.
export function editRule(rule: Rule): Rule {
  if (rule.action !== 'follow_target') return { ...defaults, ...rule }
  return {
    ...(rule.slowdown_px ? defaults : {}),
    ...rule,
    radius_px: rule.radius_px ?? 0,
    scale_x: rule.scale_x ?? 1,
    scale_y: rule.scale_y ?? 1,
  }
}

// Apply only edited motion fields. Preserve omitted defaults in legacy rules,
// plugin metadata, trigger conditions, and every other binding.
export function applyMotion(rule: Rule, draft: Rule): Rule {
  const before = editRule(rule)
  const next = { ...rule }
  const fields = ['scale_x', 'scale_y', 'radius_px', 'lead_ms', 'anti_overshoot',
    'slowdown_px', 'stop_px', 'slowdown_power', 'reverse_damping_pct'] as const
  for (const key of fields) {
    if (draft[key] === before[key]) continue
    if (draft[key] === undefined) delete next[key]
    else Object.assign(next, { [key]: draft[key] })
  }
  return next
}

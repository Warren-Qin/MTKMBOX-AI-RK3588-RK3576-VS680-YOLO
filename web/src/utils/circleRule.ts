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

import type { MtkmboxTrigger, MouseButtonName } from '../types'

// The existing board accepts log_event. The namespaced target identifies its
// UI visualization. Motion follows the live button level, not repeated edges.
export const circleTarget = 'aiyolo:ui:circle-320:v1'
export const circleButtons: MouseButtonName[] = ['left', 'right', 'middle', 'side1', 'side2']

export function isCircleRule(rule: MtkmboxTrigger) {
  return rule.action === 'log_event' && rule.edge === 'while_held' && rule.target === circleTarget
}

export function circleMask(rules: MtkmboxTrigger[]) {
  let mask = 0
  for (const rule of rules) {
    const index = circleButtons.indexOf(rule.button)
    if (index >= 0 && rule.enabled && isCircleRule(rule)) mask |= 1 << index
  }
  return mask
}

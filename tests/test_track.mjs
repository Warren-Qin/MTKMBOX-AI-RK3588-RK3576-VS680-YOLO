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
import { pose } from '../web/track/route.js'

// The default short path stays inside the 320 px crop without any input.
for (const name of ['short', 'long', 'loop', 'eight']) {
  const first = pose(name, 0)
  assert.equal(first.x, 0)
  assert.equal(first.z, 0)
  let last = first
  for (let step = 1; step <= 10000; step++) {
    const p = pose(name, step / 100)
    const diff = Math.hypot(p.x - last.x, p.z - last.z)
    assert.ok(diff <= .01001)
    if (name === 'short') assert.ok((Math.abs(p.x) + 2.3) * (160 / 4.5) < 160)
    if (name === 'loop' || name === 'eight') assert.ok(diff >= .00995)
    assert.ok(Number.isFinite(p.heading) && Number.isFinite(p.wheel))
    last = p
  }
}
assert.ok(pose('short', 1.71).x < pose('short', 1.7).x)
console.log('小车四条路线起点、连续性、短距范围和弯道速度检查通过')

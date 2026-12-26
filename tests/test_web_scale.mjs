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
import { suggestedScale } from '../web/src/utils/moveScale.ts'

assert.equal(suggestedScale(1,100,160),0.625)
assert.equal(suggestedScale(0.5,100,80),0.625)
assert.equal(suggestedScale(1,100,75),1.333)
assert.equal(suggestedScale(1,100,100),1)
assert.equal(suggestedScale(0.01,100,100),0.01)
assert.equal(suggestedScale(4,100,100),4)
for (const value of [0, NaN, -1, Infinity, '']) {
  assert.equal(suggestedScale(1,100,value),null)
  assert.equal(suggestedScale(1,value,100),null)
  assert.equal(suggestedScale(value,100,100),null)
}
assert.equal(suggestedScale(1,1,200),null)
assert.equal(suggestedScale(1,100,20),null)
console.log('移动比例换算测试通过')

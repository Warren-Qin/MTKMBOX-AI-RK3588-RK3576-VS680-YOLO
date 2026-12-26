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
import {decode, encode, fit, fromBackup, measure, speedModel} from '../web/src/utils/personalCurve.ts'
const points=Array.from({length:21},(_,i)=>[i*5,Math.sin(i*.157)*4,8*i])
assert.equal(measure(points.slice(0,4),[100,0,0],false,1),undefined)
const trial=measure(points,[100,0,0],false,1)
assert.equal(trial.key,0)
assert.equal(trial.duration,160)
const trials=Array.from({length:48},(_,key)=>({...trial,key}))
assert.throws(()=>fit(trials.slice(0,11),1))
const bytes=fit(trials,1.5)
assert.ok(bytes.length<=3856)
assert.equal(decode(bytes).length,48)
assert.equal(decode(bytes)[0].distance,150)
const fast=speedModel(bytes,2)
assert.equal(decode(fast)[3].duration,80)
assert.deepEqual(decode(fast)[3].path,decode(bytes)[3].path)
const backup=JSON.stringify({format:'mtkmbox-pcurve-v1',speedMul:2,baseToken:encode(bytes),token:encode(fast)})
assert.deepEqual(fromBackup(backup),{base:bytes,speed:2})
assert.throws(()=>decode(bytes.slice(0,-1)))
bytes[40]^=1
assert.throws(()=>decode(bytes))
console.log('个人曲线采样、模板、调速和备份测试通过')

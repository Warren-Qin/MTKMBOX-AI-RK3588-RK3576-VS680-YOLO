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
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
const require = createRequire(import.meta.url)
const ts = require('../web/node_modules/typescript')
const src = readFileSync(new URL('../web/src/utils/feedbackMail.ts', import.meta.url), 'utf8')
const js = ts.transpileModule(src, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 }
}).outputText
const mod = {}
new Function('exports', js)(mod)
const issue = {
  report_id: 'fb-123456789abc', category: 'web_ui', severity: 'low',
  title: '标题&bcc=other@example.org', actual: '换行\n测试?cc=extra#123',
  contact: 'private_email', recent_logs: ['private_log'], diagnostics: { extra: 'private_info' }
}
const draft = mod.buildFeedbackMail(issue)
const url = new URL(draft.href)
assert.equal(url.protocol, 'mailto:')
assert.equal(url.pathname, 'mtkmbox@163.com')
assert.deepEqual([...url.searchParams.keys()], ['subject', 'body'])
assert.equal(url.searchParams.get('subject'), 'MTKMBOX 问题反馈 · fb-123456789abc')
assert.equal(url.searchParams.get('body'), draft.body)
assert.match(draft.body, /换行\r\n测试\?cc=extra#123/)
assert.doesNotMatch(draft.body, /private_|HDMI 信号/)
assert.throws(() => mod.buildFeedbackMail({ ...issue, report_id: 'fb-123456789abc\ncc:other' }))
const diag = mod.buildFeedbackMail({...issue, diagnostics: { hdmi_locked:false, mtkmbox_baud_rate:4000000 }})
assert.match(diag.body, /未锁定\r\n串口速率 4000000/)
const long = mod.buildFeedbackMail({...issue, steps:'测'.repeat(600)})
assert(long.longBody)
assert(long.body.endsWith('测'.repeat(600)))
assert.equal(new URL(long.href).searchParams.get('body'), long.body)
const raw = { ...issue, report_id: undefined, actual: '故障＠中文 192.0.2.1 | dev@example.org &bcc=abc#def\n  日志<test> 🧪', steps:'详细步骤'.repeat(150) }
const fresh = mod.buildFeedbackMail(raw)
const freshUrl = new URL(fresh.href)
assert.equal(freshUrl.pathname, 'mtkmbox@163.com')
assert.equal(freshUrl.searchParams.get('subject'), 'MTKMBOX 问题反馈')
assert.deepEqual([...freshUrl.searchParams.keys()], ['subject', 'body'])
assert.equal(freshUrl.searchParams.get('body'), fresh.body)
assert(fresh.body.includes(raw.actual.replace('\n', '\r\n')))
assert(fresh.body.endsWith(raw.steps))
assert.doesNotMatch(fresh.body, /工单编号|undefined|private_/)
console.log('邮件预览、固定收件人、正文编码、诊断与长工单测试通过')

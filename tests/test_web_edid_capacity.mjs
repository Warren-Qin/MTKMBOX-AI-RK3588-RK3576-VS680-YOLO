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
import * as edid from '../web/src/utils/edid.ts'

const require = createRequire(new URL('../web/package.json', import.meta.url))
const { parse, compileScript } = require('@vue/compiler-sfc')
const ts = require('typescript')
const vue = require('vue')
const { renderToString } = require('vue/server-renderer')
const source = name => readFileSync(new URL('../web/src/' + name, import.meta.url), 'utf8')
const transpile = code => ts.transpile(code, { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS })
const { descriptor } = parse(source('components/HardwareView.vue'), { filename: 'HardwareView.vue' })
const script = compileScript(descriptor, { id: 'edid', inlineTemplate: true })
const view = {}
new Function('require', 'exports', transpile(script.content))(id => {
  if (id === 'vue') return vue
  if (id === '../utils/edid') return edid
  return { default: () => null }
}, view)

const output = (bytes, connector = 'card0-HDMI-A-1') => ({
  connector, status: 'connected', edid_present: true, edid_bytes: bytes, edid_blocks: bytes / 128,
})
const candidate = bytes => ({
  candidate_id: 'pinned', sha256: 'aa', byte_length: bytes, source_byte_length: bytes, clone_mode: 'exact',
  byte_exact_match: true, report: { max_driver_blocks: 4, exceeds_driver_capacity: false },
})
const extended = { max_driver_blocks: 4, driver_capacity_reported: true }
function render(status, pinned, enabled = true) {
  return renderToString(vue.h(view.default, {
    initialPage: 'hdmi', cfg: { system: { edid_write_enabled: enabled }, vision: {} },
    hardware: null, status: null, edidStatus: status, pageEdidState: edid.pinCapturedCandidate(pinned, status),
  }))
}
function disabled(html, label) {
  const button = [...html.matchAll(/<button([^>]*)>([^<]*)<\/button>/g)].find(m => m[2].includes(label))
  assert.ok(button, '缺少按钮 ' + label)
  return button[1].includes('disabled')
}

for (const capabilities of [{}, { max_driver_blocks: 2, driver_capacity_reported: true }, extended]) {
  const limit = capabilities === extended ? 512 : 256
  for (const bytes of [128, 256, 384, 512, 640, 1024]) {
    const html = await render({ ...capabilities, hdmi_outputs: [output(bytes)] }, candidate(bytes))
    assert.ok(html.includes(bytes + ' B（' + bytes / 128 + ' 块）'))
    assert.ok(html.includes(limit + ' B（' + limit / 128 + ' 块）'))
    assert.match(html, /仅升级应用无法扩大驱动容量/)
    assert.equal(disabled(html, '首次启动一键完成'), bytes > limit)
    assert.equal(disabled(html, '写入本页确认候选'), bytes > limit)
    assert.equal(disabled(html, '只读采集候选'), false)
    if (bytes > limit) assert.match(html, /超过 HDMI IN.*不会截断/)
  }
}
for (const fields of [{ max_driver_blocks: 4 }, { ...extended, driver_capacity_reported: false }, { ...extended, max_driver_blocks: 8 }]) {
  assert.equal(edid.edidCapacity(fields).bytes, 256)
}
const multi = { hdmi_outputs: [output(384), output(256, 'card0-HDMI-A-2')] }
assert.match(edid.edidSource(multi).warning, /多台/)
assert.match(edid.edidSource(multi, 'card0-HDMI-A-1').warning, /超过/)
assert.equal(edid.edidSource(multi, 'card0-HDMI-A-2').warning, '')
assert.equal(edid.edidSource(multi, 'missing').source, undefined)
for (const invalid of [{ status: 'disconnected' }, { stable_read: false }, { edid_valid: false }, { edid_blocks: 1 }]) {
  assert.equal(edid.edidSource({ hdmi_outputs: [{ ...output(256), ...invalid }] }).source, undefined)
}
const status = { ...extended, hdmi_outputs: [output(256)] }
const old = { ...candidate(384), report: { max_driver_blocks: 2, exceeds_driver_capacity: true } }
assert.match(edid.candidateWriteWarning(status, old), /重新采集/)
assert.match(edid.candidateWriteWarning(status, { ...candidate(256), source_byte_length: 384 }), /不一致/)
const clamp = { ...candidate(256), clone_mode: 'safe_clamp', source_byte_length: 384, byte_exact_match: false }
assert.match(edid.candidateWriteWarning(status, clamp), /不能用于真实首绑/)
assert.equal(edid.candidateWriteWarning({ require_first_boot_edid: false }, clamp), '')
assert.ok(edid.candidateWriteWarning({ require_first_boot_edid: false }, { ...clamp, byte_length: 384 }))
const downgraded = await render({ hdmi_outputs: [output(256)], candidate: { ...candidate(256), candidate_id: 'external' } }, candidate(512))
assert.equal(disabled(downgraded, '首次启动一键完成'), false)
assert.equal(disabled(downgraded, '写入本页确认候选'), true)
assert.match(downgraded, /本页锁定.*512 B/)
assert.equal(disabled(await render(status, candidate(256), false), '写入本页确认候选'), true)
for (const busy of [{ edid_busy: true }, { edid_subprocess_stuck: true }, { edid_gate_state: 'subprocess_stuck_busy' }]) {
  const html = await render({ ...status, ...busy }, candidate(256))
  for (const label of [busy.edid_busy ? '视觉服务串行执行中' : '首次启动一键完成', '只读采集候选', '写入本页确认候选']) assert.equal(disabled(html, label), true)
}

// The global first-boot banner and the hardware panel share the same App write handlers.
const app = source('App.vue')
const handlers = ['provisionFirstBootEdid', 'applyEdid'].map(name =>
  app.match(new RegExp('async function ' + name + '[\\s\\S]*?\\n}'))[0]).join('\n')
const notices = []
const appStatus = { value: { hdmi_outputs: [output(384)] } }
const page = { value: edid.pinCapturedCandidate(candidate(384)) }
const { provisionFirstBootEdid, applyEdid } = new Function(
  'edidSource', 'candidateWriteWarning', 'sameCandidateIdentity', 'edidWriteBusy', 'edidStatus', 'pageEdidState', 'showToast', 'edidBinding',
  transpile(handlers) + '\nreturn { provisionFirstBootEdid, applyEdid }',
)(edid.edidSource, edid.candidateWriteWarning, edid.sameCandidateIdentity, { value: false }, appStatus, page,
  message => notices.push(message), { get value() { return edid.edidBindingState(appStatus.value) } })
await provisionFirstBootEdid()
await applyEdid(edid.buildApplyEdidPayload(page.value))
assert.equal(notices.length, 2)
for (const notice of notices) assert.match(notice, /384 B 超过 HDMI IN 的 256 B/)
appStatus.value = status
await applyEdid({ ...edid.buildApplyEdidPayload(page.value), candidate_id: 'external' })
assert.match(notices.at(-1), /候选编号/)

// A retained binding may be too long for a downgraded driver even when the new monitor fits.
const banner = app.slice(app.lastIndexOf('<div', app.indexOf('edidBinding.overLimit ||')),
  app.indexOf('<div v-if="status?.network_guard?.pending"'))
const bannerView = { render: vue.compile(banner) }
async function renderBanner(status) {
  return renderToString(vue.h({
    ...bannerView,
    setup: () => ({
      edidBinding: edid.edidBindingState(status), autoEdidSource: edid.edidSource(status),
      edidStatus: status, status: { vision: { capture_allowed: false } }, cfg: { system: {} },
      edidWriteBusy: false, edidBusy: false, navigate: () => {}, provisionFirstBootEdid: () => {},
    }),
  }))
}
for (const bytes of [384, 512]) {
  const retained = {
    hdmi_outputs: [output(256)], active_binding: { byte_length: bytes, sha256: 'aa', first_boot_bound: true },
    edid_gate_state: 'capacity_exceeded', edid_provisioned: false, edid_bound_on_disk: true,
    factory_backup_valid: true, factory_backup: { byte_length: 256, sha256: 'bb' },
  }
  const hardware = await render(retained, candidate(256))
  for (const html of [hardware, await renderBanner(retained)]) {
    assert.match(html, /已确认绑定超过当前驱动容量/)
    assert.match(html, /原始绑定.*已保留.*恢复支持 4 块的内核驱动.*手动恢复有效的原厂备份/)
    assert.doesNotMatch(html, /首次启动一键完成|读取并写入显示器信息|首次接线|首次连接显示器/)
  }
  assert.equal(disabled(hardware, '恢复已备份的原厂 EDID'), false)
  assert.equal(disabled(hardware, '写入本页确认候选'), true)
  assert.match(hardware, /无法在换屏失败时恢复原始绑定/)
  const blockedFactory = await render({ ...retained, factory_backup: { byte_length: 512 } }, candidate(256))
  assert.equal(disabled(blockedFactory, '恢复已备份的原厂 EDID'), true)
  assert.match(blockedFactory, /原厂备份超过当前驱动容量/)
  assert.equal(disabled(hardware, '只读采集候选'), false)
  assert.doesNotMatch(await renderBanner({ ...retained, factory_backup_valid: false }), /手动恢复有效/)
  assert.doesNotMatch(await renderBanner({ ...retained, factory_backup: { byte_length: 512 } }), /手动恢复有效/)
  assert.equal(edid.edidBindingState({ ...retained, edid_gate_state: undefined }).overLimit, true)
  appStatus.value = retained
  await provisionFirstBootEdid()
  assert.match(notices.at(-1), /原始绑定.*已保留/)
}
for (const flag of [{ edid_provisioned: true }, { has_confirmed_binding: true }, { store_state: 'bound' }, { edid_bound_on_disk: true }]) {
  const bound = { ...status, ...flag }
  assert.doesNotMatch(await render(bound, candidate(256)), /首次启动一键完成/)
  assert.doesNotMatch(await renderBanner(bound), /读取并写入显示器信息/)
}
const first = { edid_gate_state: 'capacity_exceeded', hdmi_outputs: [output(512)] }
for (const html of [await render(first, candidate(512)), await renderBanner(first)]) {
  assert.match(html, /首次绑定的显示器 EDID 超过驱动容量/)
  assert.doesNotMatch(html, /原始绑定.*已保留/)
}
assert.equal(disabled(await renderBanner(first), '读取并写入显示器信息'), true)
assert.equal(edid.edidBindingState(null, { edid_bound_on_disk: true, edid_gate_state: 'capacity_exceeded' }).overLimit, true)

// Run the actual API functions with an in-memory transport. Exact reads carry no block count.
const requests = []
const apiModule = {}
new Function('exports', 'fetch', transpile(source('api.ts')))(apiModule, async (path, options) => {
  requests.push(JSON.parse(options.body))
  return { ok: true, json: async () => ({ ok: true }) }
})
await apiModule.api.captureEdid('exact', '1080p120', 1, 'A')
await apiModule.api.captureEdid('safe_clamp', '1080p60', 2, 'B')
assert.deepEqual(requests, [{ mode: 'exact', connector: 'A' }, { mode: 'safe_clamp', profile: '1080p60', blocks: 2, connector: 'B' }])
console.log('EDID capacity, source selection, pinned writes, Vue controls and capture requests passed')

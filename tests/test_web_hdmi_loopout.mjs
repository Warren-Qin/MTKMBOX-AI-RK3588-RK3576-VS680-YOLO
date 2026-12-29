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

const require = createRequire(new URL('../web/package.json', import.meta.url))
const { parse, compileScript } = require('@vue/compiler-sfc')
const ts = require('typescript')
const vue = require('vue')
const { renderToString } = require('vue/server-renderer')
const source = name => readFileSync(new URL('../web/src/' + name, import.meta.url), 'utf8')
const { descriptor } = parse(source('components/HdmiLoopout.vue'), { filename: 'HdmiLoopout.vue' })
const script = compileScript(descriptor, { id: 'loopout', inlineTemplate: true })
const js = ts.transpileModule(script.content, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const mod = {}
new Function('require', 'exports', js)(require, mod)
const component = mod.default
const active = {
  enabled: true, supported: true, state: 'active', connector: 'card0-HDMI-A-1',
  mode: '1920x1080@120.00', path: 'dmabuf', fps: 119.95, displayed_frames: 128, dropped_frames: 3,
}
const props = {
  enabled: true, verified: true,
  status: { simulated: false, vision: { running: true, signal_locked: true, capture_allowed: true } },
}
function render(output, patch = {}, vision = {}) {
  const status = { ...props.status, vision: { ...props.status.vision, hdmi_loopout: output, ...vision } }
  return renderToString(vue.h(component, { ...props, status, ...patch }))
}
const live = await render(active)
for (const token of ['正在输出', active.connector, active.mode, 'dmabuf', 'FPS', '已显示 128 帧', '丢帧 3', '复制显示', '不等待 YOLO']) {
  assert.ok(live.includes(token), token)
}
assert.match(live, /<input[^>]*checked/)
const off = await render({ ...active, state: 'off', enabled: false }, { enabled: false })
assert.match(off, /已关闭/)
assert.doesNotMatch(off, /<input[^>]*(checked|disabled)/)
for (const [state, label] of Object.entries({
  starting: '正在启动', waiting_input: '等待 HDMI 输入', waiting_display: '等待显示器',
  error: '输出异常', unsupported: '当前版本不支持',
})) {
  const html = await render({ ...active, state })
  assert.ok(html.includes(label), state)
  assert.doesNotMatch(html, /正在输出|<input[^>]*disabled/)
}
for (const [output, patch, vision] of [
  [undefined], [{ ...active, supported: false }], [active, { verified: false }],
  [active, { status: { ...props.status, simulated: true, vision: { ...props.status.vision, hdmi_loopout: active } } }],
  [active, {}, { running: false }], [active, {}, { capture_allowed: false }],
  [active, {}, { edid_verified_this_boot: false }],
]) {
  const blocked = await render(output, { ...patch, enabled: false }, vision)
  assert.match(blocked, /<input[^>]*disabled/)
  const closing = await render(output, patch, vision)
  assert.doesNotMatch(closing, /正在输出|<input[^>]*disabled/)
}
assert.doesNotMatch(await render(active, {}, { signal_locked: false }), /正在输出/)
assert.doesNotMatch(await render(active, { enabled: false }), /正在输出/)
assert.match(await render(active, { saving: true }), /<input[^>]*disabled/)
assert.match(await render({ ...active, state: 'error', last_error: '<bad>' }), /&lt;bad&gt;/)
const changes = []
const vnode = component.setup(props, { emit: (...args) => changes.push(args) })({}, [])
const input = vnode.children[0].children.find(child => child.type === 'input')
const target = { checked: false }
input.props.onChange({ target })
assert.equal(target.checked, true)
assert.deepEqual(changes, [['change', false]])
const hardware = source('components/HardwareView.vue')
assert.match(hardware, /cfg\.vision\.hdmi_loopout === true/)
assert.match(hardware, /liveReadbackVerified && edidStatus\?\.capture_allowed/)
for (const text of [hardware, source('utils/guide.ts'), source('App.vue')]) {
  assert.doesNotMatch(text, /平时两个 HDMI OUT 留空|拔下 OUT|拔掉 HDMI OUT 显示器/)
}
assert.match(live, /仅传视频，不转发音频/)
assert.match(live, /本次环出.*已显示 128 帧.*丢帧 3/)
assert.match(live, /DMA-BUF 直出/)
assert.match(await render({ ...active, state: 'error' }), /自动重试/)
const lowBuffers = await render({ ...active, state: 'error', last_error: '驱动缓冲不足，已保留原采集' })
assert.match(lowBuffers, /驱动缓冲不足.*关闭环出后再开启/)
assert.doesNotMatch(lowBuffers, /自动重试/)
// Exercise the real App handler and API, replacing only the network transport.
const handler = source('App.vue').match(/async function setHdmiLoopout[\s\S]*?\n}/)[0]
const baseline = { config_version: 5, vision: { autostart: true }, detection: { count: 2 } }
const cfgSnapshot = { value: JSON.stringify(baseline) }
const cfg = { value: structuredClone(baseline) }
cfg.value.vision.autostart = false
const saving = { value: false }
const modal = { value: false }
const requests = []
const apiModule = {}
const transpile = code => ts.transpile(code, { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS })
let reply
new Function('exports', 'fetch', transpile(source('api.ts')))(apiModule, (path, options) => {
  requests.push({ path, method: options.method, body: JSON.parse(options.body) })
  return new Promise(resolve => { reply = (data, ok = true) => resolve({ ok, json: async () => data }) })
})
const setLoopout = new Function('cfg', 'cfgSnapshot', 'saving', 'api', 'protectWrites', 'showWriteAuthModal', 'showToast',
  transpile(handler) + '\nreturn setHdmiLoopout'
)(cfg, cfgSnapshot, saving, apiModule.api, { value: true }, modal, () => {})
const failed = setLoopout(true)
await setLoopout(false)
assert.equal(requests.length, 1)
assert.equal(cfg.value.vision.hdmi_loopout, undefined)
reply({ error: 'unauthorized' }, false)
await failed
assert.equal(modal.value, true)
assert.equal(saving.value, false)
assert.equal(cfg.value.vision.hdmi_loopout, undefined)
assert.deepEqual(JSON.parse(cfgSnapshot.value), baseline)
const pending = setLoopout(true)
cfg.value.detection.count = 7
const saved = { config_version: 6, updated_at: 'now', vision: { hdmi_loopout: true, autostart: true }, detection: { count: 1 } }
reply(saved)
await pending
assert.deepEqual(requests[1], { path: '/api/v1/hardware/hdmi/loopout', method: 'PUT', body: { enabled: true } })
assert.deepEqual(cfg.value, { ...saved, vision: { autostart: false, hdmi_loopout: true }, detection: { count: 7 } })
assert.deepEqual(JSON.parse(cfgSnapshot.value), { ...saved, detection: { count: 2 } })
const stale = setLoopout(false)
reply({ config_version: 5, vision: { hdmi_loopout: false } })
await stale
assert.equal(cfg.value.vision.hdmi_loopout, true)
assert.equal(JSON.parse(cfgSnapshot.value).config_version, 6)
const closing = setLoopout(false)
reply({ config_version: 7, vision: { hdmi_loopout: false } })
await closing
assert.equal(cfg.value.vision.hdmi_loopout, false)
assert.equal(JSON.parse(cfgSnapshot.value).vision.hdmi_loopout, false)
assert.equal(cfg.value.detection.count, 7)
console.log('HDMI loopout UI, EDID gating, dedicated PUT, draft, undo and concurrency checks passed')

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
import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'

const require = createRequire(new URL('../web/package.json', import.meta.url))
const { parse, compileScript } = require('vue/compiler-sfc')
const { transformSync } = require('esbuild')
const { createRenderer, ref, h, nextTick } = require('vue')
function load(filename) {
  let source = readFileSync(new URL('../web/src/' + filename, import.meta.url), 'utf8')
  if (filename.endsWith('.vue')) {
    source = compileScript(parse(source, { filename }).descriptor, { id: 'circle', inlineTemplate: true }).content
  }
  const mod = { exports: {} }
  const code = transformSync(source, { loader: 'ts', format: 'cjs' }).code
  new Function('require', 'module', 'exports', code)(require, mod, mod.exports)
  return mod.exports
}
const { circleMask, circleTarget } = load('utils/circleRule.ts')
const CircleTest = load('components/CircleTest.vue').default
const rule = { action: 'log_event', target: circleTarget, enabled: true, edge: 'while_held', button: 'side1' }
assert.equal(circleMask([{ ...rule, enabled: false }, { ...rule, target: '' }, { ...rule, edge: 'on_press' }]), 0)
assert.equal(circleMask([rule, { ...rule, button: 'right' }]), 10)

let stream, opens = 0, closed = false
globalThis.window = globalThis
globalThis.EventSource = class {
  constructor() { stream = this; opens++ }
  close() { closed = true }
}
const el = tag => ({ tag, children: [] })
const renderer = createRenderer({
  insertStaticContent(html, p) { const n = el(html); p.children.push(n); n.parent = p; return [n, n] },
  createElement: el, createComment: el, createText: el,
  insert(n, p) { p.children.push(n); n.parent = p },
  remove(n) { n.parent.children.splice(n.parent.children.indexOf(n), 1) },
  parentNode: n => n.parent, nextSibling: () => null,
  patchProp() {}, setText() {}, setElementText() {},
})
const tab = ref('hardware')
const enabled = ref(circleMask(JSON.parse(JSON.stringify([rule]))))
const root = el('root')
const app = renderer.createApp({ render: () => h('main', [
  h('div', tab.value), enabled.value ? h(CircleTest, { enabledMask: enabled.value }) : null,
]) })
app.mount(root)
const visible = () => root.children[0].children.some(n => n.tag === 'aside')
async function send(mask, expected, connected = true) {
  stream.onmessage({ data: JSON.stringify({ mask, connected }) })
  await nextTick()
  assert.equal(visible(), expected)
}
await send(1, false)
await send(8, true)
tab.value = 'overview'
await nextTick()
assert.equal(opens, 1)
assert.equal(visible(), true)
await send(0, false)
await send(8, true)
await send(8, false, false)
await send(8, true)
enabled.value = 0
await nextTick()
assert.equal(visible(), false)
assert.equal(closed, true)
app.unmount()
console.log('转圈规则模拟测试通过')

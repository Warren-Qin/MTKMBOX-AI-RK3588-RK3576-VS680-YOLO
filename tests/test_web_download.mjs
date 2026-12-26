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
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../web/', import.meta.url))
const require = createRequire(new URL('../web/package.json', import.meta.url))
const { h } = require('vue')
const { renderToString } = require('vue/server-renderer')
const { createServer } = await import('../web/node_modules/vite/dist/node/index.js')
const vite = await createServer({ root, optimizeDeps: { noDiscovery: true, include: [] }, server: { middlewareMode: true, hmr: false, watch: null }, appType: 'custom' })
try {
  const { default: Meter } = await vite.ssrLoadModule('/src/components/ModelDownload.vue')
  const render = (job) => renderToString(h(Meter, { job }))
  const download = { file: 'yolov8n.pt', received: 2000000, total: 13532826, bytes_per_second: 500000,
    idle_seconds: 0, elapsed_seconds: 5, file_seconds_left: 115, file_bytes_left: 4549796 }
  const running = (changes) => render({ status: 'running', stage: 'download', download: { ...download, ...changes } })
  const normal = await running({})
  for (const text of ['14%', '2.00 MB / 13.53 MB', '500.0 KB/s', '下载预计还需 24 秒']) assert.ok(normal.includes(text), text)
  const stalled = await running({ bytes_per_second: 0, idle_seconds: 5 })
  assert.match(stalled, /已 5 秒 未收到数据/)
  assert.doesNotMatch(stalled, /预计还需/)
  assert.match(await running({ bytes_per_second: 1024 }), /可能超时/)
  const next = await running({ file: 'coco128.zip', received: 6549796, bytes_per_second: 0, file_bytes_left: 6983030 })
  assert.match(next, /48%/)
  assert.match(next, /正在测速/)
  const failed = await render({ status: 'failed', stage: 'error', download })
  assert.doesNotMatch(failed, /预计还需|测速|KB\/s/)
  const conversion = await render({ status: 'running', stage: 'rknn_build', progress: 75, conversion_seconds: 16 })
  assert.match(conversion, /75%/)
  assert.match(conversion, /已用 16 秒/)
  assert.doesNotMatch(conversion, /下载预计|KB\/s/)
  console.log('模型下载与转换状态渲染通过')
} finally {
  await vite.close()
}

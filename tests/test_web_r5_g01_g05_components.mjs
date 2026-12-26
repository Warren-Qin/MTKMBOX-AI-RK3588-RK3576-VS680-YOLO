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

/**
 * Round 5 (G01 & G05) real Vue 3 SFC component & utility verification:
 *   1. Real `ModelsView.vue` SSR rendering for same-ID upgrade (both 320 RGB person -> 640 BGR dog
 *      AND same weights + same 320x320 person -> dog): confirmed A shown separately, candidate B
 *      rendered with ENABLED "试跑并切换" button (NOT disabled "当前使用") and emitting 3-tuple
 *      `{ model_id, sha256, manifest_sha256 }`.
 *   2. `resolveActiveModel` never leaks candidate B classes into `DetectionView.vue`.
 *   3. Real `DetectionView.vue` SSR rendering for G05:
 *      - Active 1920x1080 center_px 320x320 matching frame -> renders "1:1 像素直裁实测命中"
 *      - Paused (`detection_enabled: false`) -> renders "检测已暂停" and NEVER "1:1 像素直裁实测命中"
 *      - Same-ID, same-320x320 manifest version drift (`person` -> `dog`) -> renders "待核验"
 *      - Vision restart (`vision_instance_id` changed) -> renders "待核验"
 *      - Model switch in progress (`switch_in_progress: true`) -> renders "待核验"
 */
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, '..')
const require = createRequire(import.meta.url)

const ts = require(path.join(repoRoot, 'web', 'node_modules', 'typescript'))
const { parse, compileScript } = require(path.join(repoRoot, 'web', 'node_modules', '@vue', 'compiler-sfc'))
const Vue = require(path.join(repoRoot, 'web', 'node_modules', 'vue'))
const { renderToString } = require(path.join(repoRoot, 'web', 'node_modules', 'vue', 'server-renderer'))

const tsCache = new Map()
function loadTsModule(absPath) {
  const norm = path.normalize(absPath)
  if (tsCache.has(norm)) return tsCache.get(norm)
  const src = fs.readFileSync(norm, 'utf8')
  const js = ts.transpileModule(src, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
  }).outputText
  const mod = { exports: {} }
  const customRequire = (id) => {
    if (id.startsWith('.')) {
      const base = path.resolve(path.dirname(norm), id)
      const cand = fs.existsSync(base + '.ts') ? base + '.ts' : base
      return loadTsModule(cand)
    }
    return {}
  }
  new Function('require', 'exports', 'module', js)(customRequire, mod.exports, mod)
  tsCache.set(norm, mod.exports)
  return mod.exports
}

function loadVueSfc(relPath, extraStubs = {}) {
  const abs = path.join(repoRoot, relPath)
  const src = fs.readFileSync(abs, 'utf8')
  const { descriptor } = parse(src, { filename: path.basename(relPath) })
  const compiled = compileScript(descriptor, {
    id: path.basename(relPath, '.vue').toLowerCase(),
    inlineTemplate: true,
  })
  const js = ts.transpileModule(compiled.content, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
  }).outputText
  const mod = { exports: {} }
  const customRequire = (id) => {
    if (id === 'vue') return Vue
    if (id in extraStubs) return extraStubs[id]
    if (id.startsWith('.')) {
      const base = path.resolve(path.dirname(abs), id)
      if (fs.existsSync(base + '.ts')) return loadTsModule(base + '.ts')
    }
    return {}
  }
  new Function('require', 'exports', 'module', js)(customRequire, mod.exports, mod)
  return mod.exports.default
}

const modelSwitchMod = loadTsModule(path.join(repoRoot, 'web/src/utils/modelSwitch.ts'))
const roiMod = loadTsModule(path.join(repoRoot, 'web/src/utils/roi.ts'))

const ModelsView = loadVueSfc('web/src/components/ModelsView.vue', {
  './ModelDownload.vue': { default: loadVueSfc('web/src/components/ModelDownload.vue') },
})
const PreviewCanvasStub = Vue.defineComponent({
  name: 'PreviewCanvas',
  props: ['frame', 'roi', 'editable', 'showBoxes', 'showRoi', 'status', 'mjpegUrl'],
  template: '<div class="preview-stub"></div>',
})
const HdmiSignalGuide = loadVueSfc('web/src/components/HdmiSignalGuide.vue')
const DetectionView = loadVueSfc('web/src/components/DetectionView.vue', {
  './PreviewCanvas.vue': { default: PreviewCanvasStub },
  './HdmiSignalGuide.vue': { default: HdmiSignalGuide },
})

const shaA = 'a'.repeat(64)
const shaB = 'b'.repeat(64)
const mshaA = '1'.repeat(64)
const mshaB = '2'.repeat(64)
const mshaSameWeightDog = '3'.repeat(64)

const modelA320 = {
  id: 'demo320',
  name: 'DemoA 320 RGB',
  arch: 'yolov8',
  model_file: 'demo_a.rknn',
  sha256: shaA,
  manifest_sha256: mshaA,
  target_platform: 'rk3588',
  input: { width: 320, height: 320, channels: 3, color_order: 'RGB', dtype: 'uint8' },
  quantization: { mode: 'int8', calibration_dataset: 'cal' },
  output_layout: 'yolov8_dfl_3branch',
  decoder_version: 'yolov8_dfl_v1',
  classes: ['person'],
  valid: true,
  is_active_version: true,
}

const candB640 = {
  id: 'demo320',
  name: 'DemoB 640 BGR',
  arch: 'yolov8',
  model_file: 'demo_b.rknn',
  sha256: shaB,
  manifest_sha256: mshaB,
  target_platform: 'rk3588',
  input: { width: 640, height: 640, channels: 3, color_order: 'BGR', dtype: 'uint8' },
  quantization: { mode: 'int8', calibration_dataset: 'cal' },
  output_layout: 'yolov8_dfl_3branch',
  decoder_version: 'yolov8_dfl_v1',
  classes: ['dog'],
  valid: true,
  is_active_version: false,
}

const candSameWeightDog = {
  ...modelA320,
  name: 'DemoA SameWeight Dog',
  manifest_sha256: mshaSameWeightDog,
  classes: ['dog'],
  is_active_version: false,
}

// One-click demo is opt-in. Only a confirmed model should link directly to the test scene.
{
  const id = 'ultralytics-yolov8n-320-int8'
  const model = { ...modelA320, id, name: 'YOLOv8n' }
  const job = { job_id: 'job1', model_id: id, arch: 'yolov8', precision: 'int8', size: 320, progress: 4, logs: [] }
  const render = (extra = {}) => renderToString(Vue.createSSRApp(ModelsView, {
    models: [], activeModelId: '', jobs: [], convertRunning: false, uploading: false, ...extra,
  }))
  const empty = await render()
  assert.ok(empty.includes('一键下载并转换') && empty.includes('COCO128') && !empty.includes('track.html'))
  const busy = await render({ jobs: [{ ...job, status: 'running', message: '下载校准图片' }], convertRunning: true })
  assert.ok(busy.includes('处理中…') && busy.includes('下载校准图片') && busy.includes('<progress'))
  const failed = await render({ jobs: [{ ...job, status: 'failed', message: '校验失败' }] })
  assert.ok(failed.includes('重新下载并转换') && failed.includes('role="alert"'))
  const candidate = await render({ models: [model] })
  assert.ok(candidate.includes('试跑并切换') && !candidate.includes('track.html') && !candidate.includes('一键下载并转换'))
  const active = await render({ models: [model], activeModelId: id, activeModel: model })
  assert.ok(active.includes('href="./track.html"'))
  assert.ok(active.includes('href="./track.html?scene=people"'))
}

// ---------- G01 Test 1: Real ModelsView.vue SSR — confirmed A (320 RGB person) vs candidate B (640 BGR dog) ----------
{
  const html = await renderToString(
    Vue.createSSRApp(ModelsView, {
      models: [candB640],
      activeModelId: 'demo320',
      activeModel: modelA320,
      activeModelSha256: shaA,
      activeModelManifestSha256: mshaA,
      runtimeModel: {
        vision_online: true,
        model_loaded: true,
        active_model_id: 'demo320',
        active_model_sha256: shaA,
        active_model_manifest_sha256: mshaA,
        matches_confirmed: true,
      },
      jobs: [],
      convertRunning: false,
      uploading: false,
    }),
  )
  assert.ok(html.includes('当前已确认生效模型'), 'ModelsView must render dedicated confirmed active model block')
  assert.ok(html.includes('DemoA 320 RGB') && html.includes('320×320 RGB') && html.includes('person'), 'Confirmed A metadata must be displayed')
  assert.ok(html.includes('同 ID 新候选（未生效）'), 'Candidate B row must show same-ID unconfirmed candidate badge')
  assert.ok(html.includes('试跑并切换'), 'Candidate B must show enabled 试跑并切换 button')
  assert.ok(!html.includes('>当前使用</button>'), 'Candidate B must NOT be mislabeled as disabled 当前使用')
  assert.ok(!html.includes('>移除</button>'), 'Same-ID candidate row must keep 移除 hidden while ID is active')

  const payloadB = modelSwitchMod.buildModelSwitchPayload(candB640)
  assert.deepEqual(payloadB, { model_id: 'demo320', sha256: shaB, manifest_sha256: mshaB })
}

// ---------- G01 Test 2: Real ModelsView.vue SSR — same ID + same weights + same 320x320, person -> dog ----------
{
  const html = await renderToString(
    Vue.createSSRApp(ModelsView, {
      models: [candSameWeightDog],
      activeModelId: 'demo320',
      activeModel: modelA320,
      activeModelSha256: shaA,
      activeModelManifestSha256: mshaA,
      jobs: [],
      convertRunning: false,
      uploading: false,
    }),
  )
  assert.ok(html.includes('DemoA 320 RGB') && html.includes('person'), 'Confirmed A (person) must remain shown')
  assert.ok(html.includes('试跑并切换'), 'Same-weight class-changed candidate (dog) must render enabled 试跑并切换 button')
  assert.ok(!html.includes('>当前使用</button>'), 'Same-weight class-changed candidate must NOT be disabled as 当前使用')
  assert.equal(
    modelSwitchMod.isModelVersionActive(candSameWeightDog, { id: 'demo320', sha256: shaA, manifest_sha256: mshaA }),
    false,
  )
  assert.equal(
    modelSwitchMod.isModelVersionActive(modelA320, { id: 'demo320', sha256: shaA, manifest_sha256: mshaA }),
    true,
  )
}

// ---------- G01 Test 3: resolveActiveModel never leaks candidate B classes to DetectionView ----------
{
  const resolvedWithApi = modelSwitchMod.resolveActiveModel([candB640], modelA320, {
    id: 'demo320',
    sha256: shaA,
    manifest_sha256: mshaA,
  })
  assert.deepEqual(resolvedWithApi?.classes, ['person'])

  const resolvedWithoutApi = modelSwitchMod.resolveActiveModel([candB640], null, {
    id: 'demo320',
    sha256: shaA,
    manifest_sha256: mshaA,
  })
  assert.equal(resolvedWithoutApi, null, 'Must NOT fall back to unconfirmed candidate B when active_model is absent')
}

// ---------- G05 Tests: Real DetectionView.vue SSR + computeEffectiveFrameMetrics ----------
const baseCfg = {
  schema_version: '1.0',
  config_version: 5,
  vision: {
    autostart: true,
    device_discovery: 'by_capability',
    driver_match: 'hdmirx',
    pixel_format_preference: ['NV12'],
    use_rga: true,
    use_dmabuf: true,
    buffer_count: 4,
    inference_mode: 'single_core',
    worker_threads: 1,
    npu_core_mask: 'core0',
    out_of_order_policy: 'drop_stale',
  },
  detection: {
    enabled: true,
    active_model_id: 'demo320',
    active_model_sha256: shaA,
    active_model_manifest_sha256: mshaA,
    confidence_threshold: 0.25,
    nms_iou_threshold: 0.45,
    max_detections: 100,
    roi: { mode: 'center_px', x: 0, y: 0, width: 1, height: 1, pixel_width: 320, pixel_height: 320 },
    enabled_class_ids: [],
    active_preset: '320×320 居中像素裁剪',
    presets: [],
  },
  preview: { enabled: true, protocol: 'mjpeg', width: 640, height: 360, max_fps: 12, jpeg_quality: 75, idle_stop_when_no_viewer: true },
  mtkmbox: { autostart: false, enabled: false, protocol: 'auto', port_path: '', baud_rate: 115200, poll_interval_ms: 5, debounce_ms: 15, triggers: [] },
  network: { interface: 'eth0', hostname: 'aiyolo', mode: 'dhcp', bind_control_port: 80, rollback_timeout_sec: 60 },
  system: { theme: 'dark', log_level: 'info', record_video: false, upload_cloud: false, edid_write_enabled: false },
}

const live320Frame = {
  frame_id: 120,
  signal_generation: 3,
  monotonic_ts_ns: 999999,
  simulated: false,
  vision_instance_id: 'vis-inst-1',
  source_width: 1920,
  source_height: 1080,
  model_id: 'demo320',
  model_sha256: shaA,
  model_manifest_sha256: mshaA,
  preprocess_path: 'rga_dmabuf',
  roi_px: { x: 800, y: 380, width: 320, height: 320 },
  letterbox: { input_width: 320, input_height: 320, scale: 1.0, pad_x: 0, pad_y: 0 },
  boxes: [],
  timings_ms: { capture_wait_ms: 1, preprocess_ms: 1, infer_ms: 4, postprocess_ms: 1, board_total_ms: 7 },
}

const makeStatus = (visionOverrides = {}) => ({
  data_source: 'board_ipc_live',
  simulated: false,
  uptime_sec: 100,
  config_version: 5,
  vision: {
    running: true,
    signal_locked: true,
    detection_enabled: true,
    signal_generation: 3,
    vision_instance_id: 'vis-inst-1',
    input_timing: '1920x1080 @ 60.00 Hz',
    pixel_format: 'NV12',
    capture_fps: 60,
    infer_fps: 60,
    preview_fps: 12,
    driver_dropped_frames: 0,
    infer_skipped_frames: 0,
    preview_dropped_frames: 0,
    board_latency_p95_ms: 8,
    e2e_latency_p95_ms: 12,
    preprocess_path: 'rga_dmabuf',
    active_model_id: 'demo320',
    active_model_sha256: shaA,
    active_model_manifest_sha256: mshaA,
    model_loaded: true,
    model_input_width: 320,
    model_input_height: 320,
    switch_in_progress: false,
    last_error: '',
    ...visionOverrides,
  },
  mouse_bridge: { running: false, mode: '', device_label: '', compat_status: '', udc_state: '', last_error: '' },
  resources: { cpu_pct: 10, mem_used_mb: 500, mem_total_mb: 4096, soc_temp_c: 45, npu_temp_c: 42, disk_used_gb: 5, disk_total_gb: 32, lan_ip: '192.168.1.50' },
})

// G05 Case 1: Positive 1920x1080 center_px 320x320 exact 1:1 hit
{
  const st = makeStatus()
  const m = roiMod.computeEffectiveFrameMetrics(live320Frame, st, baseCfg.detection.roi)
  assert.equal(m.hasValidFrame, true)
  assert.equal(m.exact1to1Hit, true)
  assert.deepEqual(m.roiPx, { x: 800, y: 380, width: 320, height: 320 })

  const html = await renderToString(
    Vue.createSSRApp(DetectionView, { cfg: baseCfg, frame: live320Frame, status: st, activeModel: modelA320, saving: false }),
  )
  assert.ok(html.includes('1:1 像素直裁实测命中'), 'Live matching 320x320 frame must display 1:1 hit')
  assert.ok(html.includes('活动信号模式') && html.includes('HDMI 实际输入'))
  assert.ok(html.includes('320×320') && html.includes('800, 380'), 'Live matching frame must display exact crop coords')
}

// G05 Case 2: Paused detection (detection_enabled=false) with stale 320x320 frame
{
  const stPaused = makeStatus({ detection_enabled: false })
  const m = roiMod.computeEffectiveFrameMetrics(live320Frame, stPaused, baseCfg.detection.roi)
  assert.equal(m.hasValidFrame, false)
  assert.equal(m.paused, true)
  assert.equal(m.exact1to1Hit, null)

  const html = await renderToString(
    Vue.createSSRApp(DetectionView, { cfg: baseCfg, frame: live320Frame, status: stPaused, activeModel: modelA320, saving: false }),
  )
  assert.ok(html.includes('检测已暂停'), 'Paused detection must clearly display 检测已暂停')
  assert.ok(!html.includes('1:1 像素直裁实测命中'), 'Paused detection must NEVER display stale 1:1 像素直裁实测命中')
}

// G05 Case 3: Same ID + same 320x320 size, manifest version changed (person -> dog)
{
  const stDog = makeStatus({ active_model_manifest_sha256: mshaSameWeightDog })
  const m = roiMod.computeEffectiveFrameMetrics(live320Frame, stDog, baseCfg.detection.roi)
  assert.equal(m.hasValidFrame, false)
  assert.equal(m.exact1to1Hit, null)

  const html = await renderToString(
    Vue.createSSRApp(DetectionView, { cfg: baseCfg, frame: live320Frame, status: stDog, activeModel: candSameWeightDog, saving: false }),
  )
  assert.ok(html.includes('待核验'), 'Same-size manifest change must show 待核验 until matching frame arrives')
  assert.ok(!html.includes('1:1 像素直裁实测命中'), 'Same-size manifest change must NOT show stale 1:1 hit')
}

// G05 Case 4: Vision restart (vision_instance_id changed) + Case 5: switch_in_progress=true
{
  const stRestart = makeStatus({ vision_instance_id: 'vis-inst-2-restarted' })
  const mRestart = roiMod.computeEffectiveFrameMetrics(live320Frame, stRestart, baseCfg.detection.roi)
  assert.equal(mRestart.hasValidFrame, false)
  assert.equal(mRestart.exact1to1Hit, null)

  const htmlRestart = await renderToString(
    Vue.createSSRApp(DetectionView, { cfg: baseCfg, frame: live320Frame, status: stRestart, activeModel: modelA320, saving: false }),
  )
  assert.ok(htmlRestart.includes('待核验') && !htmlRestart.includes('1:1 像素直裁实测命中'))

  const stSwitching = makeStatus({ switch_in_progress: true })
  const mSwitch = roiMod.computeEffectiveFrameMetrics(live320Frame, stSwitching, baseCfg.detection.roi)
  assert.equal(mSwitch.hasValidFrame, false)
  assert.equal(mSwitch.exact1to1Hit, null)
}

console.log('[test_web_r5_g01_g05_components] ALL real Vue SFC (ModelsView + DetectionView) & G01/G05 checks passed')

// Input timing, declared modes and processing rates are independent.
{
  const vision = { running: true, signal_locked: true, input_timing: '3840x2160 @ 60.00 Hz', capture_fps: 59.98, infer_fps: 54.2 }
  const timings = [{ width: 1920, height: 1080, refresh_hz: 120, interlaced: false }]
  const renderGuide = () => renderToString(Vue.createSSRApp(HdmiSignalGuide, { status: { vision }, timings }))
  let html = await renderGuide()
  assert.ok(html.includes('3840x2160 @ 60.00 Hz') && html.includes('54.2') && html.includes('（120 Hz）'))
  Object.assign(vision, { input_timing: '1920x1080 @ 120.00 Hz', capture_fps: 120, infer_fps: 118.8 })
  html = await renderGuide()
  assert.ok(html.includes('1920x1080 @ 120.00 Hz') && html.includes('118.8'))
  vision.signal_locked = false
  html = await renderGuide()
  assert.ok(html.includes('等待 HDMI 信号') && !html.includes('118.8') && !html.includes('1920x1080 @ 120.00 Hz'))
}

// Local forms default to enabled. Rendering the form must not send a rule.
{
  const MoveScale = loadVueSfc('web/src/components/MoveScale.vue')
  const MotionSettings = loadVueSfc('web/src/components/MotionSettings.vue', {
    './MoveScale.vue': { default: MoveScale },
  })
  const { editRule, applyMotion, clearRamp } = loadTsModule(path.join(repoRoot, 'web/src/utils/automation.ts'))
  const rule = { action: 'follow_target', name: '旧规则', enabled: false, plugin: { id: 'test' }, cooldown_ms: 500 }
  const draft = editRule(rule)
  const compact = await renderToString(Vue.createSSRApp(MotionSettings, { draft, frame: null, compact: true }))
  assert.match(compact, /水平 X 倍率<input[^>]*value="1"/)
  assert.match(compact, /垂直 Y 倍率<input[^>]*value="1"/)
  assert.match(compact, /更多移动参数/)
  assert.match(compact, /aria-expanded="true"/)
  Object.assign(draft, { scale_x: 0.4, lead_ms: 20, enabled: true, cooldown_ms: 0 })
  assert.deepEqual(applyMotion(rule, draft), { ...rule, scale_x: 0.4, lead_ms: 20 })
  const rampRule = { ...rule, slowdown_px: 40, stop_px: 0, reverse_damping_pct: 0 }
  const withRamp = editRule(rampRule)
  assert.deepEqual(applyMotion(rampRule, withRamp), rampRule)
  clearRamp(withRamp)
  assert.deepEqual(applyMotion(rampRule, withRamp), rule)
  const AutomationView = loadVueSfc('web/src/components/AutomationView.vue', {
    './MotionSettings.vue': { default: MotionSettings },
    './PersonalCurve.vue': { default: loadVueSfc('web/src/components/PersonalCurve.vue') },
  })
  const html = await renderToString(Vue.createSSRApp(AutomationView, {
    status: null, frame: null, cfg: { mtkmbox: { triggers: [] } },
  }))
  assert.ok(html.includes('克隆人手') && html.includes('等待串口'))
  const form = html.match(/<form[\s\S]*?<\/form>/)[0]
  const [basic, advanced] = form.split('<details')
  assert.match(basic, /<option value="follow_target">跟踪目标/)
  assert.match(basic, /立即触发（无冷却）/)
  assert.match(basic, /新目标首帧即可跟踪/)
  assert.match(basic, /没有目标时等待，松键即停/)
  assert.match(basic, /type="checkbox" checked/)
  assert.doesNotMatch(html, /启动执行/)
  assert.doesNotMatch(basic, /最低置信度|连续确认帧数|触发条件|冷却时间（ms）/)
  assert.doesNotMatch(advanced.split('>')[0], /open/)
  assert.match(advanced, /移动倍率 X ×0\.5 \/ Y ×0\.5/)
  assert.doesNotMatch(basic, /防过冲已开启/)
  assert.match(advanced, /<input type="checkbox"> 防过冲/)
  assert.match(advanced, /<input type="checkbox"> 自适应提前量/)
  const diag = await renderToString(Vue.createSSRApp(AutomationView, {
    frame: null, cfg: { mtkmbox: { triggers: [] } },
    status: { mtkmbox: { follow_link: { busy: 3, disconnects: 1, last_gap_us: 12500, peak_per_second: 59 } } },
  }))
  assert.ok(diag.includes('写忙跳过 3 次') && diag.includes('异常断开 1 次') && diag.includes('12.50 ms'))
  assert.match(advanced, /<input type="checkbox" checked> 近中心减速/)
  for (const [label, value] of [['减速起始距离',40], ['中心停止范围',4], ['减速强度',1], ['反向减速上限',50]]) {
    assert.match(advanced, new RegExp(label + '[^<]*<input[^>]*value="' + value + '"'))
  }
  assert.match(advanced, /恢复默认（0\.5 倍）/)
  assert.match(advanced, /设为 1:1/)
  for (const axis of ['水平 X', '垂直 Y']) {
    assert.match(advanced, new RegExp(axis + ' 倍率<input[^>]*value="0[.]5"'))
  }
  for (const field of ['高级设置','中心筛选边长','最低置信度','手动调节移动倍率','随机半径']) {
    assert.ok(advanced.includes(field), field)
  }
}

// The factory overlay opts out of both attachments. The UI must follow the
// device settings independently and default to neither on older configurations.
{
  const FeedbackView = loadVueSfc('web/src/components/FeedbackView.vue')
  for (const [diagnostics, logs] of [[false, false], [true, false], [false, true], [true, true], []]) {
    const feedback = diagnostics === undefined ? undefined : {
      include_diagnostics_default: diagnostics, include_logs_default: logs, endpoint_url: '',
    }
    const html = await renderToString(Vue.createSSRApp(FeedbackView, {
      cfg: { system: { log_level: 'info' }, feedback },
      feedbackData: null, debugCap: null, debugCapBusy: false, busy: false, saving: false,
    }))
    const inputs = [...html.matchAll(/<input type="checkbox"([^>]*)>\s*本机工单保留/g)]
    assert.deepEqual(inputs.map(m => m[1].includes('checked')), [!!diagnostics, !!logs])
  }
}

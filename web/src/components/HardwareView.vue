<!--
SPDX-License-Identifier: CPAL-1.0
The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
“License”); you may not use this file except in compliance with the License. You may obtain a copy
of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
computer network and provide for limited attribution for the Original Developer. In addition,
Exhibit A has been modified to be consistent with Exhibit B.
Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
KIND, either express or implied. See the License for the specific language governing rights and
limitations under the License.
The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.
-->

<script setup lang="ts">
import PersonalCurve from "./PersonalCurve.vue"
import HdmiLoopout from './HdmiLoopout.vue'
import HdmiSignalGuide from './HdmiSignalGuide.vue'
import { isCircleRule } from '../utils/circleRule'
import { computed, ref, watch } from 'vue'
import { buildApplyEdidPayload, candidateWriteWarning, edidBindingState, edidCapacity, edidSource, factoryRestoreWarning, type PageEdidCandidateState } from '../utils/edid'
import type {
  EdidApplyRequest,
  EdidStatusPayload,
  HardwareDiagnostics,
  MouseButtonName,
  MtkmboxTrigger,
  RuntimeConfig,
  StatusPayload,
  TriggerAction,
  TriggerEdge,
} from '../types'

const props = defineProps<{
  initialPage?: 'mtkmbox' | 'hdmi' | 'curve'
  hardware: HardwareDiagnostics | null
  edidStatus?: EdidStatusPayload | null
  pageEdidState?: PageEdidCandidateState | null
  edidBusy?: boolean
  saving?: boolean
  status: StatusPayload | null
  cfg: RuntimeConfig
}>()

const emit = defineEmits<{
  (e: 'refresh'): void
  (e: 'save-cfg'): void
  (e: 'set-hdmi-loopout', enabled: boolean): void
  (e: 'sim-mtk-btn', btn: MouseButtonName, pressed: boolean): void
  (e: 'provision-edid', connector: string): void
  (e: 'capture-edid', mode: 'exact' | 'safe_clamp', profile: '1080p60' | '1080p120', blocks: 1 | 2, connector: string): void
  (e: 'apply-edid', payload: EdidApplyRequest): void
  (e: 'adopt-external-candidate'): void
  (e: 'restore-edid'): void
}>()

// T05/F01: 仅当视觉服务在线、非写入中/未卡死、本次启动已核验且实时回读摘要与当前磁盘已确认版本完全一致时，才允许点亮绿灯
const liveReadbackVerified = computed(() => {
  const st = props.edidStatus
  if (!st) return false
  if (st.vision_online === false) return false
  if (st.edid_busy || st.edid_subprocess_stuck) return false
  if (!st.edid_verified_this_boot) return false
  if (!st.runtime_readback?.verified) return false
  const ab = st.active_binding
  if (!ab || !ab.sha256 || !ab.byte_length || ab.byte_length > edidCapacity(st).bytes) return false
  if (st.runtime_readback.sha256 && st.runtime_readback.sha256.toLowerCase() !== ab.sha256.toLowerCase()) {
    return false
  }
  if (st.runtime_readback.byte_length && st.runtime_readback.byte_length !== ab.byte_length) {
    return false
  }
  return true
})

// F02: 严格区分本页钉住确认的候选与全局最新候选；轮询绝不替换本页提交对象
const pinnedCandidate = computed(() => props.pageEdidState?.pinnedCandidate ?? null)
const externalCandidate = computed(() => props.pageEdidState?.latestGlobalCandidate ?? props.edidStatus?.candidate ?? null)
const externalCandidateChanged = computed(() => Boolean(props.pageEdidState?.externalCandidateChanged))
const edidSubprocessStuck = computed(
  () => Boolean(props.edidStatus?.edid_subprocess_stuck || props.edidStatus?.edid_gate_state === 'subprocess_stuck_busy'),
)
const canRecoverViaFactoryRestore = computed(
  () =>
    Boolean(props.edidStatus?.factory_backup_valid) &&
    Boolean(props.edidStatus?.recoverable_via_factory_restore),
)

const binding = computed(() => edidBindingState(props.edidStatus, props.status?.vision))
const driverCapacity = computed(() => edidCapacity(props.edidStatus))
const restoreWarning = computed(() => factoryRestoreWarning(props.edidStatus))
const pinnedWarning = computed(() => candidateWriteWarning(props.edidStatus, pinnedCandidate.value))
const canApplyCandidate = computed(() => {
  const cand = pinnedCandidate.value
  return Boolean(
    !props.edidBusy &&
      !props.edidStatus?.edid_busy &&
      !edidSubprocessStuck.value &&
      !pinnedWarning.value &&
      props.cfg.system.edid_write_enabled &&
      cand?.candidate_id &&
      cand?.sha256,
  )
})

function onApplyCandidate() {
  if (!canApplyCandidate.value || !props.pageEdidState) return
  const payload = buildApplyEdidPayload(props.pageEdidState)
  if (!payload) return
  emit('apply-edid', payload)
}

const subTab = ref<'mtkmbox' | 'hdmi' | 'curve'>(props.initialPage ?? 'mtkmbox')
watch(() => props.initialPage, value => { if (value) subTab.value = value })
const edidMode = ref<'exact' | 'safe_clamp'>('exact')
const edidProfile = ref<'1080p60' | '1080p120'>('1080p60')
const edidBlocks = ref<1 | 2>(2)
const edidConnector = ref('')
const selectedEdid = computed(() => edidSource(props.edidStatus, edidConnector.value))

const newName = ref('')
const newBtn = ref<MouseButtonName>('side1')
const newEdge = ref<TriggerEdge>('on_press')
const newAction = ref<TriggerAction>('toggle_detection')
const circleMode = computed(() => newAction.value === 'circle_test')
const serialTestReady = computed(() => {
  const serial = props.status?.mtkmbox
  return typeof serial?.circle_writes === 'number' && serial.connected && serial.handshake_ok &&
    serial.detected_protocol.startsWith('makcu_ascii')
})
const newTarget = ref('')

const buttonLabels: Record<MouseButtonName, string> = {
  left: '左键',
  right: '右键',
  middle: '中键',
  side1: '侧键1',
  side2: '侧键2',
}

const buttonOrder: MouseButtonName[] = ['left', 'right', 'middle', 'side1', 'side2']
const liveMask = ref<number | null>(null)
const streamState = ref('状态轮询')
const recent = ref<Partial<Record<MouseButtonName, boolean>>>({})
function isDown(b: MouseButtonName) {
  if (liveMask.value === null) return !!props.status?.mtkmbox?.buttons[b]
  return !!(liveMask.value & (1 << buttonOrder.indexOf(b)))
}

// Subscribe only while the serial panel is mounted. Keep the 1 s status poll
// separate so that an older HTTP response cannot overwrite live key levels.
watch(subTab, (tab, _, cleanup) => {
  if (tab !== 'mtkmbox' || typeof EventSource === 'undefined') return
  const stream = new EventSource('/api/v1/mtkmbox/buttons/stream', { withCredentials: true })
  let previous: number[] | null = null
  let lastSeen = Date.now()
  const timers = new Map<MouseButtonName, number>()
  function clearState() {
    previous = null
    liveMask.value = null
    streamState.value = '状态轮询'
    timers.forEach(id => window.clearTimeout(id))
    timers.clear()
    recent.value = {}
  }
  stream.onmessage = e => {
    let data
    try { data = JSON.parse(e.data) } catch { clearState(); return }
    if (!data || !Number.isInteger(data.mask) || data.mask < 0 || data.mask > 31 ||
        !Array.isArray(data.presses) || data.presses.length !== 5 ||
        !data.presses.every(Number.isInteger)) { clearState(); return }
    lastSeen = Date.now()
    if (data.connected !== true) {
      clearState()
      streamState.value = '串口未连接'
      return
    }
    streamState.value = '实时推送'
    liveMask.value = data.mask
    buttonOrder.forEach((b, bit) => {
      if (!previous || data.presses[bit] <= previous[bit]) return
      recent.value[b] = true
      window.clearTimeout(timers.get(b))
      timers.set(b, window.setTimeout(() => { recent.value[b] = false }, 180))
    })
    previous = data.presses
  }
  stream.onerror = clearState
  const watchdog = window.setInterval(() => {
    if (Date.now() - lastSeen > 2500 && liveMask.value !== null) clearState()
  }, 1000)
  cleanup(() => {
    stream.close()
    window.clearInterval(watchdog)
    clearState()
  })
}, { immediate: true })

const supportedActions = new Set<TriggerAction>([
  'toggle_detection',
  'start_detection',
  'stop_detection',
  'log_event',
  'circle_test',
])

const actionLabels: Record<TriggerAction, string> = {
  toggle_detection: '启停检测',
  start_detection: '开启检测',
  stop_detection: '停止检测',
  toggle_preview: '切换预览（板端暂未接入）',
  switch_preset: '切换检测预设（板端暂未接入）',
  circle_test: '转圈测试（串口 km.move）',
  log_event: '记录事件日志',
  local_webhook: '本地 Webhook（板端暂未接入）',
}

function addTrigger() {
  const circle = newAction.value === 'circle_test'
  if (circle && !serialTestReady.value) return
  const label = actionLabels[newAction.value]
  const name = newName.value.trim() || `${buttonLabels[newBtn.value]} ${label}`
  const item: MtkmboxTrigger = {
    id: `trg-${Date.now()}`,
    name,
    enabled: true,
    button: newBtn.value,
    edge: circle ? 'while_held' : newEdge.value,
    action: newAction.value,
    target: circle ? '' : newTarget.value.trim(),
  }
  props.cfg.mtkmbox.triggers = [...props.cfg.mtkmbox.triggers, item]
  newName.value = ''
  newTarget.value = ''
  emit('save-cfg')
}

function switchToSerial(rule: MtkmboxTrigger) {
  if (!serialTestReady.value || !isCircleRule(rule)) return
  rule.action = 'circle_test'
  rule.target = ''
  emit('save-cfg')
}

function removeTrigger(id: string) {
  props.cfg.mtkmbox.triggers = props.cfg.mtkmbox.triggers.filter((t) => t.id !== id)
  emit('save-cfg')
}
</script>

<template>
  <section class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">{{ subTab === 'hdmi' ? '视频输入与环出' : subTab === 'curve' ? '曲线与个人模板' : '透传盒子' }}</h2>
      </div>
      <div class="chips">
        <button v-if="subTab !== 'curve'" class="btn primary" :disabled="saving" @click="emit('save-cfg')">保存配置</button>
        <button v-if="subTab !== 'curve'" class="btn" @click="emit('refresh')">重新扫描</button>
      </div>
    </div>

    <div class="tabs">
      <button class="tab-btn" :class="{ active: subTab === 'mtkmbox' }" @click="subTab = 'mtkmbox'">串口与按键</button>
      <button class="tab-btn" :class="{ active: subTab === 'hdmi' }" @click="subTab = 'hdmi'">HDMI 输入</button>
      <button class="tab-btn" :class="{ active: subTab === 'curve' }" @click="subTab = 'curve'">曲线设置</button>
    </div>

    <!-- mtkmbox CH343 分页 -->
    <div v-if="subTab === 'mtkmbox'" style="display: flex; flex-direction: column; gap: 14px">
      <p class="hint">接上透传盒子后检查握手状态。通常保留自动识别即可。</p>

      <div class="ctrl-grid">
        <div class="field">
          <label style="cursor: pointer">
            <span>允许连接透传盒子</span>
            <input type="checkbox" class="switch" role="switch" v-model="cfg.mtkmbox.enabled" @change="emit('save-cfg')" />
          </label>
          <div style="font-size: 11px; color: var(--text-muted)">关闭后释放串口，停止与盒子握手。</div>
        </div>
        <div class="field">
          <label><span>目标波特率（8N1）</span></label>
          <select v-model.number="cfg.mtkmbox.baud_rate">
            <option :value="4000000">4000000 · 400 万（默认）</option>
            <option :value="115200">115200 · 兼容模式</option>
            <option :value="921600">921600</option>
            <option :value="1000000">1000000</option>
            <option :value="2000000">2000000</option>
            <option :value="3000000">3000000</option>
          </select>
          <div class="baud-status" aria-live="polite">
            <span v-if="status?.mtkmbox?.handshake_ok && status.mtkmbox.active_baud_rate" class="chip" :class="status.mtkmbox.baud_fallback?'brand':'ok'">实际握手 {{status.mtkmbox.active_baud_rate}}</span>
            <span v-else>等待串口握手</span>
            <span v-if="cfg.mtkmbox.baud_rate!==status?.mtkmbox?.baud_rate">保存配置后切换，串口将短暂重连。</span>
            <span v-else-if="status?.mtkmbox?.baud_fallback">目标速率未通过握手，已回退到可用速率。</span>
          </div>
        </div>
      </div>

      <details class="advanced-ports">
        <summary>高级串口设置</summary>
        <div class="ctrl-grid">
          <div class="field">
            <label><span>串口设备（留空自动发现 CH343）</span></label>
            <input type="text" v-model="cfg.mtkmbox.port_path" placeholder="/dev/ttyACM0 或 COM8" />
          </div>
          <div class="field">
            <label><span>协议模式</span></label>
            <select v-model="cfg.mtkmbox.protocol">
              <option value="auto">自动识别（MAKCU / Ferrum）</option>
              <option value="makcu_ascii">固定 MAKCU ASCII（严格校验）</option>
              <option value="ferrum_ascii">固定 Ferrum ASCII（严格校验）</option>
            </select>
            <div style="font-size: 11px; color: var(--text-muted)">选定特定协议时握手必须严格匹配；自动探测仅识别 CH343 (1A86:55D3/55D4)，通用 CH340/CH341 (7523) 请手填端口</div>
          </div>
          <div class="field">
            <label><span>空闲等待上限 / 重复按下消抖（ms）</span></label>
            <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 6px">
              <input type="number" aria-label="空闲等待上限" min="1" max="500" v-model.number="cfg.mtkmbox.poll_interval_ms" />
              <input type="number" aria-label="重复按下消抖" min="0" max="500" v-model.number="cfg.mtkmbox.debounce_ms" />
            </div>
            <div style="font-size: 11px; color: var(--text-muted)">有数据时立即读取。等待上限可设 1–500 ms，松开不受消抖限制。</div>
          </div>
        </div>
      </details>
      <div class="stats-grid">
        <div class="stat-box">
          <div class="stat-label">扫描到的串口候选</div>
          <div v-if="!hardware?.mtkmbox?.ch343_ports?.length" style="font-size: 12px; color: var(--text-muted); margin-top: 4px">
            当前未扫描到串口设备（接入 CH343 后点击“重新扫描”）
          </div>
          <ul v-else style="margin: 6px 0 0 16px; padding: 0; font-size: 12px">
            <li v-for="p in hardware.mtkmbox.ch343_ports" :key="p.device">
              <strong>{{ p.device }}</strong> · {{ p.description }} ({{ p.vid ?? '--' }}:{{ p.pid ?? '--' }})
              <span v-if="p.is_ch343_candidate" class="chip ok" style="margin-left: 6px; padding: 1px 6px; font-size: 11px">CH343</span>
            </li>
          </ul>
        </div>

        <div class="stat-box">
          <div class="stat-label">物理按键 · {{ streamState }} {{ status?.simulated ? '（点击下方按钮可模拟触发）' : '' }}</div>
          <div class="chips" style="margin-top: 8px">
            <button
              v-for="b in buttonOrder"
              :key="b"
              class="btn"
              :class="{ primary: isDown(b) }"
              :aria-pressed="isDown(b)"
              :style="recent[b] ? { boxShadow: '0 0 0 2px #ff882b' } : undefined"
              @pointerdown="status?.simulated && emit('sim-mtk-btn', b, true)"
              @pointerup="status?.simulated && emit('sim-mtk-btn', b, false)"
              @pointercancel="status?.simulated && emit('sim-mtk-btn', b, false)"
              @pointerleave="status?.simulated && (isDown(b) || $event.buttons !== 0) && emit('sim-mtk-btn', b, false)"
            >
              {{ buttonLabels[b] }}
            </button>
          </div>
          <div style="font-size: 11px; color: var(--text-muted); margin-top: 6px">
            实色表示按住，橙色描边表示刚刚按下。<br />最近触发：{{ status?.mtkmbox?.last_trigger ?? '无' }}
          </div>
        </div>
      </div>

      <!-- 触发规则配置表 -->
      <div class="card" style="box-shadow: none; background: var(--card-2)">
        <div class="card-head">
          <div>
            <h3 class="card-title">按键快捷操作</h3>
            <p class="hint">按键可直接执行这里的操作，无需识别目标。暂停自动化不会停用这些快捷操作。</p>
            <div v-if="circleMode || cfg.mtkmbox.triggers.some(t => t.action === 'circle_test')" style="font-size:13px; color:var(--text-muted)">
              {{ status?.mtkmbox?.circle_writes == null ? '当前串口服务未提供 km.move 转圈测试' :
                serialTestReady ? '本次服务启动以来已写入 ' + status.mtkmbox.circle_writes + ' 条 km.move' : '等待 MAKCU 串口握手' }}
            </div>
          </div>
        </div>
        <div v-if="cfg.mtkmbox.triggers.length" class="table-wrap" style="margin-bottom: 12px">
          <table>
            <thead>
              <tr>
                <th>启用</th>
                <th>规则名称</th>
                <th>按键</th>
                <th>触发时机</th>
                <th>动作</th>
                <th>参数</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="tr in cfg.mtkmbox.triggers" :key="tr.id">
                <td>
                  <input
                    type="checkbox"
                    v-model="tr.enabled"
                    :disabled="!supportedActions.has(tr.action)"
                    @change="emit('save-cfg')"
                  />
                </td>
                <td>{{ tr.name }}</td>
                <td>{{ buttonLabels[tr.button] || tr.button }}</td>
                <td>{{ tr.edge === 'while_held' ? '按住' : tr.edge === 'on_press' ? '按下' : '松开' }}</td>
                <td>
                  {{ isCircleRule(tr) ? '旧版网页预览' : actionLabels[tr.action] ?? tr.action }}
                  <span v-if="!supportedActions.has(tr.action)" class="chip warn" style="margin-left: 4px; padding: 1px 6px; font-size: 10px">
                    已禁用
                  </span>
                </td>
                <td>{{ isCircleRule(tr) || tr.action === 'circle_test' ? '320 × 320' : tr.target || '--' }}</td>
                <td>
                  <button v-if="isCircleRule(tr)" class="btn" :disabled="!serialTestReady" @click="switchToSerial(tr)">改为串口转圈</button>
                  <button class="btn danger" style="padding: 3px 8px; font-size: 11px" @click="removeTrigger(tr.id)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div style="display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 8px; align-items: end">
          <div class="field" style="padding: 8px">
            <label><span>名称</span></label>
            <input type="text" v-model="newName" placeholder="如：侧键切预设" />
          </div>
          <div class="field" style="padding: 8px">
            <label><span>按键</span></label>
            <select v-model="newBtn">
              <option value="left">左键</option>
              <option value="right">右键</option>
              <option value="middle">中键</option>
              <option value="side1">侧键 1</option>
              <option value="side2">侧键 2</option>
            </select>
          </div>
          <div class="field" style="padding: 8px">
            <label><span>触发时机</span></label>
            <select v-if="circleMode" disabled><option>按住</option></select>
            <select v-else v-model="newEdge">
              <option value="on_press">按下</option>
              <option value="on_release">释放</option>
              <option value="while_held">按住</option>
            </select>
          </div>
          <div class="field" style="padding: 8px">
            <label><span>板端动作</span></label>
            <select v-model="newAction">
              <option
                v-for="(label, act) in actionLabels"
                :key="act"
                :value="act"
                :disabled="!supportedActions.has(act as TriggerAction)"
              >
                {{ label }}
              </option>
            </select>
          </div>
          <div v-if="!circleMode" class="field" style="padding: 8px">
            <label><span>目标参数（可选）</span></label>
            <input type="text" v-model="newTarget" placeholder="预设名 / URL" />
          </div>
          <button class="btn primary" style="height: 36px" :disabled="circleMode && !serialTestReady" @click="addTrigger">
            添加规则
          </button>
          <span v-if="circleMode" style="font-size: 12px; color: var(--text-muted); align-self: center">
            按住时移动真实指针，松开即停，单次上限 30 秒。相对位移半径 160，实际像素取决于系统指针设置。
          </span>
        </div>
      </div>
    </div>

    <!-- HDMI IN 分页 -->
    <div v-else-if="subTab === 'hdmi'" style="display: flex; flex-direction: column; gap: 14px">
      <div class="stats-grid">
        <div class="stat-box">
          <div class="stat-label">采集状态</div>
          <div class="stat-val">{{ hardware?.hdmi.state ?? '未读取' }}</div>
          <div class="stat-sub">电脑接 HDMI IN，实验性环出可接一台显示器</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">节点发现方式</div>
          <div class="stat-val" style="font-size: 13px">{{ hardware?.hdmi.node ?? '按能力发现' }}</div>
          <div class="stat-sub">不固定假设 /dev/video0</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">当前输入时序</div>
          <div class="stat-val">{{ hardware?.hdmi.timing ?? '待上板读取' }}</div>
          <div class="stat-sub">首测目标：1920×1080 @ 60 / 59.94 Hz</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">EDID 采集门控与原厂备份</div>
          <div class="stat-val" style="font-size: 13px">
            {{
              edidStatus?.capture_allowed && liveReadbackVerified
                ? '本次已核验并放行采集'
                : binding.label || (edidStatus?.edid_gate_state === 'corrupt_binding'
                  ? '已确认绑定损坏（采集已阻断）'
                  : edidStatus?.edid_gate_state === 'legacy_migration_required'
                    ? '旧版绑定需人工核对（采集已阻断）'
                    : edidStatus?.edid_gate_state === 'restored_waiting_manual_rebind'
                      ? '已恢复原厂（暂停自动重绑）'
                      : edidStatus?.edid_gate_state === 'write_failed'
                        ? '写入或回读失败（采集已暂停）'
                        : edidStatus?.vision_online === false
                          ? '视觉服务离线，待核验'
                          : binding.bound ? '已确认绑定，等待本次回读核验' : '等待首次真实显示器 1:1 绑定')
            }}
          </div>
          <div class="stat-sub">
            原厂备份：
            <template v-if="edidStatus?.factory_backup_valid === false">
              无效/损坏（{{ edidStatus.factory_backup_error || '已禁止覆盖或恢复' }}）
            </template>
            <template v-else-if="edidStatus?.factory_backup?.sha256">
              有效 ({{ edidStatus.factory_backup.byte_length }}B / {{ edidStatus.factory_backup.sha256.slice(0, 10) }})
            </template>
            <template v-else-if="edidStatus?.has_default_backup">已保留</template>
            <template v-else>首次写入前校验并备份</template>
          </div>
        </div>
      </div>

      <HdmiLoopout
        :enabled="cfg.vision.hdmi_loopout === true"
        :saving="saving"
        :status="status"
        :verified="Boolean(liveReadbackVerified && edidStatus?.capture_allowed && !edidStatus.simulated && !edidBusy)"
        @change="emit('set-hdmi-loopout', $event)"
      />

      <HdmiSignalGuide
        :status="status"
        :timings="liveReadbackVerified && !edidStatus?.simulated ? edidStatus?.active_binding?.report?.cloned?.timings : undefined"
      />

      <!-- HDMI OUT 采集显示器 EDID -> 1:1 逐字节一致复刻到 HDMI IN（E07/E08/T02/T05 五态独立诚实核对） -->
      <div class="card" style="box-shadow: none; background: var(--card-2)">
        <div class="card-head">
          <div>
            <h3 class="card-title">显示器信息（EDID）</h3>
          </div>
          <div class="chips">
            <span
              class="chip"
              :class="
                edidStatus?.capture_allowed && liveReadbackVerified
                  ? 'ok'
                  : edidStatus?.edid_gate_state === 'write_failed' || edidStatus?.edid_gate_state === 'corrupt_binding'
                    ? 'danger'
                    : 'warn'
              "
            >
              {{
                edidStatus?.capture_allowed && liveReadbackVerified
                  ? '本次驱动回读通过 · 已放行采集'
                  : binding.label || (edidStatus?.edid_gate_state === 'corrupt_binding'
                    ? '绑定文件损坏 · 禁止自动换绑'
                    : edidStatus?.edid_gate_state === 'legacy_migration_required'
                      ? '旧版记录需人工核对'
                      : edidStatus?.edid_gate_state === 'restored_waiting_manual_rebind'
                        ? '已恢复默认 · 等待手动重绑'
                        : edidStatus?.edid_gate_state === 'write_failed'
                          ? '写入/回读异常 · 采集已暂停'
                          : edidStatus?.vision_online === false
                            ? '视觉离线 · 待核验'
                            : binding.bound ? '已绑定 · 待核验' : '待真实显示器 1:1 首绑')
              }}
            </span>
            <span v-if="liveReadbackVerified && edidStatus?.active_binding?.byte_exact_match" class="chip ok">
              驱动实测回读 1:1 一致
            </span>
            <span v-else-if="edidStatus?.active_binding?.deviated_from_exact || edidStatus?.candidate?.deviated_from_exact" class="chip warn">
              已偏离 1:1（非真实首绑资格）
            </span>
            <span class="chip" :class="cfg.system.edid_write_enabled ? 'warn' : 'ok'">
              {{ cfg.system.edid_write_enabled ? '手动覆写已开启' : '手动覆写护栏已锁定' }}
            </span>
          </div>
        </div>

        <p v-if="binding.bound" class="hint" :style="{ color: binding.overLimit ? 'var(--warn)' : 'var(--text-muted)' }" role="status">
          {{ binding.guidance }}
        </p>
        <p v-else style="margin: 0 0 10px; font-size: 12px; color: var(--text-muted)">
          <strong>首次接线：</strong>① 先保持 <strong>HDMI IN</strong> 暂不接源电脑；② 将真实显示器插入香橙派 <strong>HDMI OUT</strong> 并点击下方首绑按钮，待 <strong>驱动实际回读校验通过</strong> 且采集放行后；③ 环出时保留显示器接线，复制显示时将主屏接回电脑。再将源电脑接入 <strong>HDMI IN</strong>，在电脑侧独立核对完整 EDID。
        </p>

        <div
          v-if="edidStatus?.tools && (edidStatus.tools.v4l2_ctl_present === false || edidStatus.tools.python3_present === false)"
          style="margin-bottom: 10px; padding: 8px 10px; border-radius: 8px; font-size: 12px; color: var(--danger); background: rgba(239, 68, 68, 0.12)"
        >
          缺少必需系统工具（python3={{ edidStatus.tools.python3_present !== false ? '就绪' : '缺失' }}，v4l2-ctl={{ edidStatus.tools.v4l2_ctl_present !== false ? '就绪' : '缺失' }}），请在板端安装 <code>v4l-utils</code> 与 <code>python3</code> 后重试。
        </div>

        <div
          v-if="edidSubprocessStuck"
          style="margin-bottom: 10px; padding: 8px 10px; border-radius: 8px; font-size: 12px; color: var(--danger); background: rgba(239, 68, 68, 0.14); word-break: break-word"
        >
          <strong>设备写入保护已激活：</strong>上一 EDID 硬件命令在强杀后尚未确认退出，系统已维持设备忙并禁止新的 EDID 写入与采集。请等待其退出或重启视觉服务后再核验。
        </div>

        <div
          v-if="!binding.bound && !binding.label && canRecoverViaFactoryRestore && !restoreWarning"
          style="margin-bottom: 10px; padding: 8px 10px; border-radius: 8px; font-size: 12px; color: var(--accent-warm); background: rgba(245, 158, 11, 0.14); word-break: break-word"
        >
          <strong>可恢复路径（原厂备份有效）：</strong>首次绑定失败后系统已保守暂停自动绑定；无需删除绑定文件，请先点击下方「恢复已备份的原厂 EDID」，随后确认显示器已接入 HDMI OUT 再明确执行首次 1:1 绑定。
        </div>

        <div
          v-if="edidStatus?.edid_last_error"
          style="margin-bottom: 10px; padding: 8px 10px; border-radius: 8px; font-size: 12px; color: var(--warn); background: rgba(245, 158, 11, 0.12); word-break: break-word"
        >
          最近 EDID 状态/错误：{{ edidStatus.edid_last_error }}
        </div>

        <div class="stats-grid" style="margin-bottom: 12px">
          <div class="stat-box">
            <div class="stat-label">HDMI OUT · 显示器原始 EDID</div>
            <div class="stat-val">
              {{ selectedEdid.source ? `${selectedEdid.source.edid_bytes} B（${selectedEdid.source.edid_bytes / 128} 块）` : '待确认' }}
            </div>
            <div class="stat-sub">{{ selectedEdid.source?.connector }} {{ selectedEdid.source?.monitor_name }}</div>
          </div>
          <div class="stat-box">
            <div class="stat-label">HDMI IN · 驱动写入上限</div>
            <div class="stat-val">{{ driverCapacity.bytes }} B（{{ driverCapacity.blocks }} 块）</div>
            <div class="stat-sub">
              {{ driverCapacity.reported ? '当前驱动报告' : '驱动未报告容量，按旧版上限保护' }}。仅升级应用无法扩大驱动容量。
            </div>
          </div>
        </div>
        <p v-if="selectedEdid.warning && (!binding.bound || selectedEdid.source || selectedEdid.multiple || edidConnector)" class="hint" style="color: var(--warn)" role="status">{{ selectedEdid.warning }}</p>

        <div v-if="!binding.bound" class="chips" style="margin-bottom: 12px">
          <button
            class="btn primary"
            :disabled="edidBusy || edidStatus?.edid_busy || edidSubprocessStuck || !!selectedEdid.warning"
            @click="emit('provision-edid', edidConnector)"
          >
            {{ edidBusy || edidStatus?.edid_busy ? '视觉服务串行执行中…' : '★ 首次启动一键完成：从所选 HDMI OUT 1:1 采集并写入 HDMI IN' }}
          </button>
        </div>

        <div class="ctrl-grid" style="margin-bottom: 12px">
          <div class="field">
            <label><span>只读候选采集模式（不影响当前已确认绑定）</span></label>
            <select v-model="edidMode">
              <option value="exact">1:1 完整读取（默认 · 保留全部原始字节）</option>
              <option value="safe_clamp">兼容裁剪兜底（已偏离 1:1，不可完成真实首绑）</option>
            </select>
          </div>
          <div class="field" v-if="edidMode === 'safe_clamp'">
            <label><span>兼容裁剪时序规格（仅裁剪模式生效）</span></label>
            <select v-model="edidProfile">
              <option value="1080p60">1080p@60Hz 8-bit（默认最稳 + 720p60）</option>
              <option value="1080p120">1080p@120Hz 8-bit（高刷 + 1080p60/720p60）</option>
            </select>
          </div>
          <div class="field" v-if="edidMode === 'safe_clamp'">
            <label><span>兼容裁剪 EDID 块长度</span></label>
            <select v-model.number="edidBlocks">
              <option :value="2">256 字节（基础块 + 干净 CEA-861）</option>
              <option :value="1">128 字节（仅基础块）</option>
            </select>
          </div>
          <div class="field">
            <label><span>指定 HDMI OUT 连接器（多屏时必选）</span></label>
            <select v-model="edidConnector">
              <option value="">自动选取唯一已连接的 HDMI OUT</option>
              <option v-for="o in edidStatus?.hdmi_outputs ?? []" :key="o.connector" :value="o.connector">
                {{ o.connector }}（{{ o.status === 'connected' ? '已连接' : '未连接' }}{{ o.monitor_name ? ` · ${o.monitor_name}` : '' }}{{ o.status === 'connected' && o.edid_present ? ` · ${o.edid_bytes} B` : '' }}）
              </option>
            </select>
          </div>
          <div class="field">
            <label style="cursor: pointer">
              <span>允许手动覆写 HDMI IN EDID（换屏确认开关）</span>
              <input type="checkbox" v-model="cfg.system.edid_write_enabled" @change="emit('save-cfg')" />
            </label>
            <div style="font-size: 11px; color: var(--text-muted)">默认关闭；首绑完成后再次换屏需开启此开关后点击②写入</div>
          </div>
        </div>

        <p v-if="pinnedWarning" class="hint" style="color: var(--warn)" role="status">本页候选无法写入。{{ pinnedWarning }}</p>
        <div class="chips" style="margin-bottom: 12px">
          <button
            class="btn primary"
            :disabled="edidBusy || edidStatus?.edid_busy || edidSubprocessStuck || !selectedEdid.source"
            @click="emit('capture-edid', edidMode, edidProfile, edidBlocks, edidConnector)"
          >
            {{ edidBusy ? '处理中…' : edidMode === 'exact' ? '① 只读采集候选 EDID（不改重启绑定）' : '① 只读生成兼容裁剪候选（不改重启绑定）' }}
          </button>
          <button
            class="btn"
            :disabled="!canApplyCandidate"
            :title="
              edidSubprocessStuck
                ? '上一 EDID 子进程尚未确认退出，已禁止新写入'
                : !cfg.system.edid_write_enabled
                  ? '需先勾选允许手动覆写开关'
                  : !pinnedCandidate?.candidate_id
                    ? '需先在本页完成只读候选采集（或显式采用外部最新候选）'
                    : pinnedWarning
            "
            @click="onApplyCandidate"
          >
            ② 经视觉服务写入本页确认候选至 HDMI IN 并回读校验
          </button>
          <button
            class="btn danger"
            :disabled="edidBusy || edidStatus?.edid_busy || edidSubprocessStuck || !!restoreWarning"
            :title="restoreWarning"
            @click="emit('restore-edid')"
          >
            恢复已备份的原厂 EDID（含回读并暂停自动重绑）
          </button>
        </div>
        <p v-if="restoreWarning && edidStatus?.factory_backup_valid" class="hint" role="status">{{ restoreWarning }}</p>

        <!-- E07/E08/F02: 严格拆分的五项独立核对卡片，本页钉住候选与全局最新候选分开展示 -->
        <div class="stats-grid">
          <!-- 1. 候选快照（F02: 区分本页确认对象与全局最新候选） -->
          <div class="stat-box">
            <div class="stat-label">① 候选快照（本页确认对象 vs 外部全局最新）</div>
            <div class="stat-val" style="font-size: 13px">
              {{
                pinnedCandidate
                  ? `本页锁定: ${pinnedCandidate.report?.source?.monitor_name || pinnedCandidate.source_origin || '已采集'} (${pinnedCandidate.byte_length ?? '--'} B)`
                  : '本页尚未确认候选（请点击①只读采集）'
              }}
            </div>
            <div class="stat-sub" style="font-family: var(--mono)">
              <template v-if="pinnedCandidate">
                本页候选号 {{ pinnedCandidate.candidate_id || '--' }} · 源: {{ (pinnedCandidate.source_sha256 || '').slice(0, 12) }} · 候: {{ (pinnedCandidate.sha256 || '').slice(0, 12) }}
                <br />
                源 {{ pinnedCandidate.source_byte_length ?? '--' }} B · 模式 {{ pinnedCandidate.clone_mode }} · {{ pinnedCandidate.byte_exact_match ? '候选与源逐字节一致（尚未写入）' : '已偏离 1:1（不可用于首绑）' }}
              </template>
              <template v-else>只读采集仅写不可变候选目录，不影响重启恢复版本</template>
            </div>
            <div
              v-if="externalCandidateChanged && externalCandidate"
              style="margin-top: 8px; padding: 6px 8px; border-radius: 6px; font-size: 11px; background: rgba(245, 158, 11, 0.14); color: var(--warn)"
            >
              <div>
                {{
                  pinnedCandidate
                    ? '提示：检测到外部/其他页面采集了新候选，本页写入按钮仍锁定于上方候选，不会静默替换。'
                    : '检测到磁盘已有其他会话采集的全局最新候选（未自动选中）：'
                }}
              </div>
              <div style="font-family: var(--mono); margin-top: 2px">
                外部最新: {{ externalCandidate.candidate_id }} ({{ externalCandidate.byte_length ?? '--' }} B · SHA {{ (externalCandidate.sha256 || '').slice(0, 12) }})
              </div>
              <button
                class="btn"
                style="margin-top: 6px; padding: 2px 8px; font-size: 11px"
                :disabled="edidBusy"
                @click="emit('adopt-external-candidate')"
              >
                确认切换为该外部候选
              </button>
            </div>
          </div>

          <!-- 2. 已确认磁盘绑定 -->
          <div class="stat-box">
            <div class="stat-label">② 已确认绑定（下次开机重载版本）</div>
            <div class="stat-val" style="font-size: 13px">
              {{
                edidStatus?.active_binding
                  ? `${edidStatus.active_binding.report?.cloned?.monitor_name || edidStatus.active_binding.revision_id} (${edidStatus.active_binding.byte_length} B)`
                  : '尚未确认生效版本'
              }}
            </div>
            <div class="stat-sub" style="font-family: var(--mono)">
              <template v-if="edidStatus?.active_binding">
                版本 {{ edidStatus.active_binding.revision_id }} · SHA {{ edidStatus.active_binding.sha256.slice(0, 14) }}
                <br />
                首绑资格: {{ edidStatus.active_binding.first_boot_bound ? '是 (真实 OUT 1:1)' : '否 (已偏离 1:1)' }} · 来源 {{ edidStatus.active_binding.source_origin || '--' }}
              </template>
              <template v-else>未完成写入与回读原子提交前不会写入此项</template>
            </div>
          </div>

          <!-- 3. 驱动实际回读（T05: 严格仅以在线视觉实时核验为准，离线/写入中/历史落盘绝不点亮绿灯） -->
          <div class="stat-box">
            <div class="stat-label">③ 驱动实际回读（v4l2-ctl --get-edid）</div>
            <div
              class="stat-val"
              style="font-size: 13px"
              :style="{ color: liveReadbackVerified ? 'var(--ok)' : 'var(--warn)' }"
            >
              {{
                liveReadbackVerified
                  ? `已实测回读一致 (${edidStatus?.runtime_readback?.byte_length ?? '--'} B)`
                  : edidStatus?.edid_busy
                    ? '写入中（待回读核验）'
                    : edidStatus?.vision_online === false
                      ? '视觉服务离线，待核验'
                      : edidStatus?.historical_readback?.verified
                        ? '本次启动尚未核验（历史记录仅供参考）'
                        : '未完成实际驱动回读（绝不显示 IN 一致）'
              }}
            </div>
            <div class="stat-sub" style="font-family: var(--mono)">
              <template v-if="liveReadbackVerified && edidStatus?.runtime_readback?.sha256">
                回读 SHA: {{ edidStatus.runtime_readback.sha256.slice(0, 14) }} · 节点 {{ edidStatus.runtime_readback.node || edidStatus.hdmirx_node || '--' }}
              </template>
              <template v-else-if="edidStatus?.vision_online === false">
                视觉守护进程未在线，无法确认驱动当前 EDID 状态（历史落盘不代表当前生效）
              </template>
              <template v-else-if="edidStatus?.historical_readback?.verified && edidStatus.historical_readback.sha256">
                历史落盘记录: {{ edidStatus.historical_readback.sha256.slice(0, 12) }}（仅作归档，待本次开机实测回读）
              </template>
              <template v-else>需经视觉服务实际写入并调用 v4l2-ctl --get-edid 逐字节比对</template>
            </div>
          </div>

          <!-- 4. 本次启动放行门控 -->
          <div class="stat-box">
            <div class="stat-label">④ 本次启动放行与设备串行状态</div>
            <div
              class="stat-val"
              style="font-size: 13px"
              :style="{ color: edidStatus?.capture_allowed ? 'var(--ok)' : 'var(--warn)' }"
            >
              {{
                edidStatus?.capture_allowed
                  ? '本次已核验 · HDMI IN 采集已放行'
                  : `采集受门控阻断 (${edidStatus?.edid_gate_state || 'waiting_hdmi_out_monitor'})`
              }}
            </div>
            <div class="stat-sub">
              磁盘已绑={{ edidStatus?.edid_bound_on_disk ? '是' : '否' }} · 本次已核验={{ edidStatus?.edid_verified_this_boot ? '是' : '否' }} ·
              自动重绑暂停={{ edidStatus?.edid_auto_rebind_paused ? '是' : '否' }}
            </div>
          </div>

          <!-- 5. 源电脑端独立验证（E08 诚实边界） -->
          <div class="stat-box span-2">
            <div class="stat-label">⑤ 源电脑端独立核验（E08 平台与上电时序边界）</div>
            <div class="stat-val" style="font-size: 13px; color: var(--warn)">
              待源电脑端独立核对（驱动内存回读 ≠ 源电脑显卡实读）
            </div>
            <div style="font-size: 12px; color: var(--text-muted); margin-top: 4px">
              • <strong>支持范围：</strong>1:1 模式保留全部原始字节，超过 HDMI IN 当前驱动上限时仅可读取。驱动报告的容量不代表源电脑已成功读取。<br />
              • <strong>冷启动与 HPD 边界：</strong>应用层仅能延后开放业务采集，无法承诺控制开发板上电初始化前的硬件 HPD 或内核内置默认 EDID；若源电脑始终保持接线，冷启动首次枚举需在目标 BSP 实板验收确认。
            </div>
          </div>
        </div>
      </div>
    </div>

    <PersonalCurve v-else />

  </section>
</template>

<style scoped>
.baud-status{display:flex;align-items:center;gap:6px;flex-wrap:wrap;color:var(--text-muted);font-size:12px;margin-top:6px}
</style>

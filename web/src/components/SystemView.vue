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
import { ref } from 'vue'
import SshPanel from './SshPanel.vue'
import type { PageNetworkConfirmState } from '../utils/networkGuard'
import type {
  LogEntry,
  NetworkGuardState,
  OtaState,
  RuntimeConfig,
  SelfCheckReport,
  WifiNetwork,
  WifiStatus,
} from '../types'

const props = defineProps<{
  cfg: RuntimeConfig
  logs: LogEntry[]

  saving: boolean
  authRequired?: boolean
  otaState?: OtaState | null
  otaBusy?: boolean
  wifiStatus?: WifiStatus | null
  wifiNetworks?: WifiNetwork[]
  wifiBusy?: boolean
  netGuard?: NetworkGuardState
  pageNetState?: PageNetworkConfirmState | null
  selfCheck?: SelfCheckReport | null
  selfCheckBusy?: boolean
}>()

const emit = defineEmits<{
  (e: 'save-cfg'): void
  (e: 'import-cfg', jsonText: string): void
  (e: 'rollback-cfg'): void
  (e: 'apply-network'): void
  (e: 'confirm-network', txId?: string): void
  (e: 'adopt-external-net-tx'): void
  (e: 'change-password', oldPw: string, newPw: string): void

  (e: 'refresh-logs'): void
  (e: 'check-ota'): void
  (e: 'apply-ota'): void
  (e: 'rollback-ota', snapshot?: string): void
  (e: 'scan-wifi'): void
  (e: 'connect-wifi', ssid: string, password: string, hidden: boolean): void
  (e: 'forget-wifi', name: string): void
  (e: 'copy-url', text: string): void
  (e: 'run-selfcheck'): void
  (e: 'request-reboot'): void
  (e: 'logout'): void
}>()

const confirmRebootArmed = ref(false)

function triggerReboot() {
  if (!confirmRebootArmed.value) {
    confirmRebootArmed.value = true
    return
  }
  confirmRebootArmed.value = false
  emit('request-reboot')
}

const wifiSsid = ref('')
const wifiPassword = ref('')
const wifiHidden = ref(false)
const showWifiPw = ref(false)

function pickWifiSsid(ssid: string) {
  wifiSsid.value = ssid
}

function submitWifiConnect() {
  if (!wifiSsid.value.trim()) return
  emit('connect-wifi', wifiSsid.value.trim(), wifiPassword.value, wifiHidden.value)
  wifiPassword.value = ''
}

function fmtBytes(n: number | undefined): string {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

const oldPw = ref('')
const newPw = ref('')

function exportConfigJson() {
  const blob = new Blob([JSON.stringify(props.cfg, null, 2)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `mt-box-config-v${props.cfg.config_version}.json`
  a.click()
  URL.revokeObjectURL(url)
}

async function onPickConfigFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  emit('import-cfg', await file.text())
  input.value = ''
}

function submitPasswordChange() {
  emit('change-password', oldPw.value, newPw.value)
  oldPw.value = ''
  newPw.value = ''
}

function exportLogsJson() {
  const blob = new Blob([JSON.stringify(props.logs, null, 2)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = 'mt-box-logs-redacted.json'
  a.click()
  URL.revokeObjectURL(url)
}
const sections = ['网络', '系统', '诊断']
const section = ref(0)
</script>

<template>
  <div class="tabs" role="group" aria-label="切换内容">
    <button v-for="(label,i) in sections" :key="label" class="tab-btn" :class="{active: section === i}" :aria-pressed="section === i" @click="section=i">{{label}}</button>
  </div>
  <!-- 固定访问地址与 Wi-Fi 无线配网（首次插线配网，后续拔线无线访问） -->
  <section v-show="section === 0" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">访问地址与无线网络</h2>
      </div>
      <div class="chips">
        <span class="chip" :class="wifiStatus?.wifi_connected ? 'ok' : ''">
          {{ wifiStatus?.wifi_connected ? `Wi-Fi 已连：${wifiStatus.wifi_ssid} (${wifiStatus.wifi_signal}%)` : 'Wi-Fi 未连接' }}
        </span>
        <button class="btn" :disabled="wifiBusy" @click="emit('scan-wifi')">
          {{ wifiBusy ? '扫描中…' : '扫描附近 Wi-Fi' }}
        </button>
      </div>
    </div>

    <!-- 固定访问入口展示条 -->
    <div class="device-note" style="margin-bottom: 12px">
      <div style="display: flex; flex-direction: column; gap: 4px">
        <div style="font-size: 12px; color: var(--text-muted)">
          在同一局域网内，用手机或电脑访问此地址。
        </div>
        <div style="display: flex; align-items: center; gap: 10px; flex-wrap: wrap">
          <strong style="font-family: var(--mono); font-size: 18px; color: var(--accent-warm)">
            {{ wifiStatus?.fixed_url || `http://${cfg.network.hostname || 'mtbox'}.local` }}
          </strong>
          <button
            class="btn"
            style="padding: 3px 9px; font-size: 11px"
            @click="emit('copy-url', wifiStatus?.fixed_url || `http://${cfg.network.hostname || 'mtbox'}.local`)"
          >
            复制网址
          </button>
          <span class="chip">有线直连备用：http://{{ wifiStatus?.fallback_wired_ip || '192.168.168.50' }}</span>
        </div>
        <div style="font-size: 11px; color: var(--text-muted)">
          有线口 ({{ wifiStatus?.eth_iface || 'eth0' }})：{{ wifiStatus?.eth_ips?.join(' / ') || '未连接' }}
          <span v-if="wifiStatus?.wifi_ips?.length"> · 无线口 ({{ wifiStatus.wifi_iface }})：{{ wifiStatus.wifi_ips.join(' / ') }}</span>
        </div>
      </div>

    </div>

    <div class="form-grid" style="margin-bottom: 12px">
      <!-- 左：扫描到的附近 Wi-Fi 列表 -->
      <div class="field" style="gap: 8px">
        <label>
          <span>附近 Wi-Fi 列表（点击一键填入）</span>
          <span>{{ wifiNetworks?.length ?? 0 }} 个热点</span>
        </label>
        <div v-if="!wifiNetworks?.length" style="font-size: 12px; color: var(--text-muted); padding: 8px 0">
          选择“扫描附近 Wi-Fi”，也可以手动输入网络名称。
        </div>
        <div v-else style="display: flex; flex-direction: column; gap: 6px; max-height: 190px; overflow-y: auto">
          <button
            v-for="net in wifiNetworks"
            :key="net.ssid"
            type="button"
            class="btn"
            :class="{ primary: wifiSsid === net.ssid }"
            style="justify-content: space-between; width: 100%; font-weight: 500"
            @click="pickWifiSsid(net.ssid)"
          >
            <span>
              <strong>{{ net.ssid }}</strong>
              <span v-if="net.connected" style="margin-left: 6px; font-size: 11px">[当前已连]</span>
            </span>
            <span style="font-family: var(--mono); font-size: 11px; opacity: 0.9">
              {{ net.band }} · {{ net.signal }}% · {{ net.security }}
            </span>
          </button>
        </div>
      </div>

      <!-- 右：Wi-Fi 连接表单与已保存配置 -->
      <div class="field" style="gap: 8px">
        <label><span>连接家中 Wi-Fi（连接成功后自动记住，下次开机免网线直连）</span></label>
        <form @submit.prevent="submitWifiConnect" style="display: flex; flex-direction: column; gap: 8px">
          <input type="text" v-model="wifiSsid" placeholder="输入或从左侧选择 Wi-Fi 名称 (SSID)" required maxlength="64" />
          <div style="display: flex; gap: 6px">
            <input
              :type="showWifiPw ? 'text' : 'password'"
              v-model="wifiPassword"
              placeholder="Wi-Fi 密码（开放网络留空）"
              autocomplete="off"
              style="flex: 1"
            />
            <button type="button" class="btn" @click="showWifiPw = !showWifiPw">
              {{ showWifiPw ? '隐藏' : '显示' }}
            </button>
          </div>
          <div style="display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap">
            <label style="display: inline-flex; align-items: center; gap: 5px; cursor: pointer; font-size: 12px">
              <input type="checkbox" v-model="wifiHidden" />
              隐藏网络 (Hidden SSID)
            </label>
            <button type="submit" class="btn primary" :disabled="wifiBusy || !wifiSsid.trim()">
              {{ wifiBusy ? '连接中…' : '连接并记住 Wi-Fi' }}
            </button>
          </div>
        </form>

        <div v-if="wifiStatus?.saved_profiles?.length" style="margin-top: 4px; border-top: 1px solid var(--border); padding-top: 8px">
          <div style="font-size: 11px; color: var(--text-muted); margin-bottom: 6px">已记住的 Wi-Fi（开机自动重连）：</div>
          <div style="display: flex; gap: 6px; flex-wrap: wrap">
            <span v-for="p in wifiStatus.saved_profiles" :key="p.name" class="chip" style="padding-right: 4px">
              {{ p.name }}
              <button
                type="button"
                class="btn danger"
                style="padding: 1px 6px; font-size: 10px; margin-left: 4px"
                :disabled="wifiBusy"
                @click="emit('forget-wifi', p.name)"
              >
                忘记
              </button>
            </span>
          </div>
        </div>
      </div>
    </div>

    <div style="font-size: 11px; color: var(--text-muted)">
      硬件提示：{{ wifiStatus?.hardware_note || '香橙派 5 Plus 主板默认无板载 Wi-Fi 芯片，需加装 M.2 E-Key Wi-Fi 模块（如 AP6275P / AX210）或 Linux 免驱 USB Wi-Fi 网卡。Wi-Fi 密码绝不写入运行日志。' }}
    </div>
  </section>

    <section v-show="section === 0" class="card">
      <div class="card-head">
        <div>
          <h2 class="card-title">有线网络与主机名</h2>
        </div>
        <div class="chips">
          <button class="btn" :disabled="saving" @click="emit('save-cfg')">仅保存草稿</button>
          <button class="btn primary" @click="emit('apply-network')">试应用（带倒计时）</button>
        </div>
      </div>

      <div v-if="netGuard?.pending" class="stat-box" style="margin-bottom: 10px; border-color: var(--warn); background: var(--warn-bg)">
        <div style="display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap">
          <div style="color: var(--warn); font-size: 12px">
            <div>
              本页待确认事务 <code style="font-family: var(--mono)">{{ pageNetState?.pinnedTxId || netGuard.tx_id || '--' }}</code>：
              {{ pageNetState?.pinnedSummary || netGuard.last_message }}（剩余 {{ netGuard.remaining_sec }}s）
            </div>
            <div v-if="pageNetState?.externalTxChanged" style="margin-top: 4px; color: var(--danger)">
              检测到外部/重启后的新网络事务 <code style="font-family: var(--mono)">{{ netGuard.tx_id }}</code>，当前确认按钮仍锁定于你刚才看到的旧事务，不会误确认新变更。
            </div>
          </div>
          <div class="chips">
            <button
              v-if="pageNetState?.externalTxChanged"
              class="btn"
              @click="emit('adopt-external-net-tx')"
            >
              切换查看新事务
            </button>
            <button
              class="btn primary"
              @click="emit('confirm-network', pageNetState?.pinnedTxId || undefined)"
            >
              确认本页网络生效
            </button>
          </div>
        </div>
      </div>

      <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 10px">
        <div class="field">
          <label><span>网卡接口</span></label>
          <input type="text" v-model="cfg.network.interface" />
        </div>
        <div class="field">
          <label><span>主机名</span></label>
          <input type="text" v-model="cfg.network.hostname" />
        </div>
        <div class="field">
          <label><span>地址模式</span></label>
          <select v-model="cfg.network.mode">
            <option value="dhcp">DHCP 自动获取</option>
            <option value="static">静态 IP 地址</option>
          </select>
        </div>
        <div class="field">
          <label><span>失联回滚等待（秒）</span></label>
          <input type="number" min="30" max="300" v-model.number="cfg.network.rollback_timeout_sec" />
        </div>
        <template v-if="cfg.network.mode === 'static'">
          <div class="field">
            <label><span>静态 IP</span></label>
            <input type="text" v-model="cfg.network.static_ip" placeholder="192.168.1.50" />
          </div>
          <div class="field">
            <label><span>默认网关</span></label>
            <input type="text" v-model="cfg.network.gateway" placeholder="192.168.1.1" />
          </div>
        </template>
      </div>
    </section>

    <section v-show="section === 1" class="card">
      <div class="card-head">
        <div>
          <h2 class="card-title">配置与账户</h2>
        </div>
        <button v-if="authRequired" class="btn danger" @click="emit('logout')">退出登录</button>
        <span v-else class="chip ok">免密直连模式</span>
      </div>
      <div class="stats-grid" style="margin-bottom: 12px">
        <div class="stat-box">
          <div class="stat-label">配置版本</div>
          <div class="stat-val">v{{ cfg.config_version }}</div>
        </div>

      </div>
      <div class="chips" style="margin-bottom: 12px">
        <button class="btn" @click="exportConfigJson">备份导出配置</button>
        <label class="btn" style="cursor: pointer">
          导入恢复配置
          <input type="file" accept=".json,application/json" style="display: none" @change="onPickConfigFile" />
        </label>
        <button class="btn danger" @click="emit('rollback-cfg')">回滚上一版本配置</button>
        <button class="btn" @click="exportLogsJson">导出脱敏日志</button>
        <button class="btn danger" @click="triggerReboot">
          {{ confirmRebootArmed ? '再次点击确认重启盒子' : '重启设备' }}
        </button>
        <button v-if="confirmRebootArmed" class="btn" @click="confirmRebootArmed = false">取消</button>
      </div>

      <form
        v-if="authRequired"
        @submit.prevent="submitPasswordChange"
        style="display: grid; grid-template-columns: repeat(auto-fit, minmax(120px, 1fr)); gap: 8px; align-items: end"
      >
        <div class="field" style="padding: 8px">
          <label><span>当前密码</span></label>
          <input type="password" v-model="oldPw" required minlength="8" />
        </div>
        <div class="field" style="padding: 8px">
          <label><span>新密码（≥8位）</span></label>
          <input type="password" v-model="newPw" required minlength="8" />
        </div>
        <button type="submit" class="btn primary" style="height: 36px">改密</button>
      </form>
      <div v-else style="font-size: 12px; color: var(--text-muted)">
        请仅在可信局域网内管理设备。
      </div>
    </section>

  <!-- 在线增量更新（省流模式） -->
  <SshPanel v-if="section === 1 && authRequired" />

  <section v-show="section === 1" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">软件更新</h2>
      </div>
      <div class="chips">
        <span class="chip">{{ otaState?.current_version ? '当前版本 v' + otaState.current_version : '正在读取版本' }}</span>
        <span class="chip" :class="otaState?.pubkey_enabled ? 'ok' : 'warn'">
          {{ otaState?.pubkey_enabled ? 'Ed25519 公钥验签已启用' : '未配置公钥（建议公网源启用）' }}
        </span>
        <span
          class="chip"
          :class="otaState?.running ? 'warn' : otaState?.status === 'succeeded' ? 'ok' : otaState?.status === 'failed' ? 'danger' : ''"
        >
          {{
            otaState?.running
              ? `更新中 ${otaState.progress}%`
              : otaState?.plan?.has_update
                ? `可升级至 v${otaState.plan.target_version}`
                : otaState?.plan ? '当前已是最新版本' : '尚未检查'
          }}
        </span>
      </div>
    </div>

    <p class="hint">
      点“检查更新”查看版本和下载大小。官方源连接失败时自动切换镜像。安装前请暂停正在进行的任务，保持设备通电，完成后刷新页面。
      更新和回滚只替换应用文件，保留模型、网络和个人设置。
    </p>
    <details class="update-settings" v-if="cfg.ota">
      <summary>高级设置 · 更新来源</summary>
      <div class="form-grid">
      <div class="field">
        <label><span>更新清单地址</span></label>
        <input type="text" v-model="cfg.ota.manifest_url" placeholder="https://mtkmbox-mtbloody.github.io/aiyolo-ota/opi5plus/v2/stable/update-manifest.json" />
      </div>
      <div class="field">
        <label><span>更新源设置</span></label>
        <div style="display: flex; gap: 8px; align-items: center">
          <button class="btn" @click="cfg.ota.manifest_url = 'https://mtkmbox-mtbloody.github.io/aiyolo-ota/opi5plus/v2/' + (cfg.ota.channel === 'beta' ? 'beta' : 'stable') + '/update-manifest.json'">恢复官方源</button>
          <button class="btn" :disabled="saving" @click="emit('save-cfg')">保存更新源</button>
        </div>
      </div>
      </div>
    </details>

    <div style="display: flex; gap: 8px; flex-wrap: wrap; align-items: center; margin-bottom: 12px">
      <button class="btn" :disabled="otaBusy || otaState?.running" @click="emit('check-ota')">
        {{ otaBusy ? '检查中…' : '检查更新' }}
      </button>
      <button
        class="btn primary"
        :disabled="otaBusy || otaState?.running || !otaState?.plan?.has_update"
        @click="emit('apply-ota')"
      >
        {{ otaState?.running ? `正在安装 (${otaState.progress}%)` : '安装更新' }}
      </button>
      <button
        class="btn danger"
        :disabled="otaBusy || otaState?.running || !(otaState?.snapshots?.length)"
        @click="emit('rollback-ota', otaState?.snapshots?.[0]?.snapshot)"
      >
        回滚上一版本{{ otaState?.snapshots?.[0] ? ` (v${otaState.snapshots[0].from_version})` : '' }}
      </button>
      <span style="font-size: 12px; color: var(--text-muted)">{{ otaState?.message }}</span>
    </div>

    <!-- 流量节省明细卡片 -->
    <div v-if="otaState?.plan?.has_update" class="device-note" style="display: block; margin-bottom: 12px">
      <div style="display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 8px">
        <div>
          <strong style="font-size: 14px">
            v{{ otaState.plan.current_version }} → v{{ otaState.plan.target_version }}
          </strong>
          <span v-if="otaState.simulated" class="chip warn" style="margin-left: 8px; font-size: 11px">开发机沙盒真实差分演示</span>
        </div>
        <span class="chip brand">节省 {{ otaState.plan.saved_pct }}% 流量</span>
      </div>

      <div class="ctrl-grid" style="margin-bottom: 8px">
        <div class="stat-box">
          <div class="stat-label">全量压缩包体积</div>
          <div class="stat-val">{{ fmtBytes(otaState.plan.full_package_bytes) }}</div>
          <div class="stat-sub">原始总计 {{ fmtBytes(otaState.plan.raw_total_bytes) }}</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">预计下载</div>
          <div class="stat-val" style="color: var(--accent-warm)">{{ fmtBytes(otaState.plan.incremental_download_bytes) }}</div>
          <div class="stat-sub">已省下 {{ fmtBytes(otaState.plan.saved_bytes) }}</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">文件级 + 块级拆分</div>
          <div class="stat-val" style="font-size: 13px">
            跳过 {{ otaState.plan.unchanged_count }} · 差分 {{ otaState.plan.patch_count }} · 整换 {{ otaState.plan.full_count }}
          </div>
          <div class="stat-sub">未变文件 0 B 跳过</div>
        </div>
        <div class="stat-box">
          <div class="stat-label">受影响需重启服务</div>
          <div class="stat-val" style="font-size: 13px">
            {{ otaState.plan.services_to_restart.length ? otaState.plan.services_to_restart.join(', ') : '零中断（仅前端）' }}
          </div>
          <div class="stat-sub">只重启受影响的服务</div>
        </div>
      </div>

      <div v-if="otaState.plan.release_notes" style="font-size: 12px; color: var(--text-muted)">
        更新说明：{{ otaState.plan.release_notes }}
      </div>
    </div>

    <!-- 进度条与执行日志 -->
    <div v-if="otaState?.running || (otaState?.logs?.length ?? 0) > 0" style="margin-bottom: 6px">
      <div
        v-if="otaState?.running || otaState?.progress"
        style="height: 6px; background: var(--border); border-radius: 999px; overflow: hidden; margin-bottom: 8px"
      >
        <div
          :style="{
            width: `${Math.min(100, Math.max(0, otaState?.progress ?? 0))}%`,
            height: '100%',
            background: otaState?.status === 'failed' ? 'var(--danger)' : 'var(--accent)',
            transition: 'width 0.25s ease',
          }"
        />
      </div>
      <details v-if="otaState?.logs?.length">
        <summary style="font-size: 11px; color: var(--text-muted); cursor: pointer">
          查看增量更新执行日志（{{ otaState.logs.length }} 行）
        </summary>
        <pre
          style="
            margin: 6px 0 0;
            padding: 8px;
            border-radius: 6px;
            background: var(--card-2);
            border: 1px solid var(--border);
            font-size: 11px;
            max-height: 150px;
            overflow: auto;
            white-space: pre-wrap;
          "
        >{{ otaState.logs.join('\n') }}</pre>
      </details>
    </div>

    <div style="font-size: 11px; color: var(--text-muted)">
      省流架构说明：仅发布 2 KB 级 <code>update-manifest.json</code> 与不可变 <code>blobs/*.gz</code> + <code>patches/*.cdelta</code>，可放低配源站或挂对象存储/免费 CDN 零源站带宽压力；更新前自动创建本地备份快照，校验不通过零改动。
    </div>
  </section>

  <!-- 一键板端环境与核心硬件红绿灯自检 -->
  <section v-show="section === 2" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">设备自检</h2>
      </div>
      <div class="chips">
        <span v-if="selfCheck" class="chip" :class="selfCheck.overall === 'ok' ? 'ok' : selfCheck.overall === 'error' ? 'danger' : 'warn'">
          {{ selfCheck.overall === 'ok' ? '全部就绪' : selfCheck.overall === 'error' ? '存在异常项' : '有待核验项' }}
        </span>
        <button class="btn primary" :disabled="selfCheckBusy" @click="emit('run-selfcheck')">
          {{ selfCheckBusy ? '检测中…' : '运行一键自检' }}
        </button>
      </div>
    </div>

    <div v-if="!selfCheck" style="font-size: 12px; color: var(--text-muted)">
      运行自检可检查视频输入、串口、网络、内存和更新签名等状态。
    </div>
    <div v-else class="ctrl-grid">
      <div v-for="item in selfCheck.items" :key="item.id" class="stat-box">
        <div style="display: flex; justify-content: space-between; align-items: center; gap: 6px; margin-bottom: 4px">
          <strong style="font-size: 12px">{{ item.label }}</strong>
          <span class="chip" :class="item.status === 'ok' ? 'ok' : item.status === 'error' ? 'danger' : 'warn'" style="padding: 1px 6px; font-size: 10px">
            {{ item.status === 'ok' ? '正常' : item.status === 'error' ? '异常' : '注意' }}
          </span>
        </div>
        <div style="font-size: 11px; color: var(--text-muted)">{{ item.detail }}</div>
      </div>
    </div>
  </section>

  <section v-show="section === 2" class="card">
    <div class="card-head">
      <div>
        <h2 class="card-title">运行日志</h2>
      </div>
      <button class="btn" @click="emit('refresh-logs')">刷新日志</button>
    </div>
    <div class="table-wrap" style="max-height: 280px; overflow-y: auto">
      <table>
        <thead>
          <tr>
            <th>时间 (UTC)</th>
            <th>级别</th>
            <th>模块</th>
            <th>内容</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="logs.length === 0">
            <td colspan="4" style="color: var(--text-muted)">暂无日志</td>
          </tr>
          <tr v-for="(entry, idx) in [...logs].reverse()" :key="idx">
            <td style="white-space: nowrap">{{ entry.timestamp }}</td>
            <td>{{ entry.level }}</td>
            <td>{{ entry.source }}</td>
            <td>{{ entry.message }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

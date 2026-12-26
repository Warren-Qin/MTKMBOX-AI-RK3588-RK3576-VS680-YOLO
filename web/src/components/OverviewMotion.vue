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
import { computed, onMounted, ref } from 'vue'
import type { DetectionFrame } from '../types'
import { applyMotion, buttons, editRule, request, type Rule, type State } from '../utils/automation'
import MotionSettings from './MotionSettings.vue'

defineProps<{ frame: DetectionFrame | null }>()
defineEmits<{ manage: [] }>()

const snapshot = ref<Pick<State, 'rules' | 'revision'>>()
const choices = computed(() => snapshot.value?.rules.filter(r => r.action === 'follow_target') ?? [])
const selected = ref<Rule>()
const draft = ref<Rule>()
const busy = ref(false)
const error = ref('')
const saved = ref(false)
const dirty = computed(() => !!selected.value && !!draft.value &&
  JSON.stringify(editRule(selected.value)) !== JSON.stringify(draft.value))

function select(name?: string) {
  selected.value = choices.value.find(r => r.name === name) ??
    choices.value.find(r => r.enabled) ?? choices.value[0]
  draft.value = selected.value && editRule(selected.value)
  saved.value = false
}

async function load(name?: string) {
  busy.value = true
  error.value = ''
  try {
    const { revision, rules }: State = await request()
    snapshot.value = { revision, rules }
    select(name)
  } catch {
    error.value = '无法读取跟踪规则，请重新加载。'
  } finally {
    busy.value = false
  }
}
onMounted(() => load())

async function save() {
  if (busy.value || !dirty.value || !snapshot.value || !draft.value || !selected.value) return
  const { revision, rules } = snapshot.value
  const name = selected.value.name
  const updated = applyMotion(selected.value, draft.value)
  busy.value = true
  error.value = ''
  saved.value = false
  try {
    // The revision counter restarts with the service. Check the actual rules too.
    const current: State = await request()
    if (current.revision !== revision || JSON.stringify(current.rules) !== JSON.stringify(rules)) {
      throw Error('规则已在其他地方更改。请重新加载后再调整。')
    }
    await request({ op: 'save', revision, rules: rules.map(r => r.name === name ? updated : r) })
    await load(name)
    saved.value = !error.value && selected.value?.name === name
  } catch (e) {
    error.value = e instanceof TypeError || (e as Error).name === 'TimeoutError'
      ? '未收到确认，请重新加载核对保存结果。'
      : (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card tuning" :aria-busy="busy">
    <div class="card-head">
      <h2 class="card-title">鼠标移动</h2>
      <button class="text-btn" :disabled="busy || dirty" @click="$emit('manage')">管理自动化规则 ›</button>
    </div>
    <form v-if="draft && selected" @submit.prevent="save">
      <fieldset :disabled="busy">
        <label class="selector">跟踪规则
          <select :value="selected.name" :disabled="dirty" @change="select(($event.target as HTMLSelectElement).value)">
            <option v-for="r in choices" :key="r.name" :value="r.name">{{r.name}} · {{buttons[r.button]}} · {{r.enabled ? '已启用' : '未启用'}}</option>
          </select>
        </label>
        <MotionSettings :key="selected.name" :draft="draft" :frame="frame" compact />
        <div class="chips actions">
          <button class="btn primary" type="submit" :disabled="!dirty">保存调整</button>
          <button class="btn" type="button" :disabled="!dirty" @click="select(selected.name)">撤销修改</button>
          <small v-if="dirty">仅修改当前规则，保存或撤销后可切换。</small>
          <small v-else-if="saved" role="status">{{selected.enabled ? '已保存，请松开按键再按下。' : '已保存，规则仍未启用。'}}</small>
        </div>
      </fieldset>
    </form>
    <p v-else-if="busy" role="status">正在读取跟踪规则…</p>
    <p v-else-if="!error">请先在自动化中添加「跟踪目标」规则，即可在这里调节倍率和近中心减速。</p>
    <p v-if="error" role="alert">{{error}} <button class="text-btn" :disabled="busy" @click="load(selected?.name)">{{dirty ? '放弃修改并重新加载' : '重新加载'}}</button></p>
  </section>
</template>

<style scoped>
.tuning,fieldset{min-width:0}
fieldset{padding:0;border:0;margin:0}
.selector{display:flex;align-items:center;gap:12px;flex-wrap:wrap;font-size:14px}
select{max-width:100%;min-width:0;padding:9px 12px;border-radius:10px;border:1px solid var(--border);background:var(--bg-elev);color:var(--text);font:inherit}
.actions{margin-top:12px}
small,p,.selector{color:var(--text-muted)}
p{font-size:14px;line-height:1.6}
[role=alert]{color:var(--warn)}
</style>

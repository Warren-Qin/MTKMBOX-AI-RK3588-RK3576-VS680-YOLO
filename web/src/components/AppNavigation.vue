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
import { computed, ref } from 'vue'
import { navigation as items } from '../utils/guide'
import type { NavTab, StatusPayload } from '../types'
import BrandMark from './BrandMark.vue'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ tab: NavTab; status: StatusPayload | null; dark: boolean }>()
type Section = 'mtkmbox' | 'hdmi' | 'curve'
const emit = defineEmits<{ navigate: [id:NavTab, section?:Section]; theme:[] }>()
const recommendation = '推荐配合 Mt血手真透传盒子'
const page = computed(() => items.find(item => item.id === props.tab)!)
const sheet = ref<HTMLDialogElement>()
const guide = ref(false)
const checks = computed(() => [
  { name: 'HDMI 输入信号', id: 'hardware', section: 'hdmi', ready: props.status?.vision.signal_locked },
  { name: '检测模型', id: 'models', section: undefined, ready: !!props.status?.vision.active_model_id },
  { name: '透传盒子握手', id: 'hardware', section: 'mtkmbox', ready: props.status?.mtkmbox?.handshake_ok },
] as const)
function go(id: NavTab, section?: Section) {
  sheet.value?.close()
  emit('navigate', id, section)
}
function show(help: boolean) {
  guide.value = help
  if (!sheet.value?.open) sheet.value?.showModal()
  sheet.value?.scrollTo(0, 0)
}
</script>

<template>
  <aside class="sidebar">
    <div class="nav-brand">
      <BrandMark />
      <a class="origin-credit" href="https://www.mtkmbox.com" target="_blank" rel="noopener noreferrer">© MT血手哥 · www.mtkmbox.com</a>
      <small>{{ recommendation }}</small>
    </div>
    <nav aria-label="主要功能">
      <template v-for="(item, i) in items" :key="item.id">
        <div v-if="i === 0 || i === 4" class="group-label">{{ i ? '管理' : '常用' }}</div>
        <button class="nav-row" :aria-current="tab === item.id ? 'page' : undefined" @click="go(item.id)">
          <span class="tile" :class="item.id"><UiIcon :name="item.id" /></span>{{ item.title }}
        </button>
      </template>
    </nav>
    <a class="official" href="./three-license.txt" target="_blank" rel="noopener noreferrer">开源许可与署名 ↗</a>
  </aside>
  <nav class="dock" aria-label="底部导航">
    <button v-for="item in items.slice(0,4)" :key="item.id" :aria-current="tab === item.id ? 'page' : undefined" @click="go(item.id)">
      <UiIcon :name="item.id" />{{ item.title }}
    </button>
    <button :class="{ selected: items.indexOf(page) >= 4 }" aria-haspopup="dialog" @click="show(false)"><UiIcon name="more" />更多</button>
  </nav>
  <dialog ref="sheet" class="help-sheet" aria-labelledby="sheet-heading" @click.self="sheet?.close()">
    <div>
      <header>
        <h2 id="sheet-heading">{{ guide ? page.title + '使用指南' : '更多功能' }}</h2>
        <button class="circle-btn" aria-label="关闭" autofocus @click="sheet?.close()"><UiIcon name="close" /></button>
      </header>
      <template v-if="guide">
        <ol><li v-for="line in page.tips" :key="line">{{ line }}</li></ol>
        <template v-if="tab === 'overview'">
          <h3>连接检查</h3>
          <button v-for="step in checks" :key="step.name" class="nav-row" @click="go(step.id, step.section)">
            <UiIcon v-if="step.ready" class="ready" name="check" /><UiIcon v-else :name="step.id" />
            {{step.name}}<small>{{ step.ready ? '已就绪' : '去检查' }}</small><UiIcon name="next"/>
          </button>
        </template>
        <button v-else class="nav-row" @click="go('overview')"><UiIcon name="overview"/>返回总览<UiIcon name="next"/></button>
      </template>
      <template v-else>
        <button v-for="item in items.slice(4)" :key="item.id" class="nav-row" :aria-current="tab === item.id ? 'page' : undefined" @click="go(item.id)">
          <span class="tile" :class="item.id"><UiIcon :name="item.id" /></span>{{ item.title }}<UiIcon name="next" />
        </button>
        <button class="nav-row" @click="show(true)"><span class="tile"><UiIcon name="guide"/></span>使用指南<UiIcon name="next"/></button>
      </template>
      <p class="usage-note">本系统是开放式边缘算力盒子系统。请勿用于任何违法违规行为或破坏性场景。请确保个人使用合法合规。</p>
      <footer><BrandMark /><a class="origin-credit" href="https://www.mtkmbox.com" target="_blank" rel="noopener noreferrer">© MT血手哥 · www.mtkmbox.com</a><a href="./three-license.txt" target="_blank" rel="noopener noreferrer">开源许可</a></footer>
    </div>
  </dialog>
  <header class="topbar">
    <div class="nav-brand">
      <BrandMark />
      <a class="origin-credit" href="https://www.mtkmbox.com" target="_blank" rel="noopener noreferrer">© MT血手哥 · www.mtkmbox.com</a>
      <small>{{ recommendation }}</small>
    </div>
    <div class="heading">
      <h1>{{ page.title }}</h1>
      <p>{{ page.sub }}</p>
    </div>
    <div class="actions">
      <slot />
      <button class="circle-btn" :aria-label="dark ? '切换为浅色' : '切换为深色'" @click="emit('theme')"><UiIcon name="theme" /></button>
      <button class="guide-btn" aria-haspopup="dialog" @click="show(true)"><UiIcon name="guide" />使用指南</button>
    </div>
  </header>
</template>

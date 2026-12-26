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
import { DEFAULT_MOVE_SCALE } from '../utils/moveScale'
const props = defineProps<{ width: number; height: number }>()
const x = defineModel<number>('scaleX')
const y = defineModel<number>('scaleY')
</script>

<template>
 <section class="scale">
  <div class="row">
   <strong>手动调节移动倍率</strong>
   <span class="chip">{{props.width && props.height ? 'HDMI ' + props.width + ' × ' + props.height : '等待 HDMI 画面'}}</span>
   <button class="btn" type="button" @click="x=DEFAULT_MOVE_SCALE;y=DEFAULT_MOVE_SCALE">恢复默认（{{ DEFAULT_MOVE_SCALE }} 倍）</button>
   <button class="btn" type="button" @click="x=1;y=1">设为 1:1</button>
  </div>
  <div class="fields">
   <label>水平 X 倍率<input v-model.number="x" type="number" min="0.01" max="4" step="0.001" required></label>
   <label>垂直 Y 倍率<input v-model.number="y" type="number" min="0.01" max="4" step="0.001" required></label>
  </div>
  <p>移动过头就调小，距离不够就调大。每轴可设 0.01 至 4 倍，新建规则默认 {{ DEFAULT_MOVE_SCALE }} 倍。保存后松开并重新按住对应按键。</p>
 </section>
</template>
<style scoped>
.scale{padding:14px;border:1px solid var(--border);border-radius:12px;background:var(--card-2);margin:12px 0}
.row{display:flex;align-items:center;flex-wrap:wrap;gap:10px;font-size:14px}
.row button:first-of-type{margin-left:auto}
.fields{display:grid;gap:12px;grid-template-columns:repeat(auto-fit,minmax(min(170px,100%),1fr));margin:12px 0}
label,p{font-size:13px;line-height:1.65;color:var(--text-muted)}
label{display:grid;gap:5px;min-width:0}
input{box-sizing:border-box;width:100%;min-width:0;background:var(--bg-elev);border:1px solid var(--border);color:var(--text);padding:10px;border-radius:8px;font:inherit}
</style>

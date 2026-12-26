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
const paths = {
  overview: 'M3 10 12 2l9 8v10a1 1 0 0 1-1 1h-5v-8H9v8H4a1 1 0 0 1-1-1z',
  detection: 'M3 9V5q0-2 2-2h4m6 0h4q2 0 2 2v4m0 6v4q0 2-2 2h-4m-6 0H5q-2 0-2-2v-4M7.5 12a4.5 4.5 0 1 0 9 0 4.5 4.5 0 1 0-9 0',
  models: 'M12 2 2 7l10 5 10-5zM2 12l10 5 10-5M2 17l10 5 10-5',
  hardware: 'M5 9a7 7 0 0 1 14 0v6a7 7 0 0 1-14 0zM12 6v4',
  automation: 'M14 2 4 14h7l-1 8 10-13h-7z',
  plugins: 'M4 4h5a3 3 0 0 1 6 0h5v5a3 3 0 0 0 0 6v5h-5a3 3 0 0 0-6 0H4v-5a3 3 0 0 1 0-6z',
  system: 'M3 7h3m6 0h9M3 17h9m6 0h3M6 7a3 3 0 1 0 6 0 3 3 0 1 0-6 0m6 10a3 3 0 1 0 6 0 3 3 0 1 0-6 0',
  feedback: 'M9 19H7l-4 3 1-6Q2 14 2 11a10 8 0 1 1 10 8zM8 9h8m-8 4h5',
  guide: 'M12 6Q8 3 2 5v14q6-2 10 1 4-3 10-1V5q-6-2-10 1v14',
  theme: 'M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20M12 5v14a7 7 0 0 0 0-14',
  more: 'M4 12h.1m7.9 0h.1m7.9 0h.1',
  next: 'M9 5l7 7-7 7',
  close: 'M6 6l12 12M6 18 18 6',
  check: 'M4 12l5 5L20 6',
  video: 'M3 5h13v14H3zM16 10l5-3v10l-5-3',
  pulse: 'M2 12h5l3-9 4 18 3-9h5',
}
defineProps<{ name: keyof typeof paths }>()
</script>

<template>
  <svg class="ui-icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    :stroke-width="name === 'more' ? 4 : 1.85" stroke-linecap="round" stroke-linejoin="round">
    <path :d="paths[name]" />
  </svg>
</template>

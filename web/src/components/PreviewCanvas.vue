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
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { DetectionFrame, RoiConfig } from '../types'

const props = defineProps<{
  frame: DetectionFrame | null
  roi: RoiConfig
  interactive?: boolean
  previewEnabled: boolean
  signalLocked: boolean
  showMjpegStream?: boolean
}>()

const emit = defineEmits<{
  (e: 'update-roi', roi: RoiConfig): void
}>()

const canvasRef = ref<HTMLCanvasElement | null>(null)
const dragging = ref(false)
const startPt = ref<{ x: number; y: number } | null>(null)
const draftRect = ref<{ x: number; y: number; w: number; h: number } | null>(null)
const mjpegFailed = ref(false)
const mjpegRetryKey = ref(0)
let retryTimer: number | null = null

const mjpegSrc = computed(() =>
  mjpegRetryKey.value > 0 ? `/api/v1/preview.mjpg?retry=${mjpegRetryKey.value}` : '/api/v1/preview.mjpg',
)

function clearRetryTimer() {
  if (retryTimer !== null) {
    window.clearTimeout(retryTimer)
    retryTimer = null
  }
}

function onMjpegError() {
  mjpegFailed.value = true
  clearRetryTimer()
  // R03: MJPEG 瞬断或服务重启后自动延时重连，不再永久卡在失败态
  if (props.showMjpegStream && props.previewEnabled && props.signalLocked) {
    retryTimer = window.setTimeout(() => {
      retryTimer = null
      if (props.showMjpegStream && props.previewEnabled && props.signalLocked) {
        mjpegRetryKey.value += 1
        mjpegFailed.value = false
      }
    }, 2500)
  }
}

function draw() {
  const canvas = canvasRef.value
  if (!canvas) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  const w = 960
  const h = 540
  if (canvas.width !== w) canvas.width = w
  if (canvas.height !== h) canvas.height = h

  const showingImg = Boolean(props.showMjpegStream && props.previewEnabled && props.signalLocked && !mjpegFailed.value)
  ctx.clearRect(0, 0, w, h)

  // R03: 当实时 MJPEG 视频流（服务端已在同一绑定帧内绘制好 ROI 与检测框）正在显示时，
  // 禁用独立 SSE 检测框二次叠加，杜绝运动画面双框/错帧；仅在用户拖拽编辑 ROI 时绘制草稿编辑框。
  if (showingImg) {
    if (props.interactive && draftRect.value) {
      ctx.strokeStyle = '#ff602b'
      ctx.lineWidth = 2
      ctx.setLineDash([8, 6])
      ctx.strokeRect(
        draftRect.value.x * w,
        draftRect.value.y * h,
        draftRect.value.w * w,
        draftRect.value.h * h,
      )
      ctx.setLineDash([])
    }
    return
  }

  ctx.fillStyle = '#0b0c0f'
  ctx.fillRect(0, 0, w, h)
  ctx.strokeStyle = 'rgba(165, 167, 173, 0.10)'
  ctx.lineWidth = 1
  for (let gx = 0; gx < w; gx += 60) {
    ctx.beginPath()
    ctx.moveTo(gx, 0)
    ctx.lineTo(gx, h)
    ctx.stroke()
  }
  for (let gy = 0; gy < h; gy += 60) {
    ctx.beginPath()
    ctx.moveTo(0, gy)
    ctx.lineTo(w, gy)
    ctx.stroke()
  }

  if (!props.previewEnabled) {
    ctx.fillStyle = '#8ea39a'
    ctx.font = '600 18px sans-serif'
    ctx.textAlign = 'center'
    ctx.fillText('预览编码已独立关闭（采集与推理可继续运行）', w / 2, h / 2)
    return
  }

  if (!props.signalLocked) {
    ctx.fillStyle = '#f0b44c'
    ctx.font = '600 18px sans-serif'
    ctx.textAlign = 'center'
    ctx.fillText('HDMI 未锁定信号 — 旧帧与旧检测框已清空', w / 2, h / 2)
    return
  }

  // Draw active ROI (supports full / rect / center_px fixed-pixel crop)
  const srcW = props.frame?.source_width || 1920
  const srcH = props.frame?.source_height || 1080
  let activeRoi: { x: number; y: number; width: number; height: number }
  if (draftRect.value) {
    activeRoi = { x: draftRect.value.x * w, y: draftRect.value.y * h, width: draftRect.value.w * w, height: draftRect.value.h * h }
  } else if (props.roi.mode === 'full') {
    activeRoi = { x: 0, y: 0, width: w, height: h }
  } else if (props.roi.mode === 'center_px') {
    const rw = Math.max(1, Math.min(srcW, props.roi.pixel_width || 320))
    const rh = Math.max(1, Math.min(srcH, props.roi.pixel_height || 320))
    const rx = Math.floor((srcW - rw) / 2)
    const ry = Math.floor((srcH - rh) / 2)
    activeRoi = { x: (rx / srcW) * w, y: (ry / srcH) * h, width: (rw / srcW) * w, height: (rh / srcH) * h }
  } else {
    activeRoi = { x: props.roi.x * w, y: props.roi.y * h, width: props.roi.width * w, height: props.roi.height * h }
  }

  ctx.strokeStyle = props.roi.mode === 'center_px' && !draftRect.value ? '#22d3ee' : '#ff602b'
  ctx.lineWidth = 2
  ctx.setLineDash(props.roi.mode === 'rect' || draftRect.value ? [8, 6] : [])
  ctx.strokeRect(activeRoi.x, activeRoi.y, activeRoi.width, activeRoi.height)
  ctx.setLineDash([])

  const f = props.frame
  if (f) {
    const sx = w / f.source_width
    const sy = h / f.source_height
    ctx.font = '600 13px sans-serif'
    ctx.textAlign = 'left'
    for (const b of f.boxes) {
      const bx = b.x1 * sx
      const by = b.y1 * sy
      const bw = Math.max(2, (b.x2 - b.x1) * sx)
      const bh = Math.max(2, (b.y2 - b.y1) * sy)
      const locked = Boolean(b.is_locked_target)
      const predicted = Boolean(b.is_predicted)
      ctx.strokeStyle = locked ? '#2dd48f' : '#ff602b'
      ctx.lineWidth = locked ? 3 : 2.2
      ctx.setLineDash(predicted ? [6, 4] : [])
      ctx.strokeRect(bx, by, bw, bh)
      ctx.setLineDash([])
      const stateTag = predicted ? ' [COAST]' : locked ? ' [LOCK]' : ''
      const txt = `${b.class_id}:${b.class_name} ${(b.score * 100).toFixed(0)}%${stateTag}`
      const tw = ctx.measureText(txt).width + 10
      const ly = Math.max(28, by)
      ctx.fillStyle = locked ? '#2dd48f' : '#ff602b'
      ctx.fillRect(bx, ly - 20, tw, 20)
      ctx.fillStyle = '#150901'
      ctx.fillText(txt, bx + 5, ly - 6)
    }

    if (f.simulated) {
      ctx.fillStyle = 'rgba(255, 96, 43, 0.90)'
      ctx.fillRect(0, 0, w, 28)
      ctx.fillStyle = '#150901'
      ctx.font = '700 12px sans-serif'
      ctx.fillText(
        `模拟数据源（非实板画面） · FRAME #${f.frame_id} · GEN #${f.signal_generation} · ${f.source_width}×${f.source_height}`,
        12,
        18,
      )
    }
  } else {
    ctx.fillStyle = '#8ea39a'
    ctx.font = '600 15px sans-serif'
    ctx.textAlign = 'center'
    ctx.fillText(
      props.showMjpegStream && mjpegFailed.value ? 'MJPEG 流中断，正在自动重连…' : '等待检测帧数据...',
      w / 2,
      h / 2,
    )
  }
}

function normPoint(ev: PointerEvent): { x: number; y: number } {
  const rect = canvasRef.value!.getBoundingClientRect()
  return {
    x: Math.min(1, Math.max(0, (ev.clientX - rect.left) / rect.width)),
    y: Math.min(1, Math.max(0, (ev.clientY - rect.top) / rect.height)),
  }
}

function onPointerDown(ev: PointerEvent) {
  if (!props.interactive || !canvasRef.value) return
  canvasRef.value.setPointerCapture(ev.pointerId)
  dragging.value = true
  startPt.value = normPoint(ev)
  draftRect.value = null
}

function onPointerMove(ev: PointerEvent) {
  if (!dragging.value || !startPt.value) return
  const cur = normPoint(ev)
  const x = Math.min(startPt.value.x, cur.x)
  const y = Math.min(startPt.value.y, cur.y)
  const w = Math.abs(cur.x - startPt.value.x)
  const h = Math.abs(cur.y - startPt.value.y)
  if (w > 0.02 && h > 0.02) {
    draftRect.value = { x, y, w, h }
    draw()
  }
}

function onPointerUp() {
  if (!dragging.value) return
  dragging.value = false
  if (draftRect.value) {
    const r = draftRect.value
    emit('update-roi', {
      mode: 'rect',
      x: Number(r.x.toFixed(3)),
      y: Number(r.y.toFixed(3)),
      width: Number(r.w.toFixed(3)),
      height: Number(r.h.toFixed(3)),
    })
  }
  startPt.value = null
  draftRect.value = null
  draw()
}

onMounted(draw)
onBeforeUnmount(clearRetryTimer)
watch(
  () => [props.frame, props.roi, props.previewEnabled, props.signalLocked, props.showMjpegStream, mjpegFailed.value],
  () => {
    if (!props.showMjpegStream || !props.previewEnabled || !props.signalLocked) {
      clearRetryTimer()
      mjpegFailed.value = false
    }
    draw()
  },
  { deep: true },
)
</script>

<template>
  <div class="preview-box" style="background: #0b0c0f">
    <img
      v-if="showMjpegStream && previewEnabled && signalLocked && !mjpegFailed"
      :src="mjpegSrc"
      alt="MTKMBOX 实时检测画面"
      style="position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain"
      @error="onMjpegError"
    />
    <canvas
      ref="canvasRef"
      style="position: relative; z-index: 1"
      :style="{ cursor: interactive ? 'crosshair' : 'default' }"
      @pointerdown="onPointerDown"
      @pointermove="onPointerMove"
      @pointerup="onPointerUp"
      @pointercancel="onPointerUp"
    />
  </div>
</template>

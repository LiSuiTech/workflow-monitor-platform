<template>
  <Teleport to="body">
    <div v-if="visible && instance" class="lrm-mask" @click.self="onCancel">
      <div class="lrm-panel" role="dialog" aria-modal="true" aria-label="实时画面画框设置 ROI">
        <div class="lrm-header">
          <div class="lrm-title">
            <h3>画框设置 ROI</h3>
            <span class="lrm-name" :title="instance.name || instance.id">{{ instance.name || (instance.id || '').slice(0, 8) }}</span>
            <span class="lrm-state" :class="roiOpen ? 'on' : 'off'">{{ roiOpen ? 'ROI 已开启' : 'ROI 已关闭' }}</span>
          </div>
          <div class="lrm-header-actions">
            <button
              class="btn lrm-small"
              :class="paused ? 'secondary' : 'ghost'"
              type="button"
              @click="togglePause"
            >
              {{ paused ? '继续实时画面' : '暂停画面精准画框' }}
            </button>
            <button v-if="paused" class="btn ghost lrm-small" type="button" :disabled="refreshing" @click="refreshSnapshot">
              {{ refreshing ? '抓取中…' : '重新抓帧' }}
            </button>
            <button class="lrm-close" type="button" aria-label="关闭" @click="onCancel">×</button>
          </div>
        </div>

        <div class="lrm-body">
          <div class="lrm-tip-row">
            <p class="lrm-tip">在实时画面上<b>按住鼠标拖拽</b>即可画出新的 ROI 矩形框，拖拽顺滑不卡顿；需要精准微调时可点右上角「暂停画面」。</p>
            <span class="lrm-mode-pill" :class="paused ? 'paused' : 'live'">
              <i class="lrm-dot" aria-hidden="true"></i>
              {{ paused ? '已暂停定格' : '实时原始流' }}
            </span>
          </div>
          <div class="lrm-stage-wrap">
            <div
              ref="stageEl"
              class="lrm-stage"
              :style="{ aspectRatio: stageAspect }"
              @pointerdown="onPointerDown"
              @pointermove="onPointerMove"
              @pointerup="onPointerUp"
              @pointercancel="onPointerUp"
            >
              <img
                v-if="frameUrl"
                :src="frameUrl"
                alt="当前实时画面"
                draggable="false"
                @load="onFrameLoad"
                @error="onFrameError"
              />
              <div v-if="frameError" class="lrm-frame-error">{{ frameError }}</div>
              <div v-else-if="!frameLoaded" class="lrm-frame-loading">正在连接实时画面…</div>
              <svg class="lrm-overlay" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
                <defs>
                  <mask :id="maskId">
                    <rect x="0" y="0" width="100" height="100" fill="#fff" />
                    <rect :x="box.x * 100" :y="box.y * 100" :width="box.width * 100" :height="box.height * 100" fill="#000" />
                  </mask>
                </defs>
                <rect x="0" y="0" width="100" height="100" fill="rgba(2, 6, 23, 0.36)" :mask="'url(#' + maskId + ')'" />
                <rect
                  :x="box.x * 100"
                  :y="box.y * 100"
                  :width="box.width * 100"
                  :height="box.height * 100"
                  fill="rgba(250, 204, 21, 0.14)"
                  stroke="#facc15"
                  stroke-width="2.5"
                  vector-effect="non-scaling-stroke"
                />
              </svg>
              <span
                v-for="c in corners"
                :key="c.key"
                class="lrm-handle"
                :style="{ left: c.x * 100 + '%', top: c.y * 100 + '%' }"
              ></span>
              <span class="lrm-box-label" :style="labelStyle">
                ROI · {{ pct(box.width) }} × {{ pct(box.height) }}
              </span>
            </div>
          </div>

          <div class="lrm-presets">
            <span class="lrm-presets-title">快捷预设</span>
            <button
              v-for="p in presets"
              :key="p.name"
              type="button"
              class="lrm-preset"
              :class="{ on: isPreset(p.box) }"
              @click="applyPreset(p.box)"
            >{{ p.name }}</button>
          </div>

          <div class="lrm-coords">
            <label>X
              <input type="number" min="0" max="1" step="0.01" :value="fmt(box.x)" @change="onCoord('x', $event)" />
            </label>
            <label>Y
              <input type="number" min="0" max="1" step="0.01" :value="fmt(box.y)" @change="onCoord('y', $event)" />
            </label>
            <label>宽 (W)
              <input type="number" min="0.05" max="1" step="0.01" :value="fmt(box.width)" @change="onCoord('width', $event)" />
            </label>
            <label>高 (H)
              <input type="number" min="0.05" max="1" step="0.01" :value="fmt(box.height)" @change="onCoord('height', $event)" />
            </label>
            <label class="lrm-aspect">画幅比例
              <select v-model="aspect">
                <option value="16:9">16:9</option>
                <option value="4:3">4:3</option>
              </select>
            </label>
            <span class="lrm-coords-hint">归一化坐标 (0~1)</span>
          </div>

          <p v-if="error" class="banner error lrm-error">{{ error }}</p>
        </div>

        <div class="lrm-footer">
          <button class="btn danger" type="button" :disabled="saving || !roiOpen" :title="roiOpen ? '关闭该任务的 ROI 告警' : '当前 ROI 已关闭'" @click="closeRoi">
            {{ saving && savingKind === 'close' ? '关闭中…' : '关闭 ROI' }}
          </button>
          <div class="lrm-footer-right">
            <button class="btn ghost" type="button" :disabled="saving" @click="onCancel">取消</button>
            <button class="btn lrm-primary" type="button" :disabled="saving" @click="saveAndOpen">
              {{ saving && savingKind === 'open' ? '保存中…' : '保存并开启 ROI' }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { api, runtimeBase } from '../api/client'

type Box = { x: number; y: number; width: number; height: number }

const props = defineProps<{ visible: boolean; instance: any | null }>()
const emit = defineEmits<{ close: []; saved: [payload: { action: 'open' | 'close'; box?: Box }] }>()

const MIN_SIZE = 0.05
const DEFAULT_BOX: Box = { x: 0.04, y: 0.04, width: 0.92, height: 0.92 }

const presets: { name: string; box: Box }[] = [
  { name: '全画面 (92%)', box: { x: 0.04, y: 0.04, width: 0.92, height: 0.92 } },
  { name: '中心区域', box: { x: 0.2, y: 0.2, width: 0.6, height: 0.6 } },
  { name: '下半画面', box: { x: 0.05, y: 0.45, width: 0.9, height: 0.5 } },
  { name: '左半画面', box: { x: 0.04, y: 0.08, width: 0.46, height: 0.84 } },
  { name: '右半画面', box: { x: 0.5, y: 0.08, width: 0.46, height: 0.84 } },
]

const maskId = 'lrm-mask-' + Math.random().toString(36).slice(2, 8)
const stageEl = ref<HTMLElement | null>(null)
const box = reactive<Box>({ ...DEFAULT_BOX })
const aspect = ref<'16:9' | '4:3'>('16:9')
const roiOpen = ref(false)
const paused = ref(false)
const frameUrl = ref('')
const frameLoaded = ref(false)
const frameError = ref('')
const refreshing = ref(false)
const naturalAspect = ref('')
const saving = ref(false)
const savingKind = ref<'open' | 'close' | ''>('')
const error = ref('')

let dragStart: { x: number; y: number } | null = null
let boxBeforeDrag: Box | null = null
let dragMoved = false

const stageAspect = computed(() => naturalAspect.value || (aspect.value === '4:3' ? '4 / 3' : '16 / 9'))
const corners = computed(() => [
  { key: 'tl', x: box.x, y: box.y },
  { key: 'tr', x: box.x + box.width, y: box.y },
  { key: 'bl', x: box.x, y: box.y + box.height },
  { key: 'br', x: box.x + box.width, y: box.y + box.height },
])
const labelStyle = computed(() => {
  const inside = box.y < 0.08
  return {
    left: (box.x * 100) + '%',
    top: (box.y * 100) + '%',
    transform: inside ? 'translateY(2px)' : 'translateY(calc(-100% - 2px))',
  }
})

function clamp(v: number, lo: number, hi: number) { return Math.min(hi, Math.max(lo, v)) }
function round4(v: number) { return Math.round(v * 10000) / 10000 }
function fmt(v: number) { return Number.isFinite(v) ? String(Math.round(v * 100) / 100) : '' }
function pct(v: number) { return Math.round(v * 100) + '%' }

function normalizeBox(b: Partial<Box> | null | undefined): Box {
  let width = Number(b?.width)
  let height = Number(b?.height)
  let x = Number(b?.x)
  let y = Number(b?.y)
  if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) return { ...DEFAULT_BOX }
  if (!Number.isFinite(x)) x = 0
  if (!Number.isFinite(y)) y = 0
  width = clamp(width, MIN_SIZE, 1)
  height = clamp(height, MIN_SIZE, 1)
  x = clamp(x, 0, 1 - width)
  y = clamp(y, 0, 1 - height)
  return { x: round4(x), y: round4(y), width: round4(width), height: round4(height) }
}

function setBox(b: Box) {
  box.x = b.x; box.y = b.y; box.width = b.width; box.height = b.height
}

function isPreset(p: Box) {
  return Math.abs(p.x - box.x) < 0.005 && Math.abs(p.y - box.y) < 0.005 &&
    Math.abs(p.width - box.width) < 0.005 && Math.abs(p.height - box.height) < 0.005
}

function applyPreset(p: Box) { setBox(normalizeBox(p)) }

function onCoord(key: keyof Box, e: Event) {
  const input = e.target as HTMLInputElement
  const v = Number(input.value)
  if (!Number.isFinite(v)) { input.value = fmt(box[key]); return }
  const next: Box = { x: box.x, y: box.y, width: box.width, height: box.height }
  if (key === 'width') {
    next.width = clamp(v, MIN_SIZE, 1)
    next.x = clamp(next.x, 0, 1 - next.width)
  } else if (key === 'height') {
    next.height = clamp(v, MIN_SIZE, 1)
    next.y = clamp(next.y, 0, 1 - next.height)
  } else if (key === 'x') {
    next.x = clamp(v, 0, 1 - MIN_SIZE)
    next.width = clamp(next.width, MIN_SIZE, 1 - next.x)
  } else {
    next.y = clamp(v, 0, 1 - MIN_SIZE)
    next.height = clamp(next.height, MIN_SIZE, 1 - next.y)
  }
  setBox(normalizeBox(next))
  input.value = fmt(box[key])
}

function pointOf(e: PointerEvent) {
  const el = stageEl.value
  if (!el) return { x: 0, y: 0 }
  const r = el.getBoundingClientRect()
  return {
    x: clamp((e.clientX - r.left) / Math.max(1, r.width), 0, 1),
    y: clamp((e.clientY - r.top) / Math.max(1, r.height), 0, 1),
  }
}

function onPointerDown(e: PointerEvent) {
  if (e.button !== 0 || saving.value) return
  const el = stageEl.value
  if (!el) return
  e.preventDefault()
  try { el.setPointerCapture(e.pointerId) } catch { /* ignore */ }
  dragStart = pointOf(e)
  dragMoved = false
  boxBeforeDrag = { x: box.x, y: box.y, width: box.width, height: box.height }
}

function onPointerMove(e: PointerEvent) {
  if (!dragStart) return
  const p = pointOf(e)
  const dx = Math.abs(p.x - dragStart.x)
  const dy = Math.abs(p.y - dragStart.y)
  if (!dragMoved && dx < 0.01 && dy < 0.01) return
  dragMoved = true
  let x = Math.min(p.x, dragStart.x)
  let y = Math.min(p.y, dragStart.y)
  let width = Math.max(dx, MIN_SIZE)
  let height = Math.max(dy, MIN_SIZE)
  if (x + width > 1) x = 1 - width
  if (y + height > 1) y = 1 - height
  setBox({ x: round4(x), y: round4(y), width: round4(width), height: round4(height) })
}

function onPointerUp(e: PointerEvent) {
  if (!dragStart) return
  const el = stageEl.value
  try { if (el?.hasPointerCapture(e.pointerId)) el.releasePointerCapture(e.pointerId) } catch { /* ignore */ }
  if (!dragMoved && boxBeforeDrag) setBox(boxBeforeDrag)
  dragStart = null
  boxBeforeDrag = null
  dragMoved = false
}

function buildLiveStreamUrl() {
  const id = props.instance?.id
  if (!id) return ''
  return runtimeBase + '/api/v1/instances/' + id + '/stream/raw.mjpeg?t=' + Date.now()
}

function buildSnapshotUrl() {
  const id = props.instance?.id
  if (!id) return ''
  return runtimeBase + '/api/v1/instances/' + id + '/stream/snapshot.jpg?mode=raw&t=' + Date.now()
}

function togglePause() {
  paused.value = !paused.value
  frameError.value = ''
  if (paused.value) {
    refreshing.value = true
    frameUrl.value = buildSnapshotUrl()
  } else {
    frameUrl.value = buildLiveStreamUrl()
  }
}

function refreshSnapshot() {
  if (!props.instance?.id) return
  refreshing.value = true
  frameError.value = ''
  frameUrl.value = buildSnapshotUrl()
}

function onFrameLoad(e: Event) {
  const img = e.target as HTMLImageElement
  if (img.naturalWidth > 0 && img.naturalHeight > 0) {
    naturalAspect.value = img.naturalWidth + ' / ' + img.naturalHeight
  }
  frameLoaded.value = true
  frameError.value = ''
  refreshing.value = false
}

function onFrameError() {
  frameError.value = '暂时获取不到实时画面，请点击重试或稍候'
  refreshing.value = false
}

async function syncState() {
  const inst = props.instance
  if (!inst?.id) return
  let st = inst.roi_state || null
  try {
    const fresh = await api.getInstance(inst.id)
    if (fresh && fresh.roi_state !== undefined) st = fresh.roi_state
  } catch { /* fallback */ }
  if (!props.visible) return
  roiOpen.value = !!st?.open
  setBox(normalizeBox(st?.box))
  aspect.value = st?.aspect_ratio === '4:3' ? '4:3' : '16:9'
}

watch(() => [props.visible, props.instance?.id], () => {
  if (props.visible && props.instance?.id) {
    error.value = ''
    paused.value = false
    frameLoaded.value = false
    frameError.value = ''
    naturalAspect.value = ''
    frameUrl.value = buildLiveStreamUrl()
    syncState()
  } else {
    frameUrl.value = ''
  }
}, { immediate: true })

onBeforeUnmount(() => { frameUrl.value = '' })

function onCancel() {
  if (saving.value) return
  emit('close')
}

async function saveAndOpen() {
  const id = props.instance?.id
  if (!id || saving.value) return
  saving.value = true
  savingKind.value = 'open'
  error.value = ''
  try {
    const clean = normalizeBox(box)
    await api.openROI(id, {
      source: 'camera_fixed',
      aspect_ratio: aspect.value,
      display_mode: 'letterbox',
      box: clean,
    })
    roiOpen.value = true
    emit('saved', { action: 'open', box: clean })
    emit('close')
  } catch (e: any) {
    error.value = e?.message || String(e)
  } finally {
    saving.value = false
    savingKind.value = ''
  }
}

async function closeRoi() {
  const id = props.instance?.id
  if (!id || saving.value) return
  saving.value = true
  savingKind.value = 'close'
  error.value = ''
  try {
    await api.closeROI(id)
    roiOpen.value = false
    emit('saved', { action: 'close' })
    emit('close')
  } catch (e: any) {
    error.value = e?.message || String(e)
  } finally {
    saving.value = false
    savingKind.value = ''
  }
}
</script>

<style scoped>
.lrm-mask {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.56);
  backdrop-filter: blur(3px);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1200;
  padding: 16px;
}
.lrm-panel {
  background: #ffffff;
  border-radius: 14px;
  width: min(880px, 100%);
  max-height: 92vh;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.32);
}
.lrm-header, .lrm-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 13px 18px;
  border-bottom: 1px solid #e2e8f0;
}
.lrm-footer { border-bottom: 0; border-top: 1px solid #e2e8f0; }
.lrm-footer-right { display: flex; gap: 8px; }
.lrm-title { display: flex; align-items: center; gap: 10px; min-width: 0; }
.lrm-title h3 { margin: 0; font-size: 16px; font-weight: 600; white-space: nowrap; }
.lrm-name { font-size: 13px; color: #64748b; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 260px; }
.lrm-state { font-size: 12px; font-weight: 500; padding: 2px 9px; border-radius: 999px; white-space: nowrap; }
.lrm-state.on { background: #ecfdf5; color: #047857; border: 1px solid #a7f3d0; }
.lrm-state.off { background: #f1f5f9; color: #64748b; border: 1px solid #e2e8f0; }
.lrm-header-actions { display: flex; align-items: center; gap: 8px; }
.lrm-small { padding: 5px 11px; font-size: 12.5px; }
.lrm-close {
  border: 0;
  background: transparent;
  font-size: 22px;
  line-height: 1;
  cursor: pointer;
  color: #64748b;
  width: 28px;
  height: 28px;
  border-radius: 6px;
}
.lrm-close:hover { background: #f1f5f9; color: #0f172a; }

.lrm-body { padding: 14px 18px; overflow: auto; }
.lrm-tip-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 10px; }
.lrm-tip { margin: 0; font-size: 13px; color: #475569; }
.lrm-mode-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  padding: 3px 10px;
  border-radius: 999px;
  white-space: nowrap;
}
.lrm-mode-pill.live { background: #fef2f2; color: #dc2626; border: 1px solid #fecaca; }
.lrm-mode-pill.paused { background: #fffbeb; color: #b45309; border: 1px solid #fde68a; }
.lrm-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; display: inline-block; }

.lrm-stage-wrap {
  background: #020617;
  border-radius: 10px;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
  max-height: 440px;
}
.lrm-stage {
  position: relative;
  width: 100%;
  max-height: 440px;
  cursor: crosshair;
  user-select: none;
  touch-action: none;
  background: #020617;
}
.lrm-stage img {
  width: 100%;
  height: 100%;
  display: block;
  object-fit: fill;
  pointer-events: none;
}
.lrm-overlay {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
}
.lrm-handle {
  position: absolute;
  width: 10px;
  height: 10px;
  margin-left: -5px;
  margin-top: -5px;
  border-radius: 50%;
  background: #facc15;
  border: 2px solid #0f172a;
  pointer-events: none;
}
.lrm-box-label {
  position: absolute;
  padding: 2px 8px;
  border-radius: 6px;
  background: rgba(15, 23, 42, 0.85);
  color: #facc15;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  pointer-events: none;
}
.lrm-frame-loading, .lrm-frame-error {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #cbd5e1;
  font-size: 13px;
  background: rgba(2, 6, 23, 0.65);
}
.lrm-frame-error { color: #fca5a5; }

.lrm-presets {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 12px;
}
.lrm-presets-title { font-size: 12.5px; font-weight: 600; color: #475569; }
.lrm-preset {
  border: 1px solid #cbd5e1;
  background: #f8fafc;
  color: #334155;
  border-radius: 999px;
  padding: 4px 11px;
  font-size: 12px;
  cursor: pointer;
  transition: all 0.15s ease;
}
.lrm-preset:hover { border-color: #94a3b8; color: #0f172a; }
.lrm-preset.on { background: #eff6ff; border-color: #3b82f6; color: #1d4ed8; font-weight: 600; }

.lrm-coords {
  display: flex;
  align-items: flex-end;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 12px;
}
.lrm-coords label {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12px;
  color: #475569;
  font-weight: 500;
}
.lrm-coords input, .lrm-coords select {
  min-width: 78px;
  width: 86px;
  padding: 5px 8px;
  font-size: 13px;
}
.lrm-coords .lrm-aspect select { width: 92px; }
.lrm-coords-hint { font-size: 12px; color: #94a3b8; margin-left: auto; padding-bottom: 6px; }
.lrm-error { margin: 10px 0 0; }
.lrm-primary { background: #2563eb; }
</style>

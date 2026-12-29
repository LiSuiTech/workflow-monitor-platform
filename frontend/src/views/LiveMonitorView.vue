<template>
  <div class="live-page">
    <div class="page-header live-header">
      <div>
        <h2>实时预览</h2>
        <p class="muted" style="margin:4px 0 0">高帧率预览画面与检测框、ROI 叠加流；预览与识别抽帧已解耦，画面更顺畅。</p>
      </div>
      <div v-if="toast" class="live-toast">{{ toast }}</div>
    </div>

    <div v-if="running.length" class="live-control-bar">
      <label class="inline-label">
        <span>运行实例</span>
        <select v-model="selectedId" @change="onSelect">
          <option v-for="inst in running" :key="inst.id" :value="inst.id">{{ inst.name || inst.id.slice(0, 8) }}</option>
        </select>
      </label>

      <div class="live-bar-divider" aria-hidden="true"></div>

      <div class="seg" role="group" aria-label="画面模式">
        <button type="button" :class="{ on: mode === 'annotated' }" @click="mode = 'annotated'">标注直播流</button>
        <button type="button" :class="{ on: mode === 'raw' }" @click="mode = 'raw'">原始画面</button>
        <button type="button" :class="{ on: mode === 'compare' }" @click="mode = 'compare'">双画面对比</button>
      </div>

      <div class="seg" role="group" aria-label="画面布局">
        <button type="button" :class="{ on: layout === 'single' }" @click="layout = 'single'">单画面</button>
        <button type="button" :class="{ on: layout === 'quad' }" @click="layout = 'quad'">四宫格</button>
      </div>

      <label class="inline-label">
        <span>码率</span>
        <select v-model="bitrate" aria-label="码率">
          <option value="original">原画</option>
          <option value="hd">高清</option>
          <option value="standard">标准</option>
          <option value="smooth">流畅</option>
        </select>
      </label>

      <div class="live-bar-actions">
        <button class="btn" :class="roiOpen ? 'secondary' : 'ghost'" :disabled="!selectedId || roiBusy" @click="toggleROI">
          {{ roiBusy ? '处理中…' : (roiOpen ? '关闭 ROI' : '开启 ROI') }}
        </button>
        <button class="btn roi-draw-btn" :disabled="!selectedId" @click="openRoiModal">画框设置 ROI</button>
      </div>
    </div>

    <div v-if="error" class="banner error">{{ error }}</div>

    <div v-if="!running.length" class="card empty-state">
      <p style="margin:0 0 6px;font-weight:600;color:#334155">当前没有运行中的实例</p>
      <p class="muted" style="margin:0 0 14px">先到任务管理页启动一条视频流程，再回到这里查看实时画面。</p>
      <RouterLink class="btn" to="/instances">前往任务管理</RouterLink>
    </div>

    <div v-else class="live-layout">
      <section class="live-stage">
        <div v-if="layout === 'single' && mode !== 'compare'" class="player-grid one">
          <LivePlayer
            :instance-id="selectedId"
            :kind="mode === 'raw' ? 'raw' : 'annotated'"
            :title="mode === 'raw' ? '原始画面' : '标注直播流'"
            :subtitle="selected?.name || ''"
            :status="status"
            :nonce="nonce"
            :profile="bitrate"
            @reconnect="reconnect"
          />
        </div>
        <div v-else-if="layout === 'single' && mode === 'compare'" class="player-grid two">
          <LivePlayer :instance-id="selectedId" kind="raw" title="原始画面" :subtitle="selected?.name || ''" :status="status" :nonce="nonce"
            :profile="bitrate" @reconnect="reconnect" />
          <LivePlayer :instance-id="selectedId" kind="annotated" title="标注直播流" :subtitle="selected?.name || ''" :status="status" :nonce="nonce"
            :profile="bitrate" @reconnect="reconnect" />
        </div>
        <div v-else class="player-grid four">
          <LivePlayer
            v-for="inst in quadInstances"
            :key="inst.id + '-' + mode"
            :instance-id="inst.id"
            :kind="mode === 'raw' ? 'raw' : 'annotated'"
            :title="inst.id ? (mode === 'raw' ? '原始画面' : '标注直播流') : '空闲画面'"
            :subtitle="inst.id ? (inst.name || inst.id.slice(0, 8)) : ''"
            :status="inst.id ? (quadStatus[inst.id] || null) : null"
            :nonce="nonce"
            :profile="bitrate"
            :selected="!!inst.id && inst.id === selectedId"
            :clickable="!!inst.id"
            compact
            @reconnect="reconnect"
            @pick="pickQuad(inst.id)"
          />
          <p class="muted quad-hint">四宫格默认显示前 4 路运行中的实例；点击任意画面切换为单画面放大查看。</p>
        </div>
      </section>

      <aside class="live-side">
        <div class="card side-card">
          <div class="side-head">
            <h3>实时检测</h3>
            <span class="tag" :class="roiOpen ? 'ok' : ''">{{ roiOpen ? 'ROI 已开启' : 'ROI 关闭' }}</span>
          </div>
          <div class="stat-strip">
            <div class="stat-cell">
              <span class="stat-k">预览帧率</span>
              <span class="stat-v">{{ previewFpsText }}</span>
            </div>
            <div class="stat-cell">
              <span class="stat-k">识别抽帧</span>
              <span class="stat-v">{{ inferFpsText }}</span>
            </div>
            <div class="stat-cell">
              <span class="stat-k">当前目标</span>
              <span class="stat-v accent">{{ status?.detection_count || 0 }}</span>
            </div>
          </div>
          <div class="muted side-meta">
            {{ status?.width ? (status.width + '×' + status.height) : '--' }} · 已识别 {{ status?.processed_frames || 0 }} 帧
          </div>
          <div v-if="!(status?.detections || []).length" class="empty-inline">当前帧没有检测目标</div>
          <table v-else class="det-table">
            <thead><tr><th>标签</th><th>置信度</th><th>ROI</th></tr></thead>
            <tbody>
              <tr v-for="(d, idx) in status.detections" :key="idx">
                <td>{{ d.label }}</td>
                <td class="mono">{{ Number(d.confidence || 0).toFixed(2) }}</td>
                <td><span class="tag" :class="d.in_roi ? 'ok' : ''">{{ d.in_roi ? '命中' : '区域外' }}</span></td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="card side-card">
          <div class="side-head">
            <h3>最近告警</h3>
            <RouterLink class="side-link" to="/alarms">全部告警 →</RouterLink>
          </div>
          <div v-if="!(status?.alarms || []).length" class="empty-inline">暂无告警记录</div>
          <ul v-else class="alarm-feed">
            <li v-for="a in status.alarms.slice(0, 12)" :key="a.id">
              <div class="row" style="justify-content:space-between;flex-wrap:nowrap">
                <strong>{{ a.label }} <span class="mono" style="font-weight:500;color:#475569">{{ Number(a.confidence || 0).toFixed(2) }}</span></strong>
                <span class="tag" :class="pushClass(a)">{{ pushText(a) }}</span>
              </div>
              <div class="muted" style="font-size:12px;margin-top:2px">{{ formatTime(a.occurred_at) }} · {{ deviceName(a.device_id) }}</div>
            </li>
          </ul>
        </div>
      </aside>
    </div>

    <LiveRoiModal
      :visible="roiModalOpen"
      :instance="selected"
      @close="roiModalOpen = false"
      @saved="onRoiSaved"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api, runtimeBase } from '../api/client'
import LiveRoiModal from '../components/LiveRoiModal.vue'

const instances = ref<any[]>([])
const devices = ref<any[]>([])
const selectedId = ref('')
const mode = ref<'annotated' | 'raw' | 'compare'>('annotated')
const layout = ref<'single' | 'quad'>('single')
const bitrate = ref<'original' | 'hd' | 'standard' | 'smooth'>('hd')
const status = ref<any>(null)
const quadStatus = ref<Record<string, any>>({})
const error = ref('')
const toast = ref('')
const roiBusy = ref(false)
const roiModalOpen = ref(false)
const nonce = ref(Date.now())
let timer: number | undefined
let listTimer: number | undefined
let toastTimer: number | undefined

const running = computed(() => instances.value.filter((i) => i.status === 'running'))
const selected = computed(() => running.value.find((i) => i.id === selectedId.value) || null)
const roiOpen = computed(() => !!(status.value?.roi_open ?? selected.value?.roi_state?.open))
const quadInstances = computed(() => {
  const list = running.value.slice(0, 4)
  while (list.length < 4) list.push({ id: '', name: '' })
  return list
})
const previewFpsText = computed(() => {
  const v = Number(status.value?.preview_fps || status.value?.fps || 0)
  return v > 0 ? v.toFixed(1) + ' FPS' : '--'
})
const inferFpsText = computed(() => {
  const v = Number(status.value?.infer_fps || 0)
  return v > 0 ? v.toFixed(1) + ' FPS' : '--'
})

function showToast(msg: string) {
  toast.value = msg
  if (toastTimer) window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { toast.value = '' }, 2400)
}

function streamURL(id: string, kind: 'raw' | 'annotated', profile = 'hd') {
  if (!id) return ''
  return runtimeBase + '/api/v1/instances/' + id + '/stream/' + kind + '.mjpeg?profile=' + encodeURIComponent(profile || 'hd') + '&t=' + nonce.value
}

const LivePlayer = defineComponent({
  name: 'LivePlayer',
  props: {
    instanceId: { type: String, default: '' },
    kind: { type: String, default: 'annotated' },
    title: { type: String, default: '' },
    subtitle: { type: String, default: '' },
    selected: { type: Boolean, default: false },
    clickable: { type: Boolean, default: false },
    compact: { type: Boolean, default: false },
    status: { type: Object, default: null },
    nonce: { type: Number, default: 0 },
    profile: { type: String, default: 'hd' },
  },
  emits: ['reconnect', 'pick'],
  setup(props, { emit }) {
    const broken = ref(false)
    const loaded = ref(false)
    const frameW = ref(0)
    const frameH = ref(0)
    watch(() => [props.instanceId, props.kind, props.nonce, props.profile], () => { broken.value = false; loaded.value = false; frameW.value = 0; frameH.value = 0 })
    return () => {
      const src = streamURL(props.instanceId, props.kind === 'raw' ? 'raw' : 'annotated', props.profile || 'hd')
      const st: any = props.status
      const live = loaded.value && !broken.value
      const dims = frameW.value ? (frameW.value + '×' + frameH.value) : (st?.width ? (st.width + '×' + st.height) : '分辨率 --')
      const pfps = Number(st?.preview_fps || st?.fps || 0)
      const fpsLabel = pfps > 0 ? (pfps.toFixed(1) + ' FPS') : '-- FPS'
      const targets = (st?.detection_count ?? '--') + ' 目标'
      const metaParts: any[] = []
      ;[dims, fpsLabel, targets].forEach((text, i) => {
        if (i > 0) metaParts.push(h('span', { class: 'meta-sep', 'aria-hidden': 'true' }, '·'))
        metaParts.push(h('span', { class: 'meta-item' }, text))
      })
      if (broken.value) metaParts.push(h('button', { class: 'btn ghost', onClick: (e: Event) => { e.stopPropagation(); emit('reconnect') } }, '断流，点击重连'))
      return h('div', {
        class: ['player', props.compact ? 'compact' : '', props.selected ? 'selected' : '', props.clickable ? 'clickable' : ''],
        onClick: () => { if (props.clickable && props.instanceId) emit('pick') },
        title: props.clickable ? '点击切换为单画面放大查看' : undefined,
      }, [
        h('div', { class: 'player-stage' }, [
          props.instanceId
            ? h('img', {
                src,
                alt: props.title,
                onLoad: (ev: Event) => { const img = ev.target as HTMLImageElement; frameW.value = img.naturalWidth || 0; frameH.value = img.naturalHeight || 0; loaded.value = true; broken.value = false },
                onError: () => { broken.value = true; loaded.value = false },
              })
            : h('div', { class: 'player-empty' }, '暂无运行实例'),
          h('div', { class: 'player-badges-tl' }, [
            h('span', { class: 'pill pill-title' }, props.title),
            h('span', { class: ['pill', 'pill-live', live ? 'on' : ''] }, [
              h('i', { class: 'live-dot', 'aria-hidden': 'true' }),
              live ? 'LIVE' : (broken.value ? '断流' : '连接中'),
            ]),
          ]),
          h('div', { class: 'player-badges-bl' }, [h('span', { class: 'pill pill-meta' }, metaParts)]),
          (props.subtitle || (props.clickable && props.selected)) ? h('div', { class: 'player-badges-br' }, [
            props.clickable && props.selected ? h('span', { class: 'pill pill-selected' }, '当前选中') : null,
            props.subtitle ? h('span', { class: 'pill pill-name' }, props.subtitle) : null,
          ]) : null,
        ]),
      ])
    }
  },
})

function reconnect() {
  nonce.value = Date.now()
}

async function reloadInstances() {
  const list = await api.listInstances()
  instances.value = Array.isArray(list) ? list : []
  if (!selectedId.value || !running.value.some((i) => i.id === selectedId.value)) {
    const preferred = running.value.find((i) => (i.name || '').includes('楼宇道路')) || running.value[0]
    selectedId.value = preferred?.id || ''
  }
}

async function refreshQuadStatus() {
  if (layout.value !== 'quad') return
  const ids = running.value.slice(0, 4).map((i) => i.id).filter(Boolean)
  const entries = await Promise.all(ids.map(async (id) => {
    try { return [id, await api.liveStatus(id)] as const } catch { return [id, quadStatus.value[id] || null] as const }
  }))
  const next: Record<string, any> = {}
  for (const [id, st] of entries) if (st) next[id] = st
  quadStatus.value = next
}

async function pollStatus() {
  if (document.hidden) return
  try {
    if (!selectedId.value) {
      status.value = null
    } else {
      status.value = await api.liveStatus(selectedId.value)
    }
    await refreshQuadStatus()
    error.value = ''
  } catch (e: any) {
    error.value = e.message || String(e)
  }
}

function pickQuad(id: string) {
  if (!id) return
  selectedId.value = id
  layout.value = 'single'
  if (mode.value === 'compare') mode.value = 'annotated'
  pollStatus()
}

function onSelect() {
  pollStatus()
}

async function toggleROI() {
  if (!selectedId.value) return
  roiBusy.value = true
  try {
    if (roiOpen.value) {
      await api.closeROI(selectedId.value)
      showToast('已关闭 ROI 区域')
    } else {
      await api.openROI(selectedId.value, {
        source: 'camera_fixed',
        box: { x: 0.04, y: 0.04, width: 0.92, height: 0.92 },
      })
      showToast('已开启 ROI 区域')
    }
    await pollStatus()
  } catch (e: any) {
    error.value = e.message || String(e)
  } finally {
    roiBusy.value = false
  }
}

function openRoiModal() {
  if (!selectedId.value) return
  roiModalOpen.value = true
}

async function onRoiSaved(payload: { action: 'open' | 'close' }) {
  showToast(payload.action === 'open' ? 'ROI 区域已保存并实时生效' : 'ROI 已关闭')
  await pollStatus()
}

function deviceName(id: string) {
  return devices.value.find((d) => d.id === id)?.name || id || '-'
}

function pushText(a: any) {
  const ev = a?.evidence || {}
  if (ev.push_error) return '推送失败'
  if (ev.push_status) return String(ev.push_status)
  return '已记录'
}

function pushClass(a: any) {
  return a?.evidence?.push_error ? 'warn' : 'ok'
}

function formatTime(v: string) {
  if (!v) return '-'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString('zh-CN', { hour12: false })
}

onMounted(async () => {
  try { devices.value = await api.listDevices() } catch { devices.value = [] }
  await reloadInstances()
  await pollStatus()
  timer = window.setInterval(pollStatus, 1200)
  listTimer = window.setInterval(() => { if (!document.hidden) reloadInstances().catch(() => {}) }, 10000)
})
onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
  if (listTimer) window.clearInterval(listTimer)
  if (toastTimer) window.clearTimeout(toastTimer)
})
</script>

<style scoped>
.live-header { margin-bottom: 12px; align-items: center; }
.live-toast {
  background: #ecfdf5;
  color: #047857;
  border: 1px solid #a7f3d0;
  border-radius: 999px;
  padding: 5px 14px;
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
}
.live-control-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  padding: 10px 14px;
  margin-bottom: 14px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.04);
}
.inline-label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 500;
  color: #475569;
  white-space: nowrap;
}
.inline-label select { min-width: 210px; width: auto; padding: 6px 10px; }
.live-bar-divider { width: 1px; height: 22px; background: #e2e8f0; flex-shrink: 0; }
.live-bar-actions { display: flex; align-items: center; gap: 8px; margin-left: auto; }

.seg {
  display: inline-flex;
  padding: 2px;
  border: 1px solid #e2e8f0;
  border-radius: 9px;
  background: #f1f5f9;
}
.seg button {
  border: 0;
  background: transparent;
  padding: 5px 11px;
  font-size: 13px;
  font-weight: 500;
  border-radius: 7px;
  cursor: pointer;
  color: #475569;
  white-space: nowrap;
  transition: background 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}
.seg button:hover { color: #0f172a; }
.seg button.on {
  background: #2563eb;
  color: #ffffff;
  box-shadow: 0 1px 2px rgba(37, 99, 235, 0.25);
}

.roi-draw-btn { background: #d97706; color: #fff; }
.roi-draw-btn:hover:not(:disabled) { background: #b45309; }

.live-layout { display: grid; grid-template-columns: minmax(0, 1fr) 328px; gap: 16px; align-items: start; }
.player-grid { display: grid; gap: 12px; }
.player-grid.one { grid-template-columns: 1fr; }
.player-grid.two { grid-template-columns: 1fr 1fr; }
.player-grid.four { grid-template-columns: 1fr 1fr; }
.quad-hint { grid-column: 1 / -1; margin: 0; font-size: 12px; }

.player-grid :deep(.player) {
  background: #0b1220;
  border-radius: 12px;
  overflow: hidden;
  color: #e2e8f0;
  border: 2px solid transparent;
  box-shadow: 0 4px 16px rgba(15, 23, 42, 0.12);
  transition: border-color .15s ease, box-shadow .15s ease;
}
.player-grid :deep(.player.clickable) { cursor: pointer; }
.player-grid :deep(.player.clickable:hover) { border-color: rgba(96, 165, 250, .75); }
.player-grid :deep(.player.selected) { border-color: #3b82f6; box-shadow: 0 0 0 3px rgba(59, 130, 246, .25); }
.player-grid :deep(.player-stage) { position: relative; background: #020617; aspect-ratio: 16 / 9; display: flex; align-items: center; justify-content: center; }
.player-grid :deep(.player-stage img) { width: 100%; height: 100%; display: block; object-fit: contain; background: #020617; }
.player-grid :deep(.player-empty) { color: #94a3b8; font-size: 14px; }
.player-grid :deep(.player-badges-tl),
.player-grid :deep(.player-badges-bl),
.player-grid :deep(.player-badges-br) {
  position: absolute;
  display: flex;
  align-items: center;
  gap: 6px;
  pointer-events: none;
  max-width: calc(100% - 20px);
}
.player-grid :deep(.player-badges-tl) { top: 10px; left: 10px; }
.player-grid :deep(.player-badges-bl) { bottom: 10px; left: 10px; pointer-events: auto; }
.player-grid :deep(.player-badges-br) { bottom: 10px; right: 10px; }
.player-grid :deep(.pill) {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 10px;
  border-radius: 999px;
  background: rgba(15, 23, 42, .66);
  -webkit-backdrop-filter: blur(6px);
  backdrop-filter: blur(6px);
  border: 1px solid rgba(255, 255, 255, .14);
  color: #f8fafc;
  font-size: 12px;
  line-height: 18px;
  white-space: nowrap;
}
.player-grid :deep(.pill-title) { font-weight: 600; }
.player-grid :deep(.pill-name) { overflow: hidden; text-overflow: ellipsis; max-width: 260px; display: inline-block; }
.player-grid :deep(.pill-live) { font-weight: 700; letter-spacing: .5px; color: #cbd5e1; }
.player-grid :deep(.pill-live.on) { background: rgba(220, 38, 38, .86); border-color: rgba(254, 202, 202, .35); color: #fff; }
.player-grid :deep(.live-dot) { width: 7px; height: 7px; border-radius: 50%; background: #94a3b8; display: inline-block; }
.player-grid :deep(.pill-live.on .live-dot) { background: #fff; animation: live-pulse 1.6s infinite; }
.player-grid :deep(.pill-meta) { gap: 8px; font-variant-numeric: tabular-nums; }
.player-grid :deep(.meta-sep) { opacity: .6; }
.player-grid :deep(.pill-selected) { background: rgba(37, 99, 235, .86); }
.player-grid :deep(.player.compact .pill) { font-size: 11px; padding: 2px 8px; }
.player-grid :deep(.player.compact .pill-name) { max-width: 180px; }
.player-grid :deep(.pill-meta .btn.ghost) { margin-left: 4px; padding: 1px 8px; font-size: 12px; }
@keyframes live-pulse {
  0% { box-shadow: 0 0 0 0 rgba(255, 255, 255, .7); }
  70% { box-shadow: 0 0 0 6px rgba(255, 255, 255, 0); }
  100% { box-shadow: 0 0 0 0 rgba(255, 255, 255, 0); }
}

.side-card { padding: 14px 16px; }
.side-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; }
.side-head h3 { margin: 0; font-size: 14.5px; font-weight: 600; color: #0f172a; }
.side-link { font-size: 12px; color: #2563eb; font-weight: 500; }
.side-link:hover { text-decoration: underline; }
.stat-strip {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 8px;
  margin-bottom: 8px;
}
.stat-cell {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 7px 8px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.stat-k { font-size: 11px; color: #64748b; }
.stat-v { font-size: 13px; font-weight: 700; color: #0f172a; font-variant-numeric: tabular-nums; }
.stat-v.accent { color: #2563eb; }
.side-meta { font-size: 12px; margin-bottom: 10px; font-variant-numeric: tabular-nums; }
.empty-inline { text-align: center; padding: 18px 8px; color: #94a3b8; font-size: 13px; }
.det-table th, .det-table td { padding: 7px 8px; font-size: 12.5px; }
.mono { font-variant-numeric: tabular-nums; }
.alarm-feed { list-style: none; padding: 0; margin: 0; max-height: 360px; overflow: auto; }
.alarm-feed li { padding: 8px 0; border-bottom: 1px solid #f1f5f9; }
.alarm-feed li:last-child { border-bottom: 0; }

@media (max-width: 1100px) {
  .live-layout { grid-template-columns: 1fr; }
  .player-grid.two, .player-grid.four { grid-template-columns: 1fr; }
  .live-bar-actions { margin-left: 0; }
}
</style>

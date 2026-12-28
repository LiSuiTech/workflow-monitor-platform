<template>
  <div class="live-page">
    <div class="page-header">
      <div>
        <h2>实时监控</h2>
        <p class="muted" style="margin:4px 0 0">查看运行实例的原始画面与带检测框、ROI 的标注直播流。</p>
      </div>
      <div class="row live-toolbar">
        <label class="inline-label">运行实例
          <select v-model="selectedId" @change="onSelect">
            <option value="">请选择</option>
            <option v-for="inst in running" :key="inst.id" :value="inst.id">{{ inst.name || inst.id.slice(0, 8) }}</option>
          </select>
        </label>
        <div class="seg">
          <button :class="{ on: mode === 'annotated' }" @click="mode = 'annotated'">标注直播流</button>
          <button :class="{ on: mode === 'raw' }" @click="mode = 'raw'">原始画面</button>
          <button :class="{ on: mode === 'compare' }" @click="mode = 'compare'">双画面对比</button>
        </div>
        <div class="seg">
          <button :class="{ on: layout === 'single' }" @click="layout = 'single'">单画面</button>
          <button :class="{ on: layout === 'quad' }" @click="layout = 'quad'">四宫格</button>
        </div>
        <button class="btn" :class="roiOpen ? 'secondary' : ''" :disabled="!selectedId || roiBusy" @click="toggleROI">
          {{ roiOpen ? '关闭 ROI' : '开启 ROI' }}
        </button>
        <button class="btn roi-draw-btn" :disabled="!selectedId" @click="openRoiModal">画框设置 ROI</button>
      </div>
    </div>

    <div v-if="error" class="banner error">{{ error }}</div>

    <div v-if="!running.length" class="card empty-state">
      <p>当前没有运行中的实例。</p>
      <p class="muted">先到运行实例页启动一条视频流程，再回到这里查看实时画面。</p>
      <RouterLink class="btn" to="/instances">前往运行实例</RouterLink>
    </div>

    <div v-else class="live-layout">
      <section class="live-stage">
        <div v-if="layout === 'single' && mode !== 'compare'" class="player-grid one">
          <LivePlayer :instance-id="selectedId" :kind="mode === 'raw' ? 'raw' : 'annotated'" :title="mode === 'raw' ? '原始画面' : '标注直播流'" :subtitle="selected?.name || ''" :status="status" :nonce="nonce" @reconnect="reconnect" />
        </div>
        <div v-else-if="layout === 'single' && mode === 'compare'" class="player-grid two">
          <LivePlayer :instance-id="selectedId" kind="raw" title="原始画面" :subtitle="selected?.name || ''" :status="status" :nonce="nonce" @reconnect="reconnect" />
          <LivePlayer :instance-id="selectedId" kind="annotated" title="标注直播流" :subtitle="selected?.name || ''" :status="status" :nonce="nonce" @reconnect="reconnect" />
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
            :selected="!!inst.id && inst.id === selectedId"
            :clickable="!!inst.id"
            compact
            @reconnect="reconnect"
            @pick="pickQuad(inst.id)"
          />
          <p class="quad-hint muted">点击任意一格可切换为单画面放大查看。</p>
        </div>
      </section>

      <aside class="live-side">
        <div class="card">
          <h3>实时检测</h3>
          <p class="muted">{{ status?.width || '-' }}×{{ status?.height || '-' }} · {{ (status?.fps || 0).toFixed(1) }} FPS · 已处理 {{ status?.processed_frames || 0 }} 帧</p>
          <p class="muted">ROI {{ status?.roi_open ? '开启' : '关闭' }} · 当前目标 {{ status?.detection_count || 0 }}</p>
          <div v-if="!status?.detections?.length" class="empty-state" style="padding:16px">当前帧没有检测目标</div>
          <table v-else>
            <thead><tr><th>标签</th><th>置信度</th><th>ROI</th></tr></thead>
            <tbody>
              <tr v-for="(d, idx) in status.detections" :key="idx">
                <td>{{ d.label }}</td>
                <td>{{ Number(d.confidence).toFixed(2) }}</td>
                <td>{{ d.in_roi ? '命中' : '未命中' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="card">
          <h3>最近告警</h3>
          <div v-if="!status?.alarms?.length" class="empty-state" style="padding:16px">暂无告警</div>
          <ul v-else class="alarm-feed">
            <li v-for="a in status.alarms" :key="a.id">
              <div class="row" style="justify-content:space-between">
                <strong>{{ a.label }} {{ Number(a.confidence).toFixed(2) }}</strong>
                <span class="tag" :class="pushClass(a)">{{ pushText(a) }}</span>
              </div>
              <div class="muted">{{ formatTime(a.created_at) }} · {{ deviceName(a.device_id) }}</div>
            </li>
          </ul>
        </div>
      </aside>
    </div>
    <LiveRoiModal
      :visible="roiModalOpen"
      :instance="roiModalInstance"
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
const status = ref<any>(null)
const error = ref('')
const nonce = ref(Date.now())
const quadStatus = ref<Record<string, any>>({})
const roiBusy = ref(false)
const roiModalOpen = ref(false)
const roiModalInstance = computed(() => {
  const inst = selected.value
  if (!inst) return null
  // 以实时状态里的 ROI 开关为准，框坐标取实例上的 roi_state
  const open = status.value?.roi_open ?? inst.roi_state?.open
  return { ...inst, roi_state: { ...(inst.roi_state || {}), open: !!open } }
})
let timer: number | undefined

const running = computed(() => instances.value.filter((i) => i.status === 'running'))
const selected = computed(() => instances.value.find((i) => i.id === selectedId.value))
const roiOpen = computed(() => !!(status.value?.roi_open ?? selected.value?.roi_state?.open))
const quadInstances = computed(() => {
  const list = running.value.slice(0, 4)
  while (list.length < 4) list.push({ id: '', name: '空闲画面' })
  return list
})

function streamURL(id: string, kind: 'raw' | 'annotated') {
  if (!id) return ''
  return runtimeBase + '/api/v1/instances/' + id + '/stream/' + (kind === 'raw' ? 'raw' : 'annotated') + '.mjpeg?t=' + nonce.value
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
  },
  emits: ['reconnect', 'pick'],
  setup(props, { emit }) {
    const broken = ref(false)
    const loaded = ref(false)
    watch(() => [props.instanceId, props.kind, props.nonce], () => { broken.value = false; loaded.value = false })
    return () => {
      const src = streamURL(props.instanceId, props.kind === 'raw' ? 'raw' : 'annotated')
      const st: any = props.status
      const live = loaded.value && !broken.value
      const dims = st?.width ? (st.width + '×' + st.height) : '分辨率 --'
      const frames = (st?.processed_frames ?? '--') + ' 帧'
      const targets = (st?.detection_count ?? '--') + ' 目标'
      const metaParts: any[] = []
      ;[dims, frames, targets].forEach((text, i) => {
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
                onLoad: () => { loaded.value = true; broken.value = false },
                onError: () => { broken.value = true; loaded.value = false },
              })
            : h('div', { class: 'player-empty' }, '暂无运行实例'),
          h('div', { class: 'player-badges-tl' }, [
            h('span', { class: 'pill pill-title' }, props.title),
            h('span', { class: ['pill', 'pill-live', live ? 'on' : ''] }, [
              h('i', { class: 'live-dot', 'aria-hidden': 'true' }),
              live ? 'LIVE' : (broken.value ? '断流' : '等待'),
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
    const preferred = running.value.find((i) => (i.name || '').includes('行人')) || running.value[0]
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

async function poll() {
  try {
    await reloadInstances()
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
  nonce.value = Date.now()
  poll()
}

function onSelect() {
  nonce.value = Date.now()
  poll()
}

async function toggleROI() {
  if (!selectedId.value) return
  roiBusy.value = true
  try {
    if (roiOpen.value) {
      await api.closeROI(selectedId.value)
    } else {
      await api.openROI(selectedId.value, {
        source: 'camera_fixed',
        box: { x: 0.04, y: 0.04, width: 0.92, height: 0.92 },
      })
    }
    await poll()
    nonce.value = Date.now()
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

async function onRoiSaved() {
  await poll()
  nonce.value = Date.now()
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
  await poll()
  timer = window.setInterval(poll, 1000)
})
onBeforeUnmount(() => { if (timer) window.clearInterval(timer) })
</script>

<style scoped>
.live-toolbar select { min-width: 220px; width: auto; }
.inline-label { display: flex; align-items: center; gap: 8px; font-size: 13px; color: #334155; }
.seg { display: inline-flex; border: 1px solid #cbd5e1; border-radius: 8px; overflow: hidden; background: #fff; }
.seg button { border: 0; background: transparent; padding: 8px 12px; cursor: pointer; color: #334155; }
.seg button.on { background: #2563eb; color: #fff; }
.live-layout { display: grid; grid-template-columns: minmax(0, 1fr) 320px; gap: 16px; align-items: start; }
.player-grid { display: grid; gap: 12px; }
.player-grid.one { grid-template-columns: 1fr; }
.player-grid.two { grid-template-columns: 1fr 1fr; }
.player-grid.four { grid-template-columns: 1fr 1fr; }
.quad-hint { grid-column: 1 / -1; margin: 0; font-size: 12px; }

/* LivePlayer is rendered with h(), so its inner nodes do not carry this
   component's scope attribute; reach them through :deep(). */
.player-grid :deep(.player) {
  background: #0b1220;
  border-radius: 12px;
  overflow: hidden;
  color: #e2e8f0;
  border: 2px solid transparent;
  transition: border-color .15s ease, box-shadow .15s ease;
}
.player-grid :deep(.player.clickable) { cursor: pointer; }
.player-grid :deep(.player.clickable:hover) { border-color: rgba(96, 165, 250, .7); }
.player-grid :deep(.player.selected) { border-color: #3b82f6; box-shadow: 0 0 0 3px rgba(59, 130, 246, .25); }
.player-grid :deep(.player-stage) { position: relative; background: #020617; aspect-ratio: 16 / 9; display: flex; align-items: center; justify-content: center; }
.player-grid :deep(.player-stage img) { width: 100%; height: 100%; display: block; object-fit: contain; background: #020617; }
.player-grid :deep(.player-empty) { color: #94a3b8; font-size: 14px; }
.player-grid :deep(.player-badges-tl),
.player-grid :deep(.player-badges-tr),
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
.player-grid :deep(.player-badges-tr) { top: 10px; right: 10px; justify-content: flex-end; }
.player-grid :deep(.player-badges-bl) { bottom: 10px; left: 10px; pointer-events: auto; }
.player-grid :deep(.player-badges-br) { bottom: 10px; right: 10px; }
.player-grid :deep(.pill) {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 10px;
  border-radius: 999px;
  background: rgba(15, 23, 42, .62);
  -webkit-backdrop-filter: blur(6px);
  backdrop-filter: blur(6px);
  border: 1px solid rgba(255, 255, 255, .14);
  color: #f8fafc;
  font-size: 12px;
  line-height: 18px;
  white-space: nowrap;
  letter-spacing: .2px;
}
.player-grid :deep(.pill-title) { font-weight: 600; }
.player-grid :deep(.pill-name) { overflow: hidden; text-overflow: ellipsis; max-width: 260px; display: inline-block; }
.player-grid :deep(.pill-live) { font-weight: 700; letter-spacing: .6px; color: #cbd5e1; }
.player-grid :deep(.pill-live.on) { background: rgba(220, 38, 38, .82); border-color: rgba(254, 202, 202, .35); color: #fff; }
.player-grid :deep(.live-dot) { width: 7px; height: 7px; border-radius: 50%; background: #94a3b8; display: inline-block; }
.player-grid :deep(.pill-live.on .live-dot) { background: #fff; box-shadow: 0 0 0 0 rgba(255, 255, 255, .7); animation: live-pulse 1.6s infinite; }
.player-grid :deep(.pill-meta) { gap: 8px; font-variant-numeric: tabular-nums; }
.player-grid :deep(.meta-sep) { opacity: .6; }
.player-grid :deep(.pill-selected) { background: rgba(37, 99, 235, .82); }
.player-grid :deep(.player.compact .pill) { font-size: 11px; padding: 2px 8px; }
.player-grid :deep(.player.compact .pill-name) { max-width: 180px; }
.player-grid :deep(.pill-meta .btn.ghost) { margin-left: 4px; padding: 0 8px; font-size: 12px; }
@keyframes live-pulse {
  0% { box-shadow: 0 0 0 0 rgba(255, 255, 255, .7); }
  70% { box-shadow: 0 0 0 6px rgba(255, 255, 255, 0); }
  100% { box-shadow: 0 0 0 0 rgba(255, 255, 255, 0); }
}
.live-side h3 { margin: 0 0 8px; font-size: 15px; }
.alarm-feed { list-style: none; padding: 0; margin: 0; max-height: 420px; overflow: auto; }
.alarm-feed li { padding: 8px 0; border-bottom: 1px solid #e2e8f0; }
@media (max-width: 1100px) { .live-layout { grid-template-columns: 1fr; } .player-grid.two, .player-grid.four { grid-template-columns: 1fr; } }
.roi-draw-btn { background: #ca8a04; }
.roi-draw-btn:hover { background: #a16207; }
</style>

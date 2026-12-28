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
          <LivePlayer :instance-id="selectedId" :kind="mode === 'raw' ? 'raw' : 'annotated'" :title="mode === 'raw' ? '原始画面' : '标注直播流'" :status="status" :nonce="nonce" @reconnect="reconnect" />
        </div>
        <div v-else-if="layout === 'single' && mode === 'compare'" class="player-grid two">
          <LivePlayer :instance-id="selectedId" kind="raw" title="原始画面" :status="status" :nonce="nonce" @reconnect="reconnect" />
          <LivePlayer :instance-id="selectedId" kind="annotated" title="标注直播流" :status="status" :nonce="nonce" @reconnect="reconnect" />
        </div>
        <div v-else class="player-grid four">
          <LivePlayer
            v-for="inst in quadInstances"
            :key="inst.id + '-' + mode"
            :instance-id="inst.id"
            :kind="mode === 'raw' ? 'raw' : 'annotated'"
            :title="(inst.name || inst.id.slice(0, 8)) + (mode === 'compare' ? ' · 标注' : mode === 'raw' ? ' · 原始' : ' · 标注')"
            :status="inst.id === selectedId ? status : null"
            :nonce="nonce"
            @reconnect="reconnect"
          />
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
  </div>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api, runtimeBase } from '../api/client'

const instances = ref<any[]>([])
const devices = ref<any[]>([])
const selectedId = ref('')
const mode = ref<'annotated' | 'raw' | 'compare'>('annotated')
const layout = ref<'single' | 'quad'>('single')
const status = ref<any>(null)
const error = ref('')
const nonce = ref(Date.now())
const roiBusy = ref(false)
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
    status: { type: Object, default: null },
    nonce: { type: Number, default: 0 },
  },
  emits: ['reconnect'],
  setup(props, { emit }) {
    const broken = ref(false)
    const loaded = ref(false)
    watch(() => [props.instanceId, props.kind, props.nonce], () => { broken.value = false; loaded.value = false })
    return () => {
      const src = streamURL(props.instanceId, props.kind === 'raw' ? 'raw' : 'annotated')
      const st: any = props.status
      return h('div', { class: 'player' }, [
        h('div', { class: 'player-head' }, [
          h('span', props.title),
          h('span', { class: ['live-badge', loaded.value && !broken.value ? 'on' : ''] }, loaded.value && !broken.value ? 'LIVE' : '等待画面'),
        ]),
        props.instanceId
          ? h('img', {
              src,
              alt: props.title,
              onLoad: () => { loaded.value = true; broken.value = false },
              onError: () => { broken.value = true; loaded.value = false },
            })
          : h('div', { class: 'player-empty' }, '暂无运行实例'),
        h('div', { class: 'player-meta' }, [
          h('span', st?.width ? (st.width + '×' + st.height) : '分辨率 --'),
          h('span', '帧 ' + (st?.processed_frames ?? '--')),
          h('span', '目标 ' + (st?.detection_count ?? '--')),
          broken.value ? h('button', { class: 'btn ghost', onClick: () => emit('reconnect') }, '断流，点击重连') : null,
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

async function poll() {
  try {
    await reloadInstances()
    if (!selectedId.value) {
      status.value = null
      return
    }
    status.value = await api.liveStatus(selectedId.value)
    error.value = ''
  } catch (e: any) {
    error.value = e.message || String(e)
  }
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
.player { background: #0b1220; border-radius: 12px; overflow: hidden; color: #e2e8f0; min-height: 280px; display: flex; flex-direction: column; }
.player-head, .player-meta { display: flex; justify-content: space-between; gap: 8px; padding: 8px 12px; font-size: 13px; }
.player img { width: 100%; display: block; background: #020617; min-height: 240px; object-fit: contain; }
.player-empty { min-height: 240px; display: flex; align-items: center; justify-content: center; color: #94a3b8; }
.live-badge { font-size: 12px; border-radius: 999px; padding: 2px 8px; background: #334155; }
.live-badge.on { background: #dc2626; color: white; }
.live-side h3 { margin: 0 0 8px; font-size: 15px; }
.alarm-feed { list-style: none; padding: 0; margin: 0; max-height: 420px; overflow: auto; }
.alarm-feed li { padding: 8px 0; border-bottom: 1px solid #e2e8f0; }
@media (max-width: 1100px) { .live-layout { grid-template-columns: 1fr; } .player-grid.two, .player-grid.four { grid-template-columns: 1fr; } }
</style>


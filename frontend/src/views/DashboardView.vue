<template>
  <div class="dashboard-page">
    <div class="dash-main">
      <div class="dash-top">
        <section class="dcard stat-card">
          <header class="dcard-head"><h3>设备概览</h3><span class="src">devices + 实时画面状态</span></header>
          <div class="stat-grid">
            <div class="stat"><div class="stat-label">总接入</div><div class="stat-value">{{ fmtInt(d?.devices?.total) }}</div></div>
            <div class="stat"><div class="stat-label">在线</div><div class="stat-value c-green">{{ fmtInt(d?.devices?.online) }}</div></div>
            <div class="stat"><div class="stat-label">离线</div><div class="stat-value c-gray">{{ fmtInt(d?.devices?.offline) }}</div></div>
            <div class="stat"><div class="stat-label">异常</div><div class="stat-value c-red">{{ fmtInt(d?.devices?.abnormal) }}</div></div>
          </div>
        </section>

        <section class="dcard chart-card">
          <header class="dcard-head">
            <h3>内存使用率</h3>
            <div class="metric">
              <span class="metric-value">{{ fmtPct(d?.system?.memory_percent) }}</span>
              <span class="delta" :class="deltaClass(d?.delta_60s?.memory)">{{ fmtDelta(d?.delta_60s?.memory, '%') }}</span>
            </div>
          </header>
          <AreaChart :points="series.memory" color="#3b82f6" unit="%" :max="100" />
          <footer class="src-line">来源：{{ memSource }}</footer>
        </section>

        <section class="dcard disk-card">
          <header class="dcard-head"><h3>磁盘使用详情</h3></header>
          <div class="donut-wrap">
            <svg viewBox="0 0 200 200" class="donut">
              <circle cx="100" cy="100" r="78" fill="none" stroke="#1f2a3a" stroke-width="18" />
              <circle v-for="seg in donut" :key="seg.name" cx="100" cy="100" r="78" fill="none" :stroke="seg.color" stroke-width="18"
                :stroke-dasharray="seg.dash" :stroke-dashoffset="seg.offset" transform="rotate(-90 100 100)" stroke-linecap="butt" />
            </svg>
            <div class="donut-center">
              <div class="donut-used">{{ fmtBytes(disk.used_bytes) }}</div>
              <div class="donut-total">共 {{ fmtBytes(disk.total_bytes) }}</div>
            </div>
          </div>
          <ul class="legend">
            <li><span class="dot" style="background:#3b82f6"></span><span class="lg-name">系统与其他</span><span class="lg-val">{{ fmtBytes(disk.used_bytes) }}</span><span class="lg-pct">{{ pctOf(disk.used_bytes, disk.total_bytes) }}</span></li>
            <li><span class="dot" style="background:#f59e0b"></span><span class="lg-name">告警证据（MinIO）</span><span class="lg-val">{{ disk.evidence_ok ? fmtBytes(disk.evidence_bytes) : '—' }}</span><span class="lg-pct">{{ disk.evidence_ok ? (disk.evidence_objects + ' 个对象') : (disk.evidence_error || '') }}</span></li>
            <li><span class="dot" style="background:#334155"></span><span class="lg-name">剩余空间</span><span class="lg-val">{{ fmtBytes(disk.free_bytes) }}</span><span class="lg-pct">{{ pctOf(disk.free_bytes, disk.total_bytes) }}</span></li>
          </ul>
          <p class="src-line">磁盘：statfs("/") 容器根文件系统（Docker 虚拟机磁盘）。告警证据：MinIO 桶对象大小合计，存放于外接扩展盘，单独列出、未计入上方已用空间。</p>
        </section>

        <section class="dcard stat-card">
          <header class="dcard-head"><h3>任务概览</h3><span class="src">workflow-runtime 实例</span></header>
          <div class="stat-grid">
            <div class="stat"><div class="stat-label">任务总数</div><div class="stat-value">{{ fmtInt(d?.tasks?.total) }}</div></div>
            <div class="stat"><div class="stat-label">运行中</div><div class="stat-value c-blue">{{ fmtInt(d?.tasks?.running) }}</div></div>
            <div class="stat"><div class="stat-label">未启动</div><div class="stat-value c-gray">{{ fmtInt(d?.tasks?.idle) }}</div></div>
            <div class="stat"><div class="stat-label">异常</div><div class="stat-value c-red">{{ fmtInt(d?.tasks?.abnormal) }}</div></div>
          </div>
        </section>

        <section class="dcard chart-card">
          <header class="dcard-head">
            <h3>推理吞吐（FPS）</h3>
            <div class="metric">
              <span class="metric-value">{{ fmtNum(d?.inference?.fps, 1) }} <small>FPS</small></span>
              <span class="sub-tag">YOLO11n 多路实时推理</span>
            </div>
          </header>
          <AreaChart :points="series.fps" color="#14b8a6" unit="" />
          <footer class="src-line">来源：运行中实例实时 fps 之和（替代 GPU 指标，容器内无 GPU 传感器）</footer>
        </section>
      </div>

      <div class="dash-bottom">
        <section class="dcard chart-card">
          <header class="dcard-head">
            <h3>CPU 使用率</h3>
            <div class="metric">
              <span class="metric-value">{{ fmtPct(d?.system?.cpu_percent) }}</span>
              <span class="delta" :class="deltaClass(d?.delta_60s?.cpu)">{{ fmtDelta(d?.delta_60s?.cpu, '%') }}</span>
            </div>
          </header>
          <AreaChart :points="series.cpu" color="#3b82f6" unit="%" :max="100" tall />
          <footer class="src-line">来源：/proc/stat 两次采样差值 · 近 60 秒</footer>
        </section>
        <section class="dcard chart-card">
          <header class="dcard-head">
            <h3>CPU 负载（1分钟）</h3>
            <div class="metric">
              <span class="metric-value">{{ fmtNum(d?.system?.load1, 2) }}</span>
              <span class="delta" :class="deltaClass(d?.delta_60s?.load1)">{{ fmtDelta(d?.delta_60s?.load1, '') }}</span>
            </div>
          </header>
          <AreaChart :points="series.load1" color="#22c55e" unit="" tall />
          <footer class="src-line">来源：/proc/loadavg · 近 60 秒</footer>
        </section>
        <section class="dcard chart-card">
          <header class="dcard-head">
            <h3>实时检测目标数</h3>
            <div class="metric">
              <span class="metric-value">{{ fmtInt(d?.inference?.detections) }}</span>
              <span class="sub-tag">{{ fmtInt(d?.inference?.running_instances) }} 路运行中</span>
            </div>
          </header>
          <AreaChart :points="series.detections" color="#f59e0b" unit="" tall integer />
          <footer class="src-line">来源：运行中实例当前帧 detection_count 之和 · 近 60 秒</footer>
        </section>
        <section class="dcard chart-card">
          <header class="dcard-head">
            <h3>近 24 小时告警分布（按类别）</h3>
            <span class="src">共 {{ fmtInt(d?.alarms_24h?.total) }} 条 · alarm_records</span>
          </header>
          <div v-if="labels.length" class="bars">
            <div v-for="l in labels" :key="l.label" class="bar-row">
              <span class="bar-label"><i class="dot" :style="{ background: labelColor(l.label) }"></i>{{ l.label }}</span>
              <span class="bar-track"><span class="bar-fill" :style="{ width: barWidth(l.count), background: labelColor(l.label) }"></span></span>
              <span class="bar-count">{{ l.count }}</span>
              <span class="bar-ratio">{{ (l.ratio * 100).toFixed(1) }}%</span>
            </div>
          </div>
          <div v-else class="empty-dark">近 24 小时暂无告警</div>
        </section>
      </div>
      <div v-if="loadError" class="dash-error">看板数据加载失败：{{ loadError }}</div>
    </div>

    <aside class="dash-side dcard">
      <header class="dcard-head side-head">
        <h3>事件告警</h3>
        <RouterLink class="view-all" to="/alarms">查看全部 →</RouterLink>
      </header>
      <div class="event-list">
        <button v-for="a in recent" :key="a.id" class="event-item" type="button" @click="openDetail(a)">
          <div class="event-info">
            <div class="event-title"><i class="dot" :style="{ background: labelColor(a.label) }"></i><b>{{ a.label }}</b><span class="conf">{{ fmtConf(a.confidence) }}</span></div>
            <div class="event-sub">{{ a.device_name || '未知设备' }}</div>
            <div class="event-sub">{{ a.workflow_name || a.instance_name || '未知流程' }}</div>
            <div class="event-time">{{ fmtShort(a.created_at) }}</div>
          </div>
          <img v-if="a.has_snapshot" class="event-thumb" :src="'/api/v1/alarms/' + a.id + '/snapshot.jpg'" alt="告警抓拍" loading="lazy" />
          <div v-else class="event-thumb empty-thumb">无图</div>
        </button>
        <div v-if="!recent.length && d" class="empty-dark">暂无告警记录</div>
      </div>
    </aside>

    <div v-if="detailOpen" class="modal-mask" @click.self="detailOpen = false">
      <div class="modal" role="dialog" aria-label="告警详情">
        <header class="modal-head"><h3>告警详情</h3><button class="modal-close" type="button" @click="detailOpen = false">×</button></header>
        <div class="modal-body">
          <div v-if="detailError" class="dash-error">{{ detailError }}</div>
          <template v-if="detail">
            <div class="snapshot-box">
              <img v-if="detail.has_snapshot" :src="'/api/v1/alarms/' + detail.id + '/snapshot.jpg'" alt="告警抓拍图" />
              <div v-else class="empty-dark">该告警没有保存抓拍图</div>
            </div>
            <dl class="meta-grid">
              <dt>触发时间</dt><dd>{{ fmtFull(detail.created_at) }}（北京时间）</dd>
              <dt>告警类别</dt><dd><i class="dot" :style="{ background: labelColor(detail.label) }"></i> {{ detail.label }}</dd>
              <dt>置信度</dt><dd>{{ fmtConf(detail.confidence) }}</dd>
              <dt>设备</dt><dd>{{ detail.device_name || '未知设备' }}</dd>
              <dt>所属流程</dt><dd>{{ detail.workflow_name || '未知流程' }}</dd>
              <dt>运行实例</dt><dd>{{ detail.instance_name || '未命名实例' }}</dd>
              <dt>ROI 状态</dt><dd>{{ detail.roi_hit ? '命中 ROI（开框）' : '未命中 / 未启用 ROI' }}</dd>
              <dt>推送状态</dt><dd>{{ pushLabel(detail.push_status) }}<span v-if="detail.push_error" class="muted-dark">（{{ detail.push_error }}）</span></dd>
            </dl>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onMounted, onUnmounted, ref, type PropType } from 'vue'
import { api } from '../api/client'

type Pt = { t: number; v: number }

const d = ref<any | null>(null)
const loadError = ref('')
let timer: number | undefined
let inflight = false

const series = computed(() => ({
  cpu: (d.value?.series?.cpu || []) as Pt[],
  memory: (d.value?.series?.memory || []) as Pt[],
  load1: (d.value?.series?.load1 || []) as Pt[],
  fps: (d.value?.series?.fps || []) as Pt[],
  detections: (d.value?.series?.detections || []) as Pt[],
}))
const disk = computed(() => d.value?.disk || {})
const labels = computed<any[]>(() => d.value?.alarms_24h?.by_label || [])
const recent = computed<any[]>(() => d.value?.recent_alarms || [])
const memSource = computed(() => {
  const s = d.value?.system
  if (!s) return '/proc/meminfo'
  return '/proc/meminfo · 已用 ' + fmtBytes(s.memory_used) + ' / ' + fmtBytes(s.memory_total)
})

const detailOpen = ref(false)
const detail = ref<any | null>(null)
const detailError = ref('')

async function load() {
  if (inflight) return
  inflight = true
  try {
    d.value = await api.dashboardOverview()
    loadError.value = ''
  } catch (e: any) {
    loadError.value = e.message || String(e)
  } finally {
    inflight = false
  }
}

async function openDetail(a: any) {
  detailOpen.value = true
  detail.value = a
  detailError.value = ''
  try {
    detail.value = await api.getAlarmRecord(a.id)
  } catch (e: any) {
    detailError.value = e.message || String(e)
  }
}

function fmtInt(v: any) { return v === undefined || v === null ? '—' : String(Math.round(Number(v))) }
function fmtNum(v: any, n = 1) { return v === undefined || v === null ? '—' : Number(v).toFixed(n) }
function fmtPct(v: any) { return v === undefined || v === null ? '—' : Number(v).toFixed(1) + '%' }
function fmtConf(v: any) { const n = Number(v); return Number.isFinite(n) ? n.toFixed(2) : '-' }
function fmtDelta(v: any, unit: string) {
  if (v === undefined || v === null) return '近 60 秒 —'
  const n = Number(v)
  return '近 60 秒 ' + (n > 0 ? '+' : '') + n.toFixed(unit === '%' ? 1 : 2) + unit
}
function deltaClass(v: any) { const n = Number(v); return !Number.isFinite(n) || n === 0 ? '' : n > 0 ? 'up' : 'down' }
function fmtBytes(v: any) {
  const n = Number(v)
  if (!Number.isFinite(n) || v === undefined || v === null) return '—'
  const gb = n / 1024 ** 3
  if (gb >= 1024) return (gb / 1024).toFixed(2) + ' TB'
  if (gb >= 1) return gb.toFixed(1) + ' GB'
  return (n / 1024 ** 2).toFixed(1) + ' MB'
}
function pctOf(a: any, b: any) {
  const x = Number(a), y = Number(b)
  return y > 0 && Number.isFinite(x) ? ((x / y) * 100).toFixed(1) + '%' : '—'
}
function parts(v: string) {
  const dt = new Date(v)
  const p = new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).formatToParts(dt)
  const g = (t: string) => p.find(x => x.type === t)?.value || ''
  return { y: g('year'), mo: g('month'), d: g('day'), h: g('hour') === '24' ? '00' : g('hour'), mi: g('minute'), s: g('second') }
}
function fmtShort(v: string) { if (!v) return '-'; const p = parts(v); return p.mo + '-' + p.d + ' ' + p.h + ':' + p.mi + ':' + p.s }
function fmtFull(v: string) { if (!v) return '-'; const p = parts(v); return p.y + '-' + p.mo + '-' + p.d + ' ' + p.h + ':' + p.mi + ':' + p.s }
function pushLabel(s: string) {
  return ({ pushed: '已推送', failed: '推送失败', skipped: '已跳过', recorded: '仅记录' } as Record<string, string>)[s] || s || '-'
}
function labelColor(label: string) {
  if (!label) return '#94a3b8'
  if (label.includes('人') && !label.includes('自行车')) return '#22c55e'
  if (['小汽车', '货车', '公交车', '汽车', '卡车'].some(k => label.includes(k))) return '#3b82f6'
  if (['自行车', '电动车', '摩托车'].some(k => label.includes(k))) return '#f59e0b'
  return '#a78bfa'
}
function barWidth(c: number) {
  const max = Math.max(1, ...labels.value.map(l => Number(l.count) || 0))
  return Math.max(2, (Number(c) / max) * 100) + '%'
}

const donut = computed(() => {
  const total = Number(disk.value.total_bytes) || 0
  const used = Number(disk.value.used_bytes) || 0
  const free = Number(disk.value.free_bytes) || 0
  const C = 2 * Math.PI * 78
  if (!total) return []
  const segs = [
    { name: 'used', value: used, color: '#3b82f6' },
    { name: 'free', value: free, color: '#334155' },
  ]
  let acc = 0
  return segs.map(s => {
    const len = (s.value / total) * C
    const seg = { ...s, dash: len.toFixed(2) + ' ' + (C - len).toFixed(2), offset: (-acc).toFixed(2) }
    acc += len
    return seg
  })
})

// 平滑面积折线图（SVG，Catmull-Rom 转三次贝塞尔）
const AreaChart = defineComponent({
  name: 'AreaChart',
  props: {
    points: { type: Array as PropType<Pt[]>, default: () => [] },
    color: { type: String, default: '#3b82f6' },
    unit: { type: String, default: '' },
    max: { type: Number, default: 0 },
    tall: { type: Boolean, default: false },
    integer: { type: Boolean, default: false },
  },
  setup(props) {
    const gid = 'g' + Math.random().toString(36).slice(2, 9)
    return () => {
      const W = 400, H = props.tall ? 150 : 110
      const padL = 34, padR = 8, padT = 8, padB = 18
      const pts = props.points || []
      const iw = W - padL - padR, ih = H - padT - padB
      const vals = pts.map(p => Number(p.v) || 0)
      let top = props.max > 0 ? props.max : Math.max(1, ...vals) * 1.25
      if (props.integer) top = Math.max(2, Math.ceil(top))
      const now = pts.length ? pts[pts.length - 1].t : Date.now()
      const start = now - 60000
      const xy = pts.map(p => {
        const x = padL + Math.min(1, Math.max(0, (p.t - start) / 60000)) * iw
        const y = padT + ih - Math.min(1, Math.max(0, (Number(p.v) || 0) / top)) * ih
        return [x, y]
      })
      const smooth = (arr: number[][]) => {
        if (arr.length < 2) return ''
        let path = 'M' + arr[0][0].toFixed(1) + ',' + arr[0][1].toFixed(1)
        for (let i = 0; i < arr.length - 1; i++) {
          const p0 = arr[i - 1] || arr[i], p1 = arr[i], p2 = arr[i + 1], p3 = arr[i + 2] || p2
          const c1x = p1[0] + (p2[0] - p0[0]) / 6, c1y = p1[1] + (p2[1] - p0[1]) / 6
          const c2x = p2[0] - (p3[0] - p1[0]) / 6, c2y = p2[1] - (p3[1] - p1[1]) / 6
          path += ' C' + c1x.toFixed(1) + ',' + c1y.toFixed(1) + ' ' + c2x.toFixed(1) + ',' + c2y.toFixed(1) + ' ' + p2[0].toFixed(1) + ',' + p2[1].toFixed(1)
        }
        return path
      }
      const line = smooth(xy)
      const base = padT + ih
      const area = xy.length >= 2 ? line + ' L' + xy[xy.length - 1][0].toFixed(1) + ',' + base + ' L' + xy[0][0].toFixed(1) + ',' + base + ' Z' : ''
      const fmtAxis = (v: number) => (props.integer ? String(Math.round(v)) : props.max === 100 ? String(Math.round(v)) : v >= 10 ? v.toFixed(0) : v.toFixed(1))
      const children: any[] = [
        h('defs', [h('linearGradient', { id: gid, x1: 0, y1: 0, x2: 0, y2: 1 }, [
          h('stop', { offset: '0%', 'stop-color': props.color, 'stop-opacity': 0.38 }),
          h('stop', { offset: '100%', 'stop-color': props.color, 'stop-opacity': 0.02 }),
        ])]),
      ]
      for (const f of [0, 0.5, 1]) {
        const y = padT + ih * f
        children.push(h('line', { x1: padL, x2: W - padR, y1: y, y2: y, stroke: '#243041', 'stroke-dasharray': '3 4' }))
        children.push(h('text', { x: padL - 6, y: y + 3.5, 'text-anchor': 'end', fill: '#64748b', 'font-size': 9 }, fmtAxis(top * (1 - f)) + props.unit))
      }
      for (const [f, label, anchor] of [[0, '-60s', 'start'], [0.5, '-30s', 'middle'], [1, '现在', 'end']] as [number, string, string][]) {
        children.push(h('text', { x: padL + iw * f, y: H - 4, 'text-anchor': anchor, fill: '#64748b', 'font-size': 9 }, label))
      }
      if (area) children.push(h('path', { d: area, fill: 'url(#' + gid + ')' }))
      if (line) children.push(h('path', { d: line, fill: 'none', stroke: props.color, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }))
      if (xy.length) {
        const last = xy[xy.length - 1]
        children.push(h('circle', { cx: last[0], cy: last[1], r: 3, fill: props.color, stroke: '#161d27', 'stroke-width': 1.5 }))
      }
      if (xy.length < 2) children.push(h('text', { x: padL + iw / 2, y: padT + ih / 2, 'text-anchor': 'middle', fill: '#64748b', 'font-size': 10 }, '采样中…'))
      return h('svg', { viewBox: '0 0 ' + W + ' ' + H, class: 'area-chart', preserveAspectRatio: 'none' }, children)
    }
  },
})

onMounted(() => {
  load()
  timer = window.setInterval(load, 3000)
})
onUnmounted(() => { if (timer) window.clearInterval(timer) })
</script>
<style scoped>
.dashboard-page {
  display: grid;
  grid-template-columns: minmax(0, 72fr) minmax(300px, 28fr);
  gap: 14px;
  height: calc(100vh - 28px);
  min-height: 760px;
  color: #e5e7eb;
}
.dash-main { display: grid; grid-template-rows: minmax(0, 1.08fr) minmax(0, 1fr); gap: 14px; min-height: 0; }
.dash-top {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 1.15fr) minmax(0, 0.95fr);
  grid-template-rows: minmax(0, 0.8fr) minmax(0, 1.2fr);
  gap: 14px;
  min-height: 0;
}
.disk-card { grid-column: 3; grid-row: 1 / span 2; display: flex; flex-direction: column; }
.dash-bottom { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); grid-template-rows: repeat(2, minmax(0, 1fr)); gap: 14px; min-height: 0; }
.dcard {
  background: #161d27;
  border: 1px solid #243041;
  border-radius: 12px;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.25);
  padding: 14px 16px;
  min-height: 0;
  min-width: 0;
  overflow: hidden;
}
.dcard-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 8px; }
.dcard-head h3 { margin: 0; font-size: 15px; font-weight: 600; color: #f1f5f9; white-space: nowrap; }
.src { font-size: 11px; color: #64748b; }
.src-line { margin: 4px 0 0; font-size: 11px; color: #64748b; line-height: 1.4; }
.stat-card { display: flex; flex-direction: column; justify-content: space-between; }
.stat-grid { display: grid; grid-template-columns: repeat(4, 1fr); gap: 8px; flex: 1; align-items: center; }
.stat-label { font-size: 13px; color: #94a3b8; margin-bottom: 6px; }
.stat-value { font-size: 32px; font-weight: 700; color: #f8fafc; line-height: 1; font-variant-numeric: tabular-nums; }
.c-green { color: #22c55e; } .c-gray { color: #94a3b8; } .c-red { color: #ef4444; } .c-blue { color: #3b82f6; }
.chart-card { display: flex; flex-direction: column; }
.metric { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; justify-content: flex-end; }
.metric-value { font-size: 24px; font-weight: 700; color: #f8fafc; font-variant-numeric: tabular-nums; }
.metric-value small { font-size: 12px; color: #94a3b8; font-weight: 500; }
.delta { font-size: 11px; padding: 2px 6px; border-radius: 999px; background: #1f2a3a; color: #94a3b8; white-space: nowrap; }
.delta.up { color: #fca5a5; background: rgba(239, 68, 68, 0.12); }
.delta.down { color: #86efac; background: rgba(34, 197, 94, 0.12); }
.sub-tag { font-size: 11px; color: #5eead4; background: rgba(20, 184, 166, 0.12); padding: 2px 8px; border-radius: 999px; white-space: nowrap; }
.chart-card :deep(.area-chart) { width: 100%; flex: 1; min-height: 0; display: block; }
.donut-wrap { position: relative; width: min(100%, 230px); aspect-ratio: 1; margin: 4px auto 8px; flex: 0 1 auto; }
.donut { width: 100%; height: 100%; }
.donut-center { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; }
.donut-used { font-size: 26px; font-weight: 700; color: #f8fafc; }
.donut-total { font-size: 12px; color: #94a3b8; margin-top: 2px; }
.legend { list-style: none; padding: 0; margin: 4px 0 6px; display: flex; flex-direction: column; gap: 8px; }
.legend li { display: grid; grid-template-columns: 10px 1fr auto auto; gap: 8px; align-items: center; font-size: 13px; }
.lg-name { color: #cbd5e1; } .lg-val { color: #f1f5f9; font-variant-numeric: tabular-nums; } .lg-pct { color: #64748b; font-size: 12px; min-width: 52px; text-align: right; }
.dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; flex: 0 0 8px; }
.bars { display: flex; flex-direction: column; gap: 8px; justify-content: center; flex: 1; }
.bar-row { display: grid; grid-template-columns: 84px 1fr 52px 52px; gap: 10px; align-items: center; font-size: 13px; }
.bar-label { display: flex; align-items: center; gap: 6px; color: #cbd5e1; }
.bar-track { height: 10px; background: #1f2a3a; border-radius: 999px; overflow: hidden; }
.bar-fill { display: block; height: 100%; border-radius: 999px; transition: width 0.4s ease; }
.bar-count { text-align: right; color: #f1f5f9; font-variant-numeric: tabular-nums; }
.bar-ratio { text-align: right; color: #64748b; font-size: 12px; }
.dash-side { display: flex; flex-direction: column; padding: 14px 12px; }
.side-head { padding: 0 4px; }
.view-all { font-size: 12px; color: #60a5fa; }
.event-list { overflow-y: auto; display: flex; flex-direction: column; gap: 8px; padding-right: 2px; min-height: 0; }
.event-list::-webkit-scrollbar { width: 6px; }
.event-list::-webkit-scrollbar-thumb { background: #243041; border-radius: 3px; }
.event-item {
  display: flex; justify-content: space-between; align-items: center; gap: 10px;
  width: 100%; text-align: left; cursor: pointer;
  background: #111821; border: 1px solid #1f2a3a; border-radius: 10px; padding: 8px 10px; color: inherit;
}
.event-item:hover { border-color: #3b82f6; background: #131c28; }
.event-info { min-width: 0; flex: 1; }
.event-title { display: flex; align-items: center; gap: 6px; font-size: 14px; color: #f1f5f9; }
.conf { color: #94a3b8; font-variant-numeric: tabular-nums; }
.event-sub { font-size: 12px; color: #94a3b8; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; margin-top: 2px; }
.event-time { font-size: 11px; color: #64748b; margin-top: 3px; font-variant-numeric: tabular-nums; }
.event-thumb { width: 88px; height: 54px; object-fit: cover; border-radius: 6px; background: #0b1016; border: 1px solid #243041; flex: 0 0 88px; }
.empty-thumb { display: flex; align-items: center; justify-content: center; color: #64748b; font-size: 11px; }
.empty-dark { color: #64748b; font-size: 13px; text-align: center; padding: 20px 0; }
.dash-error { color: #fca5a5; font-size: 12px; margin-top: 6px; }
.modal-mask { position: fixed; inset: 0; background: rgba(2, 6, 12, 0.7); display: flex; align-items: center; justify-content: center; z-index: 50; }
.modal { width: min(860px, 92vw); max-height: 90vh; overflow: auto; background: #161d27; border: 1px solid #243041; border-radius: 12px; color: #e5e7eb; box-shadow: 0 20px 60px rgba(0,0,0,0.5); }
.modal-head { display: flex; justify-content: space-between; align-items: center; padding: 14px 18px; border-bottom: 1px solid #243041; }
.modal-head h3 { margin: 0; font-size: 16px; }
.modal-close { background: transparent; border: 0; color: #94a3b8; font-size: 22px; cursor: pointer; line-height: 1; }
.modal-body { padding: 16px 18px; }
.snapshot-box { background: #0b1016; border-radius: 8px; padding: 6px; text-align: center; }
.snapshot-box img { max-width: 100%; max-height: 460px; display: inline-block; border-radius: 4px; }
.meta-grid { display: grid; grid-template-columns: 88px 1fr 88px 1fr; gap: 10px 12px; margin: 14px 0 0; font-size: 14px; }
.meta-grid dt { color: #64748b; } .meta-grid dd { margin: 0; word-break: break-all; }
.muted-dark { color: #94a3b8; margin-left: 4px; }
@media (max-width: 1200px) {
  .dashboard-page { grid-template-columns: 1fr; height: auto; }
  .dash-side { max-height: 600px; }
}
</style>

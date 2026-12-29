<template>
  <div>
    <div class="page-header">
      <div>
        <h2>告警记录</h2>
        <p class="muted" style="margin:4px 0 0">所有运行实例触发的告警都会持久化保存，可按关键词、设备、流程、推送状态筛选并查看抓拍详情。</p>
      </div>
      <button class="btn secondary" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
    </div>

    <div class="card">
      <div class="filter-bar alarm-filter-bar">
        <div class="search-field">
          <input class="search-box" v-model="filters.q" placeholder="搜索关键词 / 标签 / 实例 / 设备" />
          <button v-if="filters.q" type="button" class="search-clear" aria-label="清空关键词" @click="filters.q = ''">×</button>
        </div>
        <select v-model="filters.device_id">
          <option value="">全部设备</option>
          <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
        <select v-model="filters.workflow_id">
          <option value="">全部流程</option>
          <option v-for="w in workflows" :key="w.id" :value="w.id">{{ w.name }}</option>
        </select>
        <select v-model="filters.push_status">
          <option value="">全部推送状态</option>
          <option value="pushed">已推送</option>
          <option value="failed">推送失败</option>
          <option value="skipped">已跳过</option>
          <option value="recorded">仅记录</option>
        </select>
        <label class="time-filter">开始
          <input type="datetime-local" v-model="filters.start_time" step="1" />
        </label>
        <label class="time-filter">结束
          <input type="datetime-local" v-model="filters.end_time" step="1" />
        </label>
        <button class="btn" @click="search">查询</button>
        <button class="btn ghost" @click="resetFilters">重置</button>
      </div>

      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!items.length && !loading" class="empty-state">暂无符合条件的告警记录。</div>
      <table v-else class="alarm-table">
        <thead>
          <tr>
            <th>触发时间</th>
            <th>抓拍</th>
            <th>告警标签</th>
            <th>置信度</th>
            <th>设备</th>
            <th>所属流程 / 实例</th>
            <th>ROI</th>
            <th>推送状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in items" :key="a.id">
            <td class="nowrap">{{ fmtTime(a.created_at) }}</td>
            <td>
              <img v-if="a.has_snapshot" class="thumb" :src="snapshotUrl(a)" alt="告警抓拍" loading="lazy" @click="openDetail(a)" />
              <span v-else class="muted">无</span>
            </td>
            <td><span class="tag label-tag">{{ a.label }}</span></td>
            <td>{{ fmtConf(a.confidence) }}</td>
            <td>{{ a.device_name || '未知设备' }}</td>
            <td>
              <div>{{ a.workflow_name || '未知流程' }}</div>
              <div class="muted">{{ a.instance_name || '未命名实例' }}</div>
            </td>
            <td><span class="tag" :class="a.roi_hit ? 'ok' : ''">{{ a.roi_hit ? '命中 ROI' : '未启用 ROI' }}</span></td>
            <td><span class="tag" :class="pushClass(a.push_status)">{{ pushLabel(a.push_status) }}</span></td>
            <td><button class="btn secondary" @click="openDetail(a)">查看详情</button></td>
          </tr>
        </tbody>
      </table>
      <ListPager
        :page="page"
        :page-size="pageSize"
        :total="total"
        @update:page="onPage"
        @update:page-size="onPageSize"
      />
    </div>

    <ModalDialog :open="detailOpen" title="告警详情" @cancel="detailOpen = false">
      <div v-if="detailError" class="banner error">{{ detailError }}</div>
      <div v-else-if="detail" class="alarm-detail">
        <div class="snapshot-box">
          <img v-if="detail.has_snapshot" :src="snapshotUrl(detail)" alt="告警抓拍图" />
          <div v-else class="empty-state">该告警没有保存抓拍图</div>
        </div>
        <dl class="meta-grid">
          <dt>触发时间</dt><dd>{{ fmtTime(detail.created_at) }}</dd>
          <dt>告警标签</dt><dd><span class="tag label-tag">{{ detail.label }}</span></dd>
          <dt>置信度</dt><dd>{{ fmtConf(detail.confidence) }}</dd>
          <dt>设备</dt><dd>{{ detail.device_name || '未知设备' }}</dd>
          <dt>所属流程</dt><dd>{{ detail.workflow_name || '未知流程' }}</dd>
          <dt>运行实例</dt><dd>{{ detail.instance_name || '未命名实例' }}</dd>
          <dt>ROI 状态</dt><dd>{{ detail.roi_hit ? '命中 ROI（开框）' : '未启用 ROI' }}</dd>
          <dt>监控范围</dt><dd>{{ detail.scope_open ? '范围内' : '未开启范围限制' }}</dd>
          <dt>推送目标</dt><dd>{{ detail.push_target || '未配置推送地址' }}</dd>
          <dt>推送状态</dt><dd><span class="tag" :class="pushClass(detail.push_status)">{{ pushLabel(detail.push_status) }}</span></dd>
          <dt>推送说明</dt><dd>{{ detail.push_error || (detail.push_status === 'pushed' ? '推送成功' : '-') }}</dd>
          <dt>告警 ID</dt><dd class="mono">{{ detail.id }}</dd>
        </dl>

        <h4>检测目标与坐标</h4>
        <table v-if="detections.length" class="det-table">
          <thead><tr><th>#</th><th>标签</th><th>置信度</th><th>x</th><th>y</th><th>宽</th><th>高</th><th>触发告警</th></tr></thead>
          <tbody>
            <tr v-for="(d, i) in detections" :key="i" :class="{ triggered: d.triggered }">
              <td>{{ i + 1 }}</td>
              <td>{{ d.label }}</td>
              <td>{{ fmtConf(d.confidence) }}</td>
              <td>{{ fmtCoord(d.bbox?.x) }}</td>
              <td>{{ fmtCoord(d.bbox?.y) }}</td>
              <td>{{ fmtCoord(d.bbox?.width) }}</td>
              <td>{{ fmtCoord(d.bbox?.height) }}</td>
              <td>{{ d.triggered ? '是' : '' }}</td>
            </tr>
          </tbody>
        </table>
        <p v-else class="muted">无检测目标明细</p>
        <p class="muted" style="margin-top:6px">坐标为相对画面宽高的归一化值（0–1）。</p>

        <div v-if="detail.video_url" style="margin-top:12px">
          <h4>告警片段</h4>
          <video class="clip" :src="detail.video_url" controls preload="metadata"></video>
        </div>
      </div>
      <div v-else class="muted">加载中…</div>
      <template #footer>
        <button class="btn secondary" type="button" @click="detailOpen = false">关闭</button>
      </template>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'
import ListPager from '../components/ListPager.vue'

const items = ref<any[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(10)
const loading = ref(false)
const loadError = ref('')
const devices = ref<any[]>([])
const workflows = ref<any[]>([])
const filters = reactive({ q: '', device_id: '', workflow_id: '', push_status: '', start_time: '', end_time: '' })

const detailOpen = ref(false)
const detail = ref<any | null>(null)
const detailError = ref('')
let timer: number | undefined

const detections = computed<any[]>(() => {
  const d = detail.value?.detections
  if (Array.isArray(d)) return d
  if (detail.value?.bbox) return [{ label: detail.value.label, confidence: detail.value.confidence, bbox: detail.value.bbox, triggered: true }]
  return []
})

function fmtTime(v: string) {
  if (!v) return '-'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  const parts = new Intl.DateTimeFormat('zh-CN', {
    timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
  }).formatToParts(d)
  const get = (t: string) => parts.find(p => p.type === t)?.value || ''
  const hour = get('hour') === '24' ? '00' : get('hour')
  return get('year') + '-' + get('month') + '-' + get('day') + ' ' + hour + ':' + get('minute') + ':' + get('second')
}
function fmtConf(v: any) {
  const n = Number(v)
  return Number.isFinite(n) ? n.toFixed(2) : '-'
}
function fmtCoord(v: any) {
  const n = Number(v)
  return Number.isFinite(n) ? n.toFixed(3) : '-'
}
function pushLabel(s: string) {
  return ({ pushed: '已推送', failed: '推送失败', skipped: '已跳过', recorded: '仅记录' } as Record<string, string>)[s] || s || '-'
}
function pushClass(s: string) {
  if (s === 'pushed') return 'ok'
  if (s === 'skipped' || s === 'recorded') return 'warn'
  if (s === 'failed') return 'bad'
  return ''
}
function snapshotUrl(a: any) {
  return a.evidence_url || ('/api/v1/alarms/' + a.id + '/snapshot.jpg')
}
function localInputToParam(v: string) {
  // datetime-local 输入的是本机本地时间；转成带时区的 ISO，后端按绝对时间比较
  if (!v) return ''
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString()
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const params = new URLSearchParams()
    params.set('page', String(page.value))
    params.set('page_size', String(pageSize.value))
    if (filters.q.trim()) params.set('q', filters.q.trim())
    if (filters.device_id) params.set('device_id', filters.device_id)
    if (filters.workflow_id) params.set('workflow_id', filters.workflow_id)
    if (filters.push_status) params.set('push_status', filters.push_status)
    const st = localInputToParam(filters.start_time)
    const et = localInputToParam(filters.end_time)
    if (st) params.set('start_time', st)
    if (et) params.set('end_time', et)
    const res = await api.listAlarmRecords(params.toString())
    items.value = res.items || []
    total.value = res.total || 0
    const pageCount = Math.max(1, Math.ceil(total.value / pageSize.value))
    if (page.value > pageCount) {
      page.value = pageCount
      loading.value = false
      return load()
    }
  } catch (e: any) {
    loadError.value = e.message || String(e)
  } finally {
    loading.value = false
  }
}
function search() { page.value = 1; load() }
let filterTimer: number | undefined
watch(
  () => [filters.q, filters.device_id, filters.workflow_id, filters.push_status, filters.start_time, filters.end_time],
  () => {
    if (filterTimer) window.clearTimeout(filterTimer)
    filterTimer = window.setTimeout(() => search(), 280)
  },
)
function resetFilters() {
  filters.q = ''; filters.device_id = ''; filters.workflow_id = ''; filters.push_status = ''; filters.start_time = ''; filters.end_time = ''
  search()
}
function onPage(p: number) { page.value = p; load() }
function onPageSize(s: number) { pageSize.value = s; page.value = 1; load() }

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

onMounted(async () => {
  try { devices.value = await api.listDevices() } catch { devices.value = [] }
  try { workflows.value = await api.listWorkflows() } catch { workflows.value = [] }
  await load()
  timer = window.setInterval(() => { if (!detailOpen.value) load() }, 10000)
})
onUnmounted(() => { if (timer) window.clearInterval(timer) })
</script>

<style scoped>
.filter-bar { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; margin-bottom: 14px; }
.filter-bar select { width: auto; min-width: 140px; }
.time-filter { display: inline-flex; flex-direction: row; align-items: center; gap: 6px; font-size: 13px; color: #475569; }
.time-filter input { width: auto; }
.alarm-table td { vertical-align: middle; }
.nowrap { white-space: nowrap; }
.thumb { width: 112px; height: 63px; object-fit: contain; border-radius: 4px; border: 1px solid #e2e8f0; cursor: pointer; display: block; background: #f1f5f9; }
.label-tag { background: #ede9fe; color: #5b21b6; }
.tag.bad { background: #fee2e2; color: #991b1b; }
.alarm-detail h4 { margin: 14px 0 8px; }
.snapshot-box { background: #0f172a; border-radius: 8px; padding: 6px; text-align: center; }
.snapshot-box img { max-width: 100%; max-height: 420px; display: inline-block; }
.meta-grid { display: grid; grid-template-columns: 96px 1fr 96px 1fr; gap: 8px 12px; margin: 14px 0 0; font-size: 14px; }
.meta-grid dt { color: #64748b; }
.meta-grid dd { margin: 0; word-break: break-all; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.det-table tr.triggered td { background: #f5f3ff; }
.clip { width: 100%; max-height: 360px; background: #000; border-radius: 6px; }
</style>

<style scoped>
.alarm-filter-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  align-items: center;
}
.alarm-filter-bar .search-field {
  flex: 1 1 240px;
  max-width: 320px;
  min-width: 220px;
}
.alarm-filter-bar select {
  width: auto;
  min-width: 140px;
  flex: 0 0 auto;
}
.alarm-filter-bar .time-filter { flex: 0 0 auto; }
.alarm-filter-bar .time-filter input {
  width: 210px;
  min-width: 210px;
}
.alarm-filter-bar .btn {
  width: auto;
  flex: 0 0 auto;
  white-space: nowrap;
}
</style>

<template>
  <div>
    <div class="page-header">
      <div>
        <h2>设备注册</h2>
        <p class="muted" style="margin:4px 0 0">按设备类型维护通道。视频/无人车登记流地址；服务器通过平台 Prometheus 连接采集，设备只登记实例标识。</p>
      </div>
      <button class="btn" @click="openCreate">新增设备</button>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>
    <div class="card">
      <div class="list-filter-bar">
        <div class="search-field">
          <input class="search-box" v-model="q" placeholder="搜索名称 / 类型" />
          <button v-if="q" type="button" class="search-clear" aria-label="清空关键词" @click="q = ''">×</button>
        </div>
        <select v-model="typeFilter" aria-label="按设备类型筛选">
          <option value="all">全部类型</option>
          <option value="camera">摄像头</option>
          <option value="drone">无人机</option>
          <option value="server">服务器</option>
        </select>
        <select v-model="enabledFilter" aria-label="按启用状态筛选">
          <option value="all">全部启用状态</option>
          <option value="enabled">已启用</option>
          <option value="disabled">已停用</option>
        </select>
        <button v-if="q || typeFilter !== 'all' || enabledFilter !== 'all'" type="button" class="btn ghost filter-reset" @click="resetDeviceFilters">重置</button>
        <span class="muted">共 {{ filtered.length }} 条</span>
      </div>
      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">
        <template v-if="items.length">
          没有符合条件的结果。
          <button type="button" class="btn ghost" @click="resetDeviceFilters">重置</button>
        </template>
        <template v-else>暂无设备。点击「新增设备」登记。</template>
      </div>
      <table v-else>
        <thead><tr><th>名称</th><th>类型</th><th>通道摘要</th><th>启用</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="d in paged" :key="d.id">
            <td>{{ d.name }}</td>
            <td>{{ typeLabel(d.type) }}</td>
            <td class="muted">{{ channelSummary(d) }}</td>
            <td><span class="tag" :class="d.enabled?'ok':''">{{ d.enabled ? '是' : '否' }}</span></td>
            <td class="row">
              <button class="btn secondary" @click="openEdit(d)">编辑</button>
              <button class="btn ghost" @click="toggle(d)">{{ d.enabled ? '停用' : '启用' }}</button>
              <button class="btn danger" @click="remove(d)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <ListPager
        v-model:page="page"
        v-model:page-size="pageSize"
        :total="filtered.length"
      />
    </div>

    <ModalDialog :open="open" :title="editingId ? '编辑设备' : '新增设备'" :saving="saving" @cancel="close" @confirm="save">
      <div class="form-grid">
        <label>名称<input v-model="form.name" /></label>
        <label>类型
          <select v-model="form.type" @change="onTypeChange">
            <option value="drone">无人机</option>
            <option value="camera">摄像头</option>
            <option value="server">服务器</option>
            <option value="ugv">无人车</option>
          </select>
        </label>

        <template v-if="form.type === 'server'">
          <div class="full channel-box">
            <strong>Prometheus 标识</strong>
            <p class="muted">服务器不再填写日志地址 / 指标地址。采集走平台统一的 Prometheus 连接；这里只登记该机器在 Prometheus 里的 instance（或主机标签）。旧地址会保留在库里但不作为采集入口。</p>
            <label class="full">instance 标识<input v-model="serverForm.prometheus_instance" placeholder="例如 10.0.0.8:9100 或 hostname:9100" /></label>
            <label>job 标签（可选）<input v-model="serverForm.prometheus_job" placeholder="例如 node" /></label>
            <label>附加标签（可选）<input v-model="serverForm.prometheus_labels" placeholder="例如 env=prod,role=api" /></label>
            <p v-if="legacyHint" class="muted full">库内仍保留的旧地址（仅追溯，界面不再用作采集）：{{ legacyHint }}</p>
          </div>
        </template>
        <template v-else>
          <div class="full channel-box">
            <div class="row" style="justify-content:space-between;align-items:center">
              <strong>{{ channelTitle }}</strong>
              <button class="btn secondary" type="button" @click="addChannel">添加通道</button>
            </div>
            <p class="muted">{{ channelHint }}</p>
            <div v-for="(ch, idx) in channels" :key="idx" class="channel-row">
              <label>通道名称<input v-model="ch.name" /></label>
              <label>通道类型
                <select v-model="ch.source_type">
                  <option v-for="opt in allowedSourceTypes" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
                </select>
              </label>
              <label class="full">{{ addressLabel(ch.source_type) }}<input v-model="ch.address" :placeholder="addressPlaceholder(ch.source_type)" /></label>
              <template v-if="ch.source_type === 'video'">
                <label>宽高比
                  <select v-model="ch.aspect_ratio"><option>16:9</option><option>4:3</option></select>
                </label>
                <label>显示模式
                  <select v-model="ch.display_mode">
                    <option value="stretch">stretch</option>
                    <option value="letterbox">letterbox</option>
                    <option value="crop">crop</option>
                  </select>
                </label>
              </template>
              <label><input type="checkbox" v-model="ch.enabled" /> 启用</label>
              <button class="btn ghost" type="button" @click="channels.splice(idx, 1)">移除通道</button>
            </div>
          </div>
        </template>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'
import ListPager from '../components/ListPager.vue'
import { usePagination } from '../composables/usePagination'

type ChannelForm = {
  id?: string
  name: string
  source_type: string
  address: string
  enabled: boolean
  aspect_ratio: string
  display_mode: string
}

const items = ref<any[]>([])
const q = ref('')
const typeFilter = ref('all')
const enabledFilter = ref('all')
const open = ref(false)
const editingId = ref('')
const editing = ref<any | null>(null)
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const form = reactive({ name: '', type: 'drone' })
const channels = ref<ChannelForm[]>([])
const serverForm = reactive({ prometheus_instance: '', prometheus_job: '', prometheus_labels: '' })
const legacyHint = ref('')

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  return items.value.filter(d => {
    if (typeFilter.value !== 'all' && d.type !== typeFilter.value) return false
    if (enabledFilter.value === 'enabled' && !d.enabled) return false
    if (enabledFilter.value === 'disabled' && d.enabled) return false
    if (!s) return true
    const typeText = typeLabel(d.type)
    return String(d.name || '').toLowerCase().includes(s)
      || String(d.type || '').toLowerCase().includes(s)
      || String(typeText || '').toLowerCase().includes(s)
  })
})
function resetDeviceFilters() {
  q.value = ''
  typeFilter.value = 'all'
  enabledFilter.value = 'all'
}
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg

const allowedSourceTypes = computed(() => {
  if (form.type === 'ugv') return [{ value: 'video', label: '视频' }, { value: 'radar', label: '雷达' }]
  return [{ value: 'video', label: '视频' }]
})

const channelTitle = computed(() => {
  if (form.type === 'server') return '服务器通道'
  if (form.type === 'ugv') return '无人车通道'
  if (form.type === 'camera') return '摄像头视频通道'
  return '无人机视频通道'
})

const channelHint = computed(() => {
  if (form.type === 'ugv') return '无人车可以同时维护多路视频和雷达通道。雷达融合分析留给后续节点，这里只登记通道。'
  return '视频通道填写地址和画面参数。当前通常一条，也可以继续添加。'
})

function typeLabel(t: string) {
  return ({ camera: '摄像头', drone: '无人机', server: '服务器', ugv: '无人车' } as Record<string, string>)[t] || t
}
function addressLabel(source: string) {
  if (source === 'radar') return '雷达地址'
  return '视频流地址'
}
function addressPlaceholder(source: string) {
  if (source === 'video') return 'rtsp://...'
  return '地址'
}
function blankChannel(source: string, name: string): ChannelForm {
  return { name, source_type: source, address: '', enabled: true, aspect_ratio: '16:9', display_mode: 'stretch' }
}
function defaultChannels(type: string): ChannelForm[] {
  if (type === 'server') return []
  if (type === 'ugv') return [blankChannel('video', '视频'), blankChannel('radar', '雷达')]
  return [blankChannel('video', '视频')]
}
function channelSummary(d: any) {
  if (d.type === 'server') {
    const meta = d.meta || {}
    const inst = meta.prometheus_instance || ''
    const job = meta.prometheus_job || ''
    if (inst) return 'Prom instance=' + inst + (job ? ' job=' + job : '')
    return '未登记 Prometheus 标识'
  }
  const list = Array.isArray(d.channels) ? d.channels : []
  if (list.length) return list.map((c: any) => (c.name || c.source_type) + ':' + (c.address || '-')).join('；')
  return d.stream_url || '-'
}
function show(type: string, text: string) {
  banner.value = { type, text }
  if (type === 'ok') setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3000)
}
function resetForm() {
  form.name = ''
  form.type = 'drone'
  channels.value = defaultChannels('drone')
  serverForm.prometheus_instance = ''
  serverForm.prometheus_job = ''
  serverForm.prometheus_labels = ''
  legacyHint.value = ''
  formError.value = ''
}
function onTypeChange() {
  if (!editingId.value) channels.value = defaultChannels(form.type)
}
function addChannel() {
  const source = allowedSourceTypes.value[0]?.value || 'video'
  channels.value.push(blankChannel(source, source === 'video' ? '视频' : source === 'radar' ? '雷达' : source === 'log' ? '日志' : '指标'))
}
function openCreate() {
  editingId.value = ''
  editing.value = null
  resetForm()
  open.value = true
}
function openEdit(d: any) {
  editingId.value = d.id
  editing.value = d
  form.name = d.name || ''
  form.type = d.type || 'drone'
  formError.value = ''
  const meta = d.meta || {}
  serverForm.prometheus_instance = String(meta.prometheus_instance || '')
  serverForm.prometheus_job = String(meta.prometheus_job || '')
  serverForm.prometheus_labels = String(meta.prometheus_labels || '')
  const legacyParts: string[] = []
  if (d.log_source) legacyParts.push('日志 ' + d.log_source)
  if (d.metric_source) legacyParts.push('指标 ' + d.metric_source)
  const list = Array.isArray(d.channels) ? d.channels : []
  for (const c of list) {
    if (c.source_type === 'log' || c.source_type === 'metric') {
      legacyParts.push((c.name || c.source_type) + ' ' + (c.address || ''))
    }
  }
  legacyHint.value = legacyParts.filter(Boolean).join('；')
  if (form.type === 'server') {
    channels.value = []
  } else if (list.length) {
    channels.value = list.filter((c: any) => c.source_type !== 'log' && c.source_type !== 'metric').map((c: any) => ({
      id: c.id,
      name: c.name || '',
      source_type: c.source_type || 'video',
      address: c.address || '',
      enabled: c.enabled !== false,
      aspect_ratio: c.params?.aspect_ratio || d.aspect_ratio || '16:9',
      display_mode: c.params?.display_mode || d.display_mode || 'stretch',
    }))
    if (!channels.value.length) channels.value = defaultChannels(form.type)
  } else {
    const seeded = defaultChannels(form.type)
    if (d.stream_url && seeded[0]) seeded[0].address = d.stream_url
    channels.value = seeded
  }
  open.value = true
}
async function save() {
  formError.value = ''
  if (!form.name.trim()) { formError.value = '请填写名称'; return }
  saving.value = true
  try {
    const existingMeta = { ...(editing.value?.meta || {}) }
    let body: Record<string, any>
    if (form.type === 'server') {
      if (!serverForm.prometheus_instance.trim()) {
        formError.value = '请填写 Prometheus instance 标识'
        saving.value = false
        return
      }
      const meta = {
        ...existingMeta,
        prometheus_instance: serverForm.prometheus_instance.trim(),
        prometheus_job: serverForm.prometheus_job.trim(),
        prometheus_labels: serverForm.prometheus_labels.trim(),
      }
      body = {
        ...(editing.value || {}),
        name: form.name,
        type: form.type,
        channels: [],
        stream_url: '',
        log_source: editing.value?.log_source || '',
        metric_source: editing.value?.metric_source || '',
        meta,
      }
    } else {
      const payloadChannels = channels.value.map((ch, idx) => ({
        id: ch.id,
        name: ch.name || ('通道' + (idx + 1)),
        source_type: ch.source_type,
        address: ch.address || '',
        enabled: ch.enabled !== false,
        params: ch.source_type === 'video' ? { aspect_ratio: ch.aspect_ratio, display_mode: ch.display_mode } : {},
      }))
      const video = payloadChannels.find(ch => ch.source_type === 'video' && ch.enabled)
      body = {
        ...(editing.value || {}),
        name: form.name,
        type: form.type,
        channels: payloadChannels,
        stream_url: video?.address || '',
        aspect_ratio: video?.params?.aspect_ratio || '',
        display_mode: video?.params?.display_mode || '',
        log_source: editing.value?.log_source || '',
        metric_source: editing.value?.metric_source || '',
        meta: existingMeta,
      }
    }
    if (editingId.value) await api.updateDevice(editingId.value, body)
    else await api.createDevice(body)
    open.value = false
    show('ok', editingId.value ? '设备已更新' : '设备已登记')
    await load()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}
async function toggle(d: any) {
  try {
    await api.enableDevice(d.id, !d.enabled)
    show('ok', d.enabled ? '已停用' : '已启用')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function remove(d: any) {
  if (d.name === '2222' || d.id === '1c4ea2a3-974d-49e4-9579-bf01dcb5fb94') {
    if (!confirm('这是你登记的设备 2222。确认仍要删除吗？')) return
  } else if (!confirm('确认删除设备「' + d.name + '」？')) {
    return
  }
  try {
    await api.deleteDevice(d.id)
    show('ok', '已删除')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}

function close() { open.value = false }
async function load() {
  loadError.value = ''
  try { items.value = await api.listDevices() }
  catch (e: any) { loadError.value = e.message || String(e) }
}

onMounted(load)
</script>

<style scoped>
.channel-box { margin-top: 8px; }
.channel-row { border: 1px solid #e2e8f0; border-radius: 10px; padding: 10px; margin-top: 8px; display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }
.channel-row .full { grid-column: 1 / -1; }
</style>

<template>
  <div>
    <div class="page-header">
      <div>
        <h2>流程编排</h2>
        <p class="muted" style="margin:4px 0 0">通用流程按设备类型区分；一条流程可绑定多台同类型设备，形成独立监控组合。</p>
      </div>
      <button class="btn" @click="openCreate">新建流程</button>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>
    <div class="card">
      <div class="wf-filter-bar">
        <div class="seg-tabs" role="tablist" aria-label="按设备类型筛选流程">
          <button
            v-for="tab in typeTabs"
            :key="tab.key"
            type="button"
            role="tab"
            class="seg-tab"
            :class="{ active: typeFilter === tab.key }"
            @click="selectTypeTab(tab.key)"
          >
            <span>{{ tab.label }}</span>
            <span class="seg-count">{{ tab.count }}</span>
          </button>
        </div>
        <div class="wf-filter-right">
          <select v-model="statusFilter" aria-label="按发布状态筛选" @change="page = 1">
            <option value="all">全部状态</option>
            <option value="published">已发布</option>
            <option value="draft">草稿</option>
          </select>
          <div class="search-field">
            <input class="search-box" v-model="q" placeholder="搜索流程名称或绑定设备" />
            <button v-if="q" type="button" class="search-clear" aria-label="清空关键词" @click="q = ''">×</button>
          </div>
          <button v-if="hasWorkflowFilter" type="button" class="btn ghost filter-reset" @click="resetWorkflowFilters">重置</button>
          <span class="muted" style="white-space:nowrap">共 {{ filtered.length }} 条</span>
        </div>
      </div>

      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">
        <template v-if="items.length">
          没有符合条件的结果。
          <button type="button" class="btn ghost" @click="resetWorkflowFilters">重置</button>
        </template>
        <template v-else>暂无流程。点击右上角「新建流程」。</template>
      </div>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>流程名称</th>
              <th>设备类型</th>
              <th>绑定设备组合</th>
              <th>状态</th>
              <th>版本</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="w in paged" :key="w.id">
              <td class="wf-name-cell">
                <div class="wf-name-main">{{ w.name }}</div>
                <div v-if="w.description" class="wf-name-desc" :title="w.description">{{ w.description }}</div>
              </td>
              <td>
                <span class="tag" :class="typeClass(w.device_type)">
                  <i class="status-dot" aria-hidden="true"></i>
                  {{ typeLabel(w.device_type) }}
                </span>
              </td>
              <td>
                <button
                  type="button"
                  class="combo-trigger"
                  :title="comboTooltip(w.id)"
                  @click="openBind(w)"
                >
                  <template v-if="comboList(w.id).length">
                    <span class="combo-count">{{ comboList(w.id).length }} 台</span>
                    <span v-for="b in comboList(w.id).slice(0, 2)" :key="b.id" class="combo-chip">
                      {{ b.device_name || deviceNameOf(b.device_id) }}
                    </span>
                    <span v-if="comboList(w.id).length > 2" class="combo-more">+{{ comboList(w.id).length - 2 }}</span>
                  </template>
                  <span v-else class="combo-empty">+ 绑定设备</span>
                </button>
              </td>
              <td>
                <span class="tag" :class="w.status === 'published' ? 'ok' : 'warn'">
                  <i class="status-dot" aria-hidden="true"></i>
                  {{ w.status === 'published' ? '已发布' : '草稿' }}
                </span>
              </td>
              <td class="mono">v{{ w.version }}</td>
              <td class="row">
                <RouterLink class="btn secondary" :to="`/workflows/${w.id}`">编排</RouterLink>
                <button class="btn" @click="openBind(w)">绑定</button>
                <button class="btn ghost" @click="openEdit(w)">改信息</button>
                <button v-if="w.status !== 'published'" class="btn ghost" @click="publish(w)">发布</button>
                <button class="btn danger" @click="remove(w)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <ListPager
        v-model:page="page"
        v-model:page-size="pageSize"
        :total="filtered.length"
      />
    </div>

    <ModalDialog :open="open" :title="editingId ? '修改流程信息' : '新建流程'" :saving="saving" :confirm-text="editingId ? '保存' : '创建并编排'" @cancel="close" @confirm="save">
      <div class="form-grid">
        <label class="full">名称<input v-model="form.name" placeholder="例如 无人机巡检示例" /></label>
        <label class="full">面向设备类型
          <select v-model="form.device_type">
            <option value="">未指定（首次绑定设备时自动确定）</option>
            <option value="camera">摄像头</option>
            <option value="drone">无人机</option>
            <option value="server">服务器</option>
          </select>
        </label>
        <label class="full">说明<textarea v-model="form.description" rows="3" placeholder="可选"></textarea></label>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
    </ModalDialog>

    <ModalDialog :open="bindOpen" :title="bindTitle" confirm-text="保存绑定" :saving="bindSaving" @cancel="bindOpen=false" @confirm="saveBindings">
      <div class="form-grid bind-dialog">
        <div class="full bound-summary">
          <div class="bound-summary-title">当前已绑定设备（{{ boundDevices.length }}）</div>
          <div v-if="boundDevices.length" class="bound-chips">
            <span v-for="b in boundDevices" :key="b.id" class="bound-chip">{{ b.device_name || deviceNameOf(b.device_id) }}<em v-if="b.enabled === false">（已停用）</em></span>
          </div>
          <div v-else class="muted">尚未绑定设备，请在下方勾选。</div>
        </div>
        <p class="full muted" style="margin:0">一条 workflow 可绑定多台<strong>同类型</strong>设备，形成一个组合。不同类型请使用不同的 workflow。勾选即加入，取消勾选即移除，点击「保存绑定」后生效。</p>
        <label class="full">当前流程设备类型
          <select v-model="bindType" :disabled="bindLoading || bindSaving">
            <option value="">未指定（显示全部设备）</option>
            <option value="camera">摄像头</option>
            <option value="drone">无人机</option>
            <option value="server">服务器</option>
          </select>
        </label>
        <div class="full">
          <div class="bind-list-head">
            <div class="bound-summary-title">选择设备（同类型，可多选）</div>
            <span class="muted">本次已勾选 {{ bindSelected.length }} 台</span>
          </div>
          <div class="search-field bind-search">
            <input class="search-box" v-model="bindQuery" placeholder="按设备名称搜索" aria-label="按设备名称搜索" />
            <button v-if="bindQuery" type="button" class="search-clear" aria-label="清空设备搜索" @click="bindQuery = ''">×</button>
          </div>
          <div class="bind-options-wrap" :class="{ loading: bindLoading }">
            <div v-if="bindLoading" class="muted">正在加载已绑定设备…</div>
            <div v-else-if="!bindCandidates.length" class="muted">没有该类型的设备，请先到「设备管理」登记。</div>
            <div v-else-if="!bindFiltered.length" class="muted">没有符合条件的结果。</div>
            <template v-else>
              <label v-for="d in bindPaged" :key="d.id" class="bind-check" :class="{ on: bindSelected.includes(d.id) }">
                <input type="checkbox" :value="d.id" v-model="bindSelected" :disabled="bindLoading || bindSaving" />
                <span>{{ d.name }}（{{ typeLabel(d.type) }}）</span>
                <span v-if="boundIds.has(d.id)" class="bound-mark">已绑定</span>
              </label>
            </template>
          </div>
          <ListPager
            v-if="!bindLoading && bindFiltered.length"
            compact
            :page="bindPage"
            :page-size="bindPageSize"
            :total="bindFiltered.length"
            :sizes="[5, 10, 20]"
            @update:page="bindPage = $event"
            @update:page-size="onBindPageSize"
          />
        </div>
        <p v-if="bindError" class="banner error full" style="margin:0">{{ bindError }}</p>
      </div>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'
import ListPager from '../components/ListPager.vue'
import { usePagination } from '../composables/usePagination'

const router = useRouter()
const items = ref<any[]>([])
const devices = ref<any[]>([])
const bindingsByWf = ref<Record<string, any[]>>({})
const q = ref('')
const statusFilter = ref('all')
const typeFilter = ref<'all' | 'camera' | 'drone' | 'server' | 'unset'>('all')
const open = ref(false)
const editingId = ref('')
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const form = reactive({ name: '', description: '', device_type: '' })
const editingGraph = ref<any>(null)

const bindOpen = ref(false)
const bindWorkflow = ref<any | null>(null)
const bindings = ref<any[]>([])
const bindType = ref('')
const bindSelected = ref<string[]>([])
const bindLoading = ref(false)
const bindSaving = ref(false)
const bindError = ref('')
const bindQuery = ref('')
const bindPage = ref(1)
const bindPageSize = ref(5)

const typeTabs = computed(() => {
  const list = items.value
  const countOf = (t: string) => list.filter((w) => (w.device_type || '') === t).length
  return [
    { key: 'all' as const, label: '全部', count: list.length },
    { key: 'camera' as const, label: '摄像头', count: countOf('camera') },
    { key: 'drone' as const, label: '无人机', count: countOf('drone') },
    { key: 'server' as const, label: '服务器', count: countOf('server') },
    { key: 'unset' as const, label: '未指定', count: countOf('') },
  ]
})

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  return items.value.filter((w) => {
    const dt = w.device_type || ''
    if (typeFilter.value === 'unset' && dt !== '') return false
    if (typeFilter.value !== 'all' && typeFilter.value !== 'unset' && dt !== typeFilter.value) return false
    if (statusFilter.value === 'published' && w.status !== 'published') return false
    if (statusFilter.value === 'draft' && w.status === 'published') return false
    if (!s) return true
    if (String(w.name || '').toLowerCase().includes(s)) return true
    const bound = bindingsByWf.value[w.id] || []
    return bound.some((b: any) => String(b.device_name || deviceNameOf(b.device_id)).toLowerCase().includes(s))
  })
})
const hasWorkflowFilter = computed(() => !!q.value.trim() || statusFilter.value !== 'all' || typeFilter.value !== 'all')
function resetWorkflowFilters() {
  q.value = ''
  statusFilter.value = 'all'
  typeFilter.value = 'all'
  page.value = 1
}
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg

function selectTypeTab(key: 'all' | 'camera' | 'drone' | 'server' | 'unset') {
  typeFilter.value = key
  page.value = 1
}

const bindTitle = computed(() => bindWorkflow.value ? `绑定设备 · ${bindWorkflow.value.name}` : '绑定设备')
const boundIds = computed(() => new Set(bindings.value.map((b: any) => b.device_id)))
const boundDevices = computed(() => bindings.value)
const bindCandidates = computed(() => {
  const t = bindType.value
  return devices.value.filter((d: any) => !t || d.type === t || boundIds.value.has(d.id))
})
const bindFiltered = computed(() => {
  const s = bindQuery.value.trim().toLowerCase()
  if (!s) return bindCandidates.value
  return bindCandidates.value.filter((d: any) => String(d.name || '').toLowerCase().includes(s))
})
const bindPageCount = computed(() => Math.max(1, Math.ceil(bindFiltered.value.length / bindPageSize.value)))
const bindPaged = computed(() => {
  const start = (bindPage.value - 1) * bindPageSize.value
  return bindFiltered.value.slice(start, start + bindPageSize.value)
})
watch([bindQuery, bindType], () => { bindPage.value = 1 })
watch(bindPageCount, (n) => { if (bindPage.value > n) bindPage.value = n })
function onBindPageSize(size: number) {
  bindPageSize.value = size
  bindPage.value = 1
}
function deviceNameOf(id: string) {
  return devices.value.find((d: any) => d.id === id)?.name || (id ? id.slice(0, 8) : '-')
}

function typeLabel(t?: string) {
  return ({ camera: '摄像头', drone: '无人机', server: '服务器' } as Record<string, string>)[t || ''] || (t || '未指定')
}
function typeClass(t?: string) {
  if (t === 'camera' || t === 'drone' || t === 'server') return t
  return 'unset'
}
function comboList(wfId: string) {
  return bindingsByWf.value[wfId] || []
}
function comboTooltip(wfId: string) {
  const list = comboList(wfId)
  if (!list.length) return '点击绑定同类型设备'
  return '已绑定：' + list.map((b: any) => b.device_name || deviceNameOf(b.device_id)).join('、') + '（点击管理）'
}
function show(type: string, text: string) {
  banner.value = { type, text }
  if (type === 'ok') setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3000)
}
function openCreate() {
  editingId.value = ''
  editingGraph.value = null
  form.name = ''
  form.description = ''
  form.device_type = typeFilter.value === 'camera' || typeFilter.value === 'drone' || typeFilter.value === 'server' ? typeFilter.value : ''
  formError.value = ''
  open.value = true
}
function openEdit(w: any) {
  editingId.value = w.id
  editingGraph.value = w.graph || { nodes: [], edges: [] }
  form.name = w.name || ''
  form.description = w.description || ''
  form.device_type = w.device_type || ''
  formError.value = ''
  open.value = true
}
function close() { open.value = false }
async function loadBindingsMap(list: any[]) {
  const map: Record<string, any[]> = {}
  await Promise.all(list.map(async (w) => {
    try { map[w.id] = await api.listWorkflowBindings(w.id) } catch { map[w.id] = [] }
  }))
  bindingsByWf.value = map
}
async function load() {
  loadError.value = ''
  try {
    const [wfs, devs] = await Promise.all([api.listWorkflows(), api.listDevices()])
    items.value = wfs
    devices.value = devs
    await loadBindingsMap(wfs)
  } catch (e: any) { loadError.value = e.message || String(e) }
}
async function save() {
  formError.value = ''
  if (!form.name.trim()) { formError.value = '请填写流程名称'; return }
  saving.value = true
  try {
    if (editingId.value) {
      await api.saveWorkflow({
        id: editingId.value,
        name: form.name,
        description: form.description,
        device_type: form.device_type || undefined,
        graph: editingGraph.value || { nodes: [], edges: [] },
      })
      open.value = false
      show('ok', '流程信息已保存')
      await load()
    } else {
      const saved: any = await api.saveWorkflow({
        name: form.name,
        description: form.description,
        device_type: form.device_type || undefined,
        graph: { nodes: [{ id: 'n-input-default', type: 'input_source', name: '输入源', params: { decode_fps: 5, collect_interval_ms: 5000, items: [] }, position: { x: 80, y: 160 } }], edges: [] },
      })
      open.value = false
      await router.push(`/workflows/${saved.id}`)
    }
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}
async function publish(w: any) {
  try {
    await api.publishWorkflow(w.id)
    show('ok', '已发布')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function remove(w: any) {
  if (!confirm(`确认删除流程「${w.name}」？`)) return
  try {
    await api.deleteWorkflow(w.id)
    show('ok', '已删除')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function openBind(w: any) {
  bindWorkflow.value = w
  bindError.value = ''
  bindSelected.value = []
  bindQuery.value = ''
  bindPage.value = 1
  bindings.value = bindingsByWf.value[w.id] ? [...bindingsByWf.value[w.id]] : []
  bindType.value = w.device_type || ''
  bindOpen.value = true
  bindLoading.value = true
  try {
    try {
      const fresh = await api.getWorkflow(w.id)
      if (fresh) bindWorkflow.value = { ...w, ...fresh }
    } catch { /* fallback */ }
    bindings.value = await api.listWorkflowBindings(w.id)
    bindingsByWf.value = { ...bindingsByWf.value, [w.id]: bindings.value }
    bindSelected.value = bindings.value.map((b: any) => b.device_id)
    if (!bindType.value) {
      const t = bindings.value.find((b: any) => b.device_type)?.device_type
      if (t) bindType.value = t
    }
  } catch (e: any) {
    bindError.value = e.message || String(e)
  } finally {
    bindLoading.value = false
  }
}
async function saveBindings() {
  bindError.value = ''
  if (!bindWorkflow.value) return
  if (bindLoading.value || bindSaving.value) return
  const wfId = bindWorkflow.value.id
  const selectedTypes = Array.from(new Set(
    bindSelected.value
      .map((id) => {
        const d = devices.value.find((x: any) => x.id === id)
        const b = bindings.value.find((x: any) => x.device_id === id)
        return String(d?.type || b?.device_type || '')
      })
      .filter(Boolean),
  ))
  if (selectedTypes.length > 1) {
    bindError.value = `一次只能绑定同类型设备，当前勾选了多种类型（${selectedTypes.map(typeLabel).join('、')}），请取消其他类型的设备后重试`
    return
  }
  const newType = bindType.value || selectedTypes[0] || ''
  if (newType && selectedTypes[0] && newType !== selectedTypes[0]) {
    bindError.value = `勾选设备类型（${typeLabel(selectedTypes[0])}）与流程设备类型（${typeLabel(newType)}）不一致，请调整后再保存`
    return
  }
  bindSaving.value = true
  try {
    if (newType !== (bindWorkflow.value.device_type || '')) {
      const full = await api.getWorkflow(wfId)
      await api.saveWorkflow({ ...full, device_type: newType || undefined })
      bindWorkflow.value = { ...bindWorkflow.value, device_type: newType }
    }
    const want = new Set(bindSelected.value)
    const current = await api.listWorkflowBindings(wfId)
    for (const b of current) {
      if (!want.has(b.device_id)) await api.deleteWorkflowBinding(b.id)
    }
    const have = new Set(current.map((b: any) => b.device_id))
    for (const id of bindSelected.value) {
      if (!have.has(id)) await api.createWorkflowBinding(wfId, { device_id: id, enabled: true })
    }
    bindings.value = await api.listWorkflowBindings(wfId)
    bindSelected.value = bindings.value.map((b: any) => b.device_id)
    bindOpen.value = false
    show('ok', '绑定设备已保存')
    await load()
  } catch (e: any) {
    bindError.value = e.message || String(e)
  } finally {
    bindSaving.value = false
  }
}
onMounted(load)
</script>

<style scoped>
.wf-filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}
.wf-filter-right {
  display: flex;
  align-items: center;
  gap: 10px;
}
.table-wrap { overflow-x: auto; }
.wf-name-cell { min-width: 170px; max-width: 260px; }
.wf-name-main { font-weight: 600; color: #0f172a; }
.wf-name-desc {
  font-size: 12px;
  color: #64748b;
  margin-top: 2px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.combo-trigger {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  border: 1px solid transparent;
  background: transparent;
  padding: 4px 6px;
  margin: -4px -6px;
  border-radius: 8px;
  cursor: pointer;
  text-align: left;
  transition: background 0.15s ease, border-color 0.15s ease;
}
.combo-trigger:hover {
  background: #eff6ff;
  border-color: #bfdbfe;
}
.combo-count {
  font-size: 11.5px;
  font-weight: 600;
  color: #1d4ed8;
  background: #dbeafe;
  padding: 1px 7px;
  border-radius: 999px;
  white-space: nowrap;
}
.combo-chip {
  font-size: 12px;
  color: #334155;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  padding: 1px 8px;
  border-radius: 6px;
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.combo-more {
  font-size: 11.5px;
  color: #475569;
  background: #e2e8f0;
  padding: 1px 6px;
  border-radius: 999px;
}
.combo-empty {
  font-size: 12.5px;
  color: #2563eb;
  border: 1px dashed #93c5fd;
  background: #f8fafc;
  padding: 2px 10px;
  border-radius: 999px;
  white-space: nowrap;
}
.mono { font-variant-numeric: tabular-nums; white-space: nowrap; }


.bind-list-head { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; }
.bind-search { display: flex; width: 100%; max-width: none; margin: 0 0 8px; }
.bound-summary { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; }
.bound-summary-title { font-size: 13px; color: #475569; margin-bottom: 8px; font-weight: 600; }
.bound-chips { display: flex; flex-wrap: wrap; gap: 8px; }
.bound-chip { background: #dbeafe; color: #1d4ed8; border: 1px solid #93c5fd; border-radius: 999px; padding: 3px 12px; font-size: 13px; }
.bound-chip em { font-style: normal; color: #64748b; }
.bind-options-wrap { min-height: 200px; display: flex; flex-direction: column; }
.bind-options-wrap.loading { justify-content: flex-start; padding-top: 8px; }
.bind-check { display: flex; flex-direction: row; align-items: center; justify-content: flex-start; gap: 8px; padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 8px; margin-bottom: 6px; font-weight: normal; cursor: pointer; text-align: left; flex-shrink: 0; }
.bind-check.on { background: #eff6ff; border-color: #93c5fd; }
.bind-check input { width: auto; min-width: auto; }
.bound-mark { margin-left: auto; font-size: 12px; color: #1d4ed8; font-weight: 500; }
</style>

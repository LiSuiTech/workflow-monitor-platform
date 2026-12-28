<template>
  <div>
    <div class="page-header">
      <div>
        <h2>Workflow 编排</h2>
        <p class="muted" style="margin:4px 0 0">通用流程定义；通过「绑定设备」按设备类型组成多设备组合后运行</p>
      </div>
      <button class="btn" @click="openCreate">新建流程</button>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>
    <div class="card">
      <div class="row" style="margin-bottom:12px">
        <input class="search-box" v-model="q" placeholder="搜索流程名称" />
        <span class="muted">共 {{ filtered.length }} 条</span>
      </div>
      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">
        暂无流程。点击「新建流程」填写名称与设备类型后进入画布编排。
      </div>
      <table v-else>
        <thead><tr><th>名称</th><th>设备类型</th><th>绑定组合</th><th>状态</th><th>版本</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="w in paged" :key="w.id">
            <td>{{ w.name }}</td>
            <td><span class="tag">{{ typeLabel(w.device_type) }}</span></td>
            <td class="muted">{{ comboText(w.id) }}</td>
            <td><span class="tag" :class="w.status==='published'?'ok':'warn'">{{ w.status }}</span></td>
            <td>v{{ w.version }}</td>
            <td class="row">
              <RouterLink class="btn secondary" :to="`/workflows/${w.id}`">编排</RouterLink>
              <button class="btn" @click="openBind(w)">绑定设备</button>
              <button class="btn ghost" @click="openEdit(w)">改信息</button>
              <button v-if="w.status !== 'published'" class="btn" @click="publish(w)">发布</button>
              <button class="btn danger" @click="remove(w)">删除</button>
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
          <select v-model="bindType">
            <option value="">未指定（显示全部设备）</option>
            <option value="camera">摄像头</option>
            <option value="drone">无人机</option>
            <option value="server">服务器</option>
          </select>
        </label>
        <div class="full">
          <div class="bound-summary-title">选择设备（同类型，可多选）</div>
          <div v-if="bindLoading" class="muted">正在加载已绑定设备…</div>
          <div v-else-if="!bindCandidates.length" class="muted">没有该类型的设备，请先到「设备管理」登记。</div>
          <label v-for="d in bindCandidates" :key="d.id" class="bind-check" :class="{ on: bindSelected.includes(d.id) }">
            <input type="checkbox" :value="d.id" v-model="bindSelected" />
            <span>{{ d.name }}（{{ typeLabel(d.type) }}）</span>
            <span v-if="boundIds.has(d.id)" class="bound-mark">已绑定</span>
          </label>
        </div>
        <p v-if="bindError" class="banner error full" style="margin:0">{{ bindError }}</p>
      </div>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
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

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  if (!s) return items.value
  return items.value.filter(w => String(w.name || '').toLowerCase().includes(s))
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg

const bindTitle = computed(() => bindWorkflow.value ? `绑定设备 · ${bindWorkflow.value.name}` : '绑定设备')
const boundIds = computed(() => new Set(bindings.value.map((b: any) => b.device_id)))
const boundDevices = computed(() => bindings.value)
const bindCandidates = computed(() => {
  const t = bindType.value
  return devices.value.filter((d: any) => !t || d.type === t || boundIds.value.has(d.id))
})
function deviceNameOf(id: string) {
  return devices.value.find((d: any) => d.id === id)?.name || (id ? id.slice(0, 8) : '-')
}

function typeLabel(t?: string) {
  return ({ camera: '摄像头', drone: '无人机', server: '服务器' } as Record<string, string>)[t || ''] || (t || '未指定')
}
function comboText(wfId: string) {
  const list = bindingsByWf.value[wfId] || []
  if (!list.length) return '未绑定'
  return list.map((b: any) => b.device_name || b.device_id.slice(0, 8)).join(' + ')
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
  form.device_type = ''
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
  bindings.value = bindingsByWf.value[w.id] ? [...bindingsByWf.value[w.id]] : []
  bindType.value = w.device_type || ''
  bindOpen.value = true
  bindLoading.value = true
  try {
    // 重新拉取最新流程信息与绑定，保证回显的是当前已保存的绑定
    try {
      const fresh = await api.getWorkflow(w.id)
      if (fresh) bindWorkflow.value = { ...w, ...fresh }
    } catch { /* 使用列表中的数据 */ }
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
  const wfId = bindWorkflow.value.id
  bindSaving.value = true
  try {
    const want = new Set(bindSelected.value)
    const current = await api.listWorkflowBindings(wfId)
    for (const b of current) {
      if (!want.has(b.device_id)) await api.deleteWorkflowBinding(b.id)
    }
    const have = new Set(current.map((b: any) => b.device_id))
    for (const id of bindSelected.value) {
      if (!have.has(id)) await api.createWorkflowBinding(wfId, { device_id: id, enabled: true })
    }
    // 设备类型有变化时同步保存到流程（仅改设备类型不会影响已发布状态）
    const newType = bindType.value || ''
    if (newType !== (bindWorkflow.value.device_type || '')) {
      const full = await api.getWorkflow(wfId)
      await api.saveWorkflow({ ...full, device_type: newType || undefined })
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
.bound-summary { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; }
.bound-summary-title { font-size: 13px; color: #475569; margin-bottom: 8px; font-weight: 600; }
.bound-chips { display: flex; flex-wrap: wrap; gap: 8px; }
.bound-chip { background: #dbeafe; color: #1d4ed8; border: 1px solid #93c5fd; border-radius: 999px; padding: 3px 12px; font-size: 13px; }
.bound-chip em { font-style: normal; color: #64748b; }
.bind-check { display: flex; align-items: center; gap: 8px; padding: 6px 8px; border: 1px solid #e2e8f0; border-radius: 6px; margin-bottom: 6px; font-weight: normal; cursor: pointer; }
.bind-check.on { background: #eff6ff; border-color: #93c5fd; }
.bind-check input { width: auto; }
.bound-mark { margin-left: auto; font-size: 12px; color: #1d4ed8; }
</style>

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
              <button class="btn" @click="publish(w)">发布</button>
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

    <ModalDialog :open="bindOpen" :title="bindTitle" confirm-text="添加绑定" :saving="bindSaving" @cancel="bindOpen=false" @confirm="addBinding">
      <div class="form-grid">
        <p class="full muted" style="margin:0">一条 workflow 可绑定多台<strong>同类型</strong>设备，形成一个组合。不同类型请使用不同的 workflow。</p>
        <label class="full">当前流程设备类型
          <input :value="typeLabel(bindWorkflow?.device_type)" disabled />
        </label>
        <label class="full">选择设备（同类型）
          <select v-model="bindDeviceId">
            <option value="">请选择设备</option>
            <option v-for="d in bindableDevices" :key="d.id" :value="d.id">{{ d.name }}（{{ typeLabel(d.type) }}）</option>
          </select>
        </label>
        <div class="full" v-if="bindings.length">
          <p style="margin:0 0 8px"><strong>已绑定组合</strong></p>
          <table>
            <thead><tr><th>设备</th><th>类型</th><th>输入节点</th><th>启用</th><th></th></tr></thead>
            <tbody>
              <tr v-for="b in pagedBindings" :key="b.id">
                <td>{{ b.device_name || b.device_id }}</td>
                <td>{{ typeLabel(b.device_type) }}</td>
                <td class="muted">{{ b.node_id || '-' }}</td>
                <td>{{ b.enabled ? '是' : '否' }}</td>
                <td><button class="btn danger" type="button" @click="removeBinding(b)">解绑</button></td>
              </tr>
            </tbody>
          </table>
          <ListPager compact
            v-model:page="bindPage"
            v-model:page-size="bindPageSize"
            :total="bindings.length"
          />
        </div>
        <p v-else class="full muted">尚未绑定设备。</p>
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
const bindDeviceId = ref('')
const bindSaving = ref(false)
const bindError = ref('')

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  if (!s) return items.value
  return items.value.filter(w => String(w.name || '').toLowerCase().includes(s))
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg
const bpg = usePagination(bindings, 5)
const { page: bindPage, pageSize: bindPageSize, paged: pagedBindings } = bpg

const bindTitle = computed(() => bindWorkflow.value ? `绑定设备 · ${bindWorkflow.value.name}` : '绑定设备')
const bindableDevices = computed(() => {
  const t = bindWorkflow.value?.device_type
  const bound = new Set(bindings.value.map((b: any) => b.device_id))
  return devices.value.filter((d: any) => {
    if (bound.has(d.id)) return false
    if (!t) return true
    return d.type === t
  })
})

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
  bindDeviceId.value = ''
  bindError.value = ''
  bindOpen.value = true
  bpg.resetPage()
  try {
    bindings.value = await api.listWorkflowBindings(w.id)
  } catch (e: any) {
    bindings.value = []
    bindError.value = e.message || String(e)
  }
}
async function addBinding() {
  bindError.value = ''
  if (!bindWorkflow.value) return
  if (!bindDeviceId.value) { bindError.value = '请选择设备'; return }
  bindSaving.value = true
  try {
    await api.createWorkflowBinding(bindWorkflow.value.id, { device_id: bindDeviceId.value, enabled: true })
    bindings.value = await api.listWorkflowBindings(bindWorkflow.value.id)
    bindDeviceId.value = ''
    show('ok', '已添加到组合')
    await load()
    bindWorkflow.value = items.value.find(x => x.id === bindWorkflow.value.id) || bindWorkflow.value
  } catch (e: any) {
    bindError.value = e.message || String(e)
  } finally {
    bindSaving.value = false
  }
}
async function removeBinding(b: any) {
  if (!confirm(`确认解绑设备「${b.device_name || b.device_id}」？`)) return
  try {
    await api.deleteWorkflowBinding(b.id)
    bindings.value = await api.listWorkflowBindings(bindWorkflow.value.id)
    show('ok', '已解绑')
    await load()
  } catch (e: any) {
    bindError.value = e.message || String(e)
  }
}
onMounted(load)
</script>

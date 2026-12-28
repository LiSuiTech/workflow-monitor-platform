<template>
  <div>
    <div class="page-header">
      <div>
        <h2>模型库</h2>
        <p class="muted" style="margin:4px 0 0">登记、编辑、启停和删除模型权重</p>
      </div>
      <button class="btn" @click="openCreate">新增模型</button>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>
    <div class="card">
      <div class="row" style="margin-bottom:12px">
        <input class="search-box" v-model="q" placeholder="搜索名称 / 框架" />
        <span class="muted">共 {{ filtered.length }} 条</span>
      </div>
      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">暂无模型。点击「新增模型」登记。</div>
      <table v-else>
        <thead><tr><th>名称</th><th>版本</th><th>框架</th><th>标签映射</th><th>默认阈值</th><th>启用</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="m in paged" :key="m.id">
            <td>{{ m.name }}</td>
            <td>{{ m.version }}</td>
            <td>{{ m.framework }}</td>
            <td>{{ formatMap(m.label_mapping) }}</td>
            <td>{{ formatMap(m.default_thresholds) }}</td>
            <td><span class="tag" :class="m.enabled?'ok':''">{{ m.enabled ? '是' : '否' }}</span></td>
            <td class="row">
              <button class="btn secondary" @click="openEdit(m)">编辑</button>
              <button class="btn ghost" @click="toggle(m)">{{ m.enabled ? '停用' : '启用' }}</button>
              <button class="btn danger" @click="remove(m)">删除</button>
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

    <ModalDialog :open="open" :title="editingId ? '编辑模型' : '新增模型'" :saving="saving" @cancel="close" @confirm="save">
      <div class="form-grid">
        <label>名称<input v-model="form.name" /></label>
        <label>版本<input v-model="form.version" /></label>
        <label>框架
          <select v-model="form.framework">
            <option value="onnx">ONNX</option>
            <option value="tensorrt">TensorRT</option>
            <option value="openvino">OpenVINO</option>
          </select>
        </label>
        <label>模型地址<input v-model="form.uri" placeholder="file:// 或 http(s)://" /></label>
        <label class="full">标签映射（person:人, car:车）<input v-model="mappingText" /></label>
        <label class="full">默认阈值（人:0.5, 车:0.4）<input v-model="thresholdText" /></label>
        <label class="full">说明<input v-model="form.description" /></label>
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

const items = ref<any[]>([])
const q = ref('')
const open = ref(false)
const editingId = ref('')
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const mappingText = ref('person:人')
const thresholdText = ref('人:0.5')
const form = reactive({ name: '', version: '1', framework: 'onnx', uri: '', description: '' })

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  if (!s) return items.value
  return items.value.filter(m =>
    String(m.name || '').toLowerCase().includes(s) || String(m.framework || '').toLowerCase().includes(s)
  )
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg

function formatMap(v: Record<string, any> | undefined) {
  if (!v) return '-'
  return Object.entries(v).map(([k, val]) => `${k}:${val}`).join(', ') || '-'
}
function parsePairs(text: string) {
  const out: Record<string, string> = {}
  for (const part of text.split(/[,，]/)) {
    const s = part.trim()
    if (!s) continue
    const i = s.indexOf(':')
    if (i < 0) throw new Error(`格式应为 键:值，收到 ${s}`)
    out[s.slice(0, i).trim()] = s.slice(i + 1).trim()
  }
  return out
}
function parseThresholds(text: string) {
  const raw = parsePairs(text)
  const out: Record<string, number> = {}
  for (const [k, v] of Object.entries(raw)) {
    const n = Number(v)
    if (Number.isNaN(n)) throw new Error(`阈值不是数字：${k}`)
    out[k] = n
  }
  return out
}
function show(type: string, text: string) {
  banner.value = { type, text }
  if (type === 'ok') setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3000)
}
function resetForm() {
  form.name = ''
  form.version = '1'
  form.framework = 'onnx'
  form.uri = ''
  form.description = ''
  mappingText.value = 'person:人'
  thresholdText.value = '人:0.5'
  formError.value = ''
}
function openCreate() {
  editingId.value = ''
  resetForm()
  open.value = true
}
function openEdit(m: any) {
  editingId.value = m.id
  form.name = m.name || ''
  form.version = m.version || '1'
  form.framework = m.framework || 'onnx'
  form.uri = m.uri || ''
  form.description = m.description || ''
  mappingText.value = formatMap(m.label_mapping).replace(/^-\s*$/, '') === '-' ? '' : Object.entries(m.label_mapping || {}).map(([k, v]) => `${k}:${v}`).join(', ')
  thresholdText.value = Object.entries(m.default_thresholds || {}).map(([k, v]) => `${k}:${v}`).join(', ')
  formError.value = ''
  open.value = true
}
function close() { open.value = false }
async function load() {
  loadError.value = ''
  try { items.value = await api.listModels() }
  catch (e: any) { loadError.value = e.message || String(e) }
}
async function save() {
  formError.value = ''
  saving.value = true
  try {
    if (!form.name.trim()) throw new Error('请填写模型名称')
    const body = {
      name: form.name,
      version: form.version,
      framework: form.framework,
      uri: form.uri,
      description: form.description,
      label_mapping: parsePairs(mappingText.value),
      default_thresholds: parseThresholds(thresholdText.value),
    }
    if (editingId.value) await api.updateModel(editingId.value, body)
    else await api.createModel(body)
    open.value = false
    show('ok', editingId.value ? '模型已更新' : '模型已登记')
    await load()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}
async function toggle(m: any) {
  try {
    await api.enableModel(m.id, !m.enabled)
    show('ok', m.enabled ? '已停用' : '已启用')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function remove(m: any) {
  if (!confirm(`确认删除模型「${m.name}」？`)) return
  try {
    await api.deleteModel(m.id)
    show('ok', '已删除')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
onMounted(load)
</script>

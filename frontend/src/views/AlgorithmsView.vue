<template>
  <div>
    <div class="page-header">
      <div>
        <h2>算法注册</h2>
        <p class="muted" style="margin:4px 0 0">登记算法、绑定模型；运行时动态阈值在 workflow 阈值节点里设置</p>
      </div>
      <button class="btn" @click="openCreate">新增算法</button>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>
    <div class="card">
      <div class="list-filter-bar">
        <div class="search-field">
          <input class="search-box" v-model="q" placeholder="搜索名称 / 编码 / 标签 / 模型" />
          <button v-if="q" type="button" class="search-clear" aria-label="清空关键词" @click="q = ''">×</button>
        </div>
        <select v-model="enabledFilter" aria-label="按启用状态筛选">
          <option value="all">全部启用状态</option>
          <option value="enabled">已启用</option>
          <option value="disabled">已停用</option>
        </select>
        <button v-if="q || enabledFilter !== 'all'" type="button" class="btn ghost filter-reset" @click="q = ''; enabledFilter = 'all'">重置</button>
        <span class="muted">共 {{ filtered.length }} 条</span>
      </div>
      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">
        <template v-if="items.length">没有符合条件的结果。<button type="button" class="btn ghost" @click="q = ''; enabledFilter = 'all'">重置</button></template>
        <template v-else>暂无算法。点击「新增算法」登记。</template>
      </div>
      <table v-else>
        <thead><tr><th>名称</th><th>编码</th><th>标签</th><th>模型</th><th>启用</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="a in paged" :key="a.id">
            <td>{{ a.name }}</td>
            <td>{{ a.code }}</td>
            <td><span class="tag" v-for="l in a.labels" :key="l" style="margin-right:4px">{{ l }}</span></td>
            <td>{{ modelName(a.model_id) }}</td>
            <td><span class="tag" :class="a.enabled?'ok':''">{{ a.enabled ? '是' : '否' }}</span></td>
            <td class="row">
              <button class="btn secondary" @click="openEdit(a)">编辑</button>
              <button class="btn ghost" @click="openRebind(a)">换模型</button>
              <button class="btn ghost" @click="toggle(a)">{{ a.enabled ? '停用' : '启用' }}</button>
              <button class="btn danger" @click="remove(a)">删除</button>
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

    <ModalDialog :open="open" :title="editingId ? '编辑算法' : '新增算法'" :saving="saving" @cancel="close" @confirm="save">
      <div class="form-grid">
        <label>名称<input v-model="form.name" /></label>
        <label>编码<input v-model="form.code" /></label>
        <label class="full">标签（逗号分隔）<input v-model="labelsText" placeholder="人,车" /></label>
        <label class="full">绑定模型
          <select v-model="form.model_id">
            <option value="">请选择模型</option>
            <option v-for="m in models" :key="m.id" :value="m.id">{{ m.name }} ({{ m.version }})</option>
          </select>
        </label>
        <label class="full">默认阈值（人:0.5）<input v-model="thresholdText" /></label>
        <label class="full">说明<input v-model="form.description" /></label>
        <p class="muted full">这里的默认阈值只是算法登记信息。运行时实际阈值在 workflow 的阈值节点里设置。</p>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
    </ModalDialog>

    <ModalDialog :open="rebindOpen" title="更换绑定模型" confirm-text="确认更换" :saving="saving" @cancel="rebindOpen=false" @confirm="doRebind">
      <label>算法 {{ rebindTarget?.name }}
        <select v-model="rebindModelId">
          <option v-for="m in models" :key="m.id" :value="m.id">{{ m.name }} ({{ m.version }})</option>
        </select>
      </label>
      <p v-if="formError" class="banner error" style="margin-top:12px">{{ formError }}</p>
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
const models = ref<any[]>([])
const q = ref('')
const enabledFilter = ref('all')
const open = ref(false)
const rebindOpen = ref(false)
const rebindTarget = ref<any | null>(null)
const rebindModelId = ref('')
const editingId = ref('')
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const labelsText = ref('人')
const thresholdText = ref('人:0.5')
const form = reactive({ name: '', code: '', model_id: '', description: '' })

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  return items.value.filter(a => {
    if (enabledFilter.value === 'enabled' && !a.enabled) return false
    if (enabledFilter.value === 'disabled' && a.enabled) return false
    if (!s) return true
    return String(a.name || '').toLowerCase().includes(s) ||
      String(a.code || '').toLowerCase().includes(s) ||
      (a.labels || []).some((l: string) => String(l).toLowerCase().includes(s)) ||
      String(modelName(a.model_id) || '').toLowerCase().includes(s)
  })
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg

function modelName(id: string) {
  return models.value.find(m => m.id === id)?.name || id?.slice(0, 8) || '-'
}
function show(type: string, text: string) {
  banner.value = { type, text }
  if (type === 'ok') setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3000)
}
function parseThresholds(text: string) {
  const out: Record<string, number> = {}
  for (const part of text.split(/[,，]/)) {
    const s = part.trim()
    if (!s) continue
    const i = s.indexOf(':')
    if (i < 0) throw new Error(`格式应为 标签:阈值，收到 ${s}`)
    const n = Number(s.slice(i + 1).trim())
    if (Number.isNaN(n)) throw new Error(`阈值不是数字：${s}`)
    out[s.slice(0, i).trim()] = n
  }
  return out
}
function resetForm() {
  form.name = ''
  form.code = ''
  form.model_id = models.value[0]?.id || ''
  form.description = ''
  labelsText.value = '人'
  thresholdText.value = '人:0.5'
  formError.value = ''
}
function openCreate() {
  editingId.value = ''
  resetForm()
  open.value = true
}
function openEdit(a: any) {
  editingId.value = a.id
  form.name = a.name || ''
  form.code = a.code || ''
  form.model_id = a.model_id || ''
  form.description = a.description || ''
  labelsText.value = (a.labels || []).join(',')
  thresholdText.value = Object.entries(a.default_thresholds || {}).map(([k, v]) => `${k}:${v}`).join(', ')
  formError.value = ''
  open.value = true
}
function close() { open.value = false }
function openRebind(a: any) {
  rebindTarget.value = a
  rebindModelId.value = a.model_id || models.value[0]?.id || ''
  formError.value = ''
  rebindOpen.value = true
}
async function load() {
  loadError.value = ''
  try {
    const [algs, ms] = await Promise.all([api.listAlgorithms(), api.listModels()])
    items.value = algs
    models.value = ms
  } catch (e: any) {
    loadError.value = e.message || String(e)
  }
}
async function save() {
  formError.value = ''
  saving.value = true
  try {
    if (!form.name.trim()) throw new Error('请填写算法名称')
    if (!form.code.trim()) throw new Error('请填写编码')
    if (!form.model_id) throw new Error('请选择模型')
    const body = {
      name: form.name,
      code: form.code,
      model_id: form.model_id,
      description: form.description,
      labels: labelsText.value.split(/[,，]/).map(s => s.trim()).filter(Boolean),
      default_thresholds: parseThresholds(thresholdText.value),
    }
    if (editingId.value) await api.updateAlgorithm(editingId.value, body)
    else await api.createAlgorithm(body)
    open.value = false
    show('ok', editingId.value ? '算法已更新' : '算法已注册')
    await load()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}
async function doRebind() {
  if (!rebindTarget.value) return
  saving.value = true
  formError.value = ''
  try {
    await api.rebindModel(rebindTarget.value.id, rebindModelId.value)
    rebindOpen.value = false
    show('ok', '模型已更换')
    await load()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}
async function toggle(a: any) {
  try {
    await api.enableAlgorithm(a.id, !a.enabled)
    show('ok', a.enabled ? '已停用' : '已启用')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function remove(a: any) {
  if (!confirm(`确认删除算法「${a.name}」？`)) return
  try {
    await api.deleteAlgorithm(a.id)
    show('ok', '已删除')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
onMounted(load)
</script>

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
        <thead><tr><th>名称</th><th>版本</th><th>框架</th><th>接入方式</th><th>部署/连接状态</th><th>标签映射</th><th>默认阈值</th><th>启用</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="m in paged" :key="m.id">
            <td>{{ m.name }}</td>
            <td>{{ m.version }}</td>
            <td>{{ m.framework }}</td>
            <td><span class="tag" :class="m.access_mode === 'api' ? 'api' : 'local'">{{ m.access_mode === 'api' ? 'API 请求' : '本地部署' }}</span></td>
            <td>
              <span class="tag" :class="statusClass(m.deploy_status)">{{ statusText(m.deploy_status, m.access_mode) }}</span>
              <div v-if="m.deploy_error" class="muted status-err">{{ m.deploy_error }}</div>
            </td>
            <td>{{ formatMap(m.label_mapping) }}</td>
            <td>{{ formatMap(m.default_thresholds) }}</td>
            <td><span class="tag" :class="m.enabled?'ok':''">{{ m.enabled ? '是' : '否' }}</span></td>
            <td class="row ops">
              <button class="btn secondary" @click="openEdit(m)">编辑</button>
              <template v-if="m.access_mode !== 'api'">
                <button v-if="localAction(m) === 'deploy'" class="btn ghost" @click="deploy(m, 'deploy')">部署</button>
                <button v-else-if="localAction(m) === 'start'" class="btn ghost" @click="deploy(m, 'start')">启动</button>
                <button v-else-if="localAction(m) === 'stop'" class="btn ghost" @click="deploy(m, 'stop')">停止</button>
              </template>
              <button v-else class="btn ghost" @click="test(m)">测试请求</button>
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
            <option v-for="opt in frameworkOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
          </select>
        </label>
        <label>模型地址<input v-model="form.uri" placeholder="file:// 或 http(s)://" /></label>
        <label class="full">接入方式
          <span class="access-switch">
            <label><input type="radio" value="local" v-model="form.access_mode" @change="onAccessModeChange" /> 本地部署</label>
            <label><input type="radio" value="api" v-model="form.access_mode" @change="onAccessModeChange" /> API 请求</label>
          </span>
        </label>
        <template v-if="form.access_mode !== 'api'">
          <label>部署目标<input v-model="form.deploy_target" placeholder="本机 或 指定服务器名称/地址" /></label>
          <label>本地服务协议
            <select v-model="form.local_protocol">
              <option value="">自动</option>
              <option value="grpc">gRPC（如 YOLO 推理服务）</option>
              <option value="openai">OpenAI 兼容（vLLM）</option>
            </select>
          </label>
          <label class="full">本地服务地址<input v-model="form.local_endpoint" placeholder="例如 host.docker.internal:50051 或 http://host.docker.internal:8000" /></label>
          <p class="muted full">模型文件或权重路径填写在上方「模型地址」。部署 / 启动会登记部署并探测本地服务；已有的 YOLO11n 本地实测服务只做关联，不会被停止。</p>
        </template>
        <template v-else>
          <label>API 协议
            <select v-model="form.api_protocol">
              <option value="openai">OpenAI 兼容（vLLM /v1/chat/completions）</option>
            </select>
          </label>
          <label>API 模型名<input v-model="form.api_model_name" placeholder="vLLM served model name" /></label>
          <label class="full">API 地址<input v-model="form.api_base_url" placeholder="例如 http://host.docker.internal:8000" /></label>
          <label class="full">API 密钥（可选，保存后不回显）<input type="password" v-model="form.api_key" autocomplete="new-password" :placeholder="editingKeySet ? '已保存密钥，留空表示不修改' : '可留空'" /></label>
        </template>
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
const form = reactive({ name: '', version: '1', framework: 'onnx', uri: '', description: '', access_mode: 'local', deploy_target: '', local_endpoint: '', local_protocol: '', api_base_url: '', api_protocol: 'openai', api_model_name: '', api_key: '' })
const editingKeySet = ref(false)
const LOCAL_FRAMEWORKS = [
  { value: 'onnx', label: 'ONNX' },
  { value: 'tensorrt', label: 'TensorRT' },
  { value: 'openvino', label: 'OpenVINO' },
]
const API_FRAMEWORKS = [{ value: 'vllm', label: 'vLLM' }]
const FRAMEWORK_LABELS: Record<string, string> = { onnx: 'ONNX', tensorrt: 'TensorRT', openvino: 'OpenVINO', vllm: 'vLLM' }
const lastLocalFramework = ref('onnx')
// 按接入方式给出框架选项；库里已保存但不在当前列表中的框架也保留，保证回显且普通保存不改写。
const frameworkOptions = computed(() => {
  const base = form.access_mode === 'api' ? API_FRAMEWORKS : LOCAL_FRAMEWORKS
  const cur = String(form.framework || '').trim()
  if (cur && !base.some(o => o.value === cur)) {
    return [...base, { value: cur, label: FRAMEWORK_LABELS[cur.toLowerCase()] || cur }]
  }
  return base
})
function onAccessModeChange() {
  if (form.access_mode === 'api') {
    if (String(form.framework || '').toLowerCase() !== 'vllm') lastLocalFramework.value = form.framework || 'onnx'
    form.framework = 'vllm'
    if (!editingId.value) {
      if (mappingText.value.trim() === 'person:人') mappingText.value = ''
      if (thresholdText.value.trim() === '人:0.5') thresholdText.value = ''
    }
  } else {
    if (!form.framework || String(form.framework).toLowerCase() === 'vllm') {
      const prev = lastLocalFramework.value
      form.framework = prev && prev.toLowerCase() !== 'vllm' ? prev : 'onnx'
    }
    if (!editingId.value) {
      if (!mappingText.value.trim()) mappingText.value = 'person:人'
      if (!thresholdText.value.trim()) thresholdText.value = '人:0.5'
    }
  }
}
// 本地模型按状态只给一个动作：未部署/失败 → 部署；已停止 → 启动；运行中 → 停止。
// 平台实测视频共用的 YOLO 本地服务不允许在模型管理中停止，因此运行中的 YOLO 不显示停止。
function localAction(m: any): 'deploy' | 'start' | 'stop' | '' {
  const s = m.deploy_status || 'not_deployed'
  if (s === 'running') {
    const key = `${m.name || ''} ${m.uri || ''}`.toLowerCase()
    return key.includes('yolo') ? '' : 'stop'
  }
  if (s === 'stopped') return 'start'
  return 'deploy'
}
function statusText(s: string, mode: string) {
  const map: Record<string, string> = { running: '运行中', stopped: '已停止', not_deployed: '未部署', connected: '已连通', failed: mode === 'api' ? '连接失败' : '部署失败', not_connected: '未接入', untested: '未测试' }
  return map[s] || (mode === 'api' ? '未测试' : '未部署')
}
function statusClass(s: string) {
  return s === 'running' || s === 'connected' ? 'ok' : (s === 'failed' ? 'bad' : '')
}
async function deploy(m: any, action: 'deploy' | 'start' | 'stop') {
  try {
    const fn = action === 'deploy' ? api.deployModel : action === 'start' ? api.startModel : api.stopModel
    const out = await fn(m.id)
    const label = action === 'deploy' ? '部署' : action === 'start' ? '启动' : '停止'
    if (out?.deploy_status === 'failed' || out?.deploy_status === 'not_deployed') show('error', `${label}未成功：${out.deploy_error || statusText(out.deploy_status, m.access_mode)}`)
    else show('ok', `${label}完成：${statusText(out?.deploy_status, m.access_mode)}`)
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function test(m: any) {
  try {
    const r = await api.testModel(m.id)
    const text = `「${m.name}」测试${r.ok ? '成功' : '失败'}：状态 ${statusText(r.status, m.access_mode)}，HTTP ${r.http_status || '-'}，耗时 ${r.elapsed_ms} ms${r.error ? '，错误：' + r.error : ''}${r.detail ? '，' + r.detail : ''}`
    show(r.ok ? 'ok' : 'error', text)
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}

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
  form.access_mode = 'local'
  form.deploy_target = ''
  form.local_endpoint = ''
  form.local_protocol = ''
  form.api_base_url = ''
  form.api_protocol = 'openai'
  form.api_model_name = ''
  form.api_key = ''
  editingKeySet.value = false
  lastLocalFramework.value = 'onnx'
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
  form.access_mode = m.access_mode === 'api' ? 'api' : 'local'
  form.deploy_target = m.deploy_target || ''
  form.local_endpoint = m.local_endpoint || ''
  form.local_protocol = m.local_protocol || ''
  form.api_base_url = m.api_base_url || ''
  form.api_protocol = m.api_protocol || 'openai'
  form.api_model_name = m.api_model_name || ''
  form.api_key = ''
  editingKeySet.value = !!m.api_key_set
  lastLocalFramework.value = form.access_mode === 'local' && String(form.framework).toLowerCase() !== 'vllm' ? form.framework : 'onnx'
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
      access_mode: form.access_mode,
      deploy_target: form.deploy_target,
      local_endpoint: form.local_endpoint,
      local_protocol: form.local_protocol,
      api_base_url: form.api_base_url,
      api_protocol: form.api_protocol,
      api_model_name: form.api_model_name,
      api_key: form.api_key,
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

<style scoped>
.access-switch { display: flex; gap: 16px; }
.tag.api { background: #ede9fe; color: #6d28d9; }
.tag.local { background: #e0f2fe; color: #0369a1; }
.tag.bad { background: #fee2e2; color: #b91c1c; }
.status-err { font-size: 12px; max-width: 220px; }
td.ops { flex-wrap: nowrap; white-space: nowrap; gap: 8px; }
td.ops .btn { padding: 6px 10px; }
</style>


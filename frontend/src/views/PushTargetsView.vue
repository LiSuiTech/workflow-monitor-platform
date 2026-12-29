<template>
  <div>
    <div class="page-header">
      <div>
        <h2>推送地址</h2>
        <p class="muted" style="margin:4px 0 0">维护告警数据推送的目标地址。Workflow 的数据推送节点从已启用的地址中检索选择。</p>
      </div>
      <button class="btn" @click="openCreate">新增推送地址</button>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>
    <div class="card">
      <div class="list-filter-bar">
        <div class="search-field">
          <input class="search-box" v-model="q" placeholder="搜索名称 / 地址 / 备注" />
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
        <template v-else>暂无推送地址。点击「新增推送地址」添加。</template>
      </div>
      <table v-else>
        <thead><tr><th>名称</th><th>地址</th><th>启用</th><th>备注</th><th>更新时间</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="t in paged" :key="t.id">
            <td>{{ t.name }}</td>
            <td style="word-break:break-all">{{ t.address }}</td>
            <td><span class="tag" :class="t.enabled ? 'ok' : ''">{{ t.enabled ? '是' : '否' }}</span></td>
            <td>{{ t.remark || '-' }}</td>
            <td>{{ fmtTime(t.updated_at) }}</td>
            <td class="row push-actions">
              <button class="btn secondary" :disabled="!!testingId" @click="runTest(t)">{{ testingId === t.id ? '测试中…' : '测试推送' }}</button>
              <button class="btn secondary" @click="openEdit(t)">编辑</button>
              <button class="btn ghost" @click="toggle(t)">{{ t.enabled ? '停用' : '启用' }}</button>
              <button class="btn danger" @click="remove(t)">删除</button>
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

    <ModalDialog :open="open" :title="editingId ? '编辑推送地址' : '新增推送地址'" :saving="saving" @cancel="close" @confirm="save">
      <div class="form-grid">
        <label class="full">名称<input v-model="form.name" placeholder="例如 告警接收服务" /></label>
        <label class="full">地址<input v-model="form.address" placeholder="https://example.local/alarm" /></label>
        <label class="full">备注<input v-model="form.remark" /></label>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
    </ModalDialog>

    <ModalDialog :open="testOpen" title="测试推送结果" @cancel="closeTest">
      <div class="push-test-result">
        <div v-if="testingId" class="banner info" role="status">正在向目标地址发送测试数据，请稍候…</div>
        <div class="push-test-summary">
          <div><span class="muted">测试结果</span>
            <div>
              <span v-if="testingId" class="tag warn">推送中…</span>
              <span v-else-if="testResult?.ok" class="tag ok">推送成功</span>
              <span v-else class="tag push-test-failed">推送失败</span>
            </div>
          </div>
          <div><span class="muted">HTTP 状态码</span><div>{{ testingId ? '-' : (testResult?.status_code || '无响应') }}</div></div>
          <div><span class="muted">耗时</span><div>{{ testingId || testResult?.latency_ms == null ? '-' : testResult.latency_ms + ' ms' }}</div></div>
        </div>
        <dl class="push-test-target">
          <dt class="muted">推送名称</dt><dd>{{ testTarget?.name }}</dd>
          <dt class="muted">目标地址</dt><dd>{{ testResult?.url || testTarget?.address }}</dd>
        </dl>
        <template v-if="!testingId">
          <div v-if="testError || (testResult && !testResult.ok)" class="banner error push-test-error" role="alert">
            <strong>错误信息</strong>
            <div>{{ testError || testResult?.error || '测试推送失败' }}</div>
          </div>
          <template v-if="testResult?.sent_payload">
            <details open>
              <summary>发送的测试 Payload（JSON）</summary>
              <pre>{{ JSON.stringify(testResult.sent_payload, null, 2) }}</pre>
            </details>
            <details open>
              <summary>目标响应内容</summary>
              <pre>{{ formattedResponse || (testResult.status_code ? '（响应内容为空）' : '（未收到响应）') }}</pre>
            </details>
          </template>
        </template>
      </div>
      <template #footer>
        <button class="btn secondary" type="button" @click="closeTest">关闭</button>
        <button class="btn" type="button" :disabled="!!testingId" @click="testTarget && runTest(testTarget)">
          {{ testingId ? '测试中…' : '再次测试' }}
        </button>
      </template>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api, type PushTestResult } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'
import ListPager from '../components/ListPager.vue'
import { usePagination } from '../composables/usePagination'

const items = ref<any[]>([])
const q = ref('')
const enabledFilter = ref('all')
const open = ref(false)
const editingId = ref('')
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const form = reactive({ name: '', address: '', remark: '' })

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  return items.value.filter(t => {
    if (enabledFilter.value === 'enabled' && !t.enabled) return false
    if (enabledFilter.value === 'disabled' && t.enabled) return false
    if (!s) return true
    return String(t.name || '').toLowerCase().includes(s) ||
      String(t.address || '').toLowerCase().includes(s) ||
      String(t.remark || '').toLowerCase().includes(s)
  })
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg

function fmtTime(v: string) {
  if (!v) return '-'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString('zh-CN', { hour12: false })
}
function show(type: string, text: string) {
  banner.value = { type, text }
  if (type === 'ok') setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3000)
}
function openCreate() {
  editingId.value = ''
  form.name = ''
  form.address = ''
  form.remark = ''
  formError.value = ''
  open.value = true
}
function openEdit(t: any) {
  editingId.value = t.id
  form.name = t.name || ''
  form.address = t.address || ''
  form.remark = t.remark || ''
  formError.value = ''
  open.value = true
}
function close() { open.value = false }
async function load() {
  loadError.value = ''
  try {
    items.value = (await api.listPushTargets()) || []
  } catch (e: any) {
    loadError.value = e.message || String(e)
  }
}
async function save() {
  formError.value = ''
  saving.value = true
  try {
    if (!form.name.trim()) throw new Error('请填写名称')
    if (!form.address.trim()) throw new Error('请填写地址')
    const body = { name: form.name.trim(), address: form.address.trim(), remark: form.remark.trim() }
    if (editingId.value) await api.updatePushTarget(editingId.value, body)
    else await api.createPushTarget(body)
    open.value = false
    show('ok', editingId.value ? '推送地址已更新' : '推送地址已新增')
    await load()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}
const testOpen = ref(false)
const testTarget = ref<any>(null)
const testingId = ref('')
const testResult = ref<Partial<PushTestResult> | null>(null)
const testError = ref('')

const formattedResponse = computed(() => {
  const text = testResult.value?.response_preview || ''
  if (!text) return ''
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
})

async function runTest(t: any) {
  if (testingId.value) return
  testingId.value = t.id
  testTarget.value = { ...t }
  testResult.value = null
  testError.value = ''
  testOpen.value = true
  try {
    testResult.value = await api.testPushTarget(t.id)
  } catch (e: any) {
    testError.value = e?.message || String(e)
  } finally {
    testingId.value = ''
  }
}
function closeTest() { testOpen.value = false }

async function toggle(t: any) {
  try {
    await api.enablePushTarget(t.id, !t.enabled)
    show('ok', t.enabled ? '已停用' : '已启用')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
async function remove(t: any) {
  if (!confirm('确认删除推送地址「' + t.name + '」？已引用它的流程在推送时会失败。')) return
  try {
    await api.deletePushTarget(t.id)
    show('ok', '已删除')
    await load()
  } catch (e: any) { show('error', e.message || String(e)) }
}
onMounted(load)
</script>

<style scoped>
.push-actions { gap: 6px; flex-wrap: nowrap; white-space: nowrap; }
.push-test-summary {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 12px;
  padding: 12px 14px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  margin-bottom: 14px;
}
.push-test-summary > div > div { margin-top: 6px; font-weight: 600; }
.push-test-failed { background: #fee2e2; color: #b91c1c; }
.push-test-target {
  display: grid;
  grid-template-columns: 64px 1fr;
  gap: 8px 12px;
  margin: 0 0 14px;
  font-size: 14px;
}
.push-test-target dd { margin: 0; overflow-wrap: anywhere; }
.push-test-error { overflow-wrap: anywhere; }
.push-test-error div { margin-top: 4px; }
.push-test-result details { margin-top: 12px; }
.push-test-result summary { cursor: pointer; font-weight: 600; font-size: 14px; }
.push-test-result pre {
  margin: 8px 0 0;
  padding: 12px;
  max-height: 220px;
  overflow: auto;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 8px;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>

<style>
.modal-panel:has(.push-test-result) { width: min(720px, 100%); }
</style>

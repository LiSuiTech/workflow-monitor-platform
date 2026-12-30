<template>
  <div>
    <div class="page-header">
      <div>
        <h2>任务管理</h2>
        <p class="muted" style="margin:4px 0 0">任务 = 已发布流程 + 绑定设备。算法与模型由「流程编排」统一管理；运行中的任务可调整检测标签、设置告警框（ROI）或切换流程，已停止的任务可启动、编辑或删除。</p>
      </div>
      <div class="row">
        <button class="btn secondary" @click="reload">刷新</button>
        <button class="btn" @click="openCreate">新建任务</button>
      </div>
    </div>

    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>

    <div class="card">
      <div class="list-filter-bar">
        <div class="search-field">
          <input class="search-box" v-model="q" placeholder="搜索任务名称 / 流程 / 设备 / 算法 / ID" />
          <button v-if="q" type="button" class="search-clear" aria-label="清空关键词" @click="q = ''">×</button>
        </div>
        <select v-model="statusFilter" aria-label="按任务状态筛选">
          <option value="all">全部状态</option>
          <option value="running">运行中</option>
          <option value="stopped">已停止</option>
          <option value="failed">失败</option>
        </select>
        <button v-if="q || statusFilter !== 'all'" type="button" class="btn ghost filter-reset" @click="q = ''; statusFilter = 'all'">重置</button>
        <span class="muted">共 {{ filtered.length }} 条</span>
      </div>
      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">
        <template v-if="instances.length">
          没有符合条件的结果。
          <button type="button" class="btn ghost" @click="q = ''; statusFilter = 'all'">重置</button>
        </template>
        <template v-else>暂无任务。点击右上角「新建任务」，选择已发布流程和绑定设备后保存或启动。</template>
      </div>
      <div v-else class="table-scroll">
      <table class="task-table">
        <colgroup>
          <col style="width:180px" /><col style="width:92px" /><col style="width:180px" /><col style="width:170px" />
          <col style="width:190px" /><col style="width:210px" /><col style="width:96px" /><col style="width:360px" />
        </colgroup>
        <thead>
          <tr><th>名称</th><th>状态</th><th>流程版本</th><th>使用算法</th><th>绑定设备</th><th>标签</th><th>告警开关</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="inst in paged" :key="inst.id" :class="{ active: selected?.id === inst.id }">
            <td>{{ inst.name || inst.id.slice(0,8) }}</td>
            <td><span class="tag" :class="statusClass(inst.status)">{{ statusLabel(inst.status) }}</span></td>
            <td>{{ workflowLabel(inst) }}</td>
            <td>
              <span v-for="a in algorithmNames(inst)" :key="a" class="algo-pill">{{ a }}</span>
            </td>
            <td>
              <template v-if="(inst.device_ids || []).length">
                <div v-for="id in inst.device_ids" :key="id" class="device-line">{{ deviceLabel(id) }}</div>
              </template>
              <span v-else class="muted">-</span>
            </td>
            <td>
              <div v-if="(inst.active_labels || []).length" class="label-tags" :title="(inst.active_labels || []).join('、')">
                <span v-for="lb in (inst.active_labels || []).slice(0, 3)" :key="lb" class="label-tag">{{ lb }}</span>
                <span v-if="(inst.active_labels || []).length > 3" class="label-more">+{{ (inst.active_labels || []).length - 3 }}</span>
              </div>
              <span v-else class="muted">流程默认</span>
            </td>
            <td>
              <template v-if="isVideoTask(inst)">ROI {{ inst.roi_state?.open ? '开' : '关' }}</template>
              <template v-else>范围 {{ inst.scope_open ? '开' : '关' }}</template>
            </td>
            <td class="actions-cell"><div class="ops-flex">
              <button class="btn secondary" @click="select(inst)">详情</button>
              <template v-if="inst.status==='running'">
                <button class="btn ghost" @click="openLabels(inst)">标签</button>
                <button v-if="isVideoTask(inst)" class="btn ghost" @click="openRoiModal(inst)">设置 ROI</button>
                <button v-else class="btn ghost" @click="doSetScope(inst, !inst.scope_open)">{{ inst.scope_open ? '关范围' : '开范围' }}</button>
                <button class="btn ghost" @click="openSwitch(inst)">切换流程</button>
                <button class="btn danger" @click="stop(inst.id)">停止</button>
              </template>
              <template v-else>
                <button class="btn" @click="restart(inst)">启动</button>
                <button class="btn ghost" @click="openEdit(inst)">编辑</button>
                <button class="btn danger" @click="removeTask(inst)">删除</button>
              </template>
            </div></td>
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

    <ModalDialog :open="detailOpen && !!selected" :title="'任务详情 · ' + (selected?.name || selected?.id || '')" @cancel="closeDetail">
      <div class="instance-detail">
      <dl class="detail-grid">
        <dt>任务 ID</dt><dd class="muted">{{ selected.id }}</dd>
        <dt>状态</dt><dd><span class="tag" :class="statusClass(selected.status)">{{ statusLabel(selected.status) }}</span></dd>
        <dt>流程</dt><dd>{{ workflowLabel(selected) }}</dd>
        <dt>使用算法</dt><dd><span v-for="a in algorithmNames(selected)" :key="a" class="algo-pill">{{ a }}</span></dd>
        <dt>对应模型</dt><dd>{{ modelNames(selected).join('、') || '-' }}</dd>
        <dt>绑定设备</dt><dd>{{ (selected.device_ids || []).map(deviceLabel).join('、') || '-' }}</dd>
        <dt>标签</dt><dd>{{ (selected.active_labels || []).join(',') || '流程默认' }}</dd>
        <dt>告警开关</dt>
        <dd>
          <template v-if="isVideoTask(selected)">ROI {{ selected.roi_state?.open ? '开' : '关' }}</template>
          <template v-else>范围 {{ selected.scope_open ? '开' : '关' }}</template>
        </dd>
      </dl>
      <h4>告警</h4>
      <div v-if="alarmError" class="banner error">{{ alarmError }}</div>
      <div v-else-if="!alarms.length" class="empty-state" style="padding:16px">暂无告警记录</div>
      <table v-else>
        <thead><tr><th>时间</th><th>标签</th><th>置信度</th><th>设备</th></tr></thead>
        <tbody>
          <tr v-for="a in pagedAlarms" :key="a.id">
            <td>{{ formatBeijing(a.created_at) }}</td>
            <td>{{ a.label }}</td>
            <td>{{ formatConfidence(a.confidence) }}</td>
            <td>{{ deviceName(a.device_id) }}</td>
          </tr>
        </tbody>
      </table>
      <ListPager
        v-model:page="alarmPage"
        v-model:page-size="alarmPageSize"
        :total="alarms.length"
      />
          </div>
      <template #footer>
        <button class="btn secondary" type="button" @click="closeDetail">关闭</button>
      </template>
    </ModalDialog>

    <ModalDialog :open="taskOpen" :title="taskMode === 'edit' ? '编辑任务' : '新建任务'" @cancel="taskOpen=false">
      <div class="form-grid">
        <label class="full">任务名称
          <input v-model="taskForm.name" placeholder="例如 巡检-1" />
        </label>
        <label class="full">已发布流程
          <select v-model="taskForm.workflow_id" @change="onWorkflowPicked">
            <option value="">请选择</option>
            <option v-for="w in workflowOptions" :key="w.id" :value="w.id">{{ w.name }} (v{{ w.version }}){{ w.status !== 'published' ? '（当前未发布，将使用最新已发布版本）' : '' }}</option>
          </select>
        </label>
        <div v-if="pickedWorkflow" class="full preview-box">
          <div class="preview-row"><span class="preview-label">流程包含的算法</span>
            <span>
              <span v-for="a in workflowAlgorithmNames(pickedWorkflow)" :key="a" class="algo-pill">{{ a }}</span>
            </span>
          </div>
          <div class="preview-row"><span class="preview-label">默认设备类型</span>
            <span class="tag">{{ typeLabel(pickedWorkflow.device_type) }}</span>
          </div>
          <div class="preview-row"><span class="preview-label">流程已绑定设备</span>
            <span>{{ pickedBindings.length ? pickedBindings.map((b: any) => b.device_name || deviceLabel(b.device_id)).join('、') : '未绑定' }}</span>
          </div>
        </div>
        <div class="full">
          <div class="label-chips-title">绑定设备（可多选{{ pickedWorkflow?.device_type ? '，已按' + typeLabel(pickedWorkflow.device_type) + '过滤' : '' }}）</div>
          <div v-if="!candidateDevices.length" class="muted">没有符合该流程设备类型的设备，请先到「设备管理」登记。</div>
          <label v-for="d in candidateDevices" :key="d.id" class="device-check">
            <input type="checkbox" :value="d.id" v-model="taskForm.device_ids" :disabled="d.enabled === false" />
            <span>{{ d.name }}（{{ typeLabel(d.type) }}）{{ d.enabled === false ? '（已停用）' : '' }}</span>
          </label>
          <p class="muted label-hint">不勾选时，启动将使用该流程在「绑定设备」中启用的设备组合。</p>
        </div>
        <p v-if="!published.length" class="muted full">还没有已发布的流程，请先到「流程编排」发布。</p>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
      <template #footer>
        <button class="btn secondary" type="button" @click="taskOpen=false">取消</button>
        <template v-if="taskMode === 'create'">
          <button class="btn secondary" type="button" :disabled="saving" @click="submitTask(false)">仅保存</button>
          <button class="btn" type="button" :disabled="saving" @click="submitTask(true)">保存并启动</button>
        </template>
        <button v-else class="btn" type="button" :disabled="saving" @click="submitTask(false)">保存修改</button>
      </template>
    </ModalDialog>

    <ModalDialog :open="labelsOpen" title="设置标签" confirm-text="应用" :saving="saving" @cancel="labelsOpen=false" @confirm="applyLabels">
      <div class="label-chips-title">常用标签（点一下选中 / 取消）</div>
      <div class="label-chips">
        <button
          v-for="lb in commonLabels"
          :key="lb"
          type="button"
          class="label-chip"
          :class="{ on: currentLabels.includes(lb) }"
          @click="toggleLabel(lb)"
        >{{ currentLabels.includes(lb) ? '✓ ' : '' }}{{ lb }}</button>
      </div>
      <label>标签（逗号分隔，可手动输入其他标签）
        <input v-model="labelsText" placeholder="例如：人,小汽车,自行车" />
      </label>
      <p class="muted label-hint">任务标签只能在流程检测节点已配置的标签内收窄，不能加入流程没有配置的标签。留空表示使用流程检测节点配置的全部标签。阈值不在这里设置，请在流程编排的目标检测节点「标签阈值」中配置；没有配置阈值的标签不会输出。</p>
      <p v-if="formError" class="banner error" style="margin-top:12px">{{ formError }}</p>
    </ModalDialog>

    <ModalDialog :open="switchOpen" title="切换流程" confirm-text="执行切换" :saving="saving" @cancel="switchOpen=false" @confirm="applySwitch">
      <div class="form-grid">
        <p class="full muted" style="margin:0">当前流程：{{ actionInst ? workflowLabel(actionInst) : '-' }}。算法与模型由流程编排统一管理，切换流程后任务将使用目标流程最新已发布版本中的算法与模型。</p>
        <label class="full">目标流程（已发布）
          <select v-model="switchWf">
            <option value="">请选择</option>
            <option v-for="w in published" :key="w.id" :value="w.id">{{ w.name }} (v{{ w.version }}){{ w.id === actionInst?.workflow_id ? '（当前流程，切换到最新版本）' : '' }}</option>
          </select>
        </label>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
    </ModalDialog>

    <LiveRoiModal
      :visible="roiModalOpen"
      :instance="roiModalInst"
      @close="roiModalOpen = false"
      @saved="onRoiSaved"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'
import LiveRoiModal from '../components/LiveRoiModal.vue'
import ListPager from '../components/ListPager.vue'
import { usePagination } from '../composables/usePagination'

const instances = ref<any[]>([])
const workflows = ref<any[]>([])
const devices = ref<any[]>([])
const algorithms = ref<any[]>([])
const models = ref<any[]>([])
const bindingsByWf = ref<Record<string, any[]>>({})
const selected = ref<any | null>(null)
const detailOpen = ref(false)
const alarms = ref<any[]>([])
const alarmError = ref('')
const q = ref('')
const statusFilter = ref('all')
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const saving = ref(false)

const taskOpen = ref(false)
const taskMode = ref<'create' | 'edit'>('create')
const editingTask = ref<any | null>(null)
const labelsOpen = ref(false)
const roiModalOpen = ref(false)
const roiModalInst = ref<any | null>(null)
const switchOpen = ref(false)
const actionInst = ref<any | null>(null)

const labelsText = ref('')
const commonLabels = ['人', '小汽车', '货车', '公交车', '自行车', '电动车/摩托车']
const currentLabels = computed(() => labelsText.value.split(/[,，]/).map(s => s.trim()).filter(Boolean))

function toggleLabel(lb: string) {
  const list = [...currentLabels.value]
  const idx = list.indexOf(lb)
  if (idx >= 0) list.splice(idx, 1)
  else list.push(lb)
  labelsText.value = list.join(',')
}

// 视频任务：流程里有视频输入 / 检测 / ROI / 标注流节点，或已有 ROI 状态；服务器监控等任务视为非视频任务。
function isVideoTask(inst: any) {
  const nodes: any[] = inst?.graph_snapshot?.nodes || []
  const types = nodes.map(n => String(n?.type || ''))
  if (types.some(t => t.includes('server') || t === 'monitor_scope')) {
    if (!types.some(t => t === 'label_detect' || t === 'roi' || t === 'annotated_stream')) return false
  }
  if (types.some(t => ['video_in', 'label_detect', 'roi', 'roi_crop', 'annotated_stream'].includes(t))) return true
  if (inst?.roi_state) return true
  // 只有通用输入源、没有检测/ROI 节点的任务（如服务器/指标监控）按非视频任务处理
  return false
}

function openRoiModal(inst: any) {
  roiModalInst.value = inst
  roiModalOpen.value = true
}

async function onRoiSaved(payload: { action: 'open' | 'close' }) {
  showOk(payload?.action === 'close' ? '告警框（ROI）已关闭' : 'ROI 已保存并开启')
  await reload()
}

const taskForm = reactive<{ name: string; workflow_id: string; device_ids: string[] }>({ name: '', workflow_id: '', device_ids: [] })
const switchWf = ref('')

const published = computed(() => workflows.value.filter(w => w.status === 'published'))
// 编辑时若原流程当前为草稿（已发布过旧版本），也列出来以便回显
const workflowOptions = computed(() => {
  const list = [...published.value]
  const cur = taskForm.workflow_id
  if (cur && !list.some(w => w.id === cur)) {
    const w = workflows.value.find(x => x.id === cur)
    if (w) list.push(w)
  }
  return list
})
const pickedWorkflow = computed(() => workflows.value.find(w => w.id === taskForm.workflow_id) || null)
const pickedBindings = computed(() => (taskForm.workflow_id ? (bindingsByWf.value[taskForm.workflow_id] || []) : []))
const candidateDevices = computed(() => {
  const t = pickedWorkflow.value?.device_type
  const chosen = new Set(taskForm.device_ids)
  return devices.value.filter(d => (!t || d.type === t || chosen.has(d.id)) && (d.enabled !== false || chosen.has(d.id)))
})

function shortId(id?: string) { return id ? id.slice(0, 8) : '-' }
function typeLabel(t?: string) {
  return ({ camera: '摄像头', drone: '无人机', server: '服务器' } as Record<string, string>)[t || ''] || (t || '未指定')
}
function statusClass(s: string) { return s === 'running' ? 'ok' : (s === 'failed' ? 'bad' : '') }
function workflowOf(id?: string) { return workflows.value.find(w => w.id === id) }
function workflowLabel(inst: any) {
  const w = workflowOf(inst?.workflow_id)
  return (w?.name || shortId(inst?.workflow_id)) + ' @ v' + (inst?.workflow_version ?? '-')
}
function deviceLabel(id: string) { return devices.value.find(d => d.id === id)?.name || shortId(id) }
function algorithmById(id?: string) { return id ? algorithms.value.find(a => a.id === id) : undefined }

// 解析流程快照中的检测节点算法（运行时若有算法覆盖则优先显示覆盖后的算法）
function detectAlgorithms(inst: any): { alg?: any; algId?: string; modelId?: string; nodeName?: string }[] {
  const nodes: any[] = inst?.graph_snapshot?.nodes || []
  const out: { alg?: any; algId?: string; modelId?: string; nodeName?: string }[] = []
  for (const n of nodes) {
    if (n?.type !== 'label_detect') continue
    const algId = inst?.algorithm_overrides?.[n.id] || n?.params?.algorithm_id
    const alg = algorithmById(algId)
    const modelId = inst?.model_overrides?.[n.id] || inst?.model_overrides?.[algId] || n?.params?.model_id || alg?.model_id
    out.push({ alg, algId, modelId, nodeName: n?.name })
  }
  return out
}
function algorithmNames(inst: any): string[] {
  const list = detectAlgorithms(inst)
  if (!list.length) {
    const nodes: any[] = inst?.graph_snapshot?.nodes || []
    const server = nodes.some(n => ['monitor_scope', 'log_metric_in', 'fault_correlate'].includes(String(n?.type || '')))
    return [server || !isVideoTask(inst) ? '服务器指标采集' : '-']
  }
  // 检测节点未绑定算法（只配了模型和标签）时，显示节点名称，避免出现「未指定算法」
  const names = list.map(x => x.alg?.name || (x.algId ? '算法 ' + shortId(x.algId) : (x.nodeName || '目标检测')))
  return Array.from(new Set(names))
}
function modelNames(inst: any): string[] {
  const ids = detectAlgorithms(inst).map(x => x.modelId).filter(Boolean) as string[]
  return Array.from(new Set(ids.map(id => models.value.find(m => m.id === id)?.name || shortId(id))))
}
function workflowAlgorithmNames(w: any): string[] {
  return algorithmNames({ graph_snapshot: w?.graph, workflow_id: w?.id })
}

function statusLabel(s: string) {
  return ({ running: '运行中', stopped: '已停止', failed: '失败' } as Record<string, string>)[s] || s || '-'
}

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  return instances.value.filter(i => {
    if (statusFilter.value !== 'all' && i.status !== statusFilter.value) return false
    if (!s) return true
    return String(i.name || '').toLowerCase().includes(s) || String(i.id || '').toLowerCase().includes(s)
      || workflowLabel(i).toLowerCase().includes(s)
      || (i.device_ids || []).some((id: string) => deviceLabel(id).toLowerCase().includes(s))
      || algorithmNames(i).some((name: string) => String(name).toLowerCase().includes(s))
  })
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg
const apg = usePagination(alarms)
const { page: alarmPage, pageSize: alarmPageSize, paged: pagedAlarms } = apg

function showOk(text: string) { banner.value = { type: 'ok', text }; setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3500) }
function showErr(text: string) { banner.value = { type: 'error', text } }

async function loadBindings(list: any[]) {
  const map: Record<string, any[]> = {}
  await Promise.all(list.map(async (w) => {
    try { map[w.id] = await api.listWorkflowBindings(w.id) } catch { map[w.id] = [] }
  }))
  bindingsByWf.value = map
}

async function reload() {
  loadError.value = ''
  try {
    const [inst, wfs, devs, algs, mods] = await Promise.all([
      api.listInstances(),
      api.listWorkflows(),
      api.listDevices(),
      api.listAlgorithms(),
      api.listModels(),
    ])
    instances.value = inst
    workflows.value = wfs
    devices.value = devs
    algorithms.value = algs
    models.value = mods
    await loadBindings(wfs)
    if (selected.value) {
      selected.value = await api.getInstance(selected.value.id)
      alarms.value = await api.listAlarms(selected.value.id)
    }
  } catch (e: any) {
    loadError.value = e.message || String(e)
  }
}

function defaultDevicesFor(workflowId: string): string[] {
  return (bindingsByWf.value[workflowId] || []).filter((b: any) => b.enabled !== false).map((b: any) => b.device_id)
}

function openCreate() {
  formError.value = ''
  taskMode.value = 'create'
  editingTask.value = null
  taskForm.name = ''
  taskForm.workflow_id = published.value[0]?.id || ''
  taskForm.device_ids = taskForm.workflow_id ? defaultDevicesFor(taskForm.workflow_id) : []
  taskOpen.value = true
}

function openEdit(inst: any) {
  formError.value = ''
  taskMode.value = 'edit'
  editingTask.value = inst
  taskForm.name = inst.name || ''
  taskForm.workflow_id = inst.workflow_id || ''
  taskForm.device_ids = [...(inst.device_ids || [])]
  taskOpen.value = true
}

function onWorkflowPicked() {
  taskForm.device_ids = taskForm.workflow_id ? defaultDevicesFor(taskForm.workflow_id) : []
}

async function submitTask(autoStart: boolean) {
  formError.value = ''
  if (!taskForm.workflow_id) { formError.value = '请选择已发布的流程'; return }
  saving.value = true
  try {
    if (taskMode.value === 'create') {
      await api.createInstance({
        workflow_id: taskForm.workflow_id,
        name: taskForm.name || undefined,
        device_ids: taskForm.device_ids.length ? [...taskForm.device_ids] : undefined,
        auto_start: autoStart,
      })
      showOk(autoStart ? '任务已创建并启动' : '任务已保存（未启动）')
    } else if (editingTask.value) {
      await api.updateInstance(editingTask.value.id, {
        name: taskForm.name,
        workflow_id: taskForm.workflow_id,
        device_ids: [...taskForm.device_ids],
      })
      showOk('任务已更新')
    }
    taskOpen.value = false
    await reload()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}

async function restart(inst: any) {
  try {
    await api.restartInstance(inst.id)
    showOk('任务已启动')
    await reload()
  } catch (e: any) {
    showErr(e.message || String(e))
  }
}

async function removeTask(inst: any) {
  if (!confirm('确认删除任务「' + (inst.name || inst.id.slice(0, 8)) + '」？历史告警记录会保留。')) return
  try {
    await api.deleteInstance(inst.id)
    showOk('任务已删除')
    if (selected.value?.id === inst.id) closeDetail()
    await reload()
  } catch (e: any) {
    showErr(e.message || String(e))
  }
}

async function stop(id: string) {
  try {
    await api.stopInstance(id)
    showOk('任务已停止')
    await reload()
  } catch (e: any) {
    showErr(e.message || String(e))
  }
}

async function doSetScope(inst: any, open: boolean) {
  try {
    await api.setScope(inst.id, open)
    showOk(open ? '范围已开启' : '范围已关闭')
    await reload()
  } catch (e: any) {
    showErr(e.message || String(e))
  }
}

function formatBeijing(v: string) {
  if (!v) return '-'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit',
    hourCycle: 'h23',
  }).formatToParts(d)
  const get = (t: string) => parts.find(p => p.type === t)?.value || ''
  return get('year') + '-' + get('month') + '-' + get('day') + ' ' + get('hour') + ':' + get('minute') + ':' + get('second')
}

function formatConfidence(v: unknown) {
  const n = Number(v)
  return Number.isFinite(n) ? n.toFixed(2) : '-'
}

function deviceName(id: string) {
  if (!id) {
    const ids: string[] = selected.value?.device_ids || []
    if (ids.length === 1) id = ids[0]
    else return '-'
  }
  return devices.value.find((d) => d.id === id)?.name || id
}

function closeDetail() {
  detailOpen.value = false
  selected.value = null
  alarms.value = []
  alarmError.value = ''
}

async function select(inst: any) {
  alarmError.value = ''
  apg.resetPage()
  try {
    selected.value = await api.getInstance(inst.id)
    detailOpen.value = true
  } catch (e: any) {
    showErr(e.message || String(e))
    return
  }
  try {
    alarms.value = await api.listAlarms(inst.id)
  } catch (e: any) {
    alarms.value = []
    alarmError.value = e.message || String(e)
  }
}

function openLabels(inst: any) {
  actionInst.value = inst
  labelsText.value = (inst.active_labels || []).join(',')
  formError.value = ''
  labelsOpen.value = true
}

async function applyLabels() {
  if (!actionInst.value) return
  saving.value = true
  formError.value = ''
  try {
    await api.setLabels(actionInst.value.id, labelsText.value.split(/[,，]/).map(s => s.trim()).filter(Boolean))
    labelsOpen.value = false
    showOk('标签已更新')
    await reload()
    if (selected.value?.id === actionInst.value.id) await select(actionInst.value)
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}

function openSwitch(inst: any) {
  actionInst.value = inst
  formError.value = ''
  switchWf.value = ''
  switchOpen.value = true
}

async function applySwitch() {
  if (!actionInst.value) return
  saving.value = true
  formError.value = ''
  try {
    if (!switchWf.value) throw new Error('请选择流程')
    await api.switchWorkflow(actionInst.value.id, switchWf.value)
    switchOpen.value = false
    showOk('流程已切换')
    await reload()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}

onMounted(reload)
</script>

<style scoped>
tr.active { background: #eff6ff; }
.actions { flex-wrap: nowrap; white-space: nowrap; }
.label-chips-title { font-size: 13px; color: #475569; margin-bottom: 8px; }
.label-chips { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 14px; }
.label-chip {
  border: 1px solid #cbd5e1; background: #f8fafc; color: #334155;
  border-radius: 999px; padding: 5px 14px; font-size: 13px; cursor: pointer;
}
.label-chip:hover { border-color: #2563eb; }
.label-chip.on { background: #2563eb; border-color: #2563eb; color: #fff; }
.label-hint { font-size: 12px; margin: 8px 0 0; }
.instance-detail h4 { margin: 12px 0 8px; }
.algo-pill {
  display: inline-block; background: #eef2ff; color: #3730a3; border: 1px solid #c7d2fe;
  border-radius: 999px; padding: 1px 9px; font-size: 12px; margin: 1px 4px 1px 0; white-space: nowrap;
}
.device-line { white-space: nowrap; }
.preview-box { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; }
.preview-row { display: flex; gap: 12px; align-items: center; padding: 3px 0; font-size: 13px; }
.preview-label { color: #64748b; min-width: 110px; }
.device-check { display: flex; flex-direction: row; align-items: center; justify-content: flex-start; gap: 8px; padding: 6px 0; font-weight: normal; text-align: left; }
.device-check input { width: auto; }
.detail-grid { display: grid; grid-template-columns: 90px 1fr; gap: 6px 12px; margin: 0 0 8px; font-size: 13px; }
.detail-grid dt { color: #64748b; }
.detail-grid dd { margin: 0; }
.tag.bad { background: #fee2e2; color: #b91c1c; }

.table-scroll { width: 100%; overflow-x: auto; }
.task-table { width: 100%; min-width: 1478px; table-layout: fixed; }
.task-table th, .task-table td { white-space: normal; word-break: break-word; vertical-align: middle; }
.task-table td:first-child { font-weight: 600; color: #0f172a; }
.actions-cell { vertical-align: middle; }
.ops-flex { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.ops-flex .btn { padding: 5px 10px !important; font-size: 12px !important; min-width: 0 !important; width: auto !important; line-height: 1.4; }
.label-tags { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; }
.label-tag { background: #eff6ff; color: #1d4ed8; border-radius: 5px; padding: 2px 6px; font-size: 12px; line-height: 1.3; }
.label-more { font-size: 12px; color: #64748b; font-weight: 600; cursor: default; }
</style>

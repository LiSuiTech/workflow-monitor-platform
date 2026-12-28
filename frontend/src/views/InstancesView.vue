<template>
  <div>
    <div class="page-header">
      <div>
        <h2>任务管理</h2>
        <p class="muted" style="margin:4px 0 0">查看和管理已启动的检测任务。运行中的任务可调整检测标签、开关告警框（ROI），或切换模型/流程；已停止的任务可点「详情」查看告警记录。</p>
      </div>
      <div class="row">
        <button class="btn secondary" @click="reload">刷新</button>
        <button class="btn" @click="openStart">启动实例</button>
      </div>
    </div>

    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>

    <div class="card">
      <div class="row" style="margin-bottom:12px">
        <input class="search-box" v-model="q" placeholder="搜索实例名称 / ID" />
        <span class="muted">共 {{ filtered.length }} 条</span>
      </div>
      <div v-if="loadError" class="banner error">{{ loadError }}</div>
      <div v-else-if="!filtered.length" class="empty-state">
        暂无运行实例。点击右上角「启动实例」；可不选手动设备，改用流程的绑定组合。
      </div>
      <table v-else>
        <thead>
          <tr><th>名称</th><th>状态</th><th>流程版本</th><th>标签</th><th>告警开关</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="inst in paged" :key="inst.id" :class="{ active: selected?.id === inst.id }">
            <td>{{ inst.name || inst.id.slice(0,8) }}</td>
            <td><span class="tag" :class="inst.status==='running'?'ok':''">{{ inst.status }}</span></td>
            <td>{{ shortId(inst.workflow_id) }} @ v{{ inst.workflow_version }}</td>
            <td>{{ (inst.active_labels || []).join(',') || '-' }}</td>
            <td>
              <template v-if="isVideoTask(inst)">ROI {{ inst.roi_state?.open ? '开' : '关' }}</template>
              <template v-else>范围 {{ inst.scope_open ? '开' : '关' }}</template>
            </td>
            <td class="row actions">
              <button class="btn secondary" @click="select(inst)">详情</button>
              <template v-if="inst.status==='running'">
                <button class="btn ghost" @click="openLabels(inst)">标签</button>
                <button v-if="isVideoTask(inst)" class="btn ghost" @click="toggleROI(inst)">{{ inst.roi_state?.open ? '关框 (ROI)' : '开框 (ROI)' }}</button>
                <button v-else class="btn ghost" @click="doSetScope(inst, !inst.scope_open)">{{ inst.scope_open ? '关范围' : '开范围' }}</button>
                <button class="btn ghost" @click="openSwitch(inst)">切模型/流程</button>
                <button class="btn danger" @click="stop(inst.id)">停止</button>
              </template>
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

    <ModalDialog :open="detailOpen && !!selected" :title="'实例详情 · ' + (selected?.name || selected?.id || '')" @cancel="closeDetail">
      <div class="instance-detail">
      <p class="muted">ID {{ selected.id }} · workflow {{ selected.workflow_id }} · v{{ selected.workflow_version }}</p>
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

    <ModalDialog :open="startOpen" title="启动实例" confirm-text="启动" :saving="saving" @cancel="startOpen=false" @confirm="start">
      <div class="form-grid">
        <label class="full">已发布 Workflow
          <select v-model="startForm.workflow_id">
            <option value="">请选择</option>
            <option v-for="w in published" :key="w.id" :value="w.id">{{ w.name }} (v{{ w.version }})</option>
          </select>
        </label>
        <label class="full">实例名称
          <input v-model="startForm.name" placeholder="例如 巡检-1" />
        </label>
        <label class="full">设备（可选；留空则使用该 workflow 的启用绑定组合）
          <select v-model="startForm.device_id">
            <option value="">使用流程绑定组合</option>
            <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}（{{ typeLabel(d.type) }}）</option>
          </select>
        </label>
        <p class="muted full">启动时若未选手动设备，将读取该 workflow 在「绑定设备」中启用的设备组合。</p>
        <p v-if="!published.length" class="muted full">还没有已发布的 workflow，请先到编排页发布。</p>
        <p v-if="!devices.length" class="muted full">还没有设备，请先到设备注册页登记。</p>
        <p v-if="formError" class="banner error full" style="margin:0">{{ formError }}</p>
      </div>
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
      <p class="muted label-hint">点选常用标签或手动输入，留空恢复流程默认标签</p>
      <p v-if="formError" class="banner error" style="margin-top:12px">{{ formError }}</p>
    </ModalDialog>

    <ModalDialog :open="switchOpen" title="切换流程 / 算法 / 模型" confirm-text="执行切换" :saving="saving" @cancel="switchOpen=false" @confirm="applySwitch">
      <div class="form-grid">
        <label class="full">切换类型
          <select v-model="switchKind">
            <option value="workflow">切换流程</option>
            <option value="model">切换模型</option>
            <option value="algorithm">切换算法</option>
          </select>
        </label>
        <label v-if="switchKind==='workflow'" class="full">目标流程
          <select v-model="switchWf">
            <option value="">请选择</option>
            <option v-for="w in published" :key="w.id" :value="w.id">{{ w.name }}</option>
          </select>
        </label>
        <template v-if="switchKind==='model'">
          <label>节点/算法 ID<input v-model="switchModel.target_id" /></label>
          <label>模型 ID<input v-model="switchModel.model_id" /></label>
        </template>
        <template v-if="switchKind==='algorithm'">
          <label>节点 ID<input v-model="switchAlg.node_id" /></label>
          <label>算法 ID<input v-model="switchAlg.algorithm_id" /></label>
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

const instances = ref<any[]>([])
const workflows = ref<any[]>([])
const devices = ref<any[]>([])
const selected = ref<any | null>(null)
const detailOpen = ref(false)
const alarms = ref<any[]>([])
const alarmError = ref('')
const q = ref('')
const loadError = ref('')
const formError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
const saving = ref(false)

const startOpen = ref(false)
const labelsOpen = ref(false)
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

async function toggleROI(inst: any) {
  try {
    if (inst.roi_state?.open) {
      await api.closeROI(inst.id)
      showOk('告警框（ROI）已关闭')
    } else {
      const st = inst.roi_state || {}
      const node = (inst.graph_snapshot?.nodes || []).find((n: any) => n?.type === 'roi')
      const np = node?.params || {}
      const body: any = {
        source: st.source || np.source || 'camera_fixed',
        box: st.box || np.box || { x: 0, y: 0, width: 1, height: 1 },
        aspect_ratio: st.aspect_ratio || np.aspect_ratio || '',
        display_mode: st.display_mode || np.display_mode || '',
      }
      if (st.polygon || np.polygon) body.polygon = st.polygon || np.polygon
      if (st.ref_width) body.ref_width = st.ref_width
      if (st.ref_height) body.ref_height = st.ref_height
      await api.openROI(inst.id, body)
      showOk('告警框（ROI）已打开')
    }
    await reload()
  } catch (e: any) {
    showErr(e.message || String(e))
  }
}
const startForm = reactive({ workflow_id: '', name: '', device_id: '' })
const switchKind = ref<'workflow' | 'model' | 'algorithm'>('workflow')
const switchWf = ref('')
const switchModel = reactive({ target_id: '', model_id: '' })
const switchAlg = reactive({ node_id: '', algorithm_id: '' })

const published = computed(() => workflows.value.filter(w => w.status === 'published'))
const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  if (!s) return instances.value
  return instances.value.filter(i =>
    String(i.name || '').toLowerCase().includes(s) || String(i.id || '').toLowerCase().includes(s)
  )
})
const pg = usePagination(filtered)
const { page, pageSize, paged } = pg
const apg = usePagination(alarms)
const { page: alarmPage, pageSize: alarmPageSize, paged: pagedAlarms } = apg

function shortId(id?: string) { return id ? id.slice(0, 8) : '-' }
function typeLabel(t: string) {
  return ({ camera: '摄像头', drone: '无人机', server: '服务器' } as Record<string, string>)[t] || t
}
function showOk(text: string) { banner.value = { type: 'ok', text }; setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3500) }
function showErr(text: string) { banner.value = { type: 'error', text } }

async function reload() {
  loadError.value = ''
  try {
    const [inst, wfs, devs] = await Promise.all([
      api.listInstances(),
      api.listWorkflows(),
      api.listDevices(),
    ])
    instances.value = inst
    workflows.value = wfs
    devices.value = devs
    if (selected.value) {
      selected.value = await api.getInstance(selected.value.id)
      alarms.value = await api.listAlarms(selected.value.id)
    }
  } catch (e: any) {
    loadError.value = e.message || String(e)
  }
}

function openStart() {
  formError.value = ''
  startForm.workflow_id = published.value[0]?.id || ''
  startForm.name = ''
  startForm.device_id = devices.value.find(d => d.name === '2222')?.id || devices.value[0]?.id || ''
  startOpen.value = true
}

async function start() {
  formError.value = ''
  if (!startForm.workflow_id) { formError.value = '请选择已发布的 workflow'; return }
  saving.value = true
  try {
    const body: any = {
      workflow_id: startForm.workflow_id,
      name: startForm.name || undefined,
    }
    if (startForm.device_id) body.device_ids = [startForm.device_id]
    await api.startInstance(body)
    startOpen.value = false
    showOk('实例已启动')
    await reload()
  } catch (e: any) {
    formError.value = e.message || String(e)
  } finally {
    saving.value = false
  }
}

async function stop(id: string) {
  try {
    await api.stopInstance(id)
    showOk('实例已停止')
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




async function doSetScope(inst: any, open: boolean) {
  try {
    await api.setScope(inst.id, open)
    showOk(open ? '监控范围已打开' : '监控范围已关闭')
    await reload()
  } catch (e: any) {
    showErr(e.message || String(e))
  }
}

function openSwitch(inst: any) {
  actionInst.value = inst
  formError.value = ''
  switchKind.value = 'workflow'
  switchWf.value = ''
  switchModel.target_id = ''
  switchModel.model_id = ''
  switchAlg.node_id = ''
  switchAlg.algorithm_id = ''
  switchOpen.value = true
}

async function applySwitch() {
  if (!actionInst.value) return
  saving.value = true
  formError.value = ''
  try {
    if (switchKind.value === 'workflow') {
      if (!switchWf.value) throw new Error('请选择流程')
      await api.switchWorkflow(actionInst.value.id, switchWf.value)
    } else if (switchKind.value === 'model') {
      if (!switchModel.target_id || !switchModel.model_id) throw new Error('请填写节点/算法 ID 和模型 ID')
      await api.switchModel(actionInst.value.id, switchModel.target_id, switchModel.model_id)
    } else {
      if (!switchAlg.node_id || !switchAlg.algorithm_id) throw new Error('请填写节点 ID 和算法 ID')
      await api.switchAlgorithm(actionInst.value.id, switchAlg.node_id, switchAlg.algorithm_id)
    }
    switchOpen.value = false
    showOk('切换成功')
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
</style>

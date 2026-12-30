<template>
  <div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>

    <div class="card flow-card">
      <div class="flow-head">
        <div>
          <h3>自动化微调闭环</h3>
          <p class="muted">平台按设定自动采集数据、训练微调、与当前线上模型做同口径评测；达标后自动发布并热更新到目标流程，全程无需重启服务。</p>
        </div>
        <button class="btn" type="button" @click="openCreate">+ 新建自动化流水线</button>
      </div>
      <div class="flow-steps">
        <div class="step-box"><b>1 自动采集</b><span>告警样本 + 实时流预标注</span></div>
        <span class="step-arrow">→</span>
        <div class="step-box"><b>2 排队微调</b><span>GPU/MPS/CPU 自动排队</span></div>
        <span class="step-arrow">→</span>
        <div class="step-box"><b>3 对比评测</b><span>同验证集比 mAP50</span></div>
        <span class="step-arrow">→</span>
        <div class="step-box"><b>4 达标上线</b><span>发模型库并热更新流程</span></div>
        <span class="step-arrow">→</span>
        <div class="step-box"><b>5 定时循环</b><span>可开启周期自动执行</span></div>
      </div>
    </div>

    <div class="card">
      <div class="section-head">
        <h3>流水线列表</h3>
        <span class="muted">共 {{ pipelines.length }} 条 · 手动触发不受定时开关限制</span>
      </div>
      <div v-if="!pipelines.length" class="empty-state">
        还没有自动化流水线。点击右上角「新建自动化流水线」，平台即可按周期或一键完成数据采集→微调→评测→上线。
      </div>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>流水线名称</th>
              <th>执行方式</th>
              <th>数据来源</th>
              <th>目标流程 / 上线方式</th>
              <th>最近一轮结果</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in pipelines" :key="p.id" class="p-tr" :class="{ selected: selectedId === p.id }" @click="selectedId = p.id">
              <td>
                <div class="p-name">{{ p.name }}</div>
                <div class="muted sub-text">{{ p.epochs }} 轮 · 基础 {{ shortWeight(p.base_model) }}<template v-if="p.continue_from_last"> · 续训</template></div>
              </td>
              <td @click.stop>
                <label class="switch-inline" :title="'每 ' + p.interval_minutes + ' 分钟自动执行一轮'">
                  <input type="checkbox" :checked="p.enabled" @change="toggleSchedule(p)" />
                  <span>{{ p.enabled ? `每 ${p.interval_minutes} 分钟` : '手动触发' }}</span>
                </label>
              </td>
              <td class="muted src-cell">{{ sourceSummary(p) }}</td>
              <td class="muted">
                <div>{{ workflowName(p.workflow_id) || '仅发布到模型库' }}</div>
                <div class="sub-text">{{ p.create_new_model ? '每次新建模型' : '更新当前目标模型' }}</div>
              </td>
              <td>
                <template v-if="latestRun(p.id)">
                  <span class="tag" :class="runTagClass(latestRun(p.id)!.status)">{{ runStatusText(latestRun(p.id)!.status) }}</span>
                  <div class="sub-text" style="margin-top:4px" v-if="latestRun(p.id)!.new_map50 || latestRun(p.id)!.base_map50">
                    mAP50 {{ fmtM(latestRun(p.id)!.base_map50) }} → {{ fmtM(latestRun(p.id)!.new_map50) }}
                  </div>
                  <div class="sub-text" v-else>{{ latestRun(p.id)!.stage }}</div>
                </template>
                <span v-else class="muted">未运行过</span>
              </td>
              <td @click.stop>
                <div class="row ops">
                  <button class="btn sm-btn" type="button" :disabled="hasActiveRun(p.id)" @click="runNow(p)">立即运行一轮</button>
                  <button class="btn secondary sm-btn" type="button" @click="openEdit(p)">编辑</button>
                  <button class="btn ghost sm-btn danger-text" type="button" @click="removePipeline(p)">删除</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div class="card">
      <div class="section-head">
        <div class="row">
          <h3 style="margin:0">运行记录与效果对比</h3>
          <select :value="runFilter" class="filter-select" @change="runFilter = ($event.target as HTMLSelectElement).value">
            <option value="__selected__">{{ selectedPipeline ? '只看当前选中流水线' : '全部流水线（未选中时）' }}</option>
            <option value="__all__">全部流水线的运行记录</option>
            <option v-for="p in pipelines" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
        </div>
        <span class="muted">新模型 mAP50 高于基线且达到门槛才会自动替换线上模型</span>
      </div>
      <div v-if="!filteredRuns.length" class="empty-state">暂无运行记录。点击列表中的「立即运行一轮」启动第一轮自动化微调。</div>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>开始时间</th>
              <th>状态 / 当前阶段</th>
              <th>样本情况</th>
              <th>mAP50 基线 → 新模型</th>
              <th>新 mAP50-95 / P / R</th>
              <th>上线结果与说明</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in filteredRuns.slice(0, 30)" :key="r.id">
              <td>
                <div class="sub-text">{{ fmtTime(r.started_at) }}</div>
                <div class="sub-text muted">{{ pipelineName(r.pipeline_id) }}</div>
              </td>
              <td>
                <span class="tag" :class="runTagClass(r.status)">{{ runStatusText(r.status) }}</span>
                <div class="sub-text" style="margin-top:4px">{{ r.stage }}</div>
              </td>
              <td class="sub-text muted">
                <div v-if="r.alarm_sample_count || r.stream_sample_count">告警 {{ r.alarm_sample_count }} · 流预标 {{ r.stream_sample_count }}</div>
                <div v-if="r.dataset_train_count">训练集 {{ r.dataset_train_count }} 张</div>
                <span v-if="!r.dataset_train_count && !r.alarm_sample_count">-</span>
              </td>
              <td>
                <template v-if="r.new_map50 || r.base_map50">
                  <span class="m-base">{{ fmtM(r.base_map50) }}</span>
                  <span class="m-arrow">→</span>
                  <b class="m-new">{{ fmtM(r.new_map50) }}</b>
                  <div class="sub-text" :class="r.new_map50 >= r.base_map50 ? 'gain-ok' : 'gain-bad'">
                    {{ deltaText(r.new_map50 - r.base_map50) }}
                  </div>
                </template>
                <span v-else class="muted">评测后展示</span>
              </td>
              <td class="sub-text muted">
                <template v-if="r.new_map5095">mAP50-95 {{ fmtM(r.new_map5095) }}<br />P {{ fmtM(r.new_precision) }} · R {{ fmtM(r.new_recall) }}</template>
                <span v-else>-</span>
              </td>
              <td class="msg-cell">
                <div v-if="r.model_id" class="sub-text model-ok">模型 {{ r.model_id.slice(0, 8) }}…<template v-if="r.workflow_version"> · 流程热更 v{{ r.workflow_version }}</template></div>
                <div class="sub-text muted">{{ r.message }}</div>
              </td>
              <td>
                <div class="row ops">
                  <button v-if="r.status === 'running' || r.status === 'queued'" class="btn danger sm-btn" type="button" @click="stopRun(r)">停止本轮</button>
                  <button v-if="r.train_job_id" class="btn ghost sm-btn" type="button" @click="$emit('openJob', r.train_job_id)">训练详情</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <ModalDialog :open="modalOpen" :title="editingId ? '编辑自动化流水线' : '新建自动化流水线'" confirm-text="保存流水线" :saving="saving" @cancel="modalOpen = false" @confirm="submit">
      <div class="modal-body-grid">
        <div class="group-title">基本设置</div>
        <label class="field">流水线名称
          <input v-model="form.name" placeholder="例如：无人机场景自动闭环微调" />
        </label>
        <div class="grid-2">
          <label class="field">目标流程（上线后自动热更新）
            <select v-model="form.workflow_id">
              <option value="">不绑定流程（只发布到模型库）</option>
              <option v-for="w in workflows" :key="w.id" :value="w.id">{{ w.name }}（{{ w.status === 'published' ? '已发布' : w.status }}）</option>
            </select>
          </label>
          <label class="field">可选绑定算法
            <select v-model="form.algorithm_id">
              <option value="">不指定算法</option>
              <option v-for="a in algorithms" :key="a.id" :value="a.id">{{ a.name }}</option>
            </select>
          </label>
          <label class="field">模型更新方式
            <select v-model="modelMode">
              <option value="update">更新当前目标模型（流程无感切换新权重）</option>
              <option value="new">每次发布为新模型到模型库</option>
            </select>
          </label>
          <label class="field" v-if="modelMode === 'update' && form.target_model_id">
            <span>指定更新的模型 ID</span>
            <input :value="form.target_model_id" disabled />
          </label>
        </div>

        <div class="group-title">数据来源（自动采集）</div>
        <div class="src-block">
          <label class="check-line"><input type="checkbox" v-model="form.source_alarms" /> 从平台历史告警采集样本（原始无框抓拍图 + 检测框）</label>
          <div v-if="form.source_alarms" class="src-config">
            <label class="inline-field">最大告警样本数 <input v-model.number="form.alarm_max_samples" type="number" min="1" max="1000" /></label>
          </div>
          <label class="check-line"><input type="checkbox" v-model="form.source_stream" /> 从实时流自动抽帧并用当前模型预标注（补充本场景数据）</label>
          <div v-if="form.source_stream" class="src-config stream-grid">
            <label class="inline-field full">流地址（RTSP 或视频路径，留空自动从目标流程解析）
              <input v-model="form.stream_url" placeholder="rtsp://mediamtx:8554/drone-building-road（留空自动解析）" />
            </label>
            <label class="inline-field">采样张数 <input v-model.number="form.stream_max_samples" type="number" min="1" max="500" /></label>
            <label class="inline-field">采样间隔（秒） <input v-model.number="form.stream_interval_sec" type="number" min="0.5" step="0.5" /></label>
            <label class="inline-field">预标注置信度下限 <input v-model.number="form.stream_min_conf" type="number" min="0.1" max="0.9" step="0.05" /></label>
            <p class="hint full">提示：预标注下限默认 0.45，宁可少标也不把低分假框写进训练集；无目标背景帧会自动限量保留（最多 30%）帮助模型学习减少误检。</p>
          </div>
        </div>

        <div class="group-title">训练参数</div>
        <div class="grid-4">
          <label class="field">基础权重
            <select v-model="basePreset" @change="onBasePreset">
              <option value="yolo11s.pt">yolo11s.pt（精度优先推荐）</option>
              <option value="yolo11n.pt">yolo11n.pt（轻量快速）</option>
              <option value="__custom__">自定义权重…</option>
            </select>
          </label>
          <label class="field">训练轮数 <input v-model.number="form.epochs" type="number" min="1" max="300" /></label>
          <label class="field">输入尺寸 <input v-model.number="form.imgsz" type="number" min="32" step="32" /></label>
          <label class="field">批大小 <input v-model.number="form.batch" type="number" min="1" max="128" /></label>
          <label class="field" title="用更高分辨率导出 ONNX 能显著提升小目标（如电动车）置信度">上线推理尺寸 <input v-model.number="form.export_imgsz" type="number" min="320" step="32" /></label>
          <label class="field">早停耐心 <input v-model.number="form.patience" type="number" min="0" /></label>
          <label class="field">计算设备
            <select v-model="form.device">
              <option value="">自动选择（容器内为 CPU）</option>
              <option value="cpu">CPU</option>
              <option value="mps">MPS（仅宿主机环境）</option>
            </select>
          </label>
          <label class="field full-span check-field">
            <label class="check-line"><input type="checkbox" v-model="form.continue_from_last" /> 下一轮基于上轮最佳权重继续训练</label>
          </label>
          <label class="field full-span" v-if="basePreset === '__custom__'">自定义基础权重路径
            <input v-model="form.base_model" placeholder="绝对路径 .pt" />
          </label>
        </div>
        <label class="field">扩展超参 overrides（JSON，可选）
          <textarea v-model="overridesText" rows="2" class="mono-area" spellcheck="false"></textarea>
        </label>

        <div class="group-title">标签映射、默认阈值与上线策略</div>
        <div class="map-table">
          <div class="map-head muted">模型英文标签</div>
          <div class="map-head muted">平台中文标签</div>
          <div class="map-head muted">默认阈值</div>
          <template v-for="(row, i) in mapRows" :key="i">
            <input v-model="row.en" class="mono-in" placeholder="person" />
            <input v-model="row.zh" placeholder="人" />
            <div class="row th-wrap">
              <input v-model.number="row.th" type="number" min="0.05" max="0.95" step="0.05" />
              <button type="button" class="btn ghost sm-btn" @click="mapRows.splice(i, 1)">×</button>
            </div>
          </template>
        </div>
        <div class="row map-actions">
          <button type="button" class="btn ghost sm-btn" @click="mapRows.push({ en: '', zh: '', th: 0.35 })">+ 添加标签</button>
          <button type="button" class="btn ghost sm-btn" @click="resetDefaultMapping">恢复默认 6 类</button>
        </div>

        <div class="policy-box">
          <label class="check-line"><input type="checkbox" v-model="form.auto_add_labels" /> 上线时自动把上表标签加入目标检测节点并启用阈值（避免流程未配「电动车/摩托车」导致永不输出）</label>
          <label class="check-line"><input type="checkbox" v-model="form.auto_deploy" /> 评测达标后自动发布到模型库并热更新目标流程</label>
          <label class="inline-field" style="margin-top:8px">自动上线门槛：新 mAP50 至少比基线高
            <input v-model.number="form.min_map50_gain" type="number" min="0" max="0.5" step="0.01" style="width:90px" />
            <span class="muted">（设 0 表示不劣于当前模型即可上线）</span>
          </label>
        </div>

        <div class="policy-box">
          <label class="check-line"><input type="checkbox" v-model="form.enabled" /> 启用定时自动执行</label>
          <label v-if="form.enabled" class="inline-field" style="margin-top:6px">自动执行间隔（分钟）
            <input v-model.number="form.interval_minutes" type="number" min="5" step="5" style="width:90px" />
          </label>
        </div>

        <p v-if="formError" class="banner error" style="margin:0">{{ formError }}</p>
      </div>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'

interface MapRow { en: string; zh: string; th: number }

const DEFAULT_MAP = [
  { en: 'person', zh: '人', th: 0.35 },
  { en: 'bicycle', zh: '自行车', th: 0.3 },
  { en: 'car', zh: '小汽车', th: 0.4 },
  { en: 'truck', zh: '货车', th: 0.3 },
  { en: 'bus', zh: '公交车', th: 0.32 },
  { en: 'motorcycle', zh: '电动车/摩托车', th: 0.25 },
]

defineEmits<{ openJob: [jobId: string] }>()

const pipelines = ref<any[]>([])
const runs = ref<any[]>([])
const workflows = ref<any[]>([])
const algorithms = ref<any[]>([])
const banner = ref<{ type: string; text: string } | null>(null)
let bannerTimer: ReturnType<typeof setTimeout> | null = null
const selectedId = ref('')
const runFilter = ref('__selected__')
let timer: ReturnType<typeof setInterval> | null = null

const modalOpen = ref(false)
const editingId = ref('')
const saving = ref(false)
const formError = ref('')
const mapRows = ref<MapRow[]>([])
const overridesText = ref('{}')
const modelMode = ref<'update' | 'new'>('update')
const basePreset = ref('yolo11s.pt')
const form = reactive<any>({})

const selectedPipeline = computed(() => pipelines.value.find(p => p.id === selectedId.value) || null)
const filteredRuns = computed(() => {
  if (runFilter.value === '__all__') return runs.value
  if (runFilter.value === '__selected__') {
    return selectedId.value ? runs.value.filter(r => r.pipeline_id === selectedId.value) : runs.value
  }
  return runs.value.filter(r => r.pipeline_id === runFilter.value)
})

function show(type: string, text: string) {
  banner.value = { type, text }
  if (bannerTimer) clearTimeout(bannerTimer)
  bannerTimer = setTimeout(() => { banner.value = null }, type === 'error' ? 10000 : 7000)
}

function shortWeight(w: string) { return String(w || '').split('/').pop() || '-' }
function fmtM(v: unknown) { return typeof v === 'number' && Number.isFinite(v) ? v.toFixed(4) : '-' }
function fmtTime(t?: string) {
  if (!t) return '-'
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? t : d.toLocaleString('zh-CN', { hour12: false, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}
function deltaText(d: number) { return (d >= 0 ? '+' : '') + d.toFixed(4) }
function workflowName(id: string) { return workflows.value.find(w => w.id === id)?.name || '' }
function pipelineName(id: string) { return pipelines.value.find(p => p.id === id)?.name || '已删除流水线' }

function runTagClass(s: string) {
  return ({ running: 'info', done: 'ok', skipped: 'warn', failed: 'danger', stopped: '', queued: 'warn' } as Record<string, string>)[s] || ''
}
function runStatusText(s: string) {
  return ({ running: '执行中', done: '已上线', skipped: '未上线', failed: '失败', stopped: '已停止', queued: '排队中' } as Record<string, string>)[s] || s
}
function latestRun(pid: string) {
  return runs.value.find(r => r.pipeline_id === pid) || null
}
function hasActiveRun(pid: string) {
  return runs.value.some(r => r.pipeline_id === pid && (r.status === 'running' || r.status === 'queued'))
}
function sourceSummary(p: any) {
  const parts: string[] = []
  if (p.source_alarms) parts.push(`告警 ≤${p.alarm_max_samples} 张`)
  if (p.source_stream) parts.push(`实时流预标 ${p.stream_max_samples} 张`)
  return parts.join(' + ') || '-'
}

async function loadData(silent = true) {
  try {
    const res = await api.autoPipelines() as any
    pipelines.value = res?.pipelines || []
    runs.value = res?.runs || []
    if (!selectedId.value && pipelines.value.length) selectedId.value = pipelines.value[0].id
  } catch (e: any) {
    if (!silent) show('error', '读取流水线失败：' + (e?.message || e))
  }
}

async function loadOptions() {
  try {
    const [wfs, algs] = await Promise.all([api.listWorkflows(), api.listAlgorithms()])
    workflows.value = (wfs as any[]) || []
    algorithms.value = (algs as any[]) || []
  } catch {
    workflows.value = []
  }
}

function resetDefaultMapping() {
  mapRows.value = DEFAULT_MAP.map(r => ({ ...r }))
}

function defaultFormObj() {
  const preferredWf = workflows.value.find(w => (w.name || '').includes('楼宇道路')) || workflows.value[0]
  return {
    name: '无人机场景自动闭环微调',
    workflow_id: preferredWf?.id || '',
    target_model_id: '',
    algorithm_id: '',
    create_new_model: false,
    source_alarms: true,
    alarm_max_samples: 200,
    source_stream: false,
    stream_url: '',
    stream_max_samples: 60,
    stream_interval_sec: 2.0,
    stream_min_conf: 0.45,
    base_model: 'yolo11s.pt',
    continue_from_last: false,
    epochs: 15,
    export_imgsz: 960,
    imgsz: 640,
    batch: 16,
    patience: 5,
    device: '',
    overrides: {},
    label_mapping: {},
    default_thresholds: {},
    auto_add_labels: true,
    auto_deploy: true,
    min_map50_gain: 0,
    enabled: false,
    interval_minutes: 120,
  }
}

function openCreate() {
  editingId.value = ''
  const obj = defaultFormObj()
  Object.assign(form, obj)
  modelMode.value = 'update'
  basePreset.value = 'yolo11s.pt'
  overridesText.value = '{}'
  resetDefaultMapping()
  formError.value = ''
  modalOpen.value = true
}

function openEdit(p: any) {
  editingId.value = p.id
  Object.keys(form).forEach(k => delete form[k])
  Object.assign(form, JSON.parse(JSON.stringify(p)))
  modelMode.value = p.create_new_model ? 'new' : 'update'
  if (p.base_model === 'yolo11s.pt' || p.base_model === 'yolo11n.pt') basePreset.value = p.base_model
  else { basePreset.value = '__custom__' }
  overridesText.value = JSON.stringify(p.overrides || {}, null, 2)
  const lm = p.label_mapping || {}
  const th = p.default_thresholds || {}
  const ens = Array.from(new Set([...Object.keys(lm), ...DEFAULT_MAP.map(d => d.en)]))
  mapRows.value = ens.map(en => {
    const zh = lm[en] || (DEFAULT_MAP.find(d => d.en === en)?.zh ?? en)
    return { en, zh, th: Number(th[zh] ?? DEFAULT_MAP.find(d => d.en === en)?.th ?? 0.35) }
  })
  formError.value = ''
  modalOpen.value = true
}

function onBasePreset() {
  if (basePreset.value !== '__custom__') form.base_model = basePreset.value
}

async function submit() {
  formError.value = ''
  const labelMapping: Record<string, string> = {}
  const defaultThresholds: Record<string, number> = {}
  for (const r of mapRows.value) {
    const en = r.en.trim(), zh = r.zh.trim()
    if (!en && !zh) continue
    if (!en || !zh) { formError.value = '标签映射中存在空的英文或中文标签'; return }
    if (labelMapping[en]) { formError.value = `标签 ${en} 重复`; return }
    if (!(Number(r.th) > 0 && Number(r.th) < 1)) { formError.value = `标签 ${zh} 的阈值需在 0~1 之间`; return }
    labelMapping[en] = zh
    defaultThresholds[zh] = Number(r.th)
  }
  if (!Object.keys(labelMapping).length) { formError.value = '至少需要一行标签映射'; return }
  let overrides: Record<string, any> = {}
  try {
    overrides = JSON.parse(overridesText.value || '{}')
    if (!overrides || typeof overrides !== 'object' || Array.isArray(overrides)) throw new Error('not object')
  } catch {
    formError.value = '扩展超参 overrides 不是合法的 JSON 对象'
    return
  }
  if (!form.name.trim()) { formError.value = '请填写流水线名称'; return }
  if (!form.source_alarms && !form.source_stream) { formError.value = '请至少开启一种数据来源'; return }

  const body: Record<string, any> = {
    ...form,
    create_new_model: modelMode.value === 'new',
    target_model_id: modelMode.value === 'new' ? '' : (form.target_model_id || ''),
    label_mapping: labelMapping,
    default_thresholds: defaultThresholds,
    overrides,
  }
  if (basePreset.value !== '__custom__') body.base_model = basePreset.value
  saving.value = true
  try {
    if (editingId.value) {
      await api.updateAutoPipeline(editingId.value, body)
      show('ok', '流水线配置已保存')
    } else {
      const created = await api.createAutoPipeline(body) as any
      if (created?.id) selectedId.value = created.id
      show('ok', '自动化流水线已创建，可点击「立即运行一轮」启动，或开启定时自动执行')
    }
    modalOpen.value = false
    await loadData(true)
  } catch (e: any) {
    formError.value = e?.message || String(e)
  } finally {
    saving.value = false
  }
}

async function runNow(p: any) {
  try {
    selectedId.value = p.id
    await api.runAutoPipeline(p.id)
    show('ok', `已触发流水线「${p.name}」新一轮自动执行，下方可查看各阶段进度`)
    await loadData(true)
  } catch (e: any) {
    show('error', '触发失败：' + (e?.message || e))
  }
}

async function toggleSchedule(p: any) {
  try {
    await api.updateAutoPipeline(p.id, { ...p, enabled: !p.enabled })
    await loadData(true)
  } catch (e: any) {
    show('error', '修改定时开关失败：' + (e?.message || e))
  }
}

async function removePipeline(p: any) {
  if (!window.confirm(`确认删除流水线「${p.name}」？正在执行的轮次也会停止，历史模型不受影响。`)) return
  try {
    await api.deleteAutoPipeline(p.id)
    if (selectedId.value === p.id) selectedId.value = ''
    await loadData(true)
  } catch (e: any) {
    show('error', '删除失败：' + (e?.message || e))
  }
}

async function stopRun(r: any) {
  try {
    await api.stopAutoPipelineRun(r.id)
    await loadData(true)
  } catch (e: any) {
    show('error', '停止失败：' + (e?.message || e))
  }
}

onMounted(() => {
  loadData(false)
  loadOptions()
  timer = setInterval(() => {
    if (!document.hidden) loadData(true)
  }, 4000)
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  if (bannerTimer) clearTimeout(bannerTimer)
})
</script>

<style scoped>
.card { margin-bottom: 16px; }
h3 { margin: 0; font-size: 16px; color: #0f172a; }
.row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.section-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; margin-bottom: 14px; flex-wrap: wrap; }
.flow-head { display: flex; justify-content: space-between; align-items: center; gap: 16px; margin-bottom: 14px; }
.flow-head p { margin: 6px 0 0; font-size: 13px; }
.flow-steps { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.step-box { flex: 1; min-width: 140px; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 10px 12px; display: flex; flex-direction: column; gap: 4px; }
.step-box b { font-size: 13px; color: #1d4ed8; }
.step-box span { font-size: 12px; color: #64748b; }
.step-arrow { color: #94a3b8; font-weight: 700; }

.p-name { font-weight: 600; color: #0f172a; }
.sub-text { font-size: 12px; margin-top: 2px; line-height: 1.5; }
.src-cell { font-size: 12.5px; }
.p-tr { cursor: pointer; }
tr.selected td { background: #eff6ff; }
.sm-btn { padding: 4px 10px !important; font-size: 12px !important; min-height: 30px; }
.ops { flex-wrap: nowrap; gap: 6px; }
.danger-text { color: #b91c1c; }
.switch-inline { display: inline-flex; align-items: center; gap: 6px; font-size: 12.5px; cursor: pointer; color: #334155; }
.switch-inline input { width: auto; margin: 0; }
.filter-select { font-size: 12.5px; padding: 4px 8px; border: 1px solid #cbd5e1; border-radius: 6px; background: #fff; }
.m-base { color: #64748b; font-variant-numeric: tabular-nums; }
.m-arrow { color: #94a3b8; margin: 0 6px; }
.m-new { color: #0f172a; font-variant-numeric: tabular-nums; }
.gain-ok { color: #047857; font-weight: 600; }
.gain-bad { color: #dc2626; font-weight: 600; }
.model-ok { color: #047857; font-weight: 600; }
.msg-cell { max-width: 300px; }

.modal-body-grid { display: flex; flex-direction: column; }
.group-title { font-size: 13px; font-weight: 700; color: #1d4ed8; margin: 6px 0 10px; padding-bottom: 4px; border-bottom: 1px solid #e2e8f0; }
.field { display: flex; flex-direction: column; gap: 5px; font-size: 12.5px; font-weight: 500; color: #334155; margin-bottom: 10px; }
.grid-2 { display: grid; grid-template-columns: 1fr 1fr; gap: 0 14px; }
.grid-4 { display: grid; grid-template-columns: repeat(4, 1fr); gap: 0 10px; }
.full-span { grid-column: 1 / -1; }
.check-field { justify-content: center; }
.mono-area { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.src-block { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; margin-bottom: 8px; }
.check-line { display: flex; align-items: center; gap: 8px; font-size: 12.5px; color: #334155; font-weight: 400; margin-bottom: 6px; cursor: pointer; }
.check-line input { width: auto; margin: 0; }
.src-config { padding-left: 22px; margin-top: 4px; }
.stream-grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 6px 12px; }
.inline-field { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: #475569; flex-wrap: wrap; }
.stream-grid .inline-field { flex-direction: column; align-items: flex-start; }
.full { grid-column: 1 / -1; }
.hint { font-size: 11.5px; color: #64748b; margin: 4px 0 0; line-height: 1.5; }

.map-table { display: grid; grid-template-columns: 1fr 1fr 120px; gap: 6px 8px; align-items: center; }
.map-head { font-size: 12px; }
.map-table input { width: 100%; box-sizing: border-box; }
.mono-in { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.th-wrap { flex-wrap: nowrap; gap: 4px; }
.map-actions { margin-top: 8px; margin-bottom: 10px; gap: 10px; }
.policy-box { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; margin-top: 8px; }

@media (max-width: 1100px) {
  .grid-4 { grid-template-columns: repeat(2, 1fr); }
  .grid-2 { grid-template-columns: 1fr; }
  .stream-grid { grid-template-columns: 1fr; }
}
</style>

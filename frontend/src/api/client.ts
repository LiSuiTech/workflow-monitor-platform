const ADMIN_BASE = import.meta.env.VITE_ADMIN_API || ''
const runtimeEnv = import.meta.env.VITE_RUNTIME_API
const RUNTIME_BASE = runtimeEnv ? runtimeEnv : (import.meta.env.DEV ? 'http://127.0.0.1:8082' : '/runtime-api')
export const runtimeBase = RUNTIME_BASE

// 接口失败时后端返回 {"error":"中文原因"}。页面只显示其中的原因，解析不了再显示原文。
export function errorMessageFromBody(body: string, fallback = ''): string {
  const text = (body || '').trim()
  if (text.startsWith('<')) {
    return `服务暂时不可用或正在重启，请稍后刷新重试${fallback ? `（${fallback}）` : ''}`
  }
  if (!text) return fallback
  try {
    const parsed = JSON.parse(text)
    if (parsed && typeof parsed === 'object') {
      for (const key of ['error', 'message', 'msg', 'detail']) {
        const v = (parsed as Record<string, unknown>)[key]
        if (typeof v === 'string' && v.trim()) return v.trim()
        if (v && typeof v === 'object') {
          const inner = (v as Record<string, unknown>).message ?? (v as Record<string, unknown>).error
          if (typeof inner === 'string' && inner.trim()) return inner.trim()
        }
      }
    }
  } catch {
    // 不是 JSON，按原文显示
  }
  return text
}

async function request<T>(base: string, path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${base}${path}`, {
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
    ...init,
  })
  if (!res.ok) {
    const body = await res.text()
    throw new Error(errorMessageFromBody(body, res.statusText))
  }
  if (res.status === 204) return undefined as T
  return res.json()
}

const admin = <T = any>(path: string, init?: RequestInit) => request<T>(ADMIN_BASE, path, init)
const runtime = <T = any>(path: string, init?: RequestInit) => request<T>(RUNTIME_BASE, path, init)

export interface PushTestResult {
  ok: boolean
  status_code: number
  latency_ms: number
  url: string
  sent_payload: Record<string, unknown>
  response_preview: string
  error: string
}

export interface TrainingJob {
  job_id: string
  name: string
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'stopped'
  created_at?: string
  started_at?: string
  finished_at?: string
  error?: string
  params: { base_model: string; data_yaml: string; epochs: number; imgsz: number; batch: number; lr0?: number; patience: number; device: string; overrides?: Record<string, any> }
  label_mapping: Record<string, string>
  labels?: string[]
  queue_position?: number
  progress?: { epoch: number; total_epochs: number; percent: number; map50: number; map5095: number; box_loss: number; cls_loss: number; elapsed_sec: number } | null
  best_metrics?: { map50: number; map5095: number } | null
  best_pt?: string
  onnx_path?: string
  published_model_id?: string
}

export interface TrainingDataset {
  id: string
  name: string
  data_yaml: string
  train_count: number
  val_count: number
  classes: string[]
  label_mapping?: Record<string, string>
  origin?: string
  origin_desc?: string
  extra_note?: string
  label_file_count?: number
  source?: string
}

export interface TrainingSampleLabel {
  cls: number
  cx: number
  cy: number
  w: number
  h: number
}

export interface TrainingSampleItem {
  filename: string
  width: number
  height: number
  image_base64: string
  labels: TrainingSampleLabel[]
}

export interface TrainingDatasetSamplesResponse {
  dataset_id: string
  name: string
  origin?: string
  origin_desc?: string
  extra_note?: string
  classes: string[]
  class_counts: Record<string, number>
  sample_count_total: number
  label_mapping?: Record<string, string>
  samples: TrainingSampleItem[]
}

export interface TrainingOverview {
  worker_ok: boolean
  worker_error?: string
  mps?: boolean
  host_mps_available?: boolean
  device?: string
  datasets: TrainingDataset[]
  base_models: Array<{ id: string; name: string; path: string }>
  jobs: TrainingJob[]
}

export const api = {
  trainingOverview: () => admin('/api/v1/training/overview'),
  createTrainingJob: (body: any) => admin('/api/v1/training/jobs', { method: 'POST', body: JSON.stringify(body) }),
  autoPipelines: () => admin('/api/v1/training/pipelines'),
  createAutoPipeline: (body: any) => admin('/api/v1/training/pipelines', { method: 'POST', body: JSON.stringify(body) }),
  updateAutoPipeline: (id: string, body: any) => admin('/api/v1/training/pipelines/' + encodeURIComponent(id), { method: 'PUT', body: JSON.stringify(body) }),
  deleteAutoPipeline: (id: string) => admin('/api/v1/training/pipelines/' + encodeURIComponent(id), { method: 'DELETE' }),
  runAutoPipeline: (id: string) => admin('/api/v1/training/pipelines/' + encodeURIComponent(id) + '/run', { method: 'POST', body: '{}' }),
  stopAutoPipelineRun: (id: string) => admin('/api/v1/training/pipeline-runs/' + encodeURIComponent(id) + '/stop', { method: 'POST', body: '{}' }),
  listTrainingJobs: () => admin('/api/v1/training/jobs'),
  trainingJob: (id: string) => admin('/api/v1/training/jobs/' + encodeURIComponent(id)),
  stopTrainingJob: (id: string) => admin('/api/v1/training/jobs/' + encodeURIComponent(id) + '/stop', { method: 'POST', body: '{}' }),
  publishTrainingJob: (id: string, body: any) => admin('/api/v1/training/jobs/' + encodeURIComponent(id) + '/publish', { method: 'POST', body: JSON.stringify(body) }),
  importTrainingDatasetZip: async (name: string, file: File) => {
    const qs = name ? '?name=' + encodeURIComponent(name) : ''
    const res = await fetch(`${ADMIN_BASE}/api/v1/training/datasets/import${qs}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/zip' },
      body: file,
    })
    if (!res.ok) {
      const text = await res.text()
      throw new Error(errorMessageFromBody(text, res.statusText))
    }
    return res.json() as Promise<TrainingDataset>
  },
  registerTrainingDataset: (path: string) => admin<TrainingDataset>('/api/v1/training/datasets/register', { method: 'POST', body: JSON.stringify({ path }) }),
  createDatasetFromAlarms: (body: any) => admin<{ dataset: TrainingDataset; label_mapping: Record<string, string>; sample_count: number }>('/api/v1/training/datasets/from-alarms', { method: 'POST', body: JSON.stringify(body) }),
  trainingDatasetSamples: (id: string) => admin<TrainingDatasetSamplesResponse>('/api/v1/training/datasets/samples?id=' + encodeURIComponent(id) + '&limit=12'),

  listModels: () => admin<any[]>('/api/v1/models'),
  createModel: (body: any) => admin('/api/v1/models', { method: 'POST', body: JSON.stringify(body) }),
  updateModel: (id: string, body: any) => admin(`/api/v1/models/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteModel: (id: string) => admin(`/api/v1/models/${id}`, { method: 'DELETE' }),
  enableModel: (id: string, on: boolean) => admin(`/api/v1/models/${id}/${on ? 'enable' : 'disable'}`, { method: 'POST', body: '{}' }),
  deployModel: (id: string) => admin<any>(`/api/v1/models/${id}/deploy`, { method: 'POST', body: '{}' }),
  startModel: (id: string) => admin<any>(`/api/v1/models/${id}/start`, { method: 'POST', body: '{}' }),
  stopModel: (id: string) => admin<any>(`/api/v1/models/${id}/stop`, { method: 'POST', body: '{}' }),
  testModel: (id: string) => admin<any>(`/api/v1/models/${id}/test`, { method: 'POST', body: '{}' }),

  listAlgorithms: () => admin<any[]>('/api/v1/algorithms'),
  createAlgorithm: (body: any) => admin('/api/v1/algorithms', { method: 'POST', body: JSON.stringify(body) }),
  updateAlgorithm: (id: string, body: any) => admin(`/api/v1/algorithms/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteAlgorithm: (id: string) => admin(`/api/v1/algorithms/${id}`, { method: 'DELETE' }),
  enableAlgorithm: (id: string, on: boolean) => admin(`/api/v1/algorithms/${id}/${on ? 'enable' : 'disable'}`, { method: 'POST', body: '{}' }),
  rebindModel: (id: string, model_id: string) =>
    admin(`/api/v1/algorithms/${id}/rebind-model`, { method: 'POST', body: JSON.stringify({ model_id }) }),

  listDevices: () => admin<any[]>('/api/v1/devices'),
  createDevice: (body: any) => admin('/api/v1/devices', { method: 'POST', body: JSON.stringify(body) }),
  updateDevice: (id: string, body: any) => admin(`/api/v1/devices/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteDevice: (id: string) => admin(`/api/v1/devices/${id}`, { method: 'DELETE' }),
  enableDevice: (id: string, on: boolean) => admin(`/api/v1/devices/${id}/${on ? 'enable' : 'disable'}`, { method: 'POST', body: '{}' }),

  listWorkflows: () => admin<any[]>('/api/v1/workflows'),
  getWorkflow: (id: string) => admin<any>(`/api/v1/workflows/${id}`),
  saveWorkflow: (body: any) => admin('/api/v1/workflows', { method: 'POST', body: JSON.stringify(body) }),
  deleteWorkflow: (id: string) => admin(`/api/v1/workflows/${id}`, { method: 'DELETE' }),
  publishWorkflow: (id: string) => admin(`/api/v1/workflows/${id}/publish`, { method: 'POST', body: '{}' }),
  listWorkflowVersions: (id: string) => admin<any[]>(`/api/v1/workflows/${id}/versions`),
  createWorkflowVersion: (id: string, body: { name: string; description?: string; graph?: any }) =>
    admin<any>(`/api/v1/workflows/${id}/versions`, { method: 'POST', body: JSON.stringify(body) }),
  switchWorkflowVersion: (id: string, versionId: string) =>
    admin<any>(`/api/v1/workflows/${id}/versions/${versionId}/switch`, { method: 'POST', body: '{}' }),
  updateWorkflowVersion: (id: string, versionId: string, body: { name: string; description?: string }) =>
    admin<any>(`/api/v1/workflows/${id}/versions/${versionId}`, { method: 'PATCH', body: JSON.stringify(body) }),
  deleteWorkflowVersion: (id: string, versionId: string) =>
    admin<any>(`/api/v1/workflows/${id}/versions/${versionId}`, { method: 'DELETE' }),
  listSkills: () => admin<any[]>('/api/v1/skills'),

  listWorkflowBindings: (workflowId: string) => admin<any[]>(`/api/v1/workflows/${workflowId}/bindings`),
  createWorkflowBinding: (workflowId: string, body: any) =>
    admin(`/api/v1/workflows/${workflowId}/bindings`, { method: 'POST', body: JSON.stringify(body) }),
  updateWorkflowBinding: (id: string, body: any) =>
    admin(`/api/v1/bindings/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteWorkflowBinding: (id: string) => admin(`/api/v1/bindings/${id}`, { method: 'DELETE' }),

  listPushTargets: () => admin<any[]>('/api/v1/push-targets'),
  createPushTarget: (body: any) => admin('/api/v1/push-targets', { method: 'POST', body: JSON.stringify(body) }),
  updatePushTarget: (id: string, body: any) => admin(`/api/v1/push-targets/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deletePushTarget: (id: string) => admin(`/api/v1/push-targets/${id}`, { method: 'DELETE' }),
  testPushTarget: (id: string, message?: string) =>
    request<PushTestResult>(ADMIN_BASE, '/api/v1/push-targets/' + id + '/test', {
      method: 'POST',
      body: JSON.stringify(message === undefined ? {} : { message }),
    }),
  enablePushTarget: (id: string, on: boolean) => admin(`/api/v1/push-targets/${id}/${on ? 'enable' : 'disable'}`, { method: 'POST', body: '{}' }),

  listInstances: () => runtime<any[]>('/api/v1/instances'),
  getInstance: (id: string) => runtime<any>(`/api/v1/instances/${id}`),
  startInstance: (body: any) => runtime('/api/v1/instances', { method: 'POST', body: JSON.stringify(body) }),
  createInstance: (body: any) => runtime('/api/v1/instances', { method: 'POST', body: JSON.stringify(body) }),
  updateInstance: (id: string, body: any) => runtime('/api/v1/instances/' + id, { method: 'PUT', body: JSON.stringify(body) }),
  restartInstance: (id: string) => runtime('/api/v1/instances/' + id + '/start', { method: 'POST', body: '{}' }),
  deleteInstance: (id: string) => runtime('/api/v1/instances/' + id, { method: 'DELETE' }),
  stopInstance: (id: string) => runtime(`/api/v1/instances/${id}/stop`, { method: 'POST', body: '{}' }),
  setLabels: (id: string, labels: string[]) =>
    runtime(`/api/v1/instances/${id}/labels`, { method: 'POST', body: JSON.stringify({ labels }) }),
  openROI: (id: string, body: any) => runtime(`/api/v1/instances/${id}/roi/open`, { method: 'POST', body: JSON.stringify(body) }),
  closeROI: (id: string) => runtime(`/api/v1/instances/${id}/roi/close`, { method: 'POST', body: '{}' }),
  setScope: (id: string, open: boolean) =>
    runtime(`/api/v1/instances/${id}/scope`, { method: 'POST', body: JSON.stringify({ open }) }),
  switchWorkflow: (id: string, workflow_id: string) =>
    runtime(`/api/v1/instances/${id}/switch-workflow`, { method: 'POST', body: JSON.stringify({ workflow_id }) }),
  switchModel: (id: string, target_id: string, model_id: string) =>
    runtime(`/api/v1/instances/${id}/switch-model`, { method: 'POST', body: JSON.stringify({ target_id, model_id }) }),
  switchAlgorithm: (id: string, node_id: string, algorithm_id: string) =>
    runtime(`/api/v1/instances/${id}/switch-algorithm`, { method: 'POST', body: JSON.stringify({ node_id, algorithm_id }) }),
  listAlarms: (id: string) => runtime<any[]>(`/api/v1/instances/${id}/alarms`),
  listAlarmRecords: (query: string) => admin<any>('/api/v1/alarms' + (query ? '?' + query : '')),
  getAlarmRecord: (id: string) => admin<any>('/api/v1/alarms/' + id),
  dashboardOverview: () => admin<any>('/api/v1/dashboard/overview'),
  liveStatus: (id: string) => runtime<any>(`/api/v1/instances/${id}/live`),

  getPrometheusConfig: () => admin<any>('/api/v1/platform/prometheus'),
  savePrometheusConfig: (body: any) => admin('/api/v1/platform/prometheus', { method: 'PUT', body: JSON.stringify(body) }),
  testPrometheusConfig: (body: any) => admin('/api/v1/platform/prometheus/test', { method: 'POST', body: JSON.stringify(body) }),
}

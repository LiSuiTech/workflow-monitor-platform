export type DeviceType = 'camera' | 'drone' | 'server'

export interface Model {
  id?: string
  name: string
  version: string
  framework: string
  uri?: string
  label_mapping: Record<string, string>
  default_thresholds: Record<string, number>
  description?: string
}

export interface Algorithm {
  id?: string
  name: string
  code: string
  labels: string[]
  model_id: string
  default_thresholds: Record<string, number>
  enabled?: boolean
  description?: string
}

export interface Device {
  id?: string
  name: string
  type: DeviceType
  stream_url?: string
  aspect_ratio?: string
  display_mode?: string
  frame_width?: number
  frame_height?: number
  log_source?: string
  metric_source?: string
  enabled?: boolean
}

export interface WorkflowNode {
  id: string
  type: string
  name: string
  params: Record<string, any>
  position: { x: number; y: number }
}

export interface WorkflowEdge {
  id: string
  source: string
  target: string
  source_handle?: string
  target_handle?: string
}

export interface Workflow {
  id?: string
  name: string
  description?: string
  device_type?: DeviceType
  version?: number
  status?: string
  graph: {
    nodes: WorkflowNode[]
    edges: WorkflowEdge[]
    scene?: 'video' | 'server' | string
  }
}

export interface WorkflowVersion {
  id: string
  workflow_id: string
  version: number
  name: string
  description?: string
  graph: { nodes: WorkflowNode[]; edges: WorkflowEdge[] }
  published_at: string
  is_current?: boolean
}

export const NODE_TYPES = [
  { type: 'input_source', label: '输入源' },
  { type: 'video_in', label: '视频接入（兼容）' },
  { type: 'log_metric_in', label: '日志指标接入（兼容）' },
  { type: 'label_detect', label: '标签检测' },
  { type: 'roi', label: 'ROI' },
  { type: 'monitor_scope', label: '监控范围' },
  { type: 'annotated_stream', label: '标注直播流' },
  { type: 'roi_crop', label: '区域裁剪组件' },
  { type: 'vlm_verify', label: 'VLM 复判' },
  { type: 'condition_filter', label: '条件过滤组件' },
  { type: 'count_stat', label: '区域计数统计组件' },
  { type: 'python_post', label: 'Python 后处理组件' },
  { type: 'data_push', label: '事件上报组件' },
] as const

export function defaultParams(type: string): Record<string, any> {
  switch (type) {
    case 'label_detect':
      return {
        algorithm_id: '',
        labels: ['人'],
        per_label: { 人: { threshold: 0.5, consecutive_frames: 2 } },
      }
    case 'roi':
      return { source: 'camera_fixed', default_open: false, display_mode: 'stretch', aspect_ratio: '16:9' }
    case 'data_push':
      return {
        content: 'both',
        video_before_sec: 3,
        video_after_sec: 2,
        image_source: 'annotated',
        endpoint: '',
        push_target_id: '',
        retry_count: 3,
        retry_interval_ms: 1000,
        cooldown_sec: 30,
        extra_fields: ['label', 'confidence', 'device', 'roi_status', 'occurred_at'],
      }
    case 'input_source':
      return { decode_fps: 5, collect_interval_ms: 5000, items: [] }
    case 'video_in':
      return { decode_fps: 5 }
    case 'monitor_scope':
      return { hosts: [], services: [], default_open: false }
    case 'annotated_stream':
      return { output_stream: '', draw_box: true, show_label: true, show_confidence: true, overlay_roi: true }
    case 'merge':
      return { output_stream: '', draw_box: true, show_label: true, show_confidence: true }
    case 'log_metric_in':
      return { items: [], collect_interval_ms: 5000 }
    default:
      return {}
  }
}

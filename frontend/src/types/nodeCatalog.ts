export type NodeTab = 'input' | 'infer' | 'post' | 'output'

export interface CatalogItem {
  key: string
  type: string
  paradigm?: string
  filterKind?: string
  title: string
  desc: string
  tab: NodeTab
  tabLabel: string
  group: string
  badge?: { text: string; tone: 'blue' | 'purple' }
  serverOnly?: boolean
  videoOnly?: boolean
  defaultParams: () => Record<string, any>
}

export const VIDEO_CATALOG: CatalogItem[] = [
  {
    key: 'input_video',
    type: 'input_source',
    title: '视频输入组件',
    desc: '视频输入组件，用于从摄像头或无人机视频流接入画面',
    tab: 'input',
    tabLabel: '输入',
    group: '视频任务',
    videoOnly: true,
    defaultParams: () => ({ decode_fps: 5 }),
  },
  {
    key: 'infer_detect',
    type: 'label_detect',
    paradigm: 'object_detect',
    title: '目标检测组件',
    desc: '通用目标检测组件，支持绑定算法与模型库模型',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    videoOnly: true,
    defaultParams: () => ({
      paradigm: 'object_detect',
      algorithm_id: '',
      labels: ['人'],
      per_label: { 人: { threshold: 0.5, consecutive_frames: 2 } },
      preview: true,
    }),
  },
  {
    key: 'infer_vlm_detect',
    type: 'label_detect',
    paradigm: 'vlm_detect',
    title: '视觉大模型检测组件',
    desc: '支持开放提示词的视觉大模型检测组件',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    videoOnly: true,
    defaultParams: () => ({
      paradigm: 'vlm_detect',
      algorithm_id: '',
      prompts: 'bicycle, electric bicycle, tricycle, rider, pedestrian, person, crowd, car, truck, bus, license plate',
      labels: ['person', 'car'],
      per_label: { person: { threshold: 0.5, consecutive_frames: 2 } },
      preview: true,
    }),
  },
  {
    key: 'infer_classify',
    type: 'label_detect',
    paradigm: 'image_classify',
    title: '图像分类组件',
    desc: '对输入图像或目标区域进行场景/类别分类',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    videoOnly: true,
    defaultParams: () => ({
      paradigm: 'image_classify',
      algorithm_id: '',
      labels: ['正常', '异常'],
      per_label: { 异常: { threshold: 0.6, consecutive_frames: 2 } },
      preview: true,
    }),
  },
  {
    key: 'infer_seg',
    type: 'label_detect',
    paradigm: 'instance_seg',
    title: '目标分割组件',
    desc: '通用实例/语义分割组件，输出掩码与轮廓区域',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    videoOnly: true,
    defaultParams: () => ({
      paradigm: 'instance_seg',
      algorithm_id: '',
      labels: ['积水', '占道'],
      per_label: { 积水: { threshold: 0.5, consecutive_frames: 2 } },
      preview: true,
    }),
  },
  {
    key: 'infer_ocr',
    type: 'label_detect',
    paradigm: 'ocr',
    title: '通用文字识别组件',
    desc: '识别画面中的车牌、铭牌或标语文字内容',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    videoOnly: true,
    defaultParams: () => ({
      paradigm: 'ocr',
      algorithm_id: '',
      labels: ['text'],
      per_label: { text: { threshold: 0.5, consecutive_frames: 1 } },
      preview: true,
    }),
  },
  // 后处理 - 条件过滤
  {
    key: 'post_roi',
    type: 'roi',
    title: 'ROI 区域过滤',
    desc: '根据 ROI 区域对目标数据进行过滤，支持无人机动态开框/关框',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    badge: { text: 'ROI 节点', tone: 'purple' },
    videoOnly: true,
    defaultParams: () => ({ source: 'camera_fixed', default_open: false, display_mode: 'stretch', aspect_ratio: '16:9' }),
  },
  {
    key: 'post_cf_category',
    type: 'condition_filter',
    filterKind: 'category',
    title: '类别过滤组件',
    desc: '根据允许/排除类别和置信度下限对目标数据进行过滤',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    defaultParams: () => ({ filter_kind: 'category', allow_labels: [], exclude_labels: [], min_conf: 0.5 }),
  },
  {
    key: 'post_cf_duration',
    type: 'condition_filter',
    filterKind: 'duration',
    title: '目标持续时间过滤组件',
    desc: '根据目标持续出现的秒数或连续帧数进行徘徊/滞留过滤',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    videoOnly: true,
    defaultParams: () => ({ filter_kind: 'duration', min_duration_sec: 3, min_frames: 3 }),
  },
  {
    key: 'post_cf_overlap',
    type: 'condition_filter',
    filterKind: 'overlap',
    title: '目标重叠过滤组件',
    desc: '根据两类目标框的 IoU 重叠阈值对目标数据进行过滤',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    videoOnly: true,
    defaultParams: () => ({ filter_kind: 'overlap', label_a: 'person', label_b: 'car', min_iou: 0.15, max_iou: 0 }),
  },
  {
    key: 'post_cf_text',
    type: 'condition_filter',
    filterKind: 'text',
    title: '文本过滤组件',
    desc: '使用正则表达式过滤检测标签或 OCR 识别文本',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    defaultParams: () => ({ filter_kind: 'text', pattern: '', negate: false }),
  },
  {
    key: 'post_vlm_verify',
    type: 'vlm_verify',
    title: 'VLM 复判',
    desc: '视觉语言模型后处理复判组件，用于小模型检测结果二次确认',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    videoOnly: true,
    defaultParams: () => ({
      prompt: '请判断画面中是否真实存在告警目标，排除误报阴影或反光',
      model_id: '',
      endpoint: '',
      min_conf: 0.3,
      max_conf: 0.9,
      labels: [],
      timeout_ms: 3000,
      fallback_policy: 'pass',
    }),
  },
  // 后处理 - 计数统计
  {
    key: 'post_count_stat',
    type: 'count_stat',
    title: '区域计数统计组件',
    desc: '按类别统计命中目标数量，达到最少/最多数量阈值触发告警',
    tab: 'post',
    tabLabel: '后处理',
    group: '计数统计',
    defaultParams: () => ({ labels: [], mode: 'ge', min_count: 2, max_count: 0 }),
  },
  // 后处理 - 数据处理
  {
    key: 'post_python',
    type: 'python_post',
    title: 'Python 后处理组件',
    desc: '可对编排视频图像和目标数据进行自定义过滤与规则后处理',
    tab: 'post',
    tabLabel: '后处理',
    group: '数据处理',
    defaultParams: () => ({
      exclude_labels: [],
      min_area: 0,
      min_count: 0,
      max_count: 0,
      exec_mode: 'builtin_filter',
      timeout_ms: 1000,
      script: '# def post_process(detections, context):\n#     return [d for d in detections if d["confidence"] >= 0.5]',
    }),
  },
  // 后处理 - 图像处理
  {
    key: 'post_roi_crop',
    type: 'roi_crop',
    title: '区域裁剪组件',
    desc: '根据 ROI 区域对图像进行裁剪，支持先裁图再推理或证据图裁剪',
    tab: 'post',
    tabLabel: '后处理',
    group: '图像处理',
    badge: { text: 'ROI 节点', tone: 'purple' },
    videoOnly: true,
    defaultParams: () => ({ source: 'camera_fixed', padding: 0, display_mode: 'stretch', aspect_ratio: '16:9' }),
  },
  // 输出
  {
    key: 'output_push',
    type: 'data_push',
    title: '事件上报组件',
    desc: '推送告警事件、证据图片或视频片段到已登记的推送地址',
    tab: 'output',
    tabLabel: '输出',
    group: '结果生成',
    defaultParams: () => ({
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
    }),
  },
  {
    key: 'output_stream',
    type: 'annotated_stream',
    title: '视频编码推流组件',
    desc: '将检测框与标签叠加后编码推流输出，供实时预览查看',
    tab: 'output',
    tabLabel: '输出',
    group: '结果生成',
    videoOnly: true,
    defaultParams: () => ({ output_stream: '', draw_box: true, show_label: true, show_confidence: true, overlay_roi: true }),
  },
]

export const SERVER_CATALOG: CatalogItem[] = [
  {
    key: 'input_server',
    type: 'input_source',
    title: '服务器采集输入',
    desc: '从 Prometheus 采集服务器 CPU、内存、磁盘等指标数据',
    tab: 'input',
    tabLabel: '输入',
    group: '服务器采集',
    serverOnly: true,
    defaultParams: () => ({ collect_interval_ms: 5000, items: ['cpu_usage', 'mem_usage'] }),
  },
  {
    key: 'infer_metric',
    type: 'label_detect',
    paradigm: 'metric_detect',
    title: '指标检测',
    desc: '按采集指标设置高于/低于阈值与连续次数判断异常',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    serverOnly: true,
    defaultParams: () => ({ labels: [], per_label: {} }),
  },
  {
    key: 'post_scope',
    type: 'monitor_scope',
    title: '监控范围',
    desc: '按主机与服务限定告警生效范围，对应视频流程中的 ROI',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    serverOnly: true,
    defaultParams: () => ({ hosts: [], services: [], default_open: false }),
  },
  ...VIDEO_CATALOG.filter((item) => !item.videoOnly && item.tab !== 'input' && item.tab !== 'infer'),
]

export function getCatalog(isServerFlow: boolean): CatalogItem[] {
  return isServerFlow ? SERVER_CATALOG : VIDEO_CATALOG
}

export function nodeDisplayTitle(node: { type: string; name?: string; params?: Record<string, any> }, isServerFlow: boolean): string {
  const custom = (node.name || '').trim()
  const p = node.params || {}
  if (node.type === 'input_source' || node.type === 'video_in' || node.type === 'log_metric_in') {
    if (custom && !['输入源', '视频接入', '日志指标接入', 'input_source'].includes(custom)) return custom
    return isServerFlow ? '服务器采集输入' : '视频输入组件'
  }
  if (node.type === 'label_detect') {
    if (isServerFlow) return custom && custom !== '标签检测' ? custom : '指标检测'
    const paradigm = String(p.paradigm || '')
    if (custom && !['标签检测', 'label_detect'].includes(custom)) return custom
    switch (paradigm) {
      case 'vlm_detect': return '视觉大模型检测组件'
      case 'image_classify': return '图像分类组件'
      case 'instance_seg': return '目标分割组件'
      case 'ocr': return '通用文字识别组件'
      default: return '目标检测组件'
    }
  }
  if (node.type === 'roi') return custom && custom !== 'ROI' ? custom : 'ROI 区域过滤'
  if (node.type === 'monitor_scope') return custom || '监控范围'
  if (node.type === 'roi_crop') return custom || '区域裁剪组件'
  if (node.type === 'vlm_verify') return custom || 'VLM 复判'
  if (node.type === 'python_post') return custom || 'Python 后处理组件'
  if (node.type === 'count_stat') return custom || '区域计数统计组件'
  if (node.type === 'condition_filter') {
    if (custom) return custom
    switch (p.filter_kind) {
      case 'duration': return '目标持续时间过滤组件'
      case 'overlap': return '目标重叠过滤组件'
      case 'text': return '文本过滤组件'
      default: return '类别过滤组件'
    }
  }
  if (node.type === 'data_push') return custom && custom !== '数据推送' ? custom : '事件上报组件'
  if (node.type === 'annotated_stream') return custom && custom !== '标注直播流' ? custom : '视频编码推流组件'
  return custom || '处理组件'
}

export function nodeParamSummary(node: { type: string; params?: Record<string, any> }, isServerFlow: boolean): string {
  const p = node.params || {}
  switch (node.type) {
    case 'input_source':
    case 'video_in':
    case 'log_metric_in':
      if (isServerFlow) {
        const items = Array.isArray(p.items) ? p.items.length : 0
        return items > 0 ? `已选 ${items} 项采集指标` : '无需配置'
      }
      return '无需配置'
    case 'label_detect':
      if (isServerFlow) {
        const cnt = Object.keys(p.per_label || {}).length
        return cnt > 0 ? `已配置 ${cnt} 项指标阈值` : '共 3 个可配置参数'
      }
      if (p.paradigm === 'vlm_detect') return '共 3 个可配置参数'
      return '共 4 个可配置参数'
    case 'roi':
      return p.box || (Array.isArray(p.polygon) && p.polygon.length >= 3) ? '已绘制检测区域' : '共 4 个可配置参数'
    case 'monitor_scope': {
      const h = Array.isArray(p.hosts) ? p.hosts.length : 0
      const s = Array.isArray(p.services) ? p.services.length : 0
      return h + s > 0 ? `已限定 ${h} 主机 / ${s} 服务` : '共 3 个可配置参数'
    }
    case 'roi_crop':
      return p.box || (Array.isArray(p.polygon) && p.polygon.length >= 3) ? '已配置裁剪区域' : '共 4 个可配置参数'
    case 'vlm_verify':
      return '共 5 个可配置参数'
    case 'condition_filter':
      return '共 4 个可配置参数'
    case 'count_stat':
      return '共 4 个可配置参数'
    case 'python_post':
      return '共 5 个可配置参数'
    case 'data_push':
      return '共 11 个可配置参数'
    case 'annotated_stream':
      return '共 5 个可配置参数'
    default:
      return '无需配置'
  }
}

export function nodeCategoryMeta(node: { type: string; params?: Record<string, any> }, isServerFlow: boolean): { cat: string; sub: string; tab: NodeTab } {
  switch (node.type) {
    case 'input_source':
    case 'video_in':
    case 'log_metric_in':
      return { cat: '输入', sub: isServerFlow ? '服务器采集' : '视频任务', tab: 'input' }
    case 'label_detect':
      return { cat: '推理', sub: '推理组件', tab: 'infer' }
    case 'roi':
    case 'monitor_scope':
    case 'condition_filter':
    case 'vlm_verify':
      return { cat: '后处理', sub: '条件过滤', tab: 'post' }
    case 'count_stat':
      return { cat: '后处理', sub: '计数统计', tab: 'post' }
    case 'python_post':
      return { cat: '后处理', sub: '数据处理', tab: 'post' }
    case 'roi_crop':
      return { cat: '后处理', sub: '图像处理', tab: 'post' }
    case 'data_push':
    case 'annotated_stream':
      return { cat: '输出', sub: '结果生成', tab: 'output' }
    default:
      return { cat: '处理', sub: '通用组件', tab: 'post' }
  }
}

export function isInputNodeType(t: string): boolean {
  return t === 'input_source' || t === 'video_in' || t === 'log_metric_in'
}

export function isTerminalNodeType(t: string): boolean {
  return t === 'data_push' || t === 'annotated_stream'
}

// 端口颜色语义：紫蓝色 = 原始视频流/采集流，绿色 = 推理/后处理结构化结果
export function nodePortColors(type: string): { inPrimary: 'purple' | 'green' | null; inSecondary?: 'green' | null; out: 'purple' | 'green' | null } {
  if (isInputNodeType(type)) return { inPrimary: null, out: 'purple' }
  if (type === 'label_detect') return { inPrimary: 'purple', inSecondary: 'green', out: 'green' }
  if (type === 'roi_crop') return { inPrimary: 'purple', out: 'purple' }
  if (isTerminalNodeType(type)) return { inPrimary: 'green', out: null }
  return { inPrimary: 'green', out: 'green' }
}

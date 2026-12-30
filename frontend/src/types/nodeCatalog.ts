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
    title: '视频流输入',
    desc: '从摄像头或无人机 RTSP 实时视频流接入画面',
    tab: 'input',
    tabLabel: '输入',
    group: '视频任务',
    videoOnly: true,
    defaultParams: () => ({ source_kind: 'video_stream', decode_fps: 5 }),
  },
  {
    key: 'input_image',
    type: 'input_source',
    title: '图片 / 录像输入',
    desc: '接入单张图片、批量图片或离线录像文件，用于离线识别与抓拍图检测',
    tab: 'input',
    tabLabel: '输入',
    group: '离线输入',
    videoOnly: true,
    defaultParams: () => ({ source_kind: 'image_file', media_kind: 'image', file_path: '', batch_size: 1, sample_fps: 1 }),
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
      tile_infer: false,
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
    key: 'post_cf_ppe_wear',
    type: 'condition_filter',
    filterKind: 'ppe_wear',
    title: '佩戴关系判断组件',
    desc: '判断安全帽/反光衣/口罩是否佩戴在人员对应区域。无姿态模型时用人框上部（头）或躯干带与物品框的相对位置匹配；手里拎着的安全帽不算已佩戴。',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    videoOnly: true,
    defaultParams: () => ({
      filter_kind: 'ppe_wear',
      person_label: '人',
      item_label: '安全帽',
      match_region: 'head',
      region_top_ratio: 0.35,
      region_y0_ratio: 0.25,
      region_y1_ratio: 0.85,
      min_item_overlap: 0.3,
      emit_mode: 'not_worn',
      result_label: '未戴安全帽',
      severity_hint: 'high',
    }),
  },
  {
    key: 'post_cf_proximity',
    type: 'condition_filter',
    filterKind: 'proximity',
    title: '人机距离判断组件',
    desc: '判断人员与施工机械的距离是否小于阈值。可选框间距（bbox_gap，归一化坐标最近点间距）或中心点归一化距离（center_normalized）。',
    tab: 'post',
    tabLabel: '后处理',
    group: '条件过滤',
    videoOnly: true,
    defaultParams: () => ({
      filter_kind: 'proximity',
      label_a: '人',
      label_b: '挖掘机',
      distance_mode: 'bbox_gap',
      max_distance: 0.05,
      severity_hint: 'high',
    }),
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
    title: 'Python 方法执行',
    desc: '执行 def main(inputs)：入参是上一模块的处理结果，返回同结构结果交给下一模块',
    tab: 'post',
    tabLabel: '后处理',
    group: '数据处理',
    defaultParams: () => ({
      exclude_labels: [],
      min_area: 0,
      min_count: 0,
      max_count: 0,
      exec_mode: 'script',
      timeout_ms: 3000,
      script: 'def main(inputs):\n    # inputs 是上一个模块的处理结果（检测列表、指标、日志、上游模型输出等）\n    # 返回同样结构的结果，交给下一个模块\n    return inputs\n',
    }),
  },
  {
    key: 'post_prompt_call_video',
    type: 'prompt_call',
    title: '模型提示词调用',
    desc: '选择模型库中的模型或算法并编写提示词，按模型接入方式（本地部署 / API 请求）真实调用',
    tab: 'post',
    tabLabel: '后处理',
    group: '数据处理',
    badge: { text: '模型节点', tone: 'blue' },
    defaultParams: () => ({ target_kind: 'model', model_id: '', algorithm_id: '', prompt: '请根据上游结果判断是否需要告警，只返回 JSON：need_alert、severity、confidence、root_cause、suggestion。\n上游模型输出：{{model_output}}', timeout_sec: 15, fallback_mode: 'pass_through' }),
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
  {
    key: 'post_param_judge_video',
    type: 'param_judge',
    title: '模型参数条件判断',
    desc: '按上游模型输出参数（置信度、类别、数量等）组合多条规则做二次条件判断',
    tab: 'post',
    tabLabel: '后处理',
    group: '参数判断',
    defaultParams: () => ({
      logic: 'AND',
      rules: [{ field: 'detection_count', operator: '>=', value: 1 }],
    }),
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
    key: 'input_prometheus',
    type: 'input_source',
    title: 'Prometheus 指标采集',
    desc: '从平台 Prometheus 采集服务器 CPU、内存、磁盘、网络等指标或自定义 PromQL',
    tab: 'input',
    tabLabel: '输入',
    group: '服务器采集',
    serverOnly: true,
    defaultParams: () => ({ source_kind: 'prometheus', scene: 'server', collect_interval_ms: 5000, items: ['node_cpu_seconds_total', 'node_memory_MemAvailable_bytes'], custom_promql: '' }),
  },
  {
    key: 'input_log',
    type: 'input_source',
    title: '日志采集输入',
    desc: '按关键词、正则或日志级别采集服务器或服务日志',
    tab: 'input',
    tabLabel: '输入',
    group: '服务器采集',
    serverOnly: true,
    defaultParams: () => ({ source_kind: 'log_collect', scene: 'server', collect_interval_ms: 5000, log_path: '', log_keywords: [], log_regex: '', log_levels: ['error', 'warn'], log_source: 'file' }),
  },
  {
    key: 'infer_metric_anomaly',
    type: 'metric_anomaly',
    title: '时序异常推理',
    desc: '对指标列表做基线偏离（z-score）、环比变化或基线范围判断，输出异常分与严重级别',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    serverOnly: true,
    defaultParams: () => ({ method: 'zscore', threshold: 2.5, window_size: 10, min_value: '', max_value: '' }),
  },
  {
    key: 'infer_sliding_window',
    type: 'sliding_window_agg',
    title: '滑动窗口聚合',
    desc: '按主机 / 服务 / 指标分组，在时间窗或样本窗内计算平均值、最大值、最小值、最新值、变化率和持续超标时长',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    serverOnly: true,
    defaultParams: () => ({ group_by: 'host_metric', window_type: 'count', window_size: 10, window_sec: 300, value_field: 'value', exceed_operator: '>=', exceed_value: '' }),
  },
  {
    key: 'infer_vllm_judge',
    type: 'vllm_judge',
    title: 'vLLM 模型研判',
    desc: '从模型库选择 vLLM 模型，调用 OpenAI 兼容 /v1/chat/completions 研判滑动窗口聚合结果，输出 severity、need_alert、root_cause、confidence',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: 'vLLM', tone: 'purple' },
    serverOnly: true,
    defaultParams: () => ({ target_kind: 'model', model_id: '', model_name: '', prompt: '请结合滑动窗口聚合结果 {{window_aggregates}} 判断服务器状态，只返回 JSON：need_alert、severity、confidence、root_cause、suggestion。', timeout_sec: 15, fallback_mode: 'pass_through' }),
  },
  {
    key: 'infer_llm_judge',
    type: 'llm_judge',
    title: 'LLM 智能研判（手填接口）',
    desc: '手填 OpenAI 兼容接口地址（可为 vLLM），把异常指标列表与关联日志交给大模型研判，输出是否告警、级别、置信度、根因与建议',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    serverOnly: true,
    defaultParams: () => ({ endpoint: '', api_key: '', model: '', system_prompt: '你是运维告警研判助手，请只返回 JSON：need_alert、severity、confidence、root_cause、suggestion。', timeout_sec: 10, fallback_mode: 'pass_through' }),
  },
  {
    key: 'post_list_filter',
    type: 'list_filter',
    title: '列表条件过滤',
    desc: '对多主机、多指标列表按字段条件过滤，支持任意命中、全部命中或命中数量达到 N',
    tab: 'post',
    tabLabel: '后处理',
    group: '列表判断',
    serverOnly: true,
    defaultParams: () => ({ source_field: 'metrics', field: 'value', operator: '>', target_value: 85, match_mode: 'any', min_count: 2 }),
  },
  {
    key: 'post_param_judge',
    type: 'param_judge',
    title: '模型参数条件判断',
    desc: '按上游推理输出的参数（是否异常、异常分、级别、置信度、是否告警等）组合多条规则判断',
    tab: 'post',
    tabLabel: '后处理',
    group: '参数判断',
    defaultParams: () => ({
      logic: 'AND',
      rules: [
        { field: 'is_anomaly', operator: '==', value: true },
        { field: 'severity', operator: 'in', value: 'warning,critical' },
      ],
    }),
  },
  {
    key: 'post_duration_window',
    type: 'duration_window',
    title: '持续窗口防抖',
    desc: '连续命中 N 次或持续 M 秒才放行，恢复正常后自动清零，过滤瞬时毛刺',
    tab: 'post',
    tabLabel: '后处理',
    group: '列表判断',
    serverOnly: true,
    defaultParams: () => ({ min_consecutive: 3, min_duration_sec: 0, group_by: 'host' }),
  },
  {
    key: 'post_fault_correlate',
    type: 'fault_correlate',
    title: '故障关联聚合',
    desc: '把时间窗内多主机、多服务的异常归并为一条事件，输出影响范围与根因摘要',
    tab: 'post',
    tabLabel: '后处理',
    group: '关联聚合',
    serverOnly: true,
    defaultParams: () => ({ window_sec: 60, group_by: 'host', dedup: true }),
  },
  {
    key: 'post_multi_rule',
    type: 'multi_rule',
    title: '多规则判断',
    desc: '一个节点解析多条交叉规则（并且 / 或者，支持区间），每条规则一个出口，按命中的规则分流到不同业务流程',
    tab: 'post',
    tabLabel: '后处理',
    group: '参数判断',
    serverOnly: true,
    defaultParams: () => ({
      match_mode: 'highest',
      rules: [
        { id: 'urgent', name: '紧急处置', priority: 10, logic: 'AND', action: 'urgent', conditions: [{ field: 'memory_avg', operator: '>=', value: 90 }, { field: 'temperature_last', operator: '>=', value: 75 }] },
        { id: 'mem_notify', name: '内存高通知', priority: 5, logic: 'AND', action: 'notify', conditions: [{ field: 'memory_avg', operator: '>=', value: 85 }, { field: 'memory_exceed_sec', operator: '>=', value: 180 }] },
        { id: 'temp_ticket', name: '温度严重开工单', priority: 4, logic: 'AND', action: 'ticket', conditions: [{ field: 'temperature_last', operator: '>=', value: 80 }] },
        { id: 'temp_recover', name: '温度恢复通知', priority: 3, logic: 'AND', action: 'recovery', conditions: [{ field: 'temperature_last', operator: '<', value: 60 }] },
      ],
    }),
  },
  {
    key: 'post_prompt_call_server',
    type: 'prompt_call',
    title: '模型提示词调用',
    desc: '选择模型库中的模型或算法并编写提示词，按模型接入方式（本地部署 / API 请求）真实调用',
    tab: 'post',
    tabLabel: '后处理',
    group: '数据处理',
    badge: { text: '模型节点', tone: 'blue' },
    serverOnly: true,
    defaultParams: () => ({ target_kind: 'model', model_id: '', algorithm_id: '', prompt: '请根据上游指标与模型输出判断是否需要告警，只返回 JSON：need_alert、severity、confidence、root_cause、suggestion。\n窗口聚合：{{window_aggregates}}', timeout_sec: 15, fallback_mode: 'pass_through' }),
  },
  {
    key: 'post_python_server',
    type: 'python_post',
    title: 'Python 方法执行',
    desc: '执行 def main(inputs)：入参是上一模块的处理结果，返回同结构结果交给下一模块',
    tab: 'post',
    tabLabel: '后处理',
    group: '数据处理',
    defaultParams: () => ({
      exec_mode: 'script',
      timeout_ms: 3000,
      script: 'def main(inputs):\n    # inputs 是上一个模块的处理结果（检测列表、指标、日志、上游模型输出等）\n    # 返回同样结构的结果，交给下一个模块\n    return inputs\n',
    }),
  },
  {
    key: 'output_ops_push',
    type: 'data_push',
    title: '运维告警推送',
    desc: '把服务器监控告警、指标列表与模型根因建议推送到已登记的推送地址',
    tab: 'output',
    tabLabel: '输出',
    group: '运维输出',
    serverOnly: true,
    defaultParams: () => ({
      output_scene: 'server',
      push_target_id: '',
      endpoint: '',
      severity: 'warning',
      include_metrics: true,
      include_model_advice: true,
      cooldown_sec: 60,
      retry_count: 3,
      retry_interval_ms: 1000,
    }),
  },
  {
    key: 'output_ops_webhook',
    type: 'ops_webhook',
    title: '运维回调 / 处置触发',
    desc: '调用运维 Webhook 触发重启服务、创建工单或通知 IM 等处置动作',
    tab: 'output',
    tabLabel: '输出',
    group: '运维输出',
    serverOnly: true,
    defaultParams: () => ({
      output_scene: 'server',
      webhook_url: '',
      method: 'POST',
      action: 'notify_im',
      template: '[{{severity}}] {{action}}：{{root_cause}}',
      include_model_output: true,
      only_when_alarm: true,
      timeout_sec: 5,
    }),
  },
  {
    key: 'infer_trend_forecast',
    type: 'trend_forecast',
    title: '趋势预测',
    desc: '按滑动窗口线性回归计算指标斜率，预测未来值并估算到达阈值的剩余时间，输出 forecast_value、eta_sec、trend',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    serverOnly: true,
    defaultParams: () => ({ metric: '', window_size: 12, threshold: 90, direction: 'above', horizon_sec: 3600, alert_within_sec: 3600, sample_interval_sec: 0 }),
  },
  {
    key: 'infer_log_anomaly',
    type: 'log_anomaly',
    title: '日志异常识别',
    desc: '按错误级别、关键词、正则统计异常日志数量，并与历史基线比较识别突增，输出 log_anomaly_count、anomaly_score、severity',
    tab: 'infer',
    tabLabel: '推理',
    group: '推理组件',
    badge: { text: '模型节点', tone: 'blue' },
    serverOnly: true,
    defaultParams: () => ({ levels: ['error', 'fatal'], keywords: [], regex: '', min_count: 1, surge_ratio: 3, baseline_window: 10, critical_count: 10 }),
  },
  {
    key: 'post_metric_threshold',
    type: 'metric_threshold',
    title: '指标阈值判断',
    desc: '按指标名、比较符和阈值判断指标列表，支持任意命中、全部规则命中或命中数量达到 N',
    tab: 'post',
    tabLabel: '后处理',
    group: '列表判断',
    serverOnly: true,
    defaultParams: () => ({ rules: [{ metric: 'cpu_pct', operator: '>', threshold: 85, severity: 'warning' }], match_mode: 'any', min_count: 1 }),
  },
  {
    key: 'post_no_data_alert',
    type: 'no_data_alert',
    title: '无数据告警',
    desc: '采集结果为空、采集失败、指定指标缺失或超过设定时间没有新样本时判定为异常',
    tab: 'post',
    tabLabel: '后处理',
    group: '列表判断',
    serverOnly: true,
    defaultParams: () => ({ source_field: 'metrics', expected_metrics: [], stale_sec: 60, severity: 'critical' }),
  },
  {
    key: 'post_silence_window',
    type: 'silence_window',
    title: '静默或维护窗口',
    desc: '在维护时间段、指定星期或维护标记开启时抑制告警，避免计划维护期间误报',
    tab: 'post',
    tabLabel: '后处理',
    group: '参数判断',
    serverOnly: true,
    defaultParams: () => ({ timezone: 'Asia/Shanghai', maintenance: false, suppress: true, windows: [{ start: '02:00', end: '04:00', weekdays: [], reason: '例行维护' }] }),
  },
  {
    key: 'post_severity_map',
    type: 'severity_map',
    title: '告警级别映射',
    desc: '把异常分、异常类型、命中数量等参数按规则映射为 info / warning / critical 等级别',
    tab: 'post',
    tabLabel: '后处理',
    group: '参数判断',
    serverOnly: true,
    defaultParams: () => ({
      rules: [
        { field: 'anomaly_score', operator: '>=', value: 5, severity: 'critical' },
        { field: 'anomaly_type', operator: '==', value: 'no_data', severity: 'critical' },
        { field: 'is_anomaly', operator: '==', value: true, severity: 'warning' },
      ],
      default_severity: 'info',
    }),
  },
  {
    key: 'output_alert_recovery',
    type: 'alert_recovery',
    title: '告警恢复通知',
    desc: '记录异常状态，当条件从异常恢复为正常时发送恢复事件（event=recovery），不会重复发送告警',
    tab: 'output',
    tabLabel: '输出',
    group: '运维输出',
    serverOnly: true,
    defaultParams: () => ({ output_scene: 'server', endpoint: '', timeout_sec: 5, min_firing_sec: 0 }),
  },
  {
    key: 'output_ticket',
    type: 'ticket_output',
    title: '工单输出',
    desc: '向工单系统或 Webhook 提交工单，内容包含主机、级别、优先级、摘要和根因',
    tab: 'output',
    tabLabel: '输出',
    group: '运维输出',
    serverOnly: true,
    defaultParams: () => ({ output_scene: 'server', ticket_url: '', ticket_type: 'incident', assignee: '', priority: '', only_when_alarm: true, timeout_sec: 5 }),
  },
]

export function getCatalog(isServerFlow: boolean): CatalogItem[] {
  return isServerFlow ? SERVER_CATALOG : VIDEO_CATALOG
}

export function nodeDisplayTitle(node: { type: string; name?: string; params?: Record<string, any> }, isServerFlow: boolean): string {
  const custom = (node.name || '').trim()
  const p = node.params || {}
  if (node.type === 'input_source' || node.type === 'video_in' || node.type === 'log_metric_in') {
    const kind = String(p.source_kind || '')
    const generic = ['输入源', '视频接入', '日志指标接入', 'input_source', '视频输入组件', '服务器采集输入']
    if (custom && !generic.includes(custom)) return custom
    if (kind === 'image_file') return '图片 / 录像输入'
    if (kind === 'log_collect') return '日志采集输入'
    if (kind === 'prometheus') return 'Prometheus 指标采集'
    if (kind === 'video_stream') return '视频流输入'
    return isServerFlow ? 'Prometheus 指标采集' : '视频流输入'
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
  if (node.type === 'python_post') return custom && custom !== 'Python 后处理组件' ? custom : 'Python 方法执行'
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
  if (node.type === 'data_push') {
    if (p.output_scene === 'server' || (isServerFlow && (!custom || custom === '数据推送' || custom === '事件上报组件'))) return custom && !['数据推送', '事件上报组件'].includes(custom) ? custom : '运维告警推送'
    return custom && custom !== '数据推送' ? custom : '事件上报组件'
  }
  if (node.type === 'metric_anomaly') return custom || '时序异常推理'
  if (node.type === 'llm_judge') return custom && custom !== 'LLM 智能研判' ? custom : 'LLM 智能研判（手填接口）'
  if (node.type === 'vllm_judge') return 'vLLM 模型研判'
  if (node.type === 'sliding_window_agg') return custom || '滑动窗口聚合'
  if (node.type === 'multi_rule') return custom || '多规则判断'
  if (node.type === 'prompt_call') return custom || '模型提示词调用'
  if (node.type === 'list_filter') return custom || '列表条件过滤'
  if (node.type === 'param_judge') return custom || '模型参数条件判断'
  if (node.type === 'duration_window') return custom || '持续窗口防抖'
  if (node.type === 'fault_correlate') return custom || '故障关联聚合'
  if (node.type === 'ops_webhook') return custom || '运维回调 / 处置触发'
  if (node.type === 'trend_forecast') return custom || '趋势预测'
  if (node.type === 'log_anomaly') return custom || '日志异常识别'
  if (node.type === 'metric_threshold') return custom || '指标阈值判断'
  if (node.type === 'no_data_alert') return custom || '无数据告警'
  if (node.type === 'silence_window') return custom || '静默或维护窗口'
  if (node.type === 'severity_map') return custom || '告警级别映射'
  if (node.type === 'alert_recovery') return custom || '告警恢复通知'
  if (node.type === 'ticket_output') return custom || '工单输出'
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
        return items > 0 ? `已选 ${items} 项采集指标` : '默认采集指标'
      }
      if (p.stream_url) return `自定义流 · ${p.decode_fps || 12} FPS`
      return `抽帧 ${p.decode_fps || 12} FPS`
    case 'label_detect':
      if (isServerFlow) {
        const cnt = Object.keys(p.per_label || {}).length
        return cnt > 0 ? `已配 ${cnt} 项指标阈值` : '未配置指标阈值'
      }
      if (p.paradigm === 'vlm_detect') {
        const pr = String(p.prompts || '').trim()
        return pr ? `提示词：${pr.slice(0, 18)}${pr.length > 18 ? '…' : ''}` : '视觉大模型开放检测'
      }
      if (p.paradigm === 'image_classify') return '图像分类模式'
      {
        const labels = Array.isArray(p.labels) ? p.labels : []
        if (!labels.length) return '未选择检测标签'
        const head = labels.slice(0, 2).join('、')
        return labels.length > 2 ? `${head} 等 ${labels.length} 类` : `${head}（${labels.length} 类）`
      }
    case 'roi':
      return (p.box || (Array.isArray(p.polygon) && p.polygon.length >= 3) ? '已绘区域' : '全画面范围') + (p.default_open === false ? ' · 默认关' : ' · 默认开')
    case 'monitor_scope': {
      const h = Array.isArray(p.hosts) ? p.hosts.length : 0
      const s = Array.isArray(p.services) ? p.services.length : 0
      return h + s > 0 ? `已限定 ${h} 主机 / ${s} 服务` : (p.default_open === false ? '监控范围（默认关）' : '全部监控范围')
    }
    case 'roi_crop':
      return p.box || (Array.isArray(p.polygon) && p.polygon.length >= 3) ? '已配置裁剪区域' : '未绘裁剪框'
    case 'vlm_verify':
      return p.model_id ? '已选复判模型' : '未选复判模型'
    case 'condition_filter':
      return p.expression ? String(p.expression).slice(0, 24) : (p.field ? `${p.field} ${p.operator || ''}` : '未配过滤条件')
    case 'count_stat':
      return `统计 ${p.mode || 'gte'} · 阈值 ${p.count ?? p.threshold ?? 1}`
    case 'python_post':
      return p.script && String(p.script).includes('def main') ? 'main(inputs) 自定义脚本' : '内置脚本处理'
    case 'sliding_window_agg': {
      const win = p.window_type === 'time' ? `时间窗 ${p.window_sec || 300}s` : `样本窗 ${p.window_size || 10} 个`
      return `${win} 聚合`
    }
    case 'vllm_judge': {
      const name = p.model_name || p.algorithm_name
      return name ? `vLLM · ${name}` : 'vLLM · 未选择模型'
    }
    case 'prompt_call': {
      const name = p.target_kind === 'algorithm' ? p.algorithm_name : p.model_name
      return name ? `${p.target_kind === 'algorithm' ? '算法' : '模型'}：${name}` : '未选择模型 / 算法'
    }
    case 'multi_rule': {
      const n = Array.isArray(p.rules) ? p.rules.length : 0
      return `${n} 条规则 · ${p.match_mode === 'all' ? '多命中分流' : '首条命中'}`
    }
    case 'data_push':
      if (p.push_target_id) return `推送目标已选 · 冷却 ${p.cooldown_sec ?? 5}s`
      if (p.endpoint) return `自定义推送地址 · 冷却 ${p.cooldown_sec ?? 5}s`
      return '未选择推送目标'
    case 'annotated_stream':
      return p.draw_box === false ? '推流 · 不画检测框' : '推流 · 画检测框'
    default:
      return ''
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
      return { cat: '输出', sub: isServerFlow || (node.params || {}).output_scene === 'server' ? '运维输出' : '结果生成', tab: 'output' }
    case 'ops_webhook':
    case 'alert_recovery':
    case 'ticket_output':
      return { cat: '输出', sub: '运维输出', tab: 'output' }
    case 'sliding_window_agg':
    case 'vllm_judge':
    case 'metric_anomaly':
    case 'llm_judge':
    case 'trend_forecast':
    case 'log_anomaly':
      return { cat: '推理', sub: '推理组件', tab: 'infer' }
    case 'list_filter':
    case 'duration_window':
    case 'metric_threshold':
    case 'no_data_alert':
      return { cat: '后处理', sub: '列表判断', tab: 'post' }
    case 'param_judge':
    case 'multi_rule':
    case 'prompt_call':
    case 'silence_window':
    case 'severity_map':
      return { cat: '后处理', sub: '参数判断', tab: 'post' }
    case 'fault_correlate':
      return { cat: '后处理', sub: '关联聚合', tab: 'post' }
    default:
      return { cat: '处理', sub: '通用组件', tab: 'post' }
  }
}

export function isInputNodeType(t: string): boolean {
  return t === 'input_source' || t === 'video_in' || t === 'log_metric_in'
}

export function isTerminalNodeType(t: string): boolean {
  return t === 'data_push' || t === 'annotated_stream' || t === 'ops_webhook' || t === 'alert_recovery' || t === 'ticket_output'
}

// 端口颜色语义：紫蓝色 = 原始视频流/采集流，绿色 = 推理/后处理结构化结果
export function nodePortColors(type: string): { inPrimary: 'purple' | 'green' | null; inSecondary?: 'green' | null; out: 'purple' | 'green' | null } {
  if (isInputNodeType(type)) return { inPrimary: null, out: 'purple' }
  if (type === 'label_detect') return { inPrimary: 'purple', inSecondary: 'green', out: 'green' }
  if (type === 'roi_crop') return { inPrimary: 'purple', out: 'purple' }
  if (isTerminalNodeType(type)) return { inPrimary: 'green', out: null }
  return { inPrimary: 'green', out: 'green' }
}

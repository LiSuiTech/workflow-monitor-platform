<template>
  <div class="params-form" v-if="local">
    <template v-if="type === 'roi' || type === 'roi_crop'">
      <label>来源
        <select v-model="local.source">
          <option value="camera_fixed">摄像头固定</option>
          <option value="drone_open">无人机开框</option>
        </select>
      </label>
      <label>画面比例 <input v-model="local.aspect_ratio" placeholder="16:9" /></label>
      <label>显示模式
        <select v-model="local.display_mode">
          <option value="stretch">stretch</option>
          <option value="crop">crop</option>
          <option value="letterbox">letterbox</option>
        </select>
      </label>
      <label v-if="type === 'roi'"><input type="checkbox" v-model="local.default_open" /> 默认打开（摄像头固定 ROI）</label>
      <label v-if="type === 'roi_crop'">裁剪边距（归一化 0~0.2）
        <input type="number" step="0.01" min="0" max="0.2" v-model.number="local.padding" />
      </label>
      <p class="muted">上传本地图片后可画矩形或多边形，保存后重新打开仍会保留。</p>
      <div class="roi-test">
        <div class="roi-upload">
          <div class="roi-upload-title">测试图片</div>
          <div class="roi-upload-row">
            <button class="btn roi-upload-btn" type="button" @click="pickRoiFile">{{ roiImageUrl ? '更换图片' : '上传图片' }}</button>
            <span class="roi-file-state" :class="{ empty: !roiImageUrl && !roiUploading }">{{ roiFileLabel }}</span>
          </div>
          <input ref="roiFileInput" class="roi-file-hidden" type="file" accept="image/png,image/jpeg,image/webp,image/gif" @change="onRoiFile" />
        </div>
        <p v-if="roiError && !annotatorOpen" class="banner error">{{ roiError }}</p>
        <div class="roi-side-actions">
          <button class="btn" type="button" :disabled="!roiImageUrl" @click="openAnnotator()">打开标注区</button>
        </div>
        <div v-if="roiImageUrl" class="roi-preview" @click="openAnnotator()" title="打开标注区">
          <img :src="roiImageUrl" alt="ROI 测试图片预览" draggable="false" />
          <svg class="roi-preview-shapes" viewBox="0 0 1 1" preserveAspectRatio="none" aria-hidden="true">
            <rect v-if="previewBox" :x="previewBox.x" :y="previewBox.y" :width="previewBox.width" :height="previewBox.height" />
            <polygon v-if="previewPolygon.length > 2" :points="previewPolygonPoints" />
            <polyline v-else-if="previewPolygon.length" :points="previewPolygonPoints" />
          </svg>
          <span class="roi-preview-hint">点击打开大图标注</span>
        </div>
        <p v-else class="muted">尚未上传测试图片。上传后会打开标注区，可在大图上画矩形或多边形。</p>
        <p class="muted" v-if="local.box">矩形：x={{ fmt(local.box.x) }} y={{ fmt(local.box.y) }} w={{ fmt(local.box.width) }} h={{ fmt(local.box.height) }}</p>
        <p class="muted" v-if="local.polygon && local.polygon.length">多边形顶点：{{ local.polygon.length }}</p>
      </div>

  <Teleport to="body">
    <div v-if="annotatorOpen && (type === 'roi' || type === 'roi_crop')" class="roi-annotator-mask" @click.self="closeAnnotator">
      <div class="roi-annotator" role="dialog" aria-modal="true" aria-label="ROI 标注区">
        <div class="roi-annotator-header">
          <div>
            <h3>ROI 标注区</h3>
            <p class="roi-annotator-sub">在大图上绘制矩形或多边形。图形会写回当前 ROI 节点，保存流程后重新打开仍会保留。</p>
          </div>
          <button class="btn" type="button" @click="closeAnnotator">完成</button>
        </div>
        <div class="roi-annotator-toolbar">
          <button class="btn roi-upload-btn" type="button" @click="pickRoiFile">{{ roiImageUrl ? '更换图片' : '上传图片' }}</button>
          <span class="roi-file-state" :class="{ empty: !roiImageUrl && !roiUploading }">{{ roiFileLabel }}</span>
          <span class="roi-toolbar-split"></span>
          <button class="btn roi-tool" type="button" :class="{ active: drawMode === 'box' }" @click="setDrawMode('box')">画矩形</button>
          <button class="btn roi-tool" type="button" :class="{ active: drawMode === 'polygon' }" @click="setDrawMode('polygon')">画多边形</button>
          <button class="btn roi-tool" type="button" @click="clearRoiShape">清除图形</button>
          <button class="btn roi-tool" type="button" v-if="drawMode === 'polygon'" @click="finishPolygon">结束多边形</button>
        </div>
        <p class="roi-annotator-hint" v-if="drawMode === 'polygon'">在图上依次点击添加顶点，双击或点「结束多边形」完成。至少 3 个点。</p>
        <p class="roi-annotator-hint" v-else>在图上按住拖动绘制矩形。</p>
        <p v-if="roiError" class="banner error">{{ roiError }}</p>
        <div class="roi-annotator-body">
          <div v-if="roiImageUrl" class="roi-stage" ref="roiStage">
            <img :src="roiImageUrl" alt="ROI 测试图片" draggable="false" @load="onRoiImageLoad" />
            <canvas
              ref="roiCanvas"
              class="roi-canvas"
              @pointerdown="onRoiDown"
              @pointermove="onRoiMove"
              @pointerup="onRoiUp"
              @pointercancel="onRoiUp"
              @dblclick="finishPolygon"
            ></canvas>
          </div>
          <div v-else class="roi-annotator-empty">
            <p>还没有测试图片。</p>
            <button class="btn" type="button" @click="pickRoiFile">上传图片</button>
          </div>
        </div>
        <div class="roi-annotator-footer">
          <span v-if="local.box">矩形：x={{ fmt(local.box.x) }} y={{ fmt(local.box.y) }} w={{ fmt(local.box.width) }} h={{ fmt(local.box.height) }}</span>
          <span v-else-if="local.polygon && local.polygon.length">多边形顶点：{{ local.polygon.length }}</span>
          <span v-else-if="polyDraft.length">正在绘制多边形，已添加 {{ polyDraft.length }} 个点</span>
          <span v-else>尚未绘制图形</span>
        </div>
      </div>
    </div>
  </Teleport>
    </template>

    <template v-else-if="type === 'data_push' && isServerOutput">
      <div class="scope-note"><p><strong>运维告警推送</strong>：把服务器监控产生的告警推送到已登记地址，可附带指标列表与模型研判的根因和建议。</p></div>
      <div class="push-target-picker">
        <label>推送地址</label>
        <input
          :value="pushTargetInputValue"
          placeholder="搜索已启用的推送地址"
          @focus="onPushTargetFocus"
          @input="onPushTargetInput"
          @blur="onPushTargetBlur"
          @click="onPushTargetFocus"
        />
        <div v-if="pushTargetOpen" class="push-target-options">
          <button type="button" class="push-target-option" @mousedown.prevent @click="choosePushTarget('')">未选择</button>
          <button
            v-for="t in filteredPushTargets"
            :key="t.id"
            type="button"
            class="push-target-option"
            :class="{ active: local.push_target_id === t.id }"
            @mousedown.prevent
            @click="choosePushTarget(t.id)"
          >{{ t.name }} · {{ t.address }}</button>
          <p v-if="!filteredPushTargets.length" class="muted" style="margin:6px 8px">没有匹配的已启用推送地址</p>
        </div>
        <p class="muted">当前选择：{{ selectedPushTargetLabel }}</p>
        <p v-if="pushTargetError" class="banner error">{{ pushTargetError }}</p>
      </div>
      <label>告警级别
        <select v-model="local.severity">
          <option value="normal">普通</option>
          <option value="warning">警告</option>
          <option value="critical">严重</option>
        </select>
      </label>
      <label><input type="checkbox" v-model="local.include_metrics" /> 附带指标列表</label>
      <label><input type="checkbox" v-model="local.include_model_advice" /> 附带模型根因与处置建议</label>
      <label>冷却时间(秒) <input type="number" min="0" v-model.number="local.cooldown_sec" /></label>
      <label>重试次数 <input type="number" min="0" v-model.number="local.retry_count" /></label>
      <label>重试间隔(ms) <input type="number" min="0" v-model.number="local.retry_interval_ms" /></label>
    </template>

    <template v-else-if="type === 'data_push'">
      <label>推送内容
        <select v-model="local.content">
          <option value="image">图片</option>
          <option value="video">视频</option>
          <option value="both">图片+视频</option>
        </select>
      </label>
      <label>告警前秒数 <input type="number" v-model.number="local.video_before_sec" /></label>
      <label>告警后秒数 <input type="number" v-model.number="local.video_after_sec" /></label>
      <label>图片来源
        <select v-model="local.image_source">
          <option value="original">原图</option>
          <option value="annotated">标注图</option>
        </select>
      </label>
      <div class="push-target-picker">
        <label>推送地址</label>
        <input
          :value="pushTargetInputValue"
          placeholder="搜索已启用的推送地址"
          @focus="onPushTargetFocus"
          @input="onPushTargetInput"
          @blur="onPushTargetBlur"
          @click="onPushTargetFocus"
        />
        <div v-if="pushTargetOpen" class="push-target-options">
          <button type="button" class="push-target-option" @mousedown.prevent @click="choosePushTarget('')">未选择</button>
          <button
            v-for="t in filteredPushTargets"
            :key="t.id"
            type="button"
            class="push-target-option"
            :class="{ active: local.push_target_id === t.id }"
            @mousedown.prevent
            @click="choosePushTarget(t.id)"
          >{{ t.name }} · {{ t.address }}</button>
          <p v-if="!filteredPushTargets.length" class="muted" style="margin:6px 8px">没有匹配的已启用推送地址</p>
        </div>
        <p class="muted">当前选择：{{ selectedPushTargetLabel }}</p>
        <p v-if="pushTargetError" class="banner error">{{ pushTargetError }}</p>
      </div>
      <label>重试次数 <input type="number" v-model.number="local.retry_count" /></label>
      <label>重试间隔(ms) <input type="number" v-model.number="local.retry_interval_ms" /></label>
      <label>告警冷却(秒) <input type="number" v-model.number="local.cooldown_sec" min="0" /></label>
      <p class="muted">同一目标在冷却时间内不重复告警；目标离开再回来或冷却到期后可再次告警。关框再开框算新的告警机会。</p>
      <label>附带字段（逗号分隔）
        <input v-model="extraFieldsDraft" style="min-width:260px" @change="commitExtraFieldsDraft" />
      </label>
    </template>

    <template v-else-if="type === 'input_source' && inputKind === 'image_file'">
      <div class="scope-note"><p><strong>图片 / 录像输入</strong>：用于离线识别或抓拍图检测。文件来源在流程绑定或任务中指定。</p></div>
      <label>输入类型
        <select v-model="local.media_kind">
          <option value="image">单张图片</option>
          <option value="image_batch">批量图片</option>
          <option value="video_file">离线录像文件</option>
        </select>
      </label>
      <label>文件路径 / 目录 <input v-model="local.file_path" placeholder="例如 /data/snapshots" style="min-width:220px" /></label>
      <label v-if="local.media_kind === 'image_batch'">每批数量 <input type="number" min="1" v-model.number="local.batch_size" /></label>
      <label v-if="local.media_kind === 'video_file'">抽帧帧率 <input type="number" min="0.1" step="0.1" v-model.number="local.sample_fps" /></label>
    </template>

    <template v-else-if="type === 'input_source' && inputKind === 'log_collect'">
      <div class="scope-note"><p><strong>日志采集输入</strong>：按关键词、正则或级别采集服务器 / 服务日志。设备请到流程列表的「绑定设备」中绑定 server。</p></div>
      <label>日志来源
        <select v-model="local.log_source">
          <option value="file">日志文件</option>
          <option value="journald">systemd journal</option>
          <option value="docker">容器日志</option>
          <option value="http">HTTP 日志接口</option>
        </select>
      </label>
      <label>日志路径 / 服务名 <input v-model="local.log_path" placeholder="例如 /var/log/app.log" style="min-width:220px" /></label>
      <p class="muted">相对路径相对于运行环境的日志目录 /var/log/wmp；日志文件需挂载到运行容器内。支持普通文本、JSON 日志与 Docker json-file 格式。</p>
      <label>回看时间（秒） <input type="number" min="10" v-model.number="local.log_lookback_sec" placeholder="默认 300" /></label>
      <label>最多返回条数 <input type="number" min="1" v-model.number="local.log_max_lines" placeholder="默认 500" /></label>
      <label>采集间隔 ms <input type="number" min="500" v-model.number="local.collect_interval_ms" /></label>
      <label>关键词（逗号分隔） <input v-model="logKeywordsDraft" placeholder="例如 timeout, OOM, panic" style="min-width:220px" @change="commitLogKeywordsDraft" /></label>
      <label>正则表达式 <input v-model="local.log_regex" placeholder="例如 error|failed" style="min-width:220px" /></label>
      <div class="full">
        <strong>日志级别</strong>
        <div class="collect-grid">
          <label v-for="lv in ['debug', 'info', 'warn', 'error', 'fatal']" :key="lv" class="collect-item">
            <input type="checkbox" :checked="(local.log_levels || []).includes(lv)" @change="toggleLogLevel(lv, ($event.target as HTMLInputElement).checked)" />
            <span>{{ lv }}</span>
          </label>
        </div>
      </div>
    </template>

    <template v-else-if="type === 'input_source' && inputKind === 'prometheus'">
      <div class="scope-note"><p><strong>Prometheus 指标采集</strong>：指标来自平台 Prometheus。服务器设备请到流程列表的「绑定设备」中绑定。</p></div>
      <label>采集间隔 ms <input type="number" min="500" v-model.number="local.collect_interval_ms" /></label>
      <div class="full" style="margin-top:8px">
        <strong>采集指标</strong>
        <div class="collect-grid">
          <label v-for="opt in prometheusCollectOptions" :key="opt.key" class="collect-item">
            <input type="checkbox" :value="opt.key" :checked="selectedCollectItems.includes(opt.key)" @change="toggleCollectItem(opt.key, ($event.target as HTMLInputElement).checked)" />
            <span>{{ opt.label }}<small class="muted"> {{ opt.key }}</small></span>
          </label>
        </div>
      </div>
      <label>自定义 PromQL（可选）
        <textarea v-model="local.custom_promql" rows="3" placeholder="例如 100 - avg by (instance) (rate(node_cpu_seconds_total{mode='idle'}[5m])) * 100" class="prompt-textarea"></textarea>
      </label>
    </template>

    <template v-else-if="type === 'input_source'">
      <p class="muted" v-if="!isServerFlow">视频输入源不在此填写设备。请到流程列表的「绑定设备」中按设备类型绑定 camera/drone/ugv。</p>
      <p class="muted" v-else>服务器输入源不在此填写设备。请到流程列表的「绑定设备」中绑定 server，指标来自平台 Prometheus。</p>
      <label v-if="!isServerFlow">解码帧率 <input type="number" step="0.1" v-model.number="local.decode_fps" /></label>
      <label v-if="isServerFlow">采集间隔 ms <input type="number" v-model.number="local.collect_interval_ms" /></label>
      <template v-if="isServerFlow">
        <label>故障关联时间窗口(秒) <input type="number" v-model.number="local.fault_window_sec" min="1" /></label>
        <label><input type="checkbox" v-model="local.fault_use_dependencies" /> 按依赖关联</label>
        <p class="muted">多指标告警按时间窗口关联；可选是否按服务依赖合并。</p>
      </template>
      <div class="full" style="margin-top:8px" v-if="isServerFlow">
        <strong>采集项（Prometheus）</strong>
        <p class="muted">阈值在采集/检测侧配置。Prometheus 只提供数值指标，不能检索原始日志文本。</p>
        <div class="collect-grid">
          <label v-for="opt in prometheusCollectOptions" :key="opt.key" class="collect-item">
            <input type="checkbox" :value="opt.key" :checked="selectedCollectItems.includes(opt.key)" @change="toggleCollectItem(opt.key, ($event.target as HTMLInputElement).checked)" />
            <span>{{ opt.label }}<small class="muted"> {{ opt.key }}</small></span>
          </label>
        </div>
      </div>
    </template>

    <template v-else-if="type === 'video_in'">
      <p class="muted">兼容旧节点。设备请优先用「绑定设备」。</p>
      <label>码流 URL（可选覆盖） <input v-model="local.stream_url" style="min-width:220px" /></label>
      <label>解码帧率 <input type="number" step="0.1" v-model.number="local.decode_fps" /></label>
    </template>

    <template v-else-if="type === 'label_detect' && isServerFlow">
      <div class="scope-note">
        <p><strong>指标检测</strong>：对服务器输入源采集到的 Prometheus 指标做阈值判断，判断结果作为异常交给监控范围和数据推送。它是从输入源分出的并行分支，本身不采集数据。</p>
        <p>阈值是指标原值（例如字节数、负载值），不限制在 0 到 1。只有勾选的采集项才会参与判断；没有勾选任何采集项时，本节点不会产生异常。</p>
      </div>
      <div v-for="row in metricRows" :key="row.key" class="metric-row" :class="{ off: !row.enabled }">
        <label class="metric-head">
          <input type="checkbox" :checked="row.enabled" @change="row.enabled = ($event.target as HTMLInputElement).checked" />
          <span>{{ metricLabel(row.key) }}<small class="muted"> {{ row.key }}</small></span>
        </label>
        <div class="metric-controls">
          <label>判断方向
            <select v-model="row.direction" :disabled="!row.enabled">
              <option value="below">低于阈值算异常</option>
              <option value="above">高于阈值算异常</option>
            </select>
          </label>
          <label>阈值
            <input type="number" step="any" v-model.number="row.threshold" :disabled="!row.enabled" style="min-width:110px" />
          </label>
          <label>连续次数
            <input type="number" min="1" v-model.number="row.consecutive_frames" :disabled="!row.enabled" style="min-width:70px" />
          </label>
        </div>
        <p class="muted metric-hint">{{ metricDirectionHint(row) }}</p>
      </div>
      <div class="metric-add row">
        <input v-model="metricCustomKey" placeholder="其他 Prometheus 指标名" style="min-width:180px" />
        <button class="btn secondary" type="button" @click="addMetricRow">添加采集项</button>
      </div>
      <p v-if="metricError" class="banner error">{{ metricError }}</p>
    </template>

    <template v-else-if="type === 'label_detect'">
      <div class="prompt-card" v-if="local.paradigm === 'vlm_detect'">
        <div class="prompt-card-title">提示词</div>
        <textarea
          v-model="local.prompts"
          rows="4"
          class="prompt-textarea"
          placeholder="bicycle, electric bicycle, pedestrian, person, car, truck, bus, license plate"
        ></textarea>
        <p class="muted prompt-hint">多组词请用英文逗号 "," 分隔，当前支持开放词汇检测。</p>
      </div>
      <template v-else>
        <label>选择算法
          <select :value="local.algorithm_id || ''" @change="onAlgorithmChange(($event.target as HTMLSelectElement).value)">
            <option value="">通用标签检测（手动配置）</option>
            <option v-for="a in enabledAlgorithms" :key="a.id" :value="a.id">{{ a.name }}（{{ a.code }}）</option>
          </select>
        </label>
        <label>检测标签（逗号分隔；任务只能识别这里配置的标签）
          <input v-model="labelsDraft" placeholder="人, 车, 火焰" @change="commitLabelsDraft" />
        </label>
      </template>

      <div class="threshold-section">
        <p class="threshold-title">标签阈值</p>
        <p class="muted" style="margin:0 0 6px">只在本检测节点配置。勾选「启用」并填写阈值后，该标签才按此阈值过滤；未启用阈值的标签不会输出，也不会改用算法或模型的默认阈值。</p>
        <div class="threshold-row threshold-head muted"><span>启用</span><span>标签</span><span>阈值</span><span>连续帧</span><span></span></div>
        <div v-for="(row, idx) in thresholdRows" :key="idx" class="threshold-row threshold-edit">
          <input type="checkbox" :checked="row.enabled" @change="row.enabled = ($event.target as HTMLInputElement).checked" title="启用该标签阈值" />
          <input v-model="row.label" placeholder="标签" />
          <input type="number" step="0.01" min="0" max="1" v-model.number="row.threshold" :disabled="!row.enabled" title="阈值" />
          <input type="number" min="1" v-model.number="row.consecutive_frames" :disabled="!row.enabled" title="连续帧" />
          <button class="btn danger sm" type="button" @click="thresholdRows.splice(idx,1)">删</button>
        </div>
        <button class="btn secondary sm" type="button" @click="thresholdRows.push({label:'', threshold:0.5, consecutive_frames:2, enabled:true})">添加标签阈值</button>
      </div>

      <div class="toggle-row">
        <label class="switch-label">
          <input type="checkbox" class="switch-input" :checked="local.preview !== false" @change="local.preview = ($event.target as HTMLInputElement).checked" />
          <span class="switch-track"></span>
          <span>预览</span>
        </label>
        <p class="muted" style="margin:2px 0 0">是否预览该组件处理后的画面数据</p>
      </div>

      <div class="adv-section">
        <button type="button" class="adv-toggle" @click="advancedOpen = !advancedOpen">
          <span>高级配置</span>
          <span class="adv-chevron" :class="{ open: advancedOpen }">‹</span>
        </button>
        <div v-if="advancedOpen" class="adv-body">
          <label>能力范式
            <select v-model="local.paradigm">
              <option value="object_detect">目标检测</option>
              <option value="vlm_detect">视觉大模型检测</option>
              <option value="image_classify">图像分类</option>
              <option value="instance_seg">目标分割</option>
              <option value="ocr">通用文字识别 (OCR)</option>
            </select>
          </label>
          <label v-if="local.paradigm === 'vlm_detect'">关联算法（可选）
            <select :value="local.algorithm_id || ''" @change="onAlgorithmChange(($event.target as HTMLSelectElement).value)">
              <option value="">开放提示词模式</option>
              <option v-for="a in enabledAlgorithms" :key="a.id" :value="a.id">{{ a.name }}（{{ a.code }}）</option>
            </select>
          </label>
          <label>网格切片增强（无人机小目标）
            <input type="checkbox" :checked="!!local.tile_infer" @change="local.tile_infer = ($event.target as HTMLInputElement).checked" style="width:auto;min-width:0" />
          </label>
          <p class="muted">默认整图直跑帧率更高。开启后按 3×3 网格切片分别推理再合并，可找回极小目标但识别帧率会下降。环境变量 AERIAL_TILES=on/off 可全局覆盖。</p>
          <label>模型覆盖（可选）
            <select v-model="modelOverride">
              <option value="">使用算法绑定的模型{{ boundModelLabel }}</option>
              <option v-for="m in modelOptions" :key="m.id" :value="m.id">{{ m.name }} · 版本 {{ m.version || '-' }}{{ m.enabled === false ? '（已停用）' : '' }}</option>
              <option v-if="modelOverrideMissing" :value="local.model_id">当前覆盖的模型不在模型库中（{{ local.model_id }}）</option>
            </select>
          </label>
          <p class="muted">留空表示使用算法绑定的模型。从模型库选择后，本节点改用所选模型。</p>
          <p v-if="modelLoadError" class="banner error">模型库读取失败：{{ modelLoadError }}</p>
        </div>
      </div>
    </template>

    <template v-else-if="type === 'vlm_verify'">
      <div class="prompt-card">
        <div class="prompt-card-title">复判提示词</div>
        <textarea v-model="local.prompt" rows="4" class="prompt-textarea" placeholder="请判断画面中是否真实存在告警目标，排除反光、阴影等误报"></textarea>
        <p class="muted prompt-hint">小模型命中后送视觉大模型二次确认，压低误报率。仅在 ROI / 监控范围打开时调用。</p>
      </div>
      <label>复判模型
        <select v-model="local.model_id">
          <option value="">未选择（不复判，直接放行）</option>
          <option v-for="m in vlmModelOptions" :key="m.id" :value="m.id" :disabled="m.enabled === false">{{ vlmModelLabel(m) }}</option>
          <option v-if="vlmSelectedMissing" :value="local.model_id">已选模型不存在或不可用于复判</option>
        </select>
      </label>
      <p v-if="modelLoadError" class="muted prompt-hint">模型列表加载失败：{{ modelLoadError }}</p>
      <p v-else-if="vlmModelOptions.length === 0" class="muted prompt-hint">没有可用于复判的视觉/对话模型，请先到「模型管理」添加并启用 vLLM 或 API 接入的视觉大模型。</p>
      <p v-if="!local.model_id && !String(local.endpoint || '').trim()" class="muted prompt-hint">当前未选择复判模型，也未填写自建复判服务端点：此节点不会复判，检测结果按回退策略处理（默认直接放行）。</p>
      <p v-else-if="local.model_id && String(local.endpoint || '').trim()" class="muted prompt-hint">同时选择了模型和自建端点时，优先使用所选模型，自建端点不生效。</p>
      <p v-else-if="local.model_id" class="muted prompt-hint">已选择模型，使用模型管理中保存的地址和密钥，通过 OpenAI 兼容接口复判，无需填写端点。</p>
      <div class="two-col">
        <label>最低置信度 <input type="number" step="0.05" min="0" max="1" v-model.number="local.min_conf" /></label>
        <label>最高置信度 <input type="number" step="0.05" min="0" max="1" v-model.number="local.max_conf" /></label>
      </div>
      <div class="adv-section">
        <button type="button" class="adv-toggle" @click="advancedOpen = !advancedOpen">
          <span>高级配置</span>
          <span class="adv-chevron" :class="{ open: advancedOpen }">‹</span>
        </button>
        <div v-if="advancedOpen" class="adv-body">
          <label>自建复判服务端点（仅用于自建复判服务，旧协议；留空且未选模型时按回退策略处理）
            <input v-model="local.endpoint" placeholder="http://127.0.0.1:9001/v1/verify" :disabled="!!local.model_id" />
          </label>
          <p class="muted prompt-hint">选择了模型时不需要填写端点；同时填写时以所选模型为准。</p>
          <label>调用失败/超时时的回退策略
            <select v-model="local.fallback_policy">
              <option value="pass">放行（保留上游检测结果）</option>
              <option value="drop">拦截（丢弃未复判结果）</option>
            </select>
          </label>
          <label>超时时间（毫秒）<input type="number" min="200" step="100" v-model.number="local.timeout_ms" /></label>
          <p class="muted prompt-hint">单位：毫秒，1000 毫秒 = 1 秒。选择模型时建议 15000 毫秒；填 3000 及以下时运行时按 15000 毫秒处理。</p>
          <label>仅复判指定类别（不选则全部）</label>
          <div class="vlm-label-choices" v-if="vlmLabelChoices.length">
            <label v-for="lb in vlmLabelChoices" :key="lb" style="display:inline-flex;align-items:center;gap:4px;margin-right:10px;">
              <input type="checkbox" :checked="vlmLabelSelected(lb)" @change="toggleVlmLabel(lb, ($event.target as HTMLInputElement).checked)" /> {{ lb }}
            </label>
          </div>
          <input :value="csvOf(local.labels)" @change="local.labels = parseCsv(($event.target as HTMLInputElement).value)" placeholder="例如：小汽车，行人，未戴安全帽" />
        </div>
      </div>
    </template>

    <template v-else-if="type === 'condition_filter'">
      <template v-if="(local.filter_kind || 'category') === 'category'">
        <label>允许类别（逗号分隔，空表示不限）
          <input :value="csvOf(local.allow_labels)" @change="local.allow_labels = parseCsv(($event.target as HTMLInputElement).value)" placeholder="person, car" />
        </label>
        <label>排除类别（逗号分隔）
          <input :value="csvOf(local.exclude_labels)" @change="local.exclude_labels = parseCsv(($event.target as HTMLInputElement).value)" placeholder="shadow, bird" />
        </label>
        <label>最低置信度 <input type="number" step="0.05" min="0" max="1" v-model.number="local.min_conf" /></label>
      </template>
      <template v-else-if="local.filter_kind === 'duration'">
        <label>持续出现时长阈值（秒）<input type="number" step="0.5" min="0" v-model.number="local.min_duration_sec" /></label>
        <label>最少连续命中帧数 <input type="number" min="1" v-model.number="local.min_frames" /></label>
        <p class="muted">适合徘徊、滞留等需要持续存在才触发告警的场景。</p>
      </template>
      <template v-else-if="local.filter_kind === 'overlap'">
        <div class="two-col">
          <label>目标 A 类别 <input v-model="local.label_a" placeholder="person" /></label>
          <label>目标 B 类别 <input v-model="local.label_b" placeholder="car" /></label>
        </div>
        <div class="two-col">
          <label>最小 IoU <input type="number" step="0.05" min="0" max="1" v-model.number="local.min_iou" /></label>
          <label>最大 IoU（0不限）<input type="number" step="0.05" min="0" max="1" v-model.number="local.max_iou" /></label>
        </div>
      </template>
      <template v-else-if="local.filter_kind === 'ppe_wear'">
        <div class="two-col">
          <label>人员类别 <input v-model="local.person_label" placeholder="人" /></label>
          <label>物品类别 <input v-model="local.item_label" placeholder="安全帽" /></label>
        </div>
        <label>匹配区域
          <select v-model="local.match_region">
            <option value="head">头部（人员框顶部）</option>
            <option value="torso">躯干带</option>
            <option value="full">整个人员框</option>
          </select>
        </label>
        <p class="muted">无姿态/头部检测框时，用人框相对区域近似：头部默认取人员框顶部比例，躯干取中间带。物品中心落入该区域，或与区域重叠比例达标，视为已佩戴；手里拎着（明显不在头部）不算佩戴。</p>
        <div class="two-col" v-if="(local.match_region || 'head') === 'head'">
          <label>头部区域占人员框高度比例 <input type="number" step="0.05" min="0.1" max="0.8" v-model.number="local.region_top_ratio" /></label>
          <label>物品与区域最小重叠比例 <input type="number" step="0.05" min="0" max="1" v-model.number="local.min_item_overlap" /></label>
        </div>
        <div class="two-col" v-else-if="local.match_region === 'torso'">
          <label>躯干起始比例 <input type="number" step="0.05" min="0" max="1" v-model.number="local.region_y0_ratio" /></label>
          <label>躯干结束比例 <input type="number" step="0.05" min="0" max="1" v-model.number="local.region_y1_ratio" /></label>
        </div>
        <div class="two-col" v-else>
          <label>物品与区域最小重叠比例 <input type="number" step="0.05" min="0" max="1" v-model.number="local.min_item_overlap" /></label>
        </div>
        <div class="two-col">
          <label>输出模式
            <select v-model="local.emit_mode">
              <option value="not_worn">未佩戴（违规）</option>
              <option value="worn">已佩戴（合规）</option>
            </select>
          </label>
          <label>命中后标签 <input v-model="local.result_label" placeholder="未戴安全帽" /></label>
        </div>
        <label>风险级别提示（写入 evidence.severity，可接多规则/级别映射）
          <select v-model="local.severity_hint">
            <option value="">不设置</option>
            <option value="high">高危违规</option>
            <option value="medium">中危预警</option>
            <option value="low">安全合规</option>
          </select>
        </label>
      </template>
      <template v-else-if="local.filter_kind === 'proximity'">
        <div class="two-col">
          <label>人员类别 <input v-model="local.label_a" placeholder="人" /></label>
          <label>机械类别 <input v-model="local.label_b" placeholder="挖掘机" /></label>
        </div>
        <label>距离算法
          <select v-model="local.distance_mode">
            <option value="bbox_gap">框间距 bbox_gap（归一化坐标下两框最近点间距，相交为 0）</option>
            <option value="center_normalized">中心点归一化距离 center_normalized</option>
          </select>
        </label>
        <label>最大距离阈值（归一化 0~1） <input type="number" step="0.01" min="0" max="1" v-model.number="local.max_distance" /></label>
        <p class="muted">距离小于等于阈值时命中并保留双方目标。这与「目标重叠过滤」的 IoU 不同，能表达靠近但未重叠的危险距离。</p>
        <label>风险级别提示
          <select v-model="local.severity_hint">
            <option value="">不设置</option>
            <option value="high">高危违规</option>
            <option value="medium">中危预警</option>
            <option value="low">安全合规</option>
          </select>
        </label>
      </template>
      <template v-else-if="local.filter_kind === 'text'">
        <label>正则表达式 <input v-model="local.pattern" placeholder="^陕A[A-Z0-9]{5}$" /></label>
        <label class="inline-check"><input type="checkbox" v-model="local.negate" /> 取反（排除匹配项）</label>
      </template>
      <div class="adv-section">
        <button type="button" class="adv-toggle" @click="advancedOpen = !advancedOpen">
          <span>高级配置</span>
          <span class="adv-chevron" :class="{ open: advancedOpen }">‹</span>
        </button>
        <div v-if="advancedOpen" class="adv-body">
          <label>过滤类型
            <select v-model="local.filter_kind">
              <option value="category">类别过滤</option>
              <option value="duration">目标持续时间过滤</option>
              <option value="overlap">目标重叠过滤 (IoU)</option>
              <option value="ppe_wear">佩戴关系判断</option>
              <option value="proximity">人机距离判断</option>
              <option value="text">文本正则过滤</option>
            </select>
          </label>
        </div>
      </div>
    </template>

    <template v-else-if="type === 'count_stat'">
      <label>统计类别（逗号分隔，空则统计全部目标）
        <input :value="csvOf(local.labels)" @change="local.labels = parseCsv(($event.target as HTMLInputElement).value)" placeholder="person" />
      </label>
      <label>触发模式
        <select v-model="local.mode">
          <option value="ge">不少于最少数量触发</option>
          <option value="le">不超过最多数量触发</option>
          <option value="range">落在数量区间内触发</option>
        </select>
      </label>
      <div class="two-col">
        <label>最少数量 <input type="number" min="0" v-model.number="local.min_count" /></label>
        <label>最多数量（0不限）<input type="number" min="0" v-model.number="local.max_count" /></label>
      </div>
      <p class="muted">命中统计结果将写入事件元数据 count_stat_total / count_stat_by_label。</p>
    </template>

    <template v-else-if="type === 'python_post'">
      <div class="scope-note">
        <p><strong>Python 方法执行</strong>：入参是<strong>上一个模块的处理结果</strong>，出参也是同样的数据结构，返回后作为本节点输出交给下一个模块（类似 Dify 代码节点）。</p>
        <p>请定义 <code>def main(inputs)</code>。<code>inputs</code> 是上一节点输出的完整结果（检测列表 detections、metadata 中的指标 metrics、日志 logs、上游模型输出 model_output 等），必须返回同样结构的 dict。脚本异常、超时、返回结构不合法或丢失上游字段时，节点会明确报错，不会当作成功。</p>
      </div>
      <label>执行方式
        <select v-model="local.exec_mode">
          <option value="script">执行 Python 方法 main(inputs)</option>
          <option value="builtin_filter">内置过滤（不执行脚本）</option>
        </select>
      </label>
      <label>Python 方法
        <textarea v-model="local.script" rows="10" class="code-textarea" spellcheck="false"></textarea>
      </label>
      <button class="btn secondary" type="button" @click="local.script = pythonTemplate">填入方法模板</button>
      <label>超时时间（毫秒，最大 30000）<input type="number" min="100" max="30000" step="100" v-model.number="local.timeout_ms" /></label>
      <template v-if="local.exec_mode === 'builtin_filter'">
        <label>排除类别（逗号分隔）
          <input :value="csvOf(local.exclude_labels)" @change="local.exclude_labels = parseCsv(($event.target as HTMLInputElement).value)" placeholder="noise, shadow" />
        </label>
        <div class="two-col">
          <label>最小框面积占比 <input type="number" step="0.005" min="0" max="1" v-model.number="local.min_area" /></label>
          <label>最少目标数 <input type="number" min="0" v-model.number="local.min_count" /></label>
        </div>
      </template>
    </template>

    <template v-else-if="type === 'sliding_window_agg'">
      <div class="scope-note"><p><strong>滑动窗口聚合</strong>：按分组在窗口内计算 avg、max、min、last、变化率（%）和持续超标时长（秒），写入 <code>指标名_avg</code>、<code>memory_avg</code>、<code>temperature_last</code> 等字段，供 vLLM 研判和多规则判断引用。</p></div>
      <label>分组方式
        <select v-model="local.group_by">
          <option value="host_metric">主机 + 指标</option>
          <option value="host">主机 host</option>
          <option value="service">服务 service</option>
          <option value="metric">指标 metric</option>
        </select>
      </label>
      <label>窗口类型
        <select v-model="local.window_type">
          <option value="count">按样本数</option>
          <option value="time">按时间</option>
        </select>
      </label>
      <label v-if="local.window_type !== 'time'">窗口样本数 <input type="number" min="1" v-model.number="local.window_size" /></label>
      <label v-else>窗口时长（秒） <input type="number" min="1" v-model.number="local.window_sec" /></label>
      <label>取值字段 <input v-model="local.value_field" placeholder="value" /></label>
      <div class="two-col">
        <label>超标判断
          <select v-model="local.exceed_operator">
            <option value="">不计算</option>
            <option v-for="op in ['>', '>=', '<', '<=']" :key="op" :value="op">{{ op }}</option>
          </select>
        </label>
        <label>超标阈值 <input type="number" step="any" v-model.number="local.exceed_value" /></label>
      </div>
    </template>

    <template v-else-if="type === 'vllm_judge' || type === 'prompt_call'">
      <div class="scope-note">
        <p v-if="type === 'vllm_judge'"><strong>vLLM 模型研判</strong>：从模型库选择模型，按该模型的接入方式调用 vLLM 的 OpenAI 兼容 <code>/v1/chat/completions</code>：本地部署的模型走本地服务，API 请求的模型走配置的 API。输入包含滑动窗口聚合结果，输出 severity、need_alert、root_cause、confidence 等给多规则判断使用。</p>
        <p v-else><strong>模型提示词调用</strong>：选择模型库中的模型或算法，编写提示词后真实调用。本地部署的模型走本地服务，API 请求的模型走配置的 API。提示词可用 <code v-pre>{{字段名}}</code> 引用上游字段，例如 <code v-pre>{{memory_avg}}</code>、<code v-pre>{{window_aggregates}}</code>。</p>
        <p>模型未接入、未部署或调用失败时，运行结果会标记为未接入或调用失败，不会当作模型判断成功。</p>
      </div>
      <label>调用对象
        <select v-model="local.target_kind">
          <option value="model">模型库模型</option>
          <option value="algorithm">算法（使用其绑定的模型）</option>
        </select>
      </label>
      <label v-if="local.target_kind !== 'algorithm'">模型
        <select v-model="local.model_id" @change="onPickModel">
          <option value="">请选择模型</option>
          <option v-for="m in modelLibrary" :key="m.id" :value="m.id">{{ m.name }}（{{ m.access_mode === 'api' ? 'API 请求' : '本地部署' }}{{ m.deploy_status ? ' · ' + accessStatusText(m.deploy_status) : '' }}）</option>
        </select>
      </label>
      <label v-else>算法
        <select v-model="local.algorithm_id" @change="onPickAlgorithm">
          <option value="">请选择算法</option>
          <option v-for="a in algorithms" :key="a.id" :value="a.id">{{ a.name }}</option>
        </select>
      </label>
      <p v-if="selectedAccessModel" class="muted">接入方式：{{ selectedAccessModel.access_mode === 'api' ? 'API 请求' : '本地部署' }} · 当前状态：{{ accessStatusText(selectedAccessModel.deploy_status) }}</p>
      <p v-if="modelLoadError" class="banner error">模型库读取失败：{{ modelLoadError }}</p>
      <label>提示词
        <textarea v-model="local.prompt" rows="6" class="prompt-textarea"></textarea>
      </label>
      <label>超时(秒) <input type="number" min="1" v-model.number="local.timeout_sec" /></label>
      <label>未接入或调用失败时
        <select v-model="local.fallback_mode">
          <option value="pass_through">继续下游，但标记失败（pass_through）</option>
          <option value="block">阻断下游（block）</option>
        </select>
      </label>
    </template>

    <template v-else-if="type === 'multi_rule'">
      <div class="scope-note"><p><strong>多规则判断</strong>：一个节点解析多条规则，每条规则可交叉多个条件。节点右侧每条规则有一个出口，再加一个「默认」出口；数据只流向命中规则对应的出口，都不命中时走默认出口。</p></div>
      <label>命中方式
        <select v-model="local.match_mode">
          <option value="highest">只走优先级最高的一条命中规则</option>
          <option value="all">所有命中规则分别走各自出口</option>
        </select>
      </label>
      <div v-for="(rule, idx) in judgeRules" :key="idx" class="multi-rule-card">
        <div class="multi-rule-head">
          <input v-model="rule.name" placeholder="规则名称" />
          <label>优先级 <input type="number" v-model.number="rule.priority" style="width:64px" /></label>
          <select v-model="rule.logic">
            <option value="AND">全部满足（并且）</option>
            <option value="OR">任一满足（或者）</option>
          </select>
          <button class="btn secondary" type="button" @click="removeRule(idx)">删除规则</button>
        </div>
        <div v-for="(c, ci) in rule.conditions" :key="ci" class="rule-row">
          <select v-model="c.field" class="rule-field">
            <option v-for="f in multiRuleFieldOptions" :key="f.value" :value="f.value">{{ f.label }}</option>
          </select>
          <select v-model="c.operator">
            <option v-for="op in ['>', '>=', '<', '<=', '==', '!=', 'between']" :key="op" :value="op">{{ op === 'between' ? '区间' : op }}</option>
          </select>
          <input v-model="c.value" :placeholder="c.operator === 'between' ? '下限' : '比较值'" />
          <input v-if="c.operator === 'between'" v-model="c.value_to" placeholder="上限" />
          <button class="btn secondary" type="button" @click="rule.conditions.splice(ci, 1)">删除</button>
        </div>
        <button class="btn secondary" type="button" @click="rule.conditions.push({ field: 'memory_avg', operator: '>=', value: 85 })">+ 添加条件</button>
        <p class="muted">出口：rule_{{ sanitizeRuleKey(String(rule.id || 'r' + (idx + 1))) }}</p>
      </div>
      <button class="btn secondary" type="button" @click="addMultiRule">+ 添加规则</button>
    </template>

    <template v-else-if="type === 'monitor_scope'">
      <div class="scope-note">
        <p><strong>监控范围</strong>是服务器流程里对应视频 ROI 的范围开关和过滤器，本身不做指标判断，也不产生异常。</p>
        <p>范围关闭时仍会采集并判断指标，但不会告警；范围打开后，只有落在下面指定主机、服务里的异常才会告警。</p>
        <p>主机、服务都留空表示不额外限制，也就是全部主机和全部服务。</p>
      </div>

      <div class="scope-block">
        <strong>主机</strong>
        <p v-if="scopeDevicesError" class="banner error">服务器设备读取失败：{{ scopeDevicesError }}</p>
        <p v-else-if="scopeDevicesLoaded && !serverHostOptions.length" class="muted">当前没有已登记的服务器设备，留空表示全部主机。可以在下面手动补充。</p>
        <div v-else class="scope-options">
          <label v-for="opt in serverHostOptions" :key="opt.value" class="collect-item">
            <input type="checkbox" :checked="scopeHosts.includes(opt.value)" @change="toggleScopeValue('hosts', opt.value, ($event.target as HTMLInputElement).checked)" />
            <span>{{ opt.name }}<small class="muted"> prometheus_instance：{{ opt.instance || '未登记，按设备名称匹配' }}{{ opt.enabled ? '' : '（已停用）' }}</small></span>
          </label>
        </div>
        <p class="muted">已选主机：{{ scopeHosts.length ? scopeHosts.join('，') : '未选择，留空表示全部主机' }}</p>
        <label>手动补充主机（逗号分隔，填写 prometheus_instance）
          <input v-model="hostsDraft" style="min-width:220px" placeholder="留空表示全部主机" @change="commitHostsDraft" />
        </label>
      </div>

      <div class="scope-block">
        <strong>服务</strong>
        <p v-if="scopeDevicesLoaded && !scopeDevicesError && !serverServiceOptions.length" class="muted">当前没有已登记的服务，留空表示全部</p>
        <div v-else class="scope-options">
          <label v-for="job in serverServiceOptions" :key="job" class="collect-item">
            <input type="checkbox" :checked="scopeServices.includes(job)" @change="toggleScopeValue('services', job, ($event.target as HTMLInputElement).checked)" />
            <span>{{ job }}<small class="muted"> prometheus_job</small></span>
          </label>
        </div>
        <p class="muted">已选服务：{{ scopeServices.length ? scopeServices.join('，') : '未选择，留空表示全部服务' }}</p>
        <label>手动补充服务（逗号分隔，填写 prometheus_job）
          <input v-model="servicesDraft" style="min-width:220px" placeholder="留空表示全部服务" @change="commitServicesDraft" />
        </label>
      </div>

      <label><input type="checkbox" v-model="local.default_open" /> 默认打开监控范围</label>
      <p class="muted">默认关闭时，范围要等运行时打开（实例的监控范围开关）后才允许告警；勾选默认打开则启动后即可按上面的范围告警。</p>
    </template>

    <template v-else-if="type === 'merge' || type === 'annotated_stream'">
      <label>输出流地址或流名称 <input v-model="local.output_stream" placeholder="例如 annotated/demo 或 rtmp://host/live/annotated" /></label>
      <label><input type="checkbox" v-model="local.draw_box" /> 画检测框</label>
      <label><input type="checkbox" v-model="local.show_label" /> 显示标签</label>
      <label><input type="checkbox" v-model="local.show_confidence" /> 显示置信度</label>
      <label v-if="type === 'annotated_stream'"><input type="checkbox" v-model="local.overlay_roi" /> 叠加 ROI 框</label>
      <p v-if="type === 'annotated_stream'" class="muted">这是持续输出的标注直播流，不是告警图片/短视频的数据推送。多条算法分支可以合并进入这一路。</p>
      <p v-if="type === 'annotated_stream'" class="muted">对外取流地址：{{ annotatedOutputHint }}</p>
      <p v-if="type === 'annotated_stream'" class="muted">运行时通过 ANNOTATED_STREAM_URL_TEMPLATE 或节点上的完整地址推出。本机若没有流媒体服务，不会真正播放。</p>
    </template>

    <template v-else-if="type === 'metric_anomaly'">
      <div class="scope-note"><p><strong>时序异常推理</strong>：对上游指标列表按滑动窗口计算异常分，输出 is_anomaly、anomaly_score、severity、anomaly_count、summary。</p></div>
      <label>判断方法
        <select v-model="local.method">
          <option value="zscore">基线偏离（z-score）</option>
          <option value="pct_change">环比变化</option>
          <option value="baseline_range">基线范围</option>
        </select>
      </label>
      <label v-if="local.method !== 'baseline_range'">{{ local.method === 'pct_change' ? '环比变化阈值(%)' : '偏离阈值(σ)' }}
        <input type="number" step="0.1" v-model.number="local.threshold" />
      </label>
      <template v-if="local.method === 'baseline_range'">
        <label>基线下限 <input type="number" step="any" v-model.number="local.min_value" /></label>
        <label>基线上限 <input type="number" step="any" v-model.number="local.max_value" /></label>
      </template>
      <label>滑动窗口样本数 <input type="number" min="2" v-model.number="local.window_size" /></label>
    </template>

    <template v-else-if="type === 'llm_judge'">
      <div class="scope-note"><p><strong>LLM 智能研判</strong>：调用 OpenAI 兼容 /v1/chat/completions，把指标列表和日志摘要交给模型，解析 need_alert、severity、confidence、root_cause、suggestion。</p></div>
      <label>接口地址 <input v-model="local.endpoint" placeholder="https://.../v1/chat/completions" style="min-width:240px" /></label>
      <label>API Key <input type="password" v-model="local.api_key" autocomplete="off" /></label>
      <label>模型名称 <input v-model="local.model" placeholder="例如 qwen2.5" /></label>
      <label>系统提示词
        <textarea v-model="local.system_prompt" rows="4" class="prompt-textarea"></textarea>
      </label>
      <label>超时(秒) <input type="number" min="1" v-model.number="local.timeout_sec" /></label>
      <label>未配置或调用失败时
        <select v-model="local.fallback_mode">
          <option value="pass_through">放行（pass_through）</option>
          <option value="block">阻断（block）</option>
        </select>
      </label>
    </template>

    <template v-else-if="type === 'list_filter'">
      <div class="scope-note"><p><strong>列表条件过滤</strong>：对指标 / 检测 / 日志列表逐项判断，按命中方式决定是否放行。</p></div>
      <label>列表来源
        <select v-model="local.source_field">
          <option value="metrics">指标列表 metrics</option>
          <option value="detections">检测 / 异常列表 detections</option>
          <option value="logs">日志列表 logs</option>
        </select>
      </label>
      <label>判断字段
        <select v-model="local.field">
          <option value="value">value 指标值</option>
          <option value="metric">metric 指标名</option>
          <option value="host">host 主机</option>
          <option value="status">status 状态</option>
          <option value="label">label 标签</option>
          <option value="confidence">confidence 置信度</option>
          <option value="level">level 日志级别</option>
          <option value="message">message 日志内容</option>
        </select>
      </label>
      <label>操作符
        <select v-model="local.operator">
          <option v-for="op in ['>', '>=', '<', '<=', '==', '!=', 'contains']" :key="op" :value="op">{{ op }}</option>
        </select>
      </label>
      <label>目标值 <input v-model="local.target_value" /></label>
      <label>命中方式
        <select v-model="local.match_mode">
          <option value="any">任意一项命中（any）</option>
          <option value="all">全部命中（all）</option>
          <option value="count_gte">命中数量达到 N（count_gte）</option>
        </select>
      </label>
      <label v-if="local.match_mode === 'count_gte'">最少命中数量 N <input type="number" min="1" v-model.number="local.min_count" /></label>
    </template>

    <template v-else-if="type === 'param_judge'">
      <div class="scope-note"><p><strong>模型参数条件判断</strong>：读取上游模型输出参数，按多条规则组合判断；不满足时阻断下游告警。</p></div>
      <label>规则组合
        <select v-model="local.logic">
          <option value="AND">全部满足（AND）</option>
          <option value="OR">任一满足（OR）</option>
        </select>
      </label>
      <div v-for="(rule, idx) in judgeRules" :key="idx" class="rule-row">
        <select v-model="rule.field" class="rule-field">
          <option v-for="f in paramFieldOptions" :key="f.value" :value="f.value">{{ f.label }}</option>
        </select>
        <select v-model="rule.operator">
          <option v-for="op in ['>', '>=', '<', '<=', '==', '!=', 'in', 'contains']" :key="op" :value="op">{{ op }}</option>
        </select>
        <select v-if="rule.field === 'is_anomaly' || rule.field === 'need_alert'" v-model="rule.value">
          <option :value="true">是</option>
          <option :value="false">否</option>
        </select>
        <select v-else-if="rule.field === 'severity' && rule.operator !== 'in'" v-model="rule.value">
          <option value="normal">normal</option>
          <option value="warning">warning</option>
          <option value="critical">critical</option>
        </select>
        <input v-else v-model="rule.value" :placeholder="rule.operator === 'in' ? '多个值用逗号分隔' : '比较值'" />
        <button class="btn secondary" type="button" @click="removeRule(idx)">删除</button>
      </div>
      <button class="btn secondary" type="button" @click="addRule">+ 添加规则</button>
    </template>

    <template v-else-if="type === 'duration_window'">
      <div class="scope-note"><p><strong>持续窗口防抖</strong>：连续命中达到次数、且持续时间达到秒数才放行；恢复正常后自动清零。</p></div>
      <label>连续命中次数 <input type="number" min="1" v-model.number="local.min_consecutive" /></label>
      <label>持续秒数（0 表示不限制） <input type="number" min="0" v-model.number="local.min_duration_sec" /></label>
      <label>分组字段
        <select v-model="local.group_by">
          <option value="host">host 主机</option>
          <option value="service">service 服务</option>
          <option value="instance_id">instance_id 实例</option>
        </select>
      </label>
    </template>

    <template v-else-if="type === 'fault_correlate'">
      <div class="scope-note"><p><strong>故障关联聚合</strong>：把时间窗内的多条异常归并，输出 correlated_count、affected_targets 与根因摘要。</p></div>
      <label>聚合时间窗(秒) <input type="number" min="1" v-model.number="local.window_sec" /></label>
      <label>分组字段
        <select v-model="local.group_by">
          <option value="host">host 主机</option>
          <option value="service">service 服务</option>
        </select>
      </label>
      <label><input type="checkbox" v-model="local.dedup" /> 去重合并同一目标的同类异常</label>
    </template>

    <template v-else-if="type === 'ops_webhook'">
      <div class="scope-note"><p><strong>运维回调 / 处置触发</strong>：向上游异常触发运维 Webhook，可附带模型研判参数。</p></div>
      <label>Webhook URL <input v-model="local.webhook_url" placeholder="https://ops.example.com/hooks/..." style="min-width:240px" /></label>
      <label>HTTP 方法
        <select v-model="local.method">
          <option value="POST">POST</option>
          <option value="PUT">PUT</option>
        </select>
      </label>
      <label>动作名称
        <select v-model="local.action">
          <option value="restart_service">restart_service 重启服务</option>
          <option value="create_ticket">create_ticket 创建工单</option>
          <option value="notify_im">notify_im 通知 IM</option>
        </select>
      </label>
      <label>消息模板
        <textarea v-model="local.template" rows="3" class="prompt-textarea" placeholder="支持 {{action}} {{severity}} {{root_cause}} {{summary}}"></textarea>
      </label>
      <label><input type="checkbox" v-model="local.include_model_output" /> 附带上游模型研判参数</label>
      <label><input type="checkbox" v-model="local.only_when_alarm" /> 仅在上游产生异常时触发</label>
      <label>超时(秒) <input type="number" min="1" v-model.number="local.timeout_sec" /></label>
    </template>

    <template v-else-if="type === 'trend_forecast'">
      <div class="scope-note"><p><strong>趋势预测</strong>：对指标滑动窗口做线性回归，输出 trend、forecast_value 与到达阈值的 eta_sec；预计在告警提前量内触及阈值时标记异常。</p></div>
      <label>指标名（留空表示全部指标） <input v-model="local.metric" placeholder="例如 disk_used_pct" /></label>
      <label>窗口样本数 <input type="number" min="2" v-model.number="local.window_size" /></label>
      <label>阈值 <input type="number" step="any" v-model.number="local.threshold" /></label>
      <label>阈值方向
        <select v-model="local.direction">
          <option value="above">上升触及上限（above）</option>
          <option value="below">下降触及下限（below）</option>
        </select>
      </label>
      <label>预测时长（秒） <input type="number" min="1" v-model.number="local.horizon_sec" /></label>
      <label>告警提前量（秒） <input type="number" min="0" v-model.number="local.alert_within_sec" /></label>
      <label>采样间隔（秒，0 表示按实际采集时间） <input type="number" min="0" v-model.number="local.sample_interval_sec" /></label>
    </template>

    <template v-else-if="type === 'log_anomaly'">
      <div class="scope-note"><p><strong>日志异常识别</strong>：统计命中级别、关键词或正则的日志条数，并与最近基线比较识别突增。</p></div>
      <div class="full">
        <strong>异常级别</strong>
        <div class="collect-grid">
          <label v-for="lv in ['debug', 'info', 'warn', 'error', 'fatal']" :key="lv" class="collect-item">
            <input type="checkbox" :checked="(local.levels || []).includes(lv)" @change="toggleListValue('levels', lv, ($event.target as HTMLInputElement).checked)" />
            <span>{{ lv }}</span>
          </label>
        </div>
      </div>
      <label>关键词（逗号分隔） <input :value="listText('keywords')" @input="setListText('keywords', ($event.target as HTMLInputElement).value)" placeholder="例如 panic, OOM, timeout" /></label>
      <label>正则表达式 <input v-model="local.regex" placeholder="例如 failed|refused" /></label>
      <label>最少异常条数 <input type="number" min="1" v-model.number="local.min_count" /></label>
      <label>突增倍数（相对基线） <input type="number" min="1" step="0.1" v-model.number="local.surge_ratio" /></label>
      <label>基线窗口（采集次数） <input type="number" min="1" v-model.number="local.baseline_window" /></label>
      <label>判定 critical 的异常条数 <input type="number" min="1" v-model.number="local.critical_count" /></label>
    </template>

    <template v-else-if="type === 'metric_threshold'">
      <div class="scope-note"><p><strong>指标阈值判断</strong>：逐条规则比较指标值；满足命中方式时标记异常，否则阻断下游。</p></div>
      <div v-for="(rule, idx) in thresholdRules" :key="idx" class="threshold-rule-row">
        <input v-model="rule.metric" placeholder="指标名，* 表示全部" />
        <select v-model="rule.operator">
          <option v-for="op in ['>', '>=', '<', '<=', '==', '!=']" :key="op" :value="op">{{ op }}</option>
        </select>
        <input type="number" step="any" v-model.number="rule.threshold" placeholder="阈值" />
        <select v-model="rule.severity">
          <option value="info">info</option>
          <option value="warning">warning</option>
          <option value="critical">critical</option>
        </select>
        <button class="btn secondary" type="button" @click="thresholdRules.splice(idx, 1)">删除</button>
      </div>
      <button class="btn secondary" type="button" @click="thresholdRules.push({ metric: '', operator: '>', threshold: 0, severity: 'warning' })">+ 添加阈值规则</button>
      <label>命中方式
        <select v-model="local.match_mode">
          <option value="any">任意规则命中（any）</option>
          <option value="all">全部规则命中（all）</option>
          <option value="count_gte">命中数量达到 N（count_gte）</option>
        </select>
      </label>
      <label v-if="local.match_mode === 'count_gte'">最少命中数量 N <input type="number" min="1" v-model.number="local.min_count" /></label>
    </template>

    <template v-else-if="type === 'no_data_alert'">
      <div class="scope-note"><p><strong>无数据告警</strong>：采集为空、采集失败、指标缺失或长时间没有新样本时产生异常。</p></div>
      <label>检查对象
        <select v-model="local.source_field">
          <option value="metrics">指标列表 metrics</option>
          <option value="logs">日志列表 logs</option>
        </select>
      </label>
      <label>必须存在的指标（逗号分隔） <input :value="listText('expected_metrics')" @input="setListText('expected_metrics', ($event.target as HTMLInputElement).value)" placeholder="例如 up, node_load1" /></label>
      <label>无新样本超时（秒，0 表示不检查） <input type="number" min="0" v-model.number="local.stale_sec" /></label>
      <label>告警级别
        <select v-model="local.severity">
          <option value="info">info</option>
          <option value="warning">warning</option>
          <option value="critical">critical</option>
        </select>
      </label>
    </template>

    <template v-else-if="type === 'silence_window'">
      <div class="scope-note"><p><strong>静默或维护窗口</strong>：时间段可写 HH:MM（每天重复，支持跨午夜）或 YYYY-MM-DD HH:MM（一次性维护）。</p></div>
      <label>时区 <input v-model="local.timezone" placeholder="Asia/Shanghai" /></label>
      <label><input type="checkbox" v-model="local.maintenance" /> 维护标记：开启后始终静默</label>
      <label><input type="checkbox" v-model="local.suppress" /> 静默期间抑制下游告警</label>
      <div v-for="(w, idx) in silenceWindows" :key="idx" class="silence-row">
        <input v-model="w.start" placeholder="开始 02:00" />
        <input v-model="w.end" placeholder="结束 04:00" />
        <input :value="(w.weekdays || []).join(',')" @input="w.weekdays = splitList(($event.target as HTMLInputElement).value)" placeholder="星期，如 mon,tue；留空每天" />
        <input v-model="w.reason" placeholder="原因" />
        <button class="btn secondary" type="button" @click="silenceWindows.splice(idx, 1)">删除</button>
      </div>
      <button class="btn secondary" type="button" @click="silenceWindows.push({ start: '02:00', end: '04:00', weekdays: [], reason: '' })">+ 添加时间段</button>
    </template>

    <template v-else-if="type === 'severity_map'">
      <div class="scope-note"><p><strong>告警级别映射</strong>：按顺序匹配规则，第一条命中的规则决定 severity。</p></div>
      <div v-for="(rule, idx) in severityRules" :key="idx" class="threshold-rule-row">
        <input v-model="rule.field" placeholder="字段，如 anomaly_score" />
        <select v-model="rule.operator">
          <option v-for="op in ['>', '>=', '<', '<=', '==', '!=', 'in', 'contains']" :key="op" :value="op">{{ op }}</option>
        </select>
        <input v-model="rule.value" placeholder="比较值" />
        <select v-model="rule.severity">
          <option value="info">info</option>
          <option value="warning">warning</option>
          <option value="critical">critical</option>
        </select>
        <button class="btn secondary" type="button" @click="severityRules.splice(idx, 1)">删除</button>
      </div>
      <button class="btn secondary" type="button" @click="severityRules.push({ field: 'anomaly_score', operator: '>=', value: 3, severity: 'warning' })">+ 添加映射规则</button>
      <label>异常但未命中规则时的默认级别
        <select v-model="local.default_severity">
          <option value="">保持原级别</option>
          <option value="info">info</option>
          <option value="warning">warning</option>
          <option value="critical">critical</option>
        </select>
      </label>
    </template>

    <template v-else-if="type === 'alert_recovery'">
      <div class="scope-note"><p><strong>告警恢复通知</strong>：仅当同一主机从异常恢复为正常时，向地址 POST 一条 event=recovery、status=resolved 的恢复事件。</p></div>
      <label>恢复通知地址 <input v-model="local.endpoint" placeholder="https://ops.example.com/recovery" style="min-width:240px" /></label>
      <label>最短异常持续（秒，0 表示不限制） <input type="number" min="0" v-model.number="local.min_firing_sec" /></label>
      <label>超时(秒) <input type="number" min="1" v-model.number="local.timeout_sec" /></label>
    </template>

    <template v-else-if="type === 'ticket_output'">
      <div class="scope-note"><p><strong>工单输出</strong>：向上游异常提交工单 JSON，包含 host、severity、priority、summary、root_cause、metrics。</p></div>
      <label>工单 / Webhook 地址 <input v-model="local.ticket_url" placeholder="https://ticket.example.com/api/tickets" style="min-width:240px" /></label>
      <label>工单类型 <input v-model="local.ticket_type" placeholder="incident" /></label>
      <label>处理人 <input v-model="local.assignee" placeholder="例如 ops" /></label>
      <label>优先级（留空按级别映射 P1-P4）
        <select v-model="local.priority">
          <option value="">按级别自动</option>
          <option value="P1">P1</option>
          <option value="P2">P2</option>
          <option value="P3">P3</option>
          <option value="P4">P4</option>
        </select>
      </label>
      <label><input type="checkbox" v-model="local.only_when_alarm" /> 仅在上游产生异常时创建工单</label>
      <label>超时(秒) <input type="number" min="1" v-model.number="local.timeout_sec" /></label>
    </template>

    <template v-else>
      <p class="muted">该节点类型暂用通用键值。</p>
      <textarea :value="JSON.stringify(local, null, 2)" rows="10" style="width:100%; font-family:ui-monospace,monospace"
        @change="onRawChange(($event.target as HTMLTextAreaElement).value)"></textarea>
    </template>

    <div style="margin-top:12px">
      <button class="btn" type="button" @click="emitApply">应用参数</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api, errorMessageFromBody } from '../api/client'

const props = defineProps<{ type: string; modelValue: Record<string, any>; showFaultCorrelate?: boolean; flowKind?: 'video' | 'server' }>()
// 按流程设备类型区分输入源参数：server 为服务器；其余（含未指定时编辑器推断出的默认值）按视频。
const isServerFlow = computed(() => props.flowKind === 'server' || (props.flowKind === undefined && props.showFaultCorrelate === true))
const inputKind = computed(() => {
  const kind = String(local.source_kind || '')
  if (kind === 'image_file' || kind === 'log_collect' || kind === 'prometheus' || kind === 'video_stream') return kind
  return isServerFlow.value ? 'prometheus' : 'video_stream'
})
const isServerOutput = computed(() => local.output_scene === 'server' || isServerFlow.value)

function splitList(v: string): string[] {
  return v.split(/[,，]/).map(x => x.trim()).filter(Boolean)
}
function listText(key: string): string {
  const v = local[key]
  return Array.isArray(v) ? v.join(', ') : String(v || '')
}
function setListText(key: string, v: string) {
  local[key] = splitList(v)
}
function toggleListValue(key: string, value: string, on: boolean) {
  const cur = new Set<string>(Array.isArray(local[key]) ? local[key] : [])
  if (on) cur.add(value); else cur.delete(value)
  local[key] = [...cur]
}
function ensureArray(key: string): any[] {
  if (!Array.isArray(local[key])) local[key] = []
  return local[key]
}
const thresholdRules = computed<any[]>({ get: () => ensureArray('rules'), set: (v) => { local.rules = v } })
const severityRules = computed<any[]>({ get: () => ensureArray('rules'), set: (v) => { local.rules = v } })
const silenceWindows = computed<any[]>({ get: () => ensureArray('windows'), set: (v) => { local.windows = v } })

function toggleLogLevel(lv: string, on: boolean) {
  const cur = new Set<string>(Array.isArray(local.log_levels) ? local.log_levels : [])
  if (on) cur.add(lv); else cur.delete(lv)
  local.log_levels = [...cur]
}
const paramFieldOptions = computed(() => {
  const server = [
    { value: 'is_anomaly', label: 'is_anomaly 是否异常' },
    { value: 'anomaly_score', label: 'anomaly_score 异常分' },
    { value: 'severity', label: 'severity 严重级别' },
    { value: 'anomaly_count', label: 'anomaly_count 异常数量' },
    { value: 'confidence', label: 'confidence 置信度' },
    { value: 'need_alert', label: 'need_alert 是否告警' },
    { value: 'matched_count', label: 'matched_count 命中数量' },
    { value: 'correlated_count', label: 'correlated_count 关联数量' },
    { value: 'root_cause', label: 'root_cause 根因' },
  ]
  const video = [
    { value: 'detection_count', label: 'detection_count 目标数量' },
    { value: 'confidence', label: 'confidence 置信度' },
    { value: 'severity', label: 'severity 严重级别' },
    { value: 'need_alert', label: 'need_alert 是否告警' },
    { value: 'roi_open', label: 'roi_open ROI 是否开启' },
    { value: 'matched_count', label: 'matched_count 命中数量' },
  ]
  return isServerFlow.value ? server : video
})
const judgeRules = computed<any[]>({
  get: () => {
    if (!Array.isArray(local.rules)) local.rules = []
    return local.rules
  },
  set: (v) => { local.rules = v },
})
function addRule() {
  if (!Array.isArray(local.rules)) local.rules = []
  local.rules.push({ field: isServerFlow.value ? 'is_anomaly' : 'detection_count', operator: isServerFlow.value ? '==' : '>=', value: isServerFlow.value ? true : 1 })
}
function removeRule(idx: number) {
  if (Array.isArray(local.rules)) local.rules.splice(idx, 1)
}
const pythonTemplate = "def main(inputs):\n    # inputs 是上一个模块的处理结果（检测列表、指标、日志、上游模型输出等）\n    # 返回同样结构的结果，交给下一个模块\n    return inputs\n"
const multiRuleFieldOptions = [
  { value: 'memory_avg', label: 'memory_avg 内存窗口均值' },
  { value: 'memory_last', label: 'memory_last 内存最新值' },
  { value: 'memory_max', label: 'memory_max 内存最大值' },
  { value: 'memory_exceed_sec', label: 'memory_exceed_sec 内存持续超标秒数' },
  { value: 'temperature_last', label: 'temperature_last 温度最新值' },
  { value: 'temperature_avg', label: 'temperature_avg 温度窗口均值' },
  { value: 'temperature_max', label: 'temperature_max 温度最大值' },
  { value: 'cpu_avg', label: 'cpu_avg CPU 窗口均值' },
  { value: 'disk_avg', label: 'disk_avg 磁盘窗口均值' },
  { value: 'agg_avg', label: 'agg_avg 首个分组均值' },
  { value: 'agg_change_rate', label: 'agg_change_rate 变化率(%)' },
  { value: 'severity', label: 'severity 模型严重级别' },
  { value: 'need_alert', label: 'need_alert 模型是否告警' },
  { value: 'confidence', label: 'confidence 模型置信度' },
  { value: 'is_anomaly', label: 'is_anomaly 是否异常' },
  { value: 'anomaly_score', label: 'anomaly_score 异常分' },
]
function addMultiRule() {
  if (!Array.isArray(local.rules)) local.rules = []
  const id = 'r' + Date.now().toString(36)
  local.rules.push({ id, name: '规则 ' + (local.rules.length + 1), priority: 1, logic: 'AND', conditions: [{ field: 'memory_avg', operator: '>=', value: 85 }] })
}
function accessStatusText(s: string) {
  const map: Record<string, string> = { running: '运行中', stopped: '已停止', not_deployed: '未部署', connected: '已连通', failed: '失败', not_connected: '未接入', untested: '未测试' }
  return map[s] || s || '未知'
}
function onPickModel() {
  const m = modelLibrary.value.find((x: any) => x.id === local.model_id)
  local.model_name = m ? m.name : ''
}
function onPickAlgorithm() {
  const a = algorithms.value.find((x: any) => x.id === local.algorithm_id)
  local.algorithm_name = a ? a.name : ''
  const m = a ? modelLibrary.value.find((x: any) => x.id === a.model_id) : null
  local.model_name = m ? m.name : ''
}
const selectedAccessModel = computed(() => {
  if (props.type !== 'vllm_judge' && props.type !== 'prompt_call') return null
  if (local.target_kind === 'algorithm') {
    const a = algorithms.value.find((x: any) => x.id === local.algorithm_id)
    return a ? modelLibrary.value.find((x: any) => x.id === a.model_id) || null : null
  }
  return modelLibrary.value.find((x: any) => x.id === local.model_id) || null
})
const emit = defineEmits<{ 'update:modelValue': [Record<string, any>]; apply: []; commit: [] }>()

const local = reactive<Record<string, any>>({})

const extraFieldsDraft = ref('')
const labelsDraft = ref('')
const hostsDraft = ref('')
const servicesDraft = ref('')
const logKeywordsDraft = ref('')

function joinListText(v: any): string {
  return Array.isArray(v) ? v.join(',') : (v ? String(v) : '')
}
function syncTextDraftsFromLocal() {
  extraFieldsDraft.value = joinListText(local.extra_fields)
  labelsDraft.value = joinListText(local.labels)
  hostsDraft.value = joinListText(local.hosts)
  servicesDraft.value = joinListText(local.services)
  logKeywordsDraft.value = joinListText(local.log_keywords)
}
function commitExtraFieldsDraft() {
  local.extra_fields = splitList(extraFieldsDraft.value)
}
function commitLabelsDraft() {
  local.labels = splitList(labelsDraft.value)
}
function commitHostsDraft() {
  local.hosts = splitList(hostsDraft.value)
}
function commitServicesDraft() {
  local.services = splitList(servicesDraft.value)
}
function commitLogKeywordsDraft() {
  local.log_keywords = splitList(logKeywordsDraft.value)
}
function commitTextDrafts() {
  if (props.type === 'data_push' && !isServerOutput.value) commitExtraFieldsDraft()
  if (props.type === 'label_detect' && !isServerFlow.value && local.paradigm !== 'vlm_detect') commitLabelsDraft()
  if (props.type === 'monitor_scope') {
    commitHostsDraft()
    commitServicesDraft()
  }
  if (props.type === 'input_source' && inputKind.value === 'log_collect') commitLogKeywordsDraft()
}
function sanitizeRuleKey(s: string): string {
  return [...s].map((ch) => (ch.codePointAt(0)! > 127 || /[A-Za-z0-9_]/.test(ch) ? ch : '_')).join('')
}

const advancedOpen = ref(false)
watch(() => props.type, () => { advancedOpen.value = false })
function csvOf(arr: any): string {
  return Array.isArray(arr) ? arr.join(', ') : ''
}
function parseCsv(val: string): string[] {
  return val.split(/[,，]/).map(s => s.trim()).filter(Boolean)
}
const prometheusCollectOptions = [
  { key: 'up', label: '存活 up' },
  { key: 'node_cpu_seconds_total', label: 'CPU' },
  { key: 'node_memory_MemAvailable_bytes', label: '内存可用' },
  { key: 'node_filesystem_avail_bytes', label: '磁盘可用' },
  { key: 'node_load1', label: '负载 load1' },
  { key: 'node_network_receive_errs_total', label: '网络错误' },
  { key: 'node_network_receive_drop_total', label: '网络丢包' },
  { key: 'probe_success', label: 'Blackbox 探测成功' },
  { key: 'probe_duration_seconds', label: 'Blackbox 探测耗时' },
  { key: 'http_request_duration_seconds', label: '应用请求耗时（若暴露）' },
  { key: 'process_cpu_seconds_total', label: '进程 CPU（若已采集）' },
]
const selectedCollectItems = computed(() => Array.isArray(local.collect_items) ? local.collect_items.map((x: any) => String(x)) : [])
function toggleCollectItem(key: string, on: boolean) {
  const cur = new Set(selectedCollectItems.value)
  if (on) cur.add(key); else cur.delete(key)
  local.collect_items = [...cur]
}
const pushTargets = ref<any[]>([])
const pushTargetQuery = ref('')
const pushTargetOpen = ref(false)
const pushTargetSearching = ref(false)
const pushTargetError = ref('')

const filteredPushTargets = computed(() => {
  const q = pushTargetQuery.value.trim().toLowerCase()
  const enabled = pushTargets.value.filter(t => t.enabled)
  if (!q) return enabled
  return enabled.filter(t =>
    String(t.name || '').toLowerCase().includes(q) ||
    String(t.address || '').toLowerCase().includes(q)
  )
})
const selectedPushTargetLabel = computed(() => {
  const id = String(local.push_target_id || '')
  if (!id) return '未选择'
  const t = pushTargets.value.find(x => x.id === id)
  if (!t) return '已选择的推送地址不存在或已删除'
  if (!t.enabled) return t.name + '（已停用）'
  return t.name + ' · ' + t.address
})
const pushTargetInputValue = computed(() => {
  if (pushTargetSearching.value) return pushTargetQuery.value
  const id = String(local.push_target_id || '')
  if (!id) return ''
  const label = selectedPushTargetLabel.value
  return label === '未选择' ? '' : label
})
function onPushTargetFocus() {
  pushTargetOpen.value = true
  pushTargetSearching.value = true
  pushTargetQuery.value = ''
}
function onPushTargetInput(ev: Event) {
  pushTargetSearching.value = true
  pushTargetOpen.value = true
  pushTargetQuery.value = (ev.target as HTMLInputElement).value
}
function onPushTargetBlur() {
  window.setTimeout(() => {
    pushTargetOpen.value = false
    pushTargetSearching.value = false
    pushTargetQuery.value = ''
  }, 120)
}
function choosePushTarget(id: string) {
  local.push_target_id = id
  local.endpoint = ''
  pushTargetOpen.value = false
  pushTargetSearching.value = false
  pushTargetQuery.value = ''
  emit('update:modelValue', buildValue())
  emit('commit')
}
async function loadPushTargets() {
  if (props.type !== 'data_push') return
  pushTargetError.value = ''
  try {
    pushTargets.value = (await api.listPushTargets()) || []
  } catch (e: any) {
    pushTargetError.value = e.message || String(e)
  }
}

const drawMode = ref<'box' | 'polygon'>('box')
const roiError = ref('')
const roiStage = ref<HTMLElement | null>(null)
const roiCanvas = ref<HTMLCanvasElement | null>(null)
const roiFileInput = ref<HTMLInputElement | null>(null)
const roiFileName = ref('')
const roiUploading = ref(false)
const annotatorOpen = ref(false)
const roiImageUrl = computed(() => {
  if (local.image_url) return String(local.image_url)
  if (local.image_id) return '/api/v1/roi-images/' + local.image_id
  return ''
})
const roiFileLabel = computed(() => {
  if (roiUploading.value) return '正在上传…'
  if (roiFileName.value) return '已上传：' + roiFileName.value
  if (roiImageUrl.value) {
    const id = String(local.image_id || '')
    return id ? '已上传测试图片（' + id.slice(0, 8) + '）' : '已上传测试图片'
  }
  return '尚未选择图片'
})
const dragStart = ref<{ x: number; y: number } | null>(null)
const dragNow = ref<{ x: number; y: number } | null>(null)
const polyDraft = ref<{ x: number; y: number }[]>([])
const previewBox = computed(() => {
  const box = local.box
  if (!box || !(Number(box.width) > 0) || !(Number(box.height) > 0)) return null
  return { x: Number(box.x) || 0, y: Number(box.y) || 0, width: Number(box.width), height: Number(box.height) }
})
const previewPolygon = computed(() => Array.isArray(local.polygon) ? local.polygon : [])
const previewPolygonPoints = computed(() => previewPolygon.value.map((pt: any) => Number(pt.x) + ',' + Number(pt.y)).join(' '))
let roiResizeObserver: ResizeObserver | null = null

function fmt(n: any) {
  const v = Number(n)
  return Number.isFinite(v) ? v.toFixed(3) : '-'
}
function commitRoi() {
  emit('update:modelValue', buildValue())
  emit('commit')
}
function pickRoiFile() {
  roiFileInput.value?.click()
}
async function openAnnotator() {
  annotatorOpen.value = true
  await nextTick()
  bindRoiResize()
  redrawRoi()
}
function closeAnnotator() {
  if (drawMode.value === 'polygon' && polyDraft.value.length >= 3) finishPolygon()
  annotatorOpen.value = false
  dragStart.value = null
  dragNow.value = null
  unbindRoiResize()
}
function setDrawMode(mode: 'box' | 'polygon') {
  if (drawMode.value === 'polygon' && mode !== 'polygon' && polyDraft.value.length >= 3) finishPolygon()
  drawMode.value = mode
  roiError.value = ''
  redrawRoi()
}
async function onRoiFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files && input.files[0]
  if (!file) return
  roiError.value = ''
  roiUploading.value = true
  const chosenName = file.name
  try {
    const body = new FormData()
    body.append('file', file)
    const res = await fetch('/api/v1/roi-images', { method: 'POST', body })
    const text = await res.text()
    if (!res.ok) throw new Error(errorMessageFromBody(text, '上传失败'))
    const data = JSON.parse(text)
    local.image_id = data.id
    local.image_url = data.url || ('/api/v1/roi-images/' + data.id)
    roiFileName.value = chosenName
    commitRoi()
    await openAnnotator()
  } catch (e: any) {
    roiError.value = e.message || String(e)
  } finally {
    roiUploading.value = false
    input.value = ''
  }
}
function canvasPoint(ev: MouseEvent) {
  const canvas = roiCanvas.value
  if (!canvas) return { x: 0, y: 0 }
  const rect = canvas.getBoundingClientRect()
  const x = (ev.clientX - rect.left) / Math.max(rect.width, 1)
  const y = (ev.clientY - rect.top) / Math.max(rect.height, 1)
  return { x: Math.min(1, Math.max(0, x)), y: Math.min(1, Math.max(0, y)) }
}
function syncCanvasSize() {
  const canvas = roiCanvas.value
  const stage = roiStage.value
  if (!canvas || !stage) return
  const img = stage.querySelector('img') as HTMLImageElement | null
  const w = Math.max(1, Math.round(img?.clientWidth || stage.clientWidth))
  const h = Math.max(1, Math.round(img?.clientHeight || stage.clientHeight))
  if (canvas.width !== w) canvas.width = w
  if (canvas.height !== h) canvas.height = h
  canvas.style.width = w + 'px'
  canvas.style.height = h + 'px'
}
function redrawRoi() {
  const canvas = roiCanvas.value
  if (!canvas) return
  syncCanvasSize()
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  ctx.clearRect(0, 0, canvas.width, canvas.height)
  const box = dragStart.value && dragNow.value && drawMode.value === 'box'
    ? normBox(dragStart.value, dragNow.value)
    : local.box
  if (box && Number(box.width) > 0 && Number(box.height) > 0) {
    ctx.strokeStyle = '#2563eb'
    ctx.lineWidth = 3
    ctx.fillStyle = 'rgba(37, 99, 235, 0.18)'
    ctx.fillRect(box.x * canvas.width, box.y * canvas.height, box.width * canvas.width, box.height * canvas.height)
    ctx.strokeRect(box.x * canvas.width, box.y * canvas.height, box.width * canvas.width, box.height * canvas.height)
  }
  const pts = polyDraft.value.length ? polyDraft.value : (Array.isArray(local.polygon) ? local.polygon : [])
  if (pts.length) {
    ctx.strokeStyle = '#dc2626'
    ctx.fillStyle = 'rgba(220, 38, 38, 0.16)'
    ctx.lineWidth = 3
    ctx.beginPath()
    pts.forEach((pt: any, i: number) => {
      const x = Number(pt.x) * canvas.width
      const y = Number(pt.y) * canvas.height
      if (i === 0) ctx.moveTo(x, y)
      else ctx.lineTo(x, y)
    })
    if (!polyDraft.value.length && pts.length > 2) ctx.closePath()
    ctx.stroke()
    if (!polyDraft.value.length && pts.length > 2) ctx.fill()
    for (const pt of pts) {
      ctx.beginPath()
      ctx.fillStyle = '#dc2626'
      ctx.arc(Number(pt.x) * canvas.width, Number(pt.y) * canvas.height, 5, 0, Math.PI * 2)
      ctx.fill()
    }
  }
}
function normBox(a: { x: number; y: number }, b: { x: number; y: number }) {
  const x = Math.min(a.x, b.x)
  const y = Math.min(a.y, b.y)
  return { x, y, width: Math.abs(a.x - b.x), height: Math.abs(a.y - b.y) }
}
function onRoiDown(ev: PointerEvent) {
  if (!roiImageUrl.value) return
  if (ev.button !== 0) return
  const canvas = roiCanvas.value
  if (canvas && ev.pointerId !== undefined) {
    try { canvas.setPointerCapture(ev.pointerId) } catch { /* ignore */ }
  }
  const pt = canvasPoint(ev)
  if (drawMode.value === 'polygon') {
    if (ev.detail > 1) return
    polyDraft.value = [...polyDraft.value, pt]
    redrawRoi()
    return
  }
  ev.preventDefault()
  dragStart.value = pt
  dragNow.value = pt
}
function onRoiMove(ev: PointerEvent) {
  if (drawMode.value !== 'box' || !dragStart.value) return
  dragNow.value = canvasPoint(ev)
  redrawRoi()
}
function onRoiUp(ev: PointerEvent) {
  if (drawMode.value !== 'box' || !dragStart.value) return
  const end = canvasPoint(ev)
  const box = normBox(dragStart.value, end)
  dragStart.value = null
  dragNow.value = null
  if (box.width < 0.01 || box.height < 0.01) { redrawRoi(); return }
  local.box = box
  local.polygon = []
  commitRoi()
  redrawRoi()
}
function finishPolygon() {
  if (drawMode.value !== 'polygon') return
  if (polyDraft.value.length < 3) {
    if (polyDraft.value.length) roiError.value = '多边形至少需要 3 个点'
    return
  }
  local.polygon = polyDraft.value.map(p => ({ x: p.x, y: p.y }))
  local.box = null
  polyDraft.value = []
  roiError.value = ''
  commitRoi()
  redrawRoi()
}
function clearRoiShape() {
  local.box = null
  local.polygon = []
  polyDraft.value = []
  dragStart.value = null
  dragNow.value = null
  roiError.value = ''
  commitRoi()
  redrawRoi()
}
function onRoiImageLoad() {
  nextTick(() => redrawRoi())
}
function bindRoiResize() {
  unbindRoiResize()
  const stage = roiStage.value
  if (!stage || typeof ResizeObserver === 'undefined') return
  roiResizeObserver = new ResizeObserver(() => redrawRoi())
  roiResizeObserver.observe(stage)
  const img = stage.querySelector('img')
  if (img) roiResizeObserver.observe(img)
}
function unbindRoiResize() {
  if (roiResizeObserver) {
    roiResizeObserver.disconnect()
    roiResizeObserver = null
  }
}
function onAnnotatorKey(ev: KeyboardEvent) {
  if (!annotatorOpen.value) return
  if (ev.key === 'Escape') closeAnnotator()
}
watch(() => [local.image_url, local.image_id, local.box, local.polygon, props.type, annotatorOpen.value], () => { nextTick(() => redrawRoi()) }, { deep: true })
watch(() => props.type, (t) => { if (t !== 'roi') closeAnnotator() })
onMounted(() => window.addEventListener('keydown', onAnnotatorKey))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onAnnotatorKey)
  unbindRoiResize()
})

type ThresholdRow = { label: string; threshold: number; consecutive_frames: number; enabled: boolean }
const thresholdRows = ref<ThresholdRow[]>([])
watch(() => Array.isArray(local.labels) ? (local.labels as string[]).join('\u0001') : '', () => {
  if (props.type !== 'label_detect' || isServerFlow.value) return
  const labels: string[] = Array.isArray(local.labels) ? local.labels : []
  const byLabel = new Map(thresholdRows.value.map(r => [r.label, r]))
  const rows: ThresholdRow[] = []
  const seen = new Set<string>()
  for (const label of labels) {
    if (!label || seen.has(label)) continue
    seen.add(label)
    rows.push(byLabel.get(label) || { label, enabled: false, threshold: 0.5, consecutive_frames: 2 })
  }
  for (const row of thresholdRows.value) {
    if (row.enabled && row.label && !seen.has(row.label)) {
      seen.add(row.label)
      rows.push(row)
    }
  }
  thresholdRows.value = rows
})
const algorithms = ref<any[]>([])

const enabledAlgorithms = computed(() => algorithms.value.filter(a => a.enabled !== false))

onMounted(async () => {
  try { algorithms.value = await api.listAlgorithms() } catch { algorithms.value = [] }
})

function syncFromProps() {
  Object.keys(local).forEach(k => delete local[k])
  Object.assign(local, JSON.parse(JSON.stringify(props.modelValue || {})))
  if (props.type === 'input_source') {
    if (local.collect_items === undefined || local.collect_items === null) {
      if (Array.isArray(local.items) && local.items.length) local.collect_items = [...local.items]
      else if (typeof local.items === 'string' && local.items.trim()) local.collect_items = local.items.split(/[,，]/).map((s: string) => s.trim()).filter(Boolean)
      else local.collect_items = []
    }
  } else {
    delete local.collect_items
  }
  syncTextDraftsFromLocal()

  if (props.type === 'data_push') {
    if (local.cooldown_sec === undefined || local.cooldown_sec === null || local.cooldown_sec === '') {
      local.cooldown_sec = 30
    }
  }
  if (props.type === 'input_source' && isServerFlow.value) {
    if (local.fault_window_sec === undefined || local.fault_window_sec === null || local.fault_window_sec === '') {
      local.fault_window_sec = 60
    }
    if (local.fault_use_dependencies === undefined) local.fault_use_dependencies = false
  }
  if (props.type === 'label_detect' && isServerFlow.value) {
    syncMetricRows()
  } else if (props.type === 'label_detect') {
    const pl = local.per_label && typeof local.per_label === 'object' ? local.per_label : {}
    const labels: string[] = Array.isArray(local.labels) ? local.labels : []
    const rows: ThresholdRow[] = []
    const seen = new Set<string>()
    for (const label of labels) {
      if (!label || seen.has(label)) continue
      seen.add(label)
      const cfg = pl[label]
      rows.push({
        label,
        enabled: !!cfg,
        threshold: cfg ? Number(cfg.threshold ?? 0.5) : 0.5,
        consecutive_frames: cfg ? Number(cfg.consecutive_frames ?? 2) : 2,
      })
    }
    for (const label of Object.keys(pl)) {
      if (seen.has(label)) continue
      seen.add(label)
      rows.push({
        label,
        enabled: true,
        threshold: Number(pl[label]?.threshold ?? 0.5),
        consecutive_frames: Number(pl[label]?.consecutive_frames ?? 2),
      })
    }
    thresholdRows.value = rows
  }
}

watch(() => [props.type, props.modelValue], syncFromProps, { immediate: true, deep: true })
watch(() => props.type, loadPushTargets, { immediate: true })
onMounted(loadPushTargets)

function onAlgorithmChange(id: string) {
  local.algorithm_id = id
  if (!id) return
  const a = algorithms.value.find(x => x.id === id)
  if (!a) return
  local.model_id = a.model_id || local.model_id || ''
  const labels: string[] = Array.isArray(a.labels) && a.labels.length ? a.labels : ['人']
  local.labels = [...labels]
  labelsDraft.value = labels.join(',')
  // 切换算法只带出标签，不把算法默认阈值写进节点；阈值由用户在本节点勾选启用。
  const previous = new Map(thresholdRows.value.filter(r => r.enabled).map(r => [r.label, r]))
  thresholdRows.value = labels.map(label => {
    const kept = previous.get(label)
    return kept ? { ...kept } : { label, enabled: false, threshold: 0.5, consecutive_frames: 2 }
  })
}

function buildValue(): Record<string, any> {
  commitTextDrafts()
  if (props.type === 'label_detect' && isServerFlow.value) {
    const per_label: Record<string, any> = {}
    const labels: string[] = []
    for (const row of metricRows.value) {
      if (!row.enabled || !row.key) continue
      labels.push(row.key)
      const threshold = Number(row.threshold)
      const consecutive = Number(row.consecutive_frames)
      per_label[row.key] = {
        threshold: Number.isFinite(threshold) ? threshold : 0,
        consecutive_frames: Number.isFinite(consecutive) && consecutive >= 1 ? Math.round(consecutive) : 1,
        direction: row.direction === 'below' ? 'below' : 'above',
      }
    }
    const out: Record<string, any> = { ...(metricBase.value || {}), ...JSON.parse(JSON.stringify(local)), detect_kind: 'server_metric', labels, per_label }
    delete out.algorithm_id
    delete out.model_id
    delete out.collect_items
    return out
  }
  if (props.type === 'label_detect') {
    const per_label: Record<string, any> = {}
    for (const row of thresholdRows.value) {
      if (!row.label || !row.enabled) continue
      per_label[row.label] = { threshold: row.threshold, consecutive_frames: row.consecutive_frames }
    }
    const labels: string[] = Array.isArray(local.labels) ? local.labels.map((x: any) => String(x)).filter(Boolean) : []
    for (const k of Object.keys(per_label)) {
      if (!labels.includes(k)) labels.push(k)
    }
    const out: Record<string, any> = JSON.parse(JSON.stringify(local))
    out.algorithm_id = local.algorithm_id || ''
    out.model_id = local.model_id || ''
    out.labels = labels
    out.per_label = per_label
    out.tile_infer = !!local.tile_infer
    delete out.collect_items
    return out
  }
  const out: Record<string, any> = JSON.parse(JSON.stringify(local))
  if (props.type === 'input_source') {
    if (Array.isArray(local.collect_items)) {
      out.items = [...local.collect_items]
      delete out.collect_items
    }
  } else {
    delete out.collect_items
  }
  return out
}


// ---- 服务器流程：指标检测 ----
type MetricDirection = 'below' | 'above'
type MetricRow = { key: string; enabled: boolean; direction: MetricDirection; threshold: number; consecutive_frames: number }
const metricRows = ref<MetricRow[]>([])
const metricBase = ref<Record<string, any>>({})
const metricCustomKey = ref('')
const metricError = ref('')
const metricDefaults: Record<string, { direction: MetricDirection; threshold: number }> = {
  up: { direction: 'below', threshold: 1 },
  node_cpu_seconds_total: { direction: 'above', threshold: 0.9 },
  node_memory_MemAvailable_bytes: { direction: 'below', threshold: 1073741824 },
  node_filesystem_avail_bytes: { direction: 'below', threshold: 10737418240 },
  node_load1: { direction: 'above', threshold: 8 },
  node_network_receive_errs_total: { direction: 'above', threshold: 0 },
  node_network_receive_drop_total: { direction: 'above', threshold: 0 },
  probe_success: { direction: 'below', threshold: 1 },
  probe_duration_seconds: { direction: 'above', threshold: 5 },
  http_request_duration_seconds: { direction: 'above', threshold: 5 },
  process_cpu_seconds_total: { direction: 'above', threshold: 0 },
}
function metricLabel(key: string) {
  return prometheusCollectOptions.find(o => o.key === key)?.label || key
}
function metricDirectionHint(row: MetricRow) {
  if (row.key === 'up' || row.key === 'probe_success') return row.direction === 'below' ? '值为 0 表示不可用；低于阈值（通常为 1）时判为异常。' : '注意：存活类指标通常应选择「低于阈值算异常」。'
  if (row.key === 'node_memory_MemAvailable_bytes' || row.key === 'node_filesystem_avail_bytes') return row.direction === 'below' ? '可用量低于阈值时判为异常，阈值单位与指标一致（字节）。' : '注意：可用量类指标通常应选择「低于阈值算异常」。'
  return row.direction === 'above' ? '指标值高于阈值时判为异常。' : '指标值低于阈值时判为异常。'
}
function syncMetricRows() {
  metricBase.value = JSON.parse(JSON.stringify(local))
  const pl: Record<string, any> = local.per_label && typeof local.per_label === 'object' ? local.per_label : {}
  const keys: string[] = []
  for (const o of prometheusCollectOptions) keys.push(o.key)
  for (const k of Object.keys(pl)) if (!keys.includes(k)) keys.push(k)
  if (Array.isArray(local.labels)) for (const l of local.labels) { const k = String(l); if (k && !keys.includes(k)) keys.push(k) }
  metricRows.value = keys.map(key => {
    const cfg = pl[key]
    const d = metricDefaults[key] || { direction: 'above' as MetricDirection, threshold: 0 }
    if (cfg && typeof cfg === 'object') {
      const dir = cfg.direction === 'below' || cfg.direction === 'lt' || cfg.direction === 'min' ? 'below' : 'above'
      return { key, enabled: true, direction: dir, threshold: Number(cfg.threshold ?? d.threshold), consecutive_frames: Number(cfg.consecutive_frames ?? 1) || 1 }
    }
    return { key, enabled: false, direction: d.direction, threshold: d.threshold, consecutive_frames: 1 }
  })
}
function addMetricRow() {
  const key = metricCustomKey.value.trim()
  metricError.value = ''
  if (!key) { metricError.value = '请填写 Prometheus 指标名'; return }
  if (!/^[a-zA-Z_:][a-zA-Z0-9_:]*$/.test(key)) { metricError.value = '指标名只能包含字母、数字、下划线和冒号'; return }
  const existing = metricRows.value.find(r => r.key === key)
  if (existing) existing.enabled = true
  else metricRows.value.push({ key, enabled: true, direction: (metricDefaults[key] || { direction: 'above' }).direction as MetricDirection, threshold: (metricDefaults[key] || { threshold: 0 }).threshold, consecutive_frames: 1 })
  metricCustomKey.value = ''
}

// ---- 监控范围：已登记服务器 ----
const scopeDevices = ref<any[]>([])
const scopeDevicesLoaded = ref(false)
const scopeDevicesError = ref('')
function deviceMeta(d: any, key: string) {
  const meta = d && d.meta && typeof d.meta === 'object' ? d.meta : {}
  const v = meta[key]
  return v === undefined || v === null ? '' : String(v).trim()
}
const serverDevices = computed(() => scopeDevices.value.filter(d => String(d.type || '') === 'server'))
const serverHostOptions = computed(() => serverDevices.value.map(d => {
  const instance = deviceMeta(d, 'prometheus_instance')
  return { id: d.id, name: String(d.name || d.id), instance, value: instance || String(d.name || d.id), enabled: d.enabled !== false }
}))
const serverServiceOptions = computed(() => {
  const out: string[] = []
  for (const d of serverDevices.value) { const job = deviceMeta(d, 'prometheus_job'); if (job && !out.includes(job)) out.push(job) }
  return out
})
const scopeHosts = computed(() => Array.isArray(local.hosts) ? local.hosts.map((x: any) => String(x)) : [])
const scopeServices = computed(() => Array.isArray(local.services) ? local.services.map((x: any) => String(x)) : [])
function toggleScopeValue(field: 'hosts' | 'services', value: string, on: boolean) {
  const cur = (Array.isArray(local[field]) ? local[field] : []).map((x: any) => String(x))
  const next = on ? (cur.includes(value) ? cur : [...cur, value]) : cur.filter((x: string) => x !== value)
  local[field] = next
  if (field === 'hosts') hostsDraft.value = next.join(',')
  else servicesDraft.value = next.join(',')
}
async function loadScopeDevices() {
  if (props.type !== 'monitor_scope') return
  scopeDevicesError.value = ''
  try { scopeDevices.value = (await api.listDevices()) || [] } catch (e: any) { scopeDevices.value = []; scopeDevicesError.value = e.message || String(e) }
  scopeDevicesLoaded.value = true
}

// ---- 视频检测：模型覆盖从模型库选择 ----
const modelLibrary = ref<any[]>([])
const modelLoadError = ref('')
const modelOptions = computed(() => modelLibrary.value)
const modelOverride = computed({
  get: () => String(local.model_id || ''),
  set: (v: string) => { local.model_id = v || '' },
})
const modelOverrideMissing = computed(() => {
  const id = String(local.model_id || '')
  return !!id && modelLibrary.value.length > 0 && !modelLibrary.value.some(m => m.id === id)
})
const boundModelLabel = computed(() => {
  const a = algorithms.value.find(x => x.id === local.algorithm_id)
  if (!a || !a.model_id) return ''
  const m = modelLibrary.value.find(x => x.id === a.model_id)
  return m ? '：' + m.name + ' · 版本 ' + (m.version || '-') : ''
})
async function loadModelLibrary() {
  if (props.type !== 'label_detect' && props.type !== 'vllm_judge' && props.type !== 'prompt_call' && props.type !== 'vlm_verify') return
  modelLoadError.value = ''
  try { modelLibrary.value = (await api.listModels()) || [] } catch (e: any) { modelLibrary.value = []; modelLoadError.value = e.message || String(e) }
}
watch(() => props.type, () => { loadScopeDevices(); loadModelLibrary() }, { immediate: true })

// ---- VLM 复判：只列可用于复判的视觉/对话模型（API 接入或 vLLM），不列 YOLO/onnx 检测模型 ----
function isVlmCapableModel(m: any): boolean {
  const fw = String(m?.framework || '').toLowerCase()
  const mode = String(m?.access_mode || '').toLowerCase()
  if (mode === 'api') return true
  return fw.includes('vllm')
}
const vlmModelOptions = computed(() => modelLibrary.value.filter(isVlmCapableModel))
const vlmSelectedMissing = computed(() => {
  const id = String(local.model_id || '')
  return !!id && !vlmModelOptions.value.some((m: any) => m.id === id)
})
function vlmModelLabel(m: any): string {
  const parts = [String(m.name || m.id)]
  const ver = String(m.version || '').trim()
  if (ver && ver !== '-') parts.push('版本 ' + ver)
  parts.push(m.access_mode === 'api' ? 'API 请求' : '本地部署')
  let label = parts.join(' · ')
  if (m.enabled === false) label += '（已停用，不可选）'
  return label
}
const vlmLabelChoices = computed(() => {
  const set = new Set<string>()
  for (const a of algorithms.value) {
    for (const lb of (Array.isArray(a.labels) ? a.labels : [])) if (lb) set.add(String(lb))
  }
  for (const lb of (Array.isArray(local.labels) ? local.labels : [])) if (lb) set.add(String(lb))
  return Array.from(set)
})
function vlmLabelSelected(lb: string): boolean {
  return Array.isArray(local.labels) && local.labels.map((x: any) => String(x)).includes(lb)
}
function toggleVlmLabel(lb: string, on: boolean) {
  const cur = (Array.isArray(local.labels) ? local.labels : []).map((x: any) => String(x))
  local.labels = on ? (cur.includes(lb) ? cur : [...cur, lb]) : cur.filter((x: string) => x !== lb)
}


const annotatedOutputHint = computed(() => {
  const stream = String(local.output_stream || '').trim()
  if (!stream) return '未填写。填写流名称后，由运行时模板 ANNOTATED_STREAM_URL_TEMPLATE 中的 {stream_id} 替换；填写完整地址则直接使用该地址。'
  if (stream.includes('://')) return stream
  return '流名称 ' + stream + '；对外地址由 ANNOTATED_STREAM_URL_TEMPLATE 将 {stream_id} 替换为该名称。播放依赖流媒体服务。'
})

function emitApply() {
  emit('update:modelValue', buildValue())
  emit('apply')
}
defineExpose({ apply: () => emitApply() })

function onRawChange(text: string) {
  try {
    Object.keys(local).forEach(k => delete local[k])
    Object.assign(local, JSON.parse(text))
    syncTextDraftsFromLocal()
  } catch { /* ignore */ }
}
</script>

<style scoped>
.params-form label { display: block; margin: 8px 0; font-size: 13px; }
.push-target-picker { margin: 8px 0; }
.push-target-picker input { width: 100%; min-width: 220px; }
.push-target-options { border: 1px solid #cbd5e1; border-radius: 8px; margin-top: 4px; max-height: 180px; overflow: auto; background: #fff; }
.push-target-option { display: block; width: 100%; text-align: left; border: 0; background: transparent; padding: 6px 8px; cursor: pointer; }
.push-target-option:hover, .push-target-option.active { background: #eff6ff; }
.params-form input[type="checkbox"] { min-width: auto; width: auto; flex: 0 0 auto; margin: 2px 6px 0 0; padding: 0; }
.params-form .collect-item > span, .params-form .metric-head > span { flex: 1 1 auto; min-width: 0; }

.roi-file-hidden { position: absolute; width: 1px; height: 1px; opacity: 0; pointer-events: none; }
.roi-upload { margin: 8px 0; }
.roi-upload-title { font-size: 13px; margin-bottom: 6px; }
.roi-upload-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.roi-upload-btn { flex: 0 0 auto; }
.roi-file-state { font-size: 13px; color: #0f172a; word-break: break-all; }
.roi-file-state.empty { color: #64748b; }
.roi-side-actions { margin: 8px 0; }
.roi-preview { position: relative; display: block; margin-top: 8px; border: 1px solid #cbd5e1; border-radius: 8px; overflow: hidden; cursor: pointer; background: #f8fafc; }
.roi-preview img { display: block; width: 100%; height: auto; background: #fff; }
.roi-preview-shapes { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; }
.roi-preview-shapes rect { fill: rgba(37, 99, 235, 0.18); stroke: #2563eb; stroke-width: 0.008; }
.roi-preview-shapes polygon, .roi-preview-shapes polyline { fill: rgba(220, 38, 38, 0.16); stroke: #dc2626; stroke-width: 0.008; }
.roi-preview-hint { position: absolute; left: 8px; bottom: 8px; background: rgba(15, 23, 42, 0.72); color: #fff; font-size: 12px; padding: 2px 8px; border-radius: 999px; }
.roi-annotator-mask { position: fixed; inset: 0; background: rgba(15, 23, 42, 0.55); z-index: 1200; display: flex; align-items: center; justify-content: center; padding: 18px; }
.roi-annotator { width: min(1280px, 96vw); height: min(920px, 94vh); background: #fff; border-radius: 14px; display: flex; flex-direction: column; overflow: hidden; box-shadow: 0 24px 60px rgba(15, 23, 42, 0.28); }
.roi-annotator-header, .roi-annotator-footer { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 18px; border-bottom: 1px solid #e2e8f0; }
.roi-annotator-footer { border-bottom: 0; border-top: 1px solid #e2e8f0; color: #334155; font-size: 13px; }
.roi-annotator-header h3 { margin: 0; font-size: 18px; }
.roi-annotator-sub { margin: 4px 0 0; color: #64748b; font-size: 13px; }
.roi-annotator-toolbar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 10px 18px 0; }
.roi-toolbar-split { width: 1px; height: 24px; background: #e2e8f0; margin: 0 4px; }
.roi-tool { background: #fff; color: #1e293b; border: 1px solid #cbd5e1; }
.roi-tool.active { background: #1d4ed8; color: #fff; border-color: #1d4ed8; }
.roi-annotator-hint { margin: 8px 18px 0; color: #475569; font-size: 13px; }
.roi-annotator .banner { margin: 8px 18px 0; }
.roi-annotator-body { flex: 1; min-height: 0; margin: 12px 18px; background: #0f172a; border-radius: 10px; display: flex; align-items: center; justify-content: center; overflow: auto; }
.roi-annotator-empty { color: #e2e8f0; text-align: center; }
.roi-stage { position: relative; display: inline-block; max-width: 100%; max-height: 100%; }
.roi-stage img { display: block; max-width: min(1180px, 92vw); max-height: calc(94vh - 220px); width: auto; height: auto; user-select: none; }
.roi-canvas { position: absolute; left: 0; top: 0; cursor: crosshair; touch-action: none; }
.collect-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 6px 10px; margin-top: 8px; }
.collect-item { display: flex; gap: 8px; align-items: flex-start; font-size: 13px; }
.collect-item small { display: block; }

.scope-note { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 8px 10px; margin: 4px 0 10px; font-size: 12.5px; color: #334155; line-height: 1.55; }
.scope-note p { margin: 0 0 4px; }
.scope-note p:last-child { margin-bottom: 0; }
.scope-block { border-top: 1px solid #e2e8f0; padding-top: 8px; margin-top: 8px; }
.scope-options { display: flex; flex-direction: column; gap: 4px; margin-top: 6px; }
.metric-row { border: 1px solid #e2e8f0; border-radius: 8px; padding: 6px 8px; margin-bottom: 8px; }
.metric-row.off { background: #f8fafc; }
.metric-head { display: flex !important; align-items: flex-start; gap: 6px; margin: 0 0 4px !important; font-weight: 600; }
.metric-head small { display: block; font-weight: 400; }
.metric-controls { display: flex; flex-wrap: wrap; gap: 4px 10px; }
.metric-controls label { margin: 2px 0 !important; }
.metric-hint { margin: 4px 0 0; font-size: 12px; }
.metric-add { display: flex; gap: 8px; align-items: center; margin-top: 6px; }

.prompt-card { background: #f3f4f6; border-radius: 10px; padding: 10px 12px; margin-bottom: 12px; }
.prompt-card-title { font-size: 12px; color: #6b7280; margin-bottom: 6px; font-weight: 500; }
.prompt-textarea { width: 100%; border: 1px solid #e5e7eb; border-radius: 8px; background: #fff; padding: 8px 10px; font-size: 13px; line-height: 1.5; color: #111827; resize: vertical; box-sizing: border-box; }
.prompt-hint { font-size: 11px; margin: 6px 0 0; color: #9ca3af; }
.code-textarea { width: 100%; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; line-height: 1.45; border: 1px solid #d1d5db; border-radius: 8px; padding: 8px; box-sizing: border-box; background: #f8fafc; }
.toggle-row { margin: 12px 0; }
.switch-label { display: inline-flex; align-items: center; gap: 8px; cursor: pointer; font-size: 13px; font-weight: 500; color: #111827; flex-direction: row !important; }
.switch-input { display: none; }
.switch-track { width: 34px; height: 20px; border-radius: 999px; background: #cbd5e1; position: relative; transition: background 0.18s; display: inline-block; flex-shrink: 0; }
.switch-track::after { content: ''; position: absolute; top: 2px; left: 2px; width: 16px; height: 16px; border-radius: 50%; background: #fff; box-shadow: 0 1px 2px rgba(0,0,0,0.2); transition: transform 0.18s; }
.switch-input:checked + .switch-track { background: #2563eb; }
.switch-input:checked + .switch-track::after { transform: translateX(14px); }
.adv-section { margin-top: 14px; border-top: 1px solid #eef0f4; padding-top: 10px; }
.adv-toggle { width: 100%; display: flex; align-items: center; justify-content: space-between; background: transparent; border: none; padding: 4px 0; font-size: 13px; font-weight: 600; color: #374151; cursor: pointer; }
.adv-chevron { font-size: 16px; color: #9ca3af; transition: transform 0.18s; display: inline-block; }
.adv-chevron.open { transform: rotate(-90deg); color: #2563eb; }
.adv-body { margin-top: 10px; display: flex; flex-direction: column; gap: 8px; }
.two-col { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }
.threshold-row { display: grid; grid-template-columns: 1fr 68px 56px auto; gap: 6px; align-items: center; margin-bottom: 6px; }
.threshold-edit, .threshold-head { grid-template-columns: 36px 1fr 68px 56px auto; }
.threshold-section { margin: 10px 0; padding: 8px 10px; border: 1px solid #d9e2ef; border-radius: 8px; }
.threshold-title { margin: 0 0 4px; font-weight: 600; }
.threshold-row input { min-width: 0 !important; width: 100%; }
.inline-check { flex-direction: row !important; align-items: center; gap: 6px; }
.btn.sm { padding: 4px 8px; font-size: 12px; }
.rule-row { display: grid; grid-template-columns: minmax(220px, 2.4fr) 64px minmax(80px, 1fr) auto; gap: 6px; align-items: center; margin: 6px 0; }
.threshold-rule-row { display: grid; grid-template-columns: minmax(110px, 1.4fr) 64px 80px 96px auto; gap: 6px; align-items: center; margin: 6px 0; }
.silence-row { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; margin: 6px 0; }
.threshold-rule-row input, .threshold-rule-row select, .silence-row input { min-width: 0; width: 100%; box-sizing: border-box; }
.rule-row select, .rule-row input { min-width: 0; width: 100%; box-sizing: border-box; }
.multi-rule-card { border: 1px solid #e5e7eb; border-radius: 8px; padding: 8px; margin: 8px 0; background: #f8fafc; }
.multi-rule-head { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; margin-bottom: 6px; }
.multi-rule-head input { min-width: 120px; }
</style>

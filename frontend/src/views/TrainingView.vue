<template>
  <div>
    <div class="page-header">
      <div>
        <h2>模型微调训练</h2>
        <p class="muted" style="margin:4px 0 0">基于已有 YOLO 权重做迁移微调，训练完成后一键导出 ONNX 并发布到模型库。</p>
      </div>
      <button class="btn secondary" type="button" :disabled="loading" @click="refreshAll">{{ loading ? '刷新中…' : '刷新' }}</button>
    </div>

    <div class="seg top-tab-bar" role="tablist" aria-label="微调模式">
      <button type="button" :class="{ on: topTab === 'auto' }" @click="topTab = 'auto'">自动化微调流水线（推荐）</button>
      <button type="button" :class="{ on: topTab === 'manual' }" @click="topTab = 'manual'">手动训练任务</button>
    </div>

    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>

    <AutoPipelinePanel v-if="topTab === 'auto'" @open-job="onOpenJobFromPipeline" />
    <div v-show="topTab === 'manual'">

    <div class="status-strip card">
      <div class="row strip-left">
        <span class="tag" :class="overview?.worker_ok ? 'ok' : 'danger'">
          {{ overview?.worker_ok ? '训练服务在线' : '训练服务离线' }}
        </span>
        <span class="tag" :class="acceleratorText === 'MPS' ? 'info' : ''">设备 {{ acceleratorText }}</span>
        <span class="muted">训练中 {{ runningJobCount }} 个 · 排队 {{ queuedJobCount }} 个</span>
        <span v-if="runningCount > 0" class="live-pill"><i class="live-dot"></i>实时刷新中</span>
      </div>
      <span class="muted strip-hint">数据集与权重位于宿主机共享目录，训练由本机训练服务执行</span>
    </div>
    <div v-if="overview && !overview.worker_ok" class="banner error">
      <div>无法连接训练服务：{{ overview.worker_error || '未知原因' }}</div>
      <div class="offline-cmd">在 Mac 项目目录执行 <code>./ml/training-service/start.sh</code> 启动训练服务（默认监听 50052），并确认 admin 配置了 <code>TRAINING_WORKER_URL=http://host.docker.internal:50052</code>。</div>
    </div>
    <div v-if="loadError" class="banner error">{{ loadError }}</div>

    <div class="workbench">
      <div class="card form-card">
        <div class="section-head">
          <h3>新建微调任务</h3>
          <span class="muted queue-note">FIFO 排队依次执行</span>
        </div>

        <label class="field">任务名称
          <input v-model="form.name" placeholder="例如：无人机车辆微调-v2" />
        </label>

        <label class="field">基础权重
          <select v-model="baseSelect" @change="onBaseSelect">
            <optgroup label="预训练通用权重">
              <option v-for="m in baseModels" :key="m.id" :value="m.path || m.name">{{ weightLabel(m) }}</option>
            </optgroup>
            <optgroup v-if="checkpointOptions.length" label="历史微调权重（继续训练）">
              <option v-for="c in checkpointOptions" :key="c.path" :value="c.path">{{ c.label }}</option>
            </optgroup>
            <option value="__custom__">自定义 .pt 路径…</option>
          </select>
        </label>
        <input v-if="baseSelect === '__custom__'" v-model="form.base_model" class="custom-weight-input" placeholder="输入宿主机上的 .pt 权重绝对路径" />

        <div class="field">
          <div class="row ds-label-row">
            <span>训练数据集</span>
            <button type="button" class="btn ghost sm ds-manage-btn" @click="openDsModal">管理 / 导入数据集</button>
          </div>
          <select v-model="datasetSelect" @change="onDatasetSelectChange">
            <option value="" disabled>请选择训练数据集</option>
            <option v-for="ds in datasets" :key="ds.id" :value="ds.data_yaml">{{ ds.name }}</option>
            <option value="__custom__">手动输入服务器 YAML 路径…</option>
          </select>
        </div>
        <input v-if="datasetSelect === '__custom__'" v-model="customDataYaml" class="custom-weight-input" placeholder="输入宿主机上的 data.yaml 绝对路径" @input="form.data_yaml = customDataYaml" />
        <div v-if="selectedDataset" class="dataset-box">
          <div class="origin-desc" :style="{ color: originColor(selectedDataset) }">数据来源：{{ selectedDataset.origin_desc || '本地目录数据集' }}</div>
          <div class="row ds-tags">
            <span class="tag info">训练 {{ selectedDataset.train_count }} 张</span>
            <span class="tag ok">验证 {{ selectedDataset.val_count }} 张</span>
            <span class="tag">{{ selectedDataset.classes?.length || 0 }} 类</span>
            <span class="tag">标注文件 {{ selectedDataset.label_file_count ?? selectedDataset.train_count }}</span>
            <button type="button" class="btn ghost sm ds-preview-btn" @click="openSamplePreview">查看样本图与标注框</button>
          </div>
          <div class="muted ds-path">{{ selectedDataset.data_yaml }}</div>
          <div v-if="selectedDataset.extra_note" class="muted ds-note">{{ selectedDataset.extra_note }}</div>
        </div>

        <div class="params-box">
          <div class="params-title">训练参数</div>
          <div class="tpl-block">
            <div class="tpl-label">参数模板</div>
            <div class="row tpl-btns">
              <button type="button" class="btn ghost sm tpl-btn" :class="{ 'tpl-active': activeTemplate === 'm4' }" @click="applyTemplate('m4')">无人机小目标（M4 推荐）</button>
              <button type="button" class="btn ghost sm tpl-btn" :class="{ 'tpl-active': activeTemplate === 'general' }" @click="applyTemplate('general')">常规通用微调</button>
              <button type="button" class="btn ghost sm tpl-btn" :class="{ 'tpl-active': activeTemplate === 'freeze' }" @click="applyTemplate('freeze')">小样本冻结主干</button>
            </div>
          </div>
          <div class="params-grid">
            <label class="field">训练轮数
              <input v-model.number="form.epochs" type="number" min="1" max="300" step="1" />
            </label>
            <label class="field">输入尺寸 (px)
              <input v-model.number="form.imgsz" type="number" min="32" step="32" />
            </label>
            <label class="field">批大小 batch
              <input v-model.number="form.batch" type="number" min="1" max="256" step="1" />
            </label>
            <label class="field">早停耐心轮数
              <input v-model.number="form.patience" type="number" min="0" step="1" />
            </label>
            <label class="field full-span">加速设备
              <select v-model="form.device" @change="deviceTouched = true">
                <option value="mps" :disabled="!canUseMps">MPS（Mac 显卡加速，推荐）</option>
                <option value="cpu">CPU（Docker 容器内纯 CPU，较慢）</option>
              </select>
              <span class="muted device-hint">{{ form.device === 'mps' ? '训练进程经宿主机 MPS 桥在 Mac 显卡上跑（管理服务仍在 Docker），约 1~2 分钟/轮。' : '纯容器内 CPU 训练，大图集约 20 分钟/轮，仅适合小样本或服务器环境。' }}</span>
            </label>
          </div>
          <details class="adv-params">
            <summary>高级超参数（学习率 / 优化器 / 数据增强 / 冻结层）</summary>
            <div class="params-grid adv-grid">
              <label class="field">初始学习率 lr0
                <input v-model="adv.lr0" placeholder="留空自动（推荐）" />
              </label>
              <label class="field">预热轮数 warmup_epochs
                <input v-model="adv.warmup_epochs" placeholder="例如 1 或 3" />
              </label>
              <label class="field">优化器 optimizer
                <input v-model="adv.optimizer" placeholder="auto / SGD / AdamW" />
              </label>
              <label class="field">最终学习率因子 lrf
                <input v-model="adv.lrf" placeholder="0.01" />
              </label>
              <label class="field">冻结层数 freeze
                <input v-model="adv.freeze" placeholder="0 不冻结，或 0,1,2" />
              </label>
              <label class="field">马赛克增强 mosaic
                <input v-model="adv.mosaic" placeholder="0~1，留空用默认" />
              </label>
              <label class="field">尺度缩放 scale
                <input v-model="adv.scale" placeholder="0~1" />
              </label>
              <label class="field full-span">混合增强 mixup
                <input v-model="adv.mixup" placeholder="0~1" />
              </label>
            </div>
          </details>
          <details class="adv-params">
            <summary>自定义扩展参数（JSON，传给 Ultralytics train）</summary>
            <textarea v-model="extraJsonText" class="extra-json-input" rows="3" spellcheck="false" placeholder='{"close_mosaic": 4, "erasing": 0}'></textarea>
          </details>
          <div v-if="overridesPreview" class="muted overrides-preview">overrides 预览：{{ overridesPreview }}</div>
        </div>

        <div class="mapping-section">
          <div class="row mapping-head">
            <span class="mapping-title">类别中文标签映射</span>
            <div class="row">
              <button type="button" class="btn ghost sm" @click="fillDatasetClasses">按数据集填充</button>
              <button type="button" class="btn ghost sm" @click="fillDefaultMapping">默认 6 类</button>
            </div>
          </div>
          <div class="mapping-table">
            <div class="mapping-row mapping-cols muted"><span>模型类别</span><span></span><span>平台标签</span><span></span></div>
            <div v-for="(row, i) in mappingRows" :key="i" class="mapping-row">
              <input v-model="row.en" class="mono-in" placeholder="如 car" />
              <span class="arrow">→</span>
              <input v-model="row.zh" placeholder="如 小汽车" />
              <button type="button" class="btn ghost sm del-btn" title="删除该类别" @click="mappingRows.splice(i, 1)">×</button>
            </div>
          </div>
          <button type="button" class="btn ghost sm add-row" @click="mappingRows.push({ en: '', zh: '' })">+ 添加类别</button>
        </div>

        <div class="submit-block">
          <button class="btn submit-btn" type="button" :disabled="creating || !form.data_yaml || !form.base_model" @click="submitJob">
            {{ creating ? '正在创建任务…' : '开始微调' }}
          </button>
          <p v-if="formError" class="form-error">{{ formError }}</p>
        </div>
      </div>

      <div class="card monitor-card">
        <template v-if="detail || selectedJobSummary">
          <div class="section-head monitor-head">
            <div class="row title-wrap">
              <h3>训练监控</h3>
              <span class="job-title-text">{{ activeJob?.name || selectedId }}</span>
              <span class="tag" :class="statusTagClass(activeStatus)">{{ statusLabel(activeStatus) }}</span>
            </div>
            <div class="row">
              <button v-if="activeStatus === 'running' || activeStatus === 'queued'" class="btn danger sm-btn" type="button" @click="stopJob(activeJob!)">{{ activeStatus === 'queued' ? '取消排队' : '停止任务' }}</button>
              <button v-if="detail && (detail.status === 'succeeded' || detail.best_pt)" class="btn sm-btn" type="button" @click="openPublish(detail)">
                {{ detail.published_model_id ? '再次发布' : '发布到模型库' }}
              </button>
            </div>
          </div>

          <div v-if="detailError" class="banner error">{{ detailError }}</div>
          <div v-if="detail?.error" class="banner error">失败原因：{{ detail.error }}</div>
          <div v-if="detail?.published_model_id" class="banner ok">
            已发布到模型库：模型 ID <code>{{ detail.published_model_id }}</code>
            <RouterLink class="btn ghost sm inline-link" to="/models">前往模型管理 →</RouterLink>
          </div>

          <div class="progress-block">
            <div class="row progress-top">
              <span class="field-title" style="margin:0">训练进度</span>
              <span class="progress-nums">
                <template v-if="activeStatus === 'queued'">{{ queueWaitText }}</template>
                <template v-else>
                  {{ activeJob?.progress ? `${Math.min(activeJob.progress.epoch, activeJob.progress.total_epochs)} / ${activeJob.progress.total_epochs} 轮` : `共 ${activeJob?.params?.epochs || '-'} 轮` }}
                  <template v-if="activeJob?.progress">（{{ formatPercent(activeJob.progress.percent) }}）</template>
                </template>
              </span>
            </div>
            <div class="progress-track">
              <div class="progress-bar" :style="{ width: progressPct + '%' }"></div>
            </div>
            <div class="row progress-foot muted">
              <span>已用 {{ formatDuration(activeJob?.progress?.elapsed_sec) }} · 预计剩余 {{ etaText }}</span>
              <span>发布后会自动生成 ONNX 并注册到推理服务</span>
            </div>
          </div>

          <div v-if="modelLabels.length" class="job-labels-line">
            <span class="muted">模型类别（{{ modelLabels.length }}）：</span>
            <span v-for="lb in modelLabels" :key="lb" class="tag">{{ labelMappingText[lb] || lb }}（{{ lb }}）</span>
          </div>
          <div v-if="overridesText" class="muted overrides-text">扩展参数：{{ overridesText }}</div>

          <div class="metric-cards">
            <div class="metric-box">
              <div class="metric-label">最新 mAP50</div>
              <div class="metric-value">{{ formatMetric(latestHistory?.map50 ?? (activeJob?.progress?.map50 ? activeJob.progress.map50 : undefined)) }}</div>
            </div>
            <div class="metric-box">
              <div class="metric-label">最新 mAP50-95</div>
              <div class="metric-value">{{ formatMetric(latestHistory?.map5095 ?? (activeJob?.progress?.map5095 ? activeJob.progress.map5095 : undefined)) }}</div>
            </div>
            <div class="metric-box highlight">
              <div class="metric-label">最佳 mAP50</div>
              <div class="metric-value ok-text">{{ formatMetric(detail?.best_metrics?.map50 ?? bestMap50) }}</div>
            </div>
            <div class="metric-box">
              <div class="metric-label">最佳 mAP50-95</div>
              <div class="metric-value ok-text">{{ formatMetric(detail?.best_metrics?.map5095 ?? bestMap5095) }}</div>
            </div>
            <div class="metric-box">
              <div class="metric-label">框定位损失 box_loss</div>
              <div class="metric-value">{{ formatLoss(latestHistory?.box_loss ?? detail?.progress?.box_loss) }}</div>
            </div>
            <div class="metric-box">
              <div class="metric-label">分类损失 cls_loss</div>
              <div class="metric-value">{{ formatLoss(latestHistory?.cls_loss ?? detail?.progress?.cls_loss) }}</div>
            </div>
          </div>

          <div class="chart-block">
            <div class="row chart-legend">
              <span class="field-title" style="margin:0">精度曲线（按验证轮次）</span>
              <span class="legend-item"><i class="legend-dot" style="background:#2563eb"></i>mAP50</span>
              <span class="legend-item"><i class="legend-dot" style="background:#16a34a"></i>mAP50-95</span>
            </div>
            <svg v-if="history.length" viewBox="0 0 600 230" class="metric-chart" role="img" aria-label="mAP 训练曲线">
              <line v-for="g in chart.grid" :key="'g' + g.y" x1="44" x2="584" :y1="g.y" :y2="g.y" stroke="#e2e8f0" stroke-dasharray="4 4" />
              <text v-for="g in chart.grid" :key="'gt' + g.y" x="38" :y="g.y + 4" text-anchor="end" font-size="11" fill="#64748b">{{ g.label }}</text>
              <text v-for="t in chart.xTicks" :key="'x' + t.x" :x="t.x" y="216" text-anchor="middle" font-size="11" fill="#64748b">{{ t.label }}</text>
              <polyline :points="chart.map50Points" fill="none" stroke="#2563eb" stroke-width="2.2" />
              <polyline :points="chart.map5095Points" fill="none" stroke="#16a34a" stroke-width="2.2" />
              <circle v-for="(p, i) in chart.dots" :key="'p' + i" :cx="p.x" :cy="p.y" r="2.6" :fill="p.series === 0 ? '#2563eb' : '#16a34a'" />
            </svg>
            <div v-else class="empty-state chart-empty">第 1 轮训练完成并验证后自动生成曲线（首轮约 1.5~2 分钟）</div>
          </div>

          <div class="log-block">
            <div class="field-title" style="margin-bottom:6px">运行日志</div>
            <pre class="log-pre">{{ cleanLog || '暂无日志输出' }}</pre>
          </div>
        </template>
        <div v-else class="monitor-empty">
          <div class="empty-icon">◎</div>
          <p>暂无训练记录</p>
          <p class="muted">在左侧配置数据集与参数，点击「开始微调」后这里会实时展示进度、精度曲线和日志。</p>
        </div>
      </div>
    </div>

    <div class="card">
      <div class="section-head">
        <h3>训练任务记录</h3>
        <span class="muted">共 {{ jobs.length }} 个任务 · 点击行查看右侧监控详情</span>
      </div>
      <div v-if="!jobs.length" class="empty-state">暂无微调任务</div>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>任务名称</th>
              <th>状态</th>
              <th style="min-width:150px">进度</th>
              <th>当前 mAP50</th>
              <th>最佳 mAP50 / mAP50-95</th>
              <th>耗时</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="job in jobs" :key="job.job_id" class="job-tr" :class="{ 'row-selected': selectedId === job.job_id }" @click="selectJob(job.job_id, true)">
              <td>
                <div class="job-name">{{ job.name }}</div>
                <div class="muted job-sub">{{ job.params?.epochs }} 轮 · batch {{ job.params?.batch }} · {{ formatTime(job.created_at) }}</div>
              </td>
              <td><span class="tag" :class="statusTagClass(job.status)">{{ jobStatusText(job) }}</span></td>
              <td>
                <div class="progress-track small"><div class="progress-bar" :style="{ width: Math.min(100, Math.max(0, job.progress?.percent || 0)) + '%' }"></div></div>
                <div class="muted job-sub">{{ job.progress ? `${job.progress.epoch}/${job.progress.total_epochs}（${formatPercent(job.progress.percent)}）` : (job.status === 'succeeded' ? '100%' : (job.status === 'running' ? '第 1 轮初始化中…' : (job.status === 'queued' ? '排队等待' : '未开始'))) }}</div>
              </td>
              <td>{{ job.progress && (job.progress.map50 || job.progress.epoch > 1) ? formatMetric(job.progress.map50) : (job.status === 'running' ? '评测中…' : '-') }}</td>
              <td>
                <template v-if="job.best_metrics">{{ formatMetric(job.best_metrics.map50) }} / {{ formatMetric(job.best_metrics.map5095) }}</template>
                <span v-else class="muted">-</span>
              </td>
              <td>{{ job.progress ? formatDuration(job.progress.elapsed_sec) : '-' }}</td>
              <td>
                <div class="row ops-row" @click.stop>
                  <button class="btn secondary sm-btn" type="button" @click="selectJob(job.job_id, true)">{{ selectedId === job.job_id ? '查看中' : '查看' }}</button>
                  <button v-if="job.status === 'running' || job.status === 'queued'" class="btn danger sm-btn" type="button" :disabled="actionBusyId === job.job_id" @click="stopJob(job)">{{ job.status === 'queued' ? '取消排队' : '停止' }}</button>
                  <button v-if="job.status === 'succeeded' || job.best_pt" class="btn sm-btn" type="button" @click="openPublish(job)">发布</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    </div>

    <ModalDialog :open="publishOpen" :title="'发布微调模型 · ' + (publishJob?.name || '')" confirm-text="确认发布" :saving="publishing" @cancel="publishOpen = false" @confirm="submitPublish">
      <div class="pub-form">
        <div class="pub-field">
          <div class="field-title">发布方式</div>
          <label class="radio-line"><input type="radio" value="create" v-model="publishForm.mode" /> 新建模型</label>
          <label class="radio-line"><input type="radio" value="update" v-model="publishForm.mode" /> 更新已有模型</label>
        </div>
        <label v-if="publishForm.mode === 'create'" class="pub-field">模型名称
          <input v-model="publishForm.name" placeholder="输入模型名称" />
        </label>
        <template v-else>
          <label class="pub-field">目标模型（覆盖其权重、标签映射与默认阈值）
            <select v-model="publishForm.target_model_id">
              <option value="" disabled>请选择模型库中的模型</option>
              <option v-for="m in modelOptions" :key="m.id" :value="m.id">{{ m.name }}（{{ m.version }}）</option>
            </select>
          </label>
          <label class="pub-field">模型名称（留空沿用原名）
            <input v-model="publishForm.name" placeholder="可选" />
          </label>
        </template>
        <label class="pub-field">发布后绑定到算法（可选）
          <select v-model="publishForm.algorithm_id">
            <option value="">暂不绑定算法</option>
            <option v-for="a in algorithmOptions" :key="a.id" :value="a.id">{{ a.name }}{{ a.code ? '（' + a.code + '）' : '' }}</option>
          </select>
        </label>

        <div class="pub-field">
          <div class="row mapping-head"><span class="field-title" style="margin:0">标签映射与默认阈值</span><span class="muted">模型英文标签 → 平台中文标签 · 阈值</span></div>
          <div class="pub-map-head muted">英文标签（点右侧 × 删除行）</div>
          <div v-for="(row, i) in pubRows" :key="i" class="pub-map-row">
            <input v-model="row.en" class="mono-in" placeholder="person" />
            <span class="arrow">→</span>
            <input v-model="row.zh" placeholder="人" />
            <input v-model.number="row.th" type="number" min="0" max="1" step="0.05" class="th-in" title="默认置信度阈值" />
            <button type="button" class="btn ghost sm del-btn" title="删除该标签行" @click="pubRows.splice(i, 1)">×</button>
          </div>
          <button type="button" class="btn ghost sm add-row" @click="pubRows.push({ en: '', zh: '', th: 0.35 })">+ 添加标签行</button>
          <div class="pub-map-note muted">第 4 列为该中文标签的默认置信度阈值（0~1）</div>
        </div>

        <p v-if="publishError" class="banner error" style="margin:0">{{ publishError }}</p>
      </div>
    </ModalDialog>

    <ModalDialog :open="dsModalOpen" title="数据集管理 / 导入" @cancel="dsModalOpen = false">
      <div class="ds-tabs">
        <button type="button" class="ds-tab" :class="{ active: dsTab === 'zip' }" @click="dsTab = 'zip'; dsError = ''">上传 YOLO ZIP</button>
        <button type="button" class="ds-tab" :class="{ active: dsTab === 'alarms' }" @click="dsTab = 'alarms'; dsError = ''">从告警样本创建</button>
        <button type="button" class="ds-tab" :class="{ active: dsTab === 'yaml' }" @click="dsTab = 'yaml'; dsError = ''">添加已有 YAML 路径</button>
      </div>

      <div v-if="dsTab === 'zip'" class="ds-pane">
        <label class="pub-field">数据集名称
          <input v-model="dsZipName" placeholder="留空则使用 zip 文件名" :disabled="dsBusy" />
        </label>
        <label class="pub-field">选择 ZIP 文件
          <input type="file" accept=".zip,application/zip" :disabled="dsBusy" @change="onZipFileChange" />
        </label>
        <div class="ds-hint-box">
          <div>ZIP 目录格式要求（解压后顶层为数据集目录）：</div>
          <ul>
            <li><code>data.yaml</code> 或 <code>dataset.yaml</code>（含 <code>names</code> 类别列表与 train/val 路径配置）</li>
            <li><code>images/</code> 图片目录（可含 <code>train/</code>、<code>val/</code> 子目录，或平铺 jpg/png 图片）</li>
            <li><code>labels/</code> 对应的 YOLO 格式 <code>.txt</code> 标注目录（目录结构与 images 对应）</li>
          </ul>
        </div>
        <p v-if="dsError" class="banner error">{{ dsError }}</p>
        <div class="ds-action-row">
          <button class="btn" type="button" :disabled="dsBusy || !dsZipFile" @click="submitDsZip">{{ dsBusy ? '上传中…' : '上传并导入' }}</button>
        </div>
      </div>

      <div v-else-if="dsTab === 'alarms'" class="ds-pane">
        <label class="pub-field">数据集名称
          <input v-model="dsAlarmName" placeholder="告警样本数据集名称" :disabled="dsBusy" />
        </label>
        <label class="pub-field">最大样本数（1~1000）
          <input v-model.number="dsAlarmMax" type="number" min="1" max="1000" step="1" :disabled="dsBusy" />
        </label>
        <div class="pub-field">
          <div class="field-title">按平台标签筛选（都不勾选表示导出全部标签）</div>
          <div class="chk-wrap">
            <label v-for="lb in COMMON_PLATFORM_LABELS" :key="lb" class="chk-line">
              <input type="checkbox" :value="lb" v-model="dsAlarmLabels" :disabled="dsBusy" />
              <span>{{ lb }}</span>
            </label>
          </div>
        </div>
        <p v-if="dsError" class="banner error">{{ dsError }}</p>
        <div class="ds-action-row">
          <button class="btn" type="button" :disabled="dsBusy || !dsAlarmName.trim()" @click="submitDsAlarms">{{ dsBusy ? '正在导出样本…' : '从告警库导出并生成数据集' }}</button>
        </div>
      </div>

      <div v-else class="ds-pane">
        <label class="pub-field">data.yaml 绝对路径（宿主机路径）
          <input v-model="dsYamlPath" placeholder="/path/to/dataset/data.yaml" :disabled="dsBusy" />
        </label>
        <p class="ds-hint-text muted">路径需对训练服务所在宿主机可访问，YAML 内引用的 images/labels 目录也请使用宿主机可达路径。</p>
        <p v-if="dsError" class="banner error">{{ dsError }}</p>
        <div class="ds-action-row">
          <button class="btn" type="button" :disabled="dsBusy || !dsYamlPath.trim()" @click="submitDsYaml">{{ dsBusy ? '添加中…' : '添加数据集' }}</button>
        </div>
      </div>

      <template #footer>
        <button class="btn secondary" type="button" :disabled="dsBusy" @click="dsModalOpen = false">关闭</button>
      </template>
    </ModalDialog>

    <ModalDialog :open="spOpen" :title="'训练样本预览 · ' + (spData?.name || spDatasetName)" @cancel="spOpen = false">
      <div class="sample-preview-modal">
        <div v-if="spLoading" class="empty-state sp-placeholder">正在加载样本图片与标注框…</div>
        <div v-else-if="spError" class="banner error">{{ spError }}</div>
        <template v-else-if="spData">
          <div class="sp-summary">
            <div class="sp-origin" :style="{ color: originColor(spData) }">{{ spData.origin_desc || '本地目录数据集' }}</div>
            <p v-if="spData.extra_note" class="muted sp-note">{{ spData.extra_note }}</p>
            <div class="row sp-stat-row">
              <span class="tag info">训练集共 {{ spData.sample_count_total }} 张图</span>
              <span class="tag">预览 {{ spData.samples.length }} 张样本</span>
              <span class="tag">{{ spData.classes.length }} 个类别</span>
            </div>
          </div>

          <div class="sp-dist-block">
            <div class="sp-sec-title">类别框数量分布（全部训练集标注框统计）</div>
            <div class="sp-dist-grid">
              <div v-for="(en, idx) in spData.classes" :key="en" class="sp-dist-item">
                <div class="sp-dist-top">
                  <span class="sp-dist-name"><i class="sp-color-dot" :style="{ background: paletteColor(idx) }"></i>{{ classZh(idx) }}（{{ en }}）</span>
                  <span class="sp-dist-count">{{ spData.class_counts?.[en] ?? 0 }}</span>
                </div>
                <div class="sp-dist-track">
                  <div class="sp-dist-bar" :style="{ width: distBarPct(en) + '%', background: paletteColor(idx) }"></div>
                </div>
              </div>
            </div>
          </div>

          <div class="sp-sec-title">样本图与标注框预览</div>
          <div v-if="!spData.samples.length" class="empty-state">暂无样本图片可预览</div>
          <div v-else class="sp-grid">
            <div v-for="s in spData.samples" :key="s.filename" class="sp-card">
              <div class="sp-stage">
                <img :src="'data:image/jpeg;base64,' + s.image_base64" :alt="s.filename" class="sp-img" />
                <div v-for="(lb, bi) in s.labels" :key="bi" class="sp-box" :style="boxStyle(lb.cls, lb.cx, lb.cy, lb.w, lb.h)">
                  <span class="sp-box-tag" :style="{ background: paletteColor(lb.cls) }">{{ classZh(lb.cls) }}</span>
                </div>
              </div>
              <div class="sp-card-foot muted" :title="s.filename">
                <span class="sp-filename">{{ s.filename }}</span>
                <span class="sp-box-count">{{ s.labels.length }} 个标注框</span>
              </div>
            </div>
          </div>
        </template>
      </div>
      <template #footer>
        <button class="btn secondary" type="button" @click="spOpen = false">关闭</button>
      </template>
    </ModalDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, type TrainingDataset, type TrainingDatasetSamplesResponse, type TrainingJob, type TrainingOverview } from '../api/client'
import ModalDialog from '../components/ModalDialog.vue'
import AutoPipelinePanel from '../components/AutoPipelinePanel.vue'

const topTab = ref<'auto' | 'manual'>('auto')

function onOpenJobFromPipeline(jobId: string) {
  topTab.value = 'manual'
  initialAutoSelected = true
  void selectJob(jobId, true)
}

type HistoryPoint = { epoch: number; box_loss: number; cls_loss: number; map50: number; map5095: number }
type TrainingDetail = TrainingJob & { history?: HistoryPoint[]; log_tail?: string }
type MapRow = { en: string; zh: string }
type PubRow = { en: string; zh: string; th: number }

const DEFAULT_LABEL_MAPPING: Record<string, string> = {
  person: '人',
  bicycle: '自行车',
  car: '小汽车',
  truck: '货车',
  bus: '公交车',
  motorcycle: '电动车/摩托车',
}
const DEFAULT_THRESHOLDS: Record<string, number> = {
  人: 0.35,
  小汽车: 0.35,
  货车: 0.35,
  公交车: 0.35,
  自行车: 0.3,
  '电动车/摩托车': 0.3,
}

const overview = ref<TrainingOverview | null>(null)
const loading = ref(false)
const loadError = ref('')
const banner = ref<{ type: string; text: string } | null>(null)
let bannerTimer: ReturnType<typeof setTimeout> | null = null

const COMMON_PLATFORM_LABELS = ['人', '小汽车', '货车', '公交车', '自行车', '电动车/摩托车']

const baseSelect = ref('')
const datasetSelect = ref('')
const customDataYaml = ref('')
const mappingRows = ref<MapRow[]>(Object.entries(DEFAULT_LABEL_MAPPING).map(([en, zh]) => ({ en, zh })))
const formError = ref('')
const creating = ref(false)
let initialAutoSelected = false
let datasetAutoSelected = false

const deviceTouched = ref(false)
const canUseMps = computed(() => Boolean(overview.value?.mps || overview.value?.host_mps_available))
const form = reactive({
  name: '',
  base_model: '',
  data_yaml: '',
  epochs: 16,
  imgsz: 640,
  batch: 16,
  patience: 5,
  device: 'cpu',
})

const adv = reactive({
  lr0: '',
  warmup_epochs: '1',
  optimizer: '',
  lrf: '',
  freeze: '',
  mosaic: '',
  scale: '',
  mixup: '',
})
const extraJsonText = ref('{}')
const activeTemplate = ref('')

const dsModalOpen = ref(false)
const dsTab = ref<'zip' | 'alarms' | 'yaml'>('zip')
const dsBusy = ref(false)
const dsError = ref('')
const dsZipName = ref('')
const dsZipFile = ref<File | null>(null)
const dsAlarmName = ref('')
const dsAlarmMax = ref(200)
const dsAlarmLabels = ref<string[]>([])
const dsYamlPath = ref('')

const spOpen = ref(false)
const spLoading = ref(false)
const spError = ref('')
const spData = ref<TrainingDatasetSamplesResponse | null>(null)
const spDatasetName = ref('')
const spMapping = ref<Record<string, string>>({})
let spSeq = 0

const SP_PALETTE = [
  '#2563eb', '#16a34a', '#ea580c', '#9333ea', '#dc2626', '#0891b2',
  '#ca8a04', '#db2777', '#4f46e5', '#0d9488', '#65a30d', '#e11d48',
  '#7c3aed', '#0284c7',
]

const selectedId = ref('')
const detail = ref<TrainingDetail | null>(null)
const detailError = ref('')
const actionBusyId = ref('')
let detailSeq = 0
let pollTimer: ReturnType<typeof setInterval> | null = null

const publishOpen = ref(false)
const publishing = ref(false)
const publishJob = ref<TrainingJob | null>(null)
const publishError = ref('')
const modelOptions = ref<any[]>([])
const algorithmOptions = ref<any[]>([])
const pubRows = ref<PubRow[]>([])
const publishForm = reactive({
  mode: 'create' as 'create' | 'update',
  name: '',
  target_model_id: '',
  algorithm_id: '',
})

const datasets = computed<TrainingDataset[]>(() => overview.value?.datasets || [])
const baseModels = computed(() => overview.value?.base_models || [])
const jobs = computed<TrainingJob[]>(() => overview.value?.jobs || [])
const selectedDataset = computed(() => datasets.value.find(d => d.data_yaml === form.data_yaml) || null)
const runningCount = computed(() => jobs.value.filter(j => j.status === 'running' || j.status === 'queued').length)
const runningJobCount = computed(() => jobs.value.filter(j => j.status === 'running').length)
const queuedJobCount = computed(() => jobs.value.filter(j => j.status === 'queued').length)
const selectedJobSummary = computed(() => jobs.value.find(j => j.job_id === selectedId.value) || null)
const activeJob = computed(() => selectedJobSummary.value || detail.value)
const activeStatus = computed(() => detail.value?.status || selectedJobSummary.value?.status || 'queued')
const queueWaitText = computed(() => {
  const pos = Number(selectedJobSummary.value?.queue_position ?? detail.value?.queue_position ?? 0)
  return pos > 0 ? `排队等待中（第 ${pos} 位），前序任务完成后自动开始` : '排队等待中，前序任务完成后自动开始'
})
const modelLabels = computed<string[]>(() => {
  if (detail.value?.labels?.length) return detail.value.labels
  if (activeJob.value?.labels?.length) return activeJob.value.labels
  return []
})
const labelMappingText = computed<Record<string, string>>(() => detail.value?.label_mapping || activeJob.value?.label_mapping || {})
const overridesText = computed(() => {
  const ov = detail.value?.params?.overrides || activeJob.value?.params?.overrides
  if (!ov || typeof ov !== 'object' || !Object.keys(ov).length) return ''
  const s = JSON.stringify(ov)
  return s.length > 120 ? s.slice(0, 120) + '…' : s
})
const overridesPreview = computed(() => {
  try {
    const ov = buildOverrides()
    return Object.keys(ov).length ? JSON.stringify(ov) : ''
  } catch {
    return ''
  }
})
const acceleratorText = computed(() => {
  if (!overview.value) return '-'
  if (overview.value.host_mps_available) return 'MPS 加速桥'
  if (overview.value.mps || String(overview.value.device || '').toLowerCase() === 'mps') return 'MPS'
  return overview.value.device ? String(overview.value.device).toUpperCase() : 'CPU'
})

const checkpointOptions = computed(() => jobs.value
  .filter(j => j.best_pt)
  .map(j => ({ path: j.best_pt!, label: `${j.name} · 最佳微调权重` })))

const progressPct = computed(() => Math.min(100, Math.max(0, Number(activeJob.value?.progress?.percent || 0))))
const etaText = computed(() => {
  const p = activeJob.value?.progress
  if (!p || !p.elapsed_sec || p.epoch < 1) return '-'
  const total = Number(p.total_epochs || form.epochs || 0)
  const remain = Math.max(0, total - Number(p.epoch))
  if (remain === 0) return '0s'
  return formatDuration((Number(p.elapsed_sec) / Number(p.epoch)) * remain)
})

const history = computed<HistoryPoint[]>(() => detail.value?.history || [])
const latestHistory = computed<HistoryPoint | null>(() => history.value.length ? history.value[history.value.length - 1] : null)
const bestMap50 = computed(() => history.value.length ? Math.max(...history.value.map(h => Number(h.map50) || 0)) : undefined)
const bestMap5095 = computed(() => history.value.length ? Math.max(...history.value.map(h => Number(h.map5095) || 0)) : undefined)

const chart = computed(() => {
  const rows = history.value
  const padL = 44, padR = 16, padT = 16, padB = 32
  const W = 600, H = 230
  const plotW = W - padL - padR, plotH = H - padT - padB
  const epochs = rows.map(r => Number(r.epoch) || 0)
  const minEp = epochs.length ? Math.min(...epochs) : 1
  const maxEp = epochs.length ? Math.max(...epochs) : 1
  const maxY = Math.max(0.2, ...rows.flatMap(r => [Number(r.map50) || 0, Number(r.map5095) || 0]))
  const niceMax = Math.ceil(maxY * 10) / 10
  const xOf = (ep: number) => padL + (maxEp === minEp ? plotW / 2 : ((ep - minEp) / (maxEp - minEp)) * plotW)
  const yOf = (v: number) => padT + plotH - (Math.min(Math.max(v, 0), niceMax) / niceMax) * plotH
  const grid = [0, 1, 2, 3, 4].map(i => ({ y: Number((padT + (plotH * i) / 4).toFixed(1)), label: (niceMax * (4 - i) / 4).toFixed(2) }))
  const xTicks = [0, 1, 2, 3, 4].map(i => {
    const ep = Math.round(minEp + ((maxEp - minEp) * i) / 4)
    return { x: Number(xOf(minEp + ((maxEp - minEp) * i) / 4).toFixed(1)), label: String(ep) }
  })
  const pts50 = rows.map(r => ({ x: Number(xOf(Number(r.epoch) || 0).toFixed(1)), y: Number(yOf(Number(r.map50) || 0).toFixed(1)) }))
  const pts95 = rows.map(r => ({ x: Number(xOf(Number(r.epoch) || 0).toFixed(1)), y: Number(yOf(Number(r.map5095) || 0).toFixed(1)) }))
  return {
    grid,
    xTicks,
    map50Points: pts50.map(p => `${p.x},${p.y}`).join(' '),
    map5095Points: pts95.map(p => `${p.x},${p.y}`).join(' '),
    dots: [
      ...pts50.map(p => ({ ...p, series: 0 })),
      ...pts95.map(p => ({ ...p, series: 1 })),
    ],
  }
})

const cleanLog = computed(() => {
  const raw = detail.value?.log_tail || ''
  const lines = raw.split('\n')
  const kept: string[] = []
  let lastBar = ''
  for (const line of lines) {
    const t = line.replace(/\s+/g, ' ').trim()
    if (!t) continue
    if (/(\d+\s*\/\s*\d+).*(it\/s|s\/it|━|╸)/.test(line)) {
      lastBar = t.slice(-140)
      continue
    }
    kept.push(t.length > 240 ? t.slice(0, 240) + '…' : t)
  }
  if (lastBar) kept.push('最新批次进度：' + lastBar)
  return kept.slice(-30).join('\n')
})

function defaultJobName() {
  const d = new Date()
  const pad = (n: number) => String(n).padStart(2, '0')
  return `无人机6类微调-${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}`
}

function weightLabel(m: { id: string; name: string; path?: string }) {
  const name = m.name || m.id
  if (name === 'yolo11n.pt') return 'YOLO11n 通用轻量模型（yolo11n.pt）'
  if (name === 'yolo11s.pt') return 'YOLO11s 高精度小模型（yolo11s.pt）'
  return name
}

function show(type: string, text: string) {
  banner.value = { type, text }
  if (bannerTimer) clearTimeout(bannerTimer)
  bannerTimer = setTimeout(() => { banner.value = null }, type === 'error' ? 12000 : 8000)
}

function statusTagClass(s: string) {
  const map: Record<string, string> = { running: 'info', succeeded: 'ok', failed: 'danger', stopped: '', queued: 'warn' }
  return map[s] ?? ''
}
function statusLabel(s: string) {
  const map: Record<string, string> = { running: '训练中', succeeded: '已完成', failed: '失败', stopped: '已停止', queued: '排队中' }
  return map[s] || s
}
function jobStatusText(j: { status: string; queue_position?: number }) {
  if (j.status === 'queued') return j.queue_position ? `排队 #${j.queue_position}` : '排队'
  return statusLabel(j.status)
}
function timestampCompact() {
  const d = new Date()
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}`
}
function formatMetric(v: unknown) {
  return typeof v === 'number' && Number.isFinite(v) ? v.toFixed(4) : '-'
}
function formatLoss(v: unknown) {
  return typeof v === 'number' && Number.isFinite(v) ? v.toFixed(4) : '-'
}
function formatPercent(v: unknown) {
  return typeof v === 'number' && Number.isFinite(v) ? `${v.toFixed(1)}%` : '-'
}
function formatDuration(sec?: number) {
  if (typeof sec !== 'number' || !Number.isFinite(sec) || sec <= 0) return '-'
  const s = Math.round(sec)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  return h ? `${h}h ${m}m` : m ? `${m}m ${r}s` : `${r}s`
}
function formatTime(t?: string) {
  if (!t) return '-'
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? t : d.toLocaleString('zh-CN', { hour12: false, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

function fillDefaultMapping() {
  mappingRows.value = Object.entries(DEFAULT_LABEL_MAPPING).map(([en, zh]) => ({ en, zh }))
}

function fillDatasetClasses() {
  const ds = selectedDataset.value
  const cls = ds?.classes || []
  const dsMap = ds?.label_mapping || {}
  if (!cls.length && !Object.keys(dsMap).length) {
    fillDefaultMapping()
    return
  }
  const current = new Map(mappingRows.value.map(r => [r.en.trim(), r.zh]))
  const keys = cls.length ? cls : Object.keys(dsMap)
  mappingRows.value = keys.map(en => ({
    en,
    zh: dsMap[en] || current.get(en) || DEFAULT_LABEL_MAPPING[en] || en,
  }))
}

function onDatasetChange() {
  fillDatasetClasses()
}

function onDatasetSelectChange() {
  if (datasetSelect.value === '__custom__') {
    form.data_yaml = customDataYaml.value.trim()
    return
  }
  form.data_yaml = datasetSelect.value
  onDatasetChange()
}

function selectDatasetInForm(ds: TrainingDataset) {
  form.data_yaml = ds.data_yaml
  datasetSelect.value = ds.data_yaml
  customDataYaml.value = ''
  onDatasetChange()
}

function applyTemplate(key: 'm4' | 'general' | 'freeze') {
  activeTemplate.value = key
  Object.assign(adv, { lr0: '', warmup_epochs: '1', optimizer: '', lrf: '', freeze: '', mosaic: '', scale: '', mixup: '' })
  extraJsonText.value = '{}'
  if (key === 'm4') {
    Object.assign(form, { epochs: 12, imgsz: 640, batch: 16, patience: 5 })
    adv.warmup_epochs = '1'
    adv.scale = '0.15'
    adv.mosaic = '0.3'
    extraJsonText.value = JSON.stringify({ close_mosaic: 4, erasing: 0 })
  } else if (key === 'general') {
    Object.assign(form, { epochs: 20, imgsz: 640, batch: 16, patience: 8 })
    adv.warmup_epochs = '3'
  } else {
    Object.assign(form, { epochs: 30, imgsz: 640, batch: 16, patience: 10 })
    adv.freeze = '10'
    adv.lr0 = '0.001'
  }
}

function buildOverrides(): Record<string, any> {
  const out: Record<string, any> = {}
  const numField = (raw: string, label: string) => {
    const s = String(raw ?? '').trim()
    if (!s) return undefined
    const n = Number(s)
    if (!Number.isFinite(n)) throw new Error(`${label} 必须是有效数字`)
    return n
  }
  const lr0 = numField(adv.lr0, '初始学习率 lr0')
  if (lr0 !== undefined) out.lr0 = lr0
  const warmup = numField(adv.warmup_epochs, '预热轮数 warmup_epochs')
  if (warmup !== undefined) out.warmup_epochs = warmup
  const lrf = numField(adv.lrf, '最终学习率因子 lrf')
  if (lrf !== undefined) out.lrf = lrf
  for (const [key, label] of [['mosaic', 'mosaic'], ['scale', 'scale'], ['mixup', 'mixup']] as const) {
    const n = numField(adv[key], label)
    if (n !== undefined) out[key] = n
  }
  const fz = String(adv.freeze ?? '').trim()
  if (fz) {
    const parts = fz.split(',').map(s => s.trim()).filter(Boolean)
    const ints = parts.map(p => Number(p))
    if (!ints.length || ints.some(n => !Number.isInteger(n))) throw new Error('冻结层数 freeze 必须是整数，或逗号分隔的整数列表（如 0,1,2）')
    out.freeze = ints.length === 1 ? ints[0] : ints
  }
  const opt = String(adv.optimizer ?? '').trim()
  if (opt) out.optimizer = opt

  const extraText = extraJsonText.value.trim()
  if (extraText && extraText !== '{}') {
    let extra: unknown
    try {
      extra = JSON.parse(extraText)
    } catch {
      throw new Error('自定义扩展参数 JSON 格式不合法，请检查')
    }
    if (!extra || typeof extra !== 'object' || Array.isArray(extra)) throw new Error('自定义扩展参数必须是 JSON 对象')
    Object.assign(out, extra as Record<string, any>)
  }
  return out
}

function onBaseSelect() {
  if (baseSelect.value === '__custom__') {
    form.base_model = ''
    return
  }
  form.base_model = baseSelect.value
}

async function loadOverview(silent = false) {
  if (!silent) loading.value = true
  try {
    const res = await api.trainingOverview() as TrainingOverview
    overview.value = res
    loadError.value = ''
    applyDefaults()
    if (!initialAutoSelected) {
      const active = jobs.value.find(j => j.status === 'running' || j.status === 'queued') || jobs.value[0]
      if (active) {
        initialAutoSelected = true
        await selectJob(active.job_id, false)
      }
    }
  } catch (e: any) {
    if (!silent) loadError.value = e?.message || String(e)
  } finally {
    if (!silent) loading.value = false
  }
}

function applyDefaults() {
  if (!form.name) form.name = defaultJobName()
  if (!deviceTouched) form.device = canUseMps.value ? 'mps' : 'cpu'
  if (!baseSelect.value) {
    const preferred = baseModels.value.find(m => m.name === 'yolo11n.pt') || baseModels.value[0]
    if (preferred) {
      baseSelect.value = preferred.path || preferred.name
      form.base_model = baseSelect.value
    }
  }
  if (!datasetAutoSelected && datasetSelect.value !== '__custom__') {
    const preferred = datasets.value.find(d => d.id.includes('visdrone6-mini')) || datasets.value[0]
    if (preferred) {
      datasetAutoSelected = true
      selectDatasetInForm(preferred)
    }
  }
}

async function loadDetail(id: string, silent = false) {
  const seq = ++detailSeq
  try {
    const res = await api.trainingJob(id) as TrainingDetail
    if (seq !== detailSeq || selectedId.value !== id) return
    detail.value = res
    detailError.value = ''
  } catch (e: any) {
    if (seq !== detailSeq || selectedId.value !== id) return
    if (!silent) detailError.value = e?.message || String(e)
  }
}

async function pollTick() {
  if (document.hidden) return
  await loadOverview(true)
  const id = selectedId.value
  if (id) {
    const st = detail.value?.status || selectedJobSummary.value?.status
    if (st === 'running' || st === 'queued' || detail.value === null) {
      await loadDetail(id, true)
    }
  }
}

function startPolling() {
  if (pollTimer !== null) return
  pollTimer = setInterval(pollTick, 3000)
}

async function selectJob(id: string, scroll = false) {
  selectedId.value = id
  detail.value = null
  detailError.value = ''
  await loadDetail(id)
  if (scroll && window.innerWidth < 1200) {
    const el = document.querySelector('.monitor-card')
    el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }
}

async function refreshAll() {
  await loadOverview()
  if (selectedId.value) await loadDetail(selectedId.value)
}

function buildMappingFromRows(rows: MapRow[]): Record<string, string> {
  const out: Record<string, string> = {}
  for (const r of rows) {
    const en = r.en.trim(), zh = r.zh.trim()
    if (!en && !zh) continue
    if (!en || !zh) throw new Error('类别映射中存在空的模型类别名或平台标签，请补全或删除该行')
    if (out[en]) throw new Error(`类别「${en}」重复定义`)
    out[en] = zh
  }
  if (!Object.keys(out).length) throw new Error('至少需要配置一个类别映射')
  return out
}

async function submitJob() {
  formError.value = ''
  banner.value = null
  if (!form.name.trim()) { formError.value = '请填写任务名称'; return }
  const baseModel = (baseSelect.value === '__custom__' ? form.base_model : baseSelect.value).trim()
  if (!baseModel) { formError.value = '请选择基础权重'; return }
  const dataYaml = form.data_yaml.trim()
  if (!dataYaml) { formError.value = '请选择或输入训练数据集 YAML 路径'; return }
  if (!Number.isFinite(Number(form.epochs)) || Number(form.epochs) < 1) { formError.value = '训练轮数需为不小于 1 的整数'; return }
  let labelMappingBody: Record<string, string>
  let overridesBody: Record<string, any>
  try {
    labelMappingBody = buildMappingFromRows(mappingRows.value)
    overridesBody = buildOverrides()
  } catch (e: any) {
    formError.value = e?.message || String(e)
    return
  }
  creating.value = true
  try {
    const body: Record<string, any> = {
      name: form.name.trim(),
      base_model: baseModel,
      data_yaml: dataYaml,
      epochs: Number(form.epochs),
      imgsz: Number(form.imgsz),
      batch: Number(form.batch),
      patience: Number(form.patience),
      device: form.device,
      label_mapping: labelMappingBody,
    }
    if (Object.keys(overridesBody).length) body.overrides = overridesBody
    const created = await api.createTrainingJob(body) as TrainingJob
    show('ok', `微调任务「${created.name || form.name}」已创建并加入队列（FIFO 依次执行），右侧可查看进度。`)
    form.name = defaultJobName()
    initialAutoSelected = true
    await loadOverview(true)
    if (created.job_id) await selectJob(created.job_id)
  } catch (e: any) {
    const msg = e?.message || String(e)
    formError.value = msg
    show('error', `创建微调任务失败：${msg}`)
  } finally {
    creating.value = false
  }
}

async function stopJob(job: { job_id: string; name?: string; status?: string }) {
  const isQueued = job.status === 'queued' || (job.job_id === selectedId.value && activeStatus.value === 'queued')
  if (isQueued) {
    if (!window.confirm(`确认取消排队任务「${job.name || job.job_id}」吗？`)) return
  } else if (!window.confirm(`确认停止任务「${job.name || job.job_id}」吗？`)) return
  actionBusyId.value = job.job_id
  try {
    await api.stopTrainingJob(job.job_id)
    show('ok', isQueued ? `已取消排队任务：${job.name || job.job_id}` : `已发送停止指令：${job.name || job.job_id}`)
    await loadOverview(true)
    if (selectedId.value === job.job_id) await loadDetail(job.job_id, true)
  } catch (e: any) {
    show('error', `停止失败：${e?.message || String(e)}`)
  } finally {
    actionBusyId.value = ''
  }
}

async function loadModelAndAlgorithmOptions() {
  try {
    const [models, algorithms] = await Promise.all([api.listModels(), api.listAlgorithms()])
    modelOptions.value = (models as any[]) || []
    algorithmOptions.value = (algorithms as any[]) || []
  } catch {
    modelOptions.value = []
    algorithmOptions.value = []
  }
}

function defaultThresholdFor(zh: string) {
  return DEFAULT_THRESHOLDS[zh] ?? 0.35
}

function openPublish(job: TrainingJob) {
  publishJob.value = job
  publishError.value = ''
  publishForm.mode = 'create'
  publishForm.name = `${job.name}-发布`
  publishForm.target_model_id = ''
  publishForm.algorithm_id = ''
  const lm = job.label_mapping || {}
  const enKeys = job.labels?.length
    ? job.labels
    : (Object.keys(lm).length ? Object.keys(lm) : Object.keys(DEFAULT_LABEL_MAPPING))
  pubRows.value = enKeys.map(en => {
    const zh = lm[en] || DEFAULT_LABEL_MAPPING[en] || en
    return { en, zh, th: defaultThresholdFor(zh) }
  })
  publishOpen.value = true
  loadModelAndAlgorithmOptions()
}

async function submitPublish() {
  const job = publishJob.value
  if (!job) return
  publishError.value = ''
  let mapping: Record<string, string> = {}
  const thresholds: Record<string, number> = {}
  try {
    const pubMapRows: MapRow[] = pubRows.value.map(r => ({ en: r.en, zh: r.zh }))
    mapping = buildMappingFromRows(pubMapRows)
    for (const r of pubRows.value) {
      const zh = r.zh.trim()
      const t = Number(r.th)
      if (!Number.isFinite(t) || t < 0 || t > 1) throw new Error(`标签「${zh}」的默认阈值必须是 0~1 之间的数字`)
      thresholds[zh] = t
    }
  } catch (e: any) {
    publishError.value = e?.message || String(e)
    return
  }
  if (publishForm.mode === 'update' && !publishForm.target_model_id) {
    publishError.value = '请选择要更新的目标模型'
    return
  }

  publishing.value = true
  try {
    const body: Record<string, any> = {
      label_mapping: mapping,
      default_thresholds: thresholds,
    }
    if (publishForm.name.trim()) body.name = publishForm.name.trim()
    if (publishForm.mode === 'update' && publishForm.target_model_id) body.target_model_id = publishForm.target_model_id
    if (publishForm.algorithm_id) body.algorithm_id = publishForm.algorithm_id
    const res = await api.publishTrainingJob(job.job_id, body) as { model: any; job: TrainingJob }
    publishOpen.value = false
    const modelName = res?.model?.name || publishForm.name
    const modelId = res?.model?.id || ''
    show('ok', `发布成功：模型「${modelName}」（ID：${modelId || '-'}）已写入模型库。可到「模型管理」点击部署探测，或到「实时预览」切换模型。`)
    await Promise.all([loadOverview(true), loadModelAndAlgorithmOptions()])
    if (selectedId.value === job.job_id) await loadDetail(job.job_id, true)
  } catch (e: any) {
    publishError.value = e?.message || String(e)
  } finally {
    publishing.value = false
  }
}

const maxClassCount = computed(() => {
  if (!spData.value) return 1
  return Math.max(1, ...spData.value.classes.map(en => Number(spData.value!.class_counts?.[en] || 0)))
})

function paletteColor(idx: number) {
  const n = Number(idx) || 0
  const safe = n >= 0 ? n : 0
  return SP_PALETTE[safe % SP_PALETTE.length]
}

function hexRgba(hex: string, alpha: number) {
  const r = parseInt(hex.slice(1, 3), 16)
  const g = parseInt(hex.slice(3, 5), 16)
  const b = parseInt(hex.slice(5, 7), 16)
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

function classZh(idx: number) {
  const en = spData.value?.classes?.[idx] || String(idx)
  return spMapping.value[en] || spData.value?.label_mapping?.[en] || DEFAULT_LABEL_MAPPING[en] || en
}

function distBarPct(en: string) {
  const count = Number(spData.value?.class_counts?.[en] || 0)
  return Math.round((count / maxClassCount.value) * 1000) / 10
}

function boxStyle(cls: number, cx: number, cy: number, w: number, h: number) {
  const color = paletteColor(cls)
  const left = Math.max(0, (cx - w / 2) * 100)
  const top = Math.max(0, (cy - h / 2) * 100)
  return {
    left: left + '%',
    top: top + '%',
    width: Math.min(100 - left, w * 100) + '%',
    height: Math.min(100 - top, h * 100) + '%',
    border: `2px solid ${color}`,
    background: hexRgba(color, 0.12),
  }
}

function originColor(d: { origin?: string; source?: string; origin_desc?: string }) {
  const s = `${d.origin || ''} ${d.source || ''} ${d.origin_desc || ''}`.toLowerCase()
  if (s.includes('alarm') || s.includes('告警')) return '#047857'
  if (d.origin || d.origin_desc) return '#1d4ed8'
  return '#475569'
}

async function openSamplePreview() {
  const ds = selectedDataset.value
  if (!ds) {
    show('error', '请先选择训练数据集，再查看样本图与标注框。')
    return
  }
  const seq = ++spSeq
  spOpen.value = true
  spDatasetName.value = ds.name
  spData.value = null
  spError.value = ''
  spLoading.value = true
  spMapping.value = { ...(ds.label_mapping || {}) }
  for (const r of mappingRows.value) {
    if (r.en.trim() && r.zh.trim() && !spMapping.value[r.en.trim()]) spMapping.value[r.en.trim()] = r.zh.trim()
  }
  try {
    const res = await api.trainingDatasetSamples(ds.id)
    if (seq !== spSeq) return
    spData.value = res
  } catch (e: any) {
    if (seq !== spSeq) return
    spError.value = e?.message || String(e)
  } finally {
    if (seq === spSeq) spLoading.value = false
  }
}

function openDsModal() {
  dsModalOpen.value = true
  dsError.value = ''
  if (!dsAlarmName.value) dsAlarmName.value = `告警样本-${timestampCompact()}`
}

function onZipFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0] || null
  dsZipFile.value = file
  if (file && !dsZipName.value.trim()) {
    dsZipName.value = file.name.replace(/\.zip$/i, '')
  }
}

async function submitDsZip() {
  if (dsBusy.value) return
  if (!dsZipFile.value) { dsError.value = '请选择要上传的 ZIP 文件'; return }
  dsBusy.value = true
  dsError.value = ''
  try {
    const ds = await api.importTrainingDatasetZip(dsZipName.value.trim(), dsZipFile.value)
    await loadOverview(true)
    selectDatasetInForm(ds)
    dsModalOpen.value = false
    dsZipFile.value = null
    show('ok', `数据集「${ds.name || dsZipName.value}」导入成功，已选中为当前训练数据集。`)
  } catch (e: any) {
    dsError.value = e?.message || String(e)
  } finally {
    dsBusy.value = false
  }
}

async function submitDsAlarms() {
  if (dsBusy.value) return
  const name = dsAlarmName.value.trim()
  if (!name) { dsError.value = '请填写数据集名称'; return }
  let maxSamples = Number(dsAlarmMax.value)
  if (!Number.isFinite(maxSamples) || maxSamples < 1) maxSamples = 200
  maxSamples = Math.min(1000, Math.round(maxSamples))
  dsAlarmMax.value = maxSamples
  dsBusy.value = true
  dsError.value = ''
  try {
    const body: Record<string, any> = { name, max_samples: maxSamples }
    if (dsAlarmLabels.value.length) body.labels = [...dsAlarmLabels.value]
    const res = await api.createDatasetFromAlarms(body)
    await loadOverview(true)
    form.data_yaml = res.dataset.data_yaml
    datasetSelect.value = res.dataset.data_yaml
    customDataYaml.value = ''
    datasetAutoSelected = true
    const entries = Object.entries(res.label_mapping || {})
    mappingRows.value = entries.length
      ? entries.map(([en, zh]) => ({ en, zh }))
      : (res.dataset.classes || []).map(en => ({ en, zh: DEFAULT_LABEL_MAPPING[en] || en }))
    const classCount = entries.length || res.dataset.classes?.length || 0
    dsModalOpen.value = false
    show('ok', `已从告警库生成数据集「${res.dataset.name || name}」：${res.sample_count} 个样本、${classCount} 个类别，标签映射已自动填充。`)
  } catch (e: any) {
    dsError.value = e?.message || String(e)
  } finally {
    dsBusy.value = false
  }
}

async function submitDsYaml() {
  if (dsBusy.value) return
  const path = dsYamlPath.value.trim()
  if (!path) { dsError.value = '请输入 data.yaml 的绝对路径'; return }
  dsBusy.value = true
  dsError.value = ''
  try {
    const ds = await api.registerTrainingDataset(path)
    await loadOverview(true)
    selectDatasetInForm(ds)
    dsModalOpen.value = false
    show('ok', `数据集「${ds.name || path}」已添加并选中。`)
  } catch (e: any) {
    dsError.value = e?.message || String(e)
  } finally {
    dsBusy.value = false
  }
}

onMounted(() => {
  loadOverview()
  loadModelAndAlgorithmOptions()
  startPolling()
})

onBeforeUnmount(() => {
  if (pollTimer !== null) clearInterval(pollTimer)
  if (bannerTimer) clearTimeout(bannerTimer)
  spSeq++
})
</script>

<style scoped>
.card { margin-bottom: 16px; }
.device-hint { font-size: 11.5px; font-weight: 400; line-height: 1.4; }
.top-tab-bar { margin-bottom: 14px; display: inline-flex; background: #e2e8f0; padding: 3px; border-radius: 10px; }
.top-tab-bar button { border: 0; background: transparent; padding: 8px 18px; font-size: 13.5px; border-radius: 8px; cursor: pointer; color: #475569; font-weight: 500; }
.top-tab-bar button.on { background: #fff; color: #1d4ed8; font-weight: 600; box-shadow: 0 1px 3px rgba(15,23,42,0.12); }
.row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.status-strip { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; padding: 12px 18px; }
.strip-left { gap: 10px; }
.strip-hint { font-size: 12px; }
.live-pill { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: #2563eb; font-weight: 500; }
.live-dot { width: 7px; height: 7px; border-radius: 50%; background: #2563eb; display: inline-block; animation: pulse 1.6s infinite; }
@keyframes pulse { 0%, 100% { opacity: 1; } 50% { opacity: 0.35; } }
.offline-cmd { font-size: 12px; margin-top: 4px; }

.workbench { display: grid; grid-template-columns: 410px minmax(0, 1fr); gap: 16px; align-items: start; }
.section-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; margin-bottom: 14px; flex-wrap: wrap; }
.section-head h3 { margin: 0; font-size: 16px; color: #0f172a; }

.field, .pub-field { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; color: #334155; margin-bottom: 12px; }
.custom-weight-input { margin-top: -6px; margin-bottom: 12px; width: 100%; box-sizing: border-box; }
.queue-note { font-size: 12px; }
.ds-label-row { justify-content: space-between; flex-wrap: nowrap; }
.ds-manage-btn { flex-shrink: 0; }
.dataset-box { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; margin: -4px 0 14px; }
.ds-tags { gap: 6px; }
.ds-path { font-size: 11px; margin-top: 6px; word-break: break-all; }
.origin-desc { font-size: 12px; font-weight: 600; line-height: 1.5; margin-bottom: 8px; }
.ds-note { font-size: 12px; line-height: 1.5; margin-top: 8px; }
.ds-preview-btn { margin-left: auto; white-space: nowrap; }

:global(.modal-panel:has(.sample-preview-modal)) { width: min(1080px, calc(100vw - 32px)); }
.sp-placeholder { padding: 48px 16px; }
.sp-summary { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 12px 14px; margin-bottom: 14px; }
.sp-origin { font-size: 13.5px; font-weight: 700; line-height: 1.5; }
.sp-note { font-size: 12px; line-height: 1.6; margin: 6px 0 0; }
.sp-stat-row { margin-top: 8px; gap: 8px; }
.sp-sec-title { font-size: 13px; font-weight: 600; color: #334155; margin: 12px 0 8px; }
.sp-dist-block { margin-bottom: 14px; }
.sp-dist-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(230px, 1fr)); gap: 10px 16px; }
.sp-dist-top { display: flex; justify-content: space-between; align-items: center; gap: 8px; font-size: 12px; margin-bottom: 4px; }
.sp-dist-name { display: inline-flex; align-items: center; gap: 6px; color: #1e293b; min-width: 0; }
.sp-color-dot { width: 8px; height: 8px; border-radius: 50%; display: inline-block; flex-shrink: 0; }
.sp-dist-count { font-variant-numeric: tabular-nums; font-weight: 600; color: #334155; }
.sp-dist-track { height: 7px; background: #e2e8f0; border-radius: 999px; overflow: hidden; }
.sp-dist-bar { height: 100%; border-radius: 999px; transition: width 0.3s ease; }
.sp-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 12px; }
.sp-card { border: 1px solid #e2e8f0; border-radius: 8px; overflow: hidden; background: #fff; }
.sp-stage { position: relative; display: inline-block; width: 100%; line-height: 0; background: #0f172a; font-size: 0; }
.sp-img { display: block; width: 100%; height: auto; }
.sp-box { position: absolute; box-sizing: border-box; pointer-events: none; }
.sp-box-tag { position: absolute; left: -2px; top: -2px; padding: 1px 4px; font-size: 10px; line-height: 1.3; color: #fff; border-radius: 0 0 3px 0; white-space: nowrap; font-weight: 500; }
.sp-card-foot { display: flex; justify-content: space-between; align-items: center; gap: 6px; padding: 5px 8px; font-size: 11px; line-height: 1.4; }
.sp-filename { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.sp-box-count { flex-shrink: 0; white-space: nowrap; }

.params-box { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 12px 12px 10px; margin-bottom: 14px; }
.params-title { font-size: 13px; font-weight: 600; color: #334155; margin-bottom: 10px; }
.params-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 0 12px; }
.params-grid .field { margin-bottom: 8px; }
.full-span { grid-column: span 2; }
.adv-params summary { font-size: 12px; color: #2563eb; cursor: pointer; padding: 4px 0; }
.adv-params + .adv-params { margin-top: 4px; }
.adv-grid { margin-top: 8px; }
.tpl-block { margin-bottom: 10px; padding-bottom: 10px; border-bottom: 1px dashed #e2e8f0; }
.tpl-label { font-size: 12px; font-weight: 500; color: #475569; margin-bottom: 6px; }
.tpl-btns { gap: 6px; }
.tpl-btn { white-space: normal; line-height: 1.3; text-align: left; }
.tpl-active { border-color: #3b82f6 !important; background: #eff6ff !important; color: #1d4ed8 !important; }
.extra-json-input { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; min-width: 0; resize: vertical; margin-top: 8px; }
.overrides-preview { font-size: 11.5px; margin-top: 8px; word-break: break-all; line-height: 1.5; }

.mapping-section { margin-bottom: 14px; }
.mapping-head { justify-content: space-between; gap: 6px; margin-bottom: 8px; }
.mapping-title { font-size: 13px; font-weight: 600; color: #334155; }
.mapping-table { display: flex; flex-direction: column; gap: 6px; }
.mapping-row { display: grid; grid-template-columns: 1fr 16px 1fr 26px; align-items: center; gap: 6px; }
.mapping-cols { font-size: 12px; font-weight: 400; }
.mono-in { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; width: 100%; box-sizing: border-box; }
.mapping-row input:not(.mono-in) { width: 100%; box-sizing: border-box; }
.arrow { color: #94a3b8; font-size: 12px; text-align: center; }
.del-btn { padding: 2px 6px !important; font-size: 14px !important; min-width: 26px; }
.add-row { margin-top: 8px; }
.sm-btn { padding: 4px 10px !important; font-size: 12px !important; min-height: 30px; }

.submit-block { display: flex; flex-direction: column; gap: 8px; }
.submit-btn { width: 100%; justify-content: center; padding: 10px 16px !important; font-size: 14px !important; }
.form-error { margin: 0; color: #b91c1c; font-size: 12.5px; }

.monitor-card { min-height: 620px; }
.monitor-head { align-items: flex-start; }
.title-wrap { gap: 10px; }
.job-title-text { font-size: 15px; font-weight: 600; color: #0f172a; max-width: 360px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.inline-link { text-decoration: none; margin-left: 8px; }

.progress-block { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 12px 14px; margin-bottom: 14px; }
.progress-top { justify-content: space-between; }
.progress-nums { font-size: 13px; font-weight: 600; color: #0f172a; font-variant-numeric: tabular-nums; }
.progress-track { height: 9px; background: #e2e8f0; border-radius: 999px; overflow: hidden; margin: 10px 0 8px; }
.progress-track.small { height: 7px; margin: 0 0 4px; }
.progress-bar { height: 100%; background: linear-gradient(90deg, #2563eb, #3b82f6); border-radius: 999px; transition: width 0.4s ease; }
.progress-foot { justify-content: space-between; font-size: 12px; }
.job-labels-line { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin: -4px 0 14px; font-size: 12px; }
.overrides-text { font-size: 12px; margin: -4px 0 14px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; word-break: break-all; }

.metric-cards { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; margin-bottom: 16px; }
.metric-box { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 10px 12px; }
.metric-box.highlight { background: #f0fdf4; border-color: #bbf7d0; }
.metric-label { font-size: 12px; color: #64748b; margin-bottom: 4px; }
.metric-value { font-size: 20px; font-weight: 700; color: #0f172a; font-variant-numeric: tabular-nums; }
.ok-text { color: #047857; }

.chart-block { margin-bottom: 14px; }
.chart-legend { gap: 14px; margin-bottom: 6px; }
.legend-item { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: #334155; }
.legend-dot { width: 9px; height: 9px; border-radius: 50%; display: inline-block; }
.metric-chart { width: 100%; height: auto; max-height: 240px; background: #fafcff; border: 1px solid #e2e8f0; border-radius: 10px; display: block; }
.chart-empty { padding: 24px 12px; }

.log-pre { margin: 0; background: #0f172a; color: #e2e8f0; padding: 10px 12px; border-radius: 10px; font-size: 11.5px; line-height: 1.55; max-height: 190px; overflow: auto; white-space: pre-wrap; word-break: break-word; }

.monitor-empty { min-height: 560px; display: flex; flex-direction: column; align-items: center; justify-content: center; text-align: center; color: #334155; padding: 24px; }
.monitor-empty .muted { max-width: 380px; font-size: 13px; line-height: 1.7; }
.empty-icon { font-size: 44px; color: #94a3b8; margin-bottom: 8px; }

.field-title { font-size: 13px; font-weight: 500; color: #334155; }
.table-wrap { overflow-x: auto; }
.job-tr { cursor: pointer; }
.job-name { font-weight: 600; color: #0f172a; }
.job-sub { font-size: 12px; margin-top: 2px; }
.ops-row { flex-wrap: nowrap; gap: 6px; }
tr.row-selected td { background: #eff6ff; }

.pub-form { display: flex; flex-direction: column; }
.pub-field { margin-bottom: 14px; }
.radio-line { display: inline-flex; flex-direction: row; align-items: center; gap: 6px; margin-right: 20px; font-weight: 400; }
.radio-line input { width: auto; min-width: 0; margin: 0; }
.pub-map-head { font-size: 12px; margin-bottom: 6px; }
.pub-map-row { display: grid; grid-template-columns: 1fr 20px 1fr 76px 28px; align-items: center; gap: 8px; margin-bottom: 6px; }
.ds-tabs { display: flex; gap: 8px; margin-bottom: 16px; flex-wrap: wrap; border-bottom: 1px solid #e2e8f0; padding-bottom: 10px; }
.ds-tab { border: 1px solid #cbd5e1; background: #f8fafc; color: #334155; border-radius: 8px; padding: 6px 12px; font-size: 13px; cursor: pointer; }
.ds-tab.active { background: #eff6ff; border-color: #60a5fa; color: #1d4ed8; font-weight: 600; }
.ds-hint-box { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px; font-size: 12px; color: #475569; margin-bottom: 12px; }
.ds-hint-box ul { margin: 6px 0 0; padding-left: 18px; line-height: 1.7; }
.ds-hint-text { font-size: 12px; margin: 0 0 12px; }
.ds-action-row { display: flex; justify-content: flex-end; margin-top: 12px; }
.chk-wrap { display: flex; flex-wrap: wrap; gap: 4px 0; }
.chk-line { display: inline-flex; flex-direction: row; align-items: center; gap: 6px; margin-right: 16px; font-weight: 400; font-size: 13px; cursor: pointer; }
.chk-line input { width: auto; min-width: 0; margin: 0; }
.pub-map-row input:not(.mono-in) { width: 100%; box-sizing: border-box; }
.th-in { text-align: center; }
.pub-map-note { font-size: 11.5px; margin-top: 4px; text-align: right; }

@media (max-width: 1200px) {
  .workbench { grid-template-columns: 1fr; }
  .monitor-card { min-height: 0; }
  .monitor-empty { min-height: 280px; }
}
</style>

<template>
  <div class="wf-editor" @keydown.delete="onDeleteKey" tabindex="0">
    <!-- 顶部精简面包屑栏 -->
    <header class="wf-topbar">
      <div class="wf-topbar-left">
        <span class="wf-brand" @click="goBack">Workflow 编排</span>
        <span class="wf-sep">/</span>
        <input
          v-if="editingTitle"
          v-model="wf.name"
          class="wf-title-input"
          @blur="editingTitle = false"
          @keydown.enter="editingTitle = false"
          autofocus
        />
        <span v-else class="wf-title" @click="editingTitle = true" title="点击修改流程名称">{{ wf.name || '未命名流程' }}</span>
        <span class="wf-ver-pill" @click="openVersionModal" title="点击查看历史版本">版本：{{ currentVersionLabel }}</span>
        <button class="wf-icon-btn sm" type="button" @click="openVersionModal" title="配置版本管理">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15.5 14"/></svg>
        </button>
        <span class="wf-scene-switch" role="group" aria-label="流程设备类型">
          <button type="button" class="wf-scene-btn" :class="{ active: wf.device_type === 'camera' }" @click="selectDeviceType('camera')">摄像头</button>
          <button type="button" class="wf-scene-btn" :class="{ active: wf.device_type === 'drone' }" @click="selectDeviceType('drone')">无人机</button>
          <button type="button" class="wf-scene-btn" :class="{ active: wf.device_type === 'server' }" @click="selectDeviceType('server')">服务器</button>
        </span>
        <span v-if="!wf.device_type" class="wf-unset-pill" title="请点击左侧按钮指定该流程面向的设备类型">未指定类型</span>
        <button type="button" class="wf-bind-pill" :class="{ bound: editorBindings.length > 0 }" @click="openEditorBind" :title="editorBindTooltip">
          <span v-if="editorBindings.length">已绑定 {{ editorBindings.length }} 台 · {{ editorBindSummary }}</span>
          <span v-else>+ 绑定设备</span>
        </button>
      </div>
      <div class="wf-topbar-right">
        <span v-if="toast" class="wf-toast" :class="toastKind">{{ toast }}</span>
        <button class="wf-close-btn" type="button" @click="goBack" title="返回列表">×</button>
      </div>
    </header>

    <!-- 主画布区域 -->
    <div class="wf-stage-wrap">
      <!-- 顶部浮动工具栏 -->
      <div class="wf-toolbar">
        <div class="wf-toolbar-group">
          <button class="wf-tool-btn" :class="{ active: leftLibOpen }" type="button" @click="leftLibOpen = !leftLibOpen" title="添加节点组件库">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></svg>
          </button>
          <button class="wf-tool-btn" type="button" :disabled="!canDeleteSelected" @click="deleteSelected" title="删除选中节点或连线">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6M14 11v6"/></svg>
          </button>
          <button class="wf-tool-btn" type="button" @click="zoomBy(0.1)" title="放大">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7"/><line x1="21" y1="21" x2="16.65" y2="16.65"/><line x1="11" y1="8" x2="11" y2="14"/><line x1="8" y1="11" x2="14" y2="11"/></svg>
          </button>
          <button class="wf-tool-btn" type="button" @click="zoomBy(-0.1)" title="缩小">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7"/><line x1="21" y1="21" x2="16.65" y2="16.65"/><line x1="8" y1="11" x2="14" y2="11"/></svg>
          </button>
          <button class="wf-tool-btn" type="button" @click="fitView" title="适配视图">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M8 3H5a2 2 0 0 0-2 2v3m18 0V5a2 2 0 0 0-2-2h-3m0 18h3a2 2 0 0 0 2-2v-3M3 16v3a2 2 0 0 0 2 2h3"/></svg>
          </button>
          <button class="wf-tool-btn" type="button" @click="autoLayout" title="自动整理布局">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="4" width="6" height="6" rx="1"/><rect x="15" y="4" width="6" height="6" rx="1"/><rect x="15" y="14" width="6" height="6" rx="1"/><path d="M9 7h6M12 7v10h3"/></svg>
          </button>
        </div>
        <div class="wf-toolbar-group">
          <button class="wf-tool-btn" :class="{ active: showGrid }" type="button" @click="showGrid = !showGrid" title="切换点阵网格">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="5" cy="5" r="1"/><circle cx="12" cy="5" r="1"/><circle cx="19" cy="5" r="1"/><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="19" r="1"/><circle cx="12" cy="19" r="1"/><circle cx="19" cy="19" r="1"/></svg>
          </button>
          <button class="wf-tool-btn" type="button" @click="saveDraft" title="保存草稿">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z"/><polyline points="17 21 17 13 7 13 7 21"/><polyline points="7 3 7 8 15 8"/></svg>
          </button>
          <button class="wf-tool-btn primary-plus" type="button" @click="openPicker(null)" title="快速选择节点">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>
          </button>
        </div>
      </div>

      <!-- 左侧浮动「添加节点」组件库面板 -->
      <aside v-if="leftLibOpen" class="wf-left-panel" @pointerdown.stop>
        <div class="wf-panel-head">
          <span class="wf-panel-title">添加节点</span>
          <div class="wf-panel-actions">
            <button class="wf-icon-btn sm" type="button" @click="libSearchOpen = !libSearchOpen" title="搜索组件">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7"/><line x1="21" y1="21" x2="16.65" y2="16.65"/></svg>
            </button>
            <button class="wf-icon-btn sm" type="button" @click="leftLibOpen = false" title="关闭">×</button>
          </div>
        </div>
        <div v-if="libSearchOpen" class="wf-lib-search">
          <input v-model="libSearchQuery" placeholder="搜索组件名称或描述..." />
        </div>
        <div class="wf-lib-tabs">
          <button
            v-for="t in libTabs"
            :key="t.key"
            type="button"
            class="wf-lib-tab"
            :class="{ active: activeLibTab === t.key }"
            @click="activeLibTab = t.key"
          >{{ t.label }}</button>
        </div>
        <div class="wf-lib-body">
          <div v-for="grp in groupedLibItems" :key="grp.group" class="wf-lib-group">
            <button type="button" class="wf-lib-group-head" @click="toggleGroup(grp.group)">
              <span>{{ grp.group }}</span>
              <span class="wf-lib-chevron" :class="{ collapsed: collapsedGroups[grp.group] }">⌄</span>
            </button>
            <div v-if="!collapsedGroups[grp.group]" class="wf-lib-list">
              <button
                v-for="item in grp.items"
                :key="item.key"
                type="button"
                class="wf-lib-card"
                @click="addNodeFromCatalog(item, null)"
              >
                <div class="wf-lib-card-title">{{ item.title }}</div>
                <div class="wf-lib-card-desc">{{ item.desc }}</div>
                <span v-if="item.badge" class="wf-lib-badge" :class="item.badge.tone">{{ item.badge.text }}</span>
              </button>
            </div>
          </div>
          <p v-if="!groupedLibItems.length" class="wf-empty-hint">无匹配组件</p>
        </div>
      </aside>

      <!-- 全屏点阵画布 -->
      <div
        ref="canvasEl"
        class="wf-canvas"
        :class="{ dotted: showGrid, panning: isPanning }"
        @pointerdown="onCanvasDown"
        @pointermove="onCanvasMove"
        @pointerup="onCanvasUp"
        @pointercancel="onCanvasCancel"
        @wheel.prevent="onCanvasWheel"
      >
        <div class="wf-viewport" :style="viewportStyle">
          <!-- SVG 连线层 -->
          <svg class="wf-edges-svg" width="4000" height="3000">
            <g v-for="edge in wf.graph.edges" :key="edge.id">
              <path
                :d="edgePath(edge)"
                class="wf-edge-hit"
                @click.stop="selectEdge(edge.id)"
              />
              <path
                :d="edgePath(edge)"
                class="wf-edge-line"
                :class="{ selected: selectedEdgeId === edge.id }"
              />
            </g>
            <path v-if="connectingWirePath" :d="connectingWirePath" class="wf-edge-draft" />
          </svg>

          <!-- 节点卡片层 -->
          <div
            v-for="node in wf.graph.nodes"
            :key="node.id"
            class="wf-node"
            :class="{ selected: selectedNodeId === node.id }"
            :style="{ left: node.position.x + 'px', top: node.position.y + 'px' }"
            @pointerdown.stop="onNodeDown($event, node)"
            @pointerup="onNodeUp($event, node)"
          >
            <!-- 左侧输入端口 -->
            <div
              v-if="portColors(node.type).inPrimary"
              class="wf-port left primary"
              :class="portColors(node.type).inPrimary"
              title="输入端口"
            ></div>
            <div
              v-if="portColors(node.type).inSecondary"
              class="wf-port left secondary"
              :class="portColors(node.type).inSecondary"
              title="辅助结果输入"
            ></div>

            <!-- 卡片三层内容 -->
            <div class="wf-node-head">
              <div class="wf-node-title">{{ displayTitle(node) }}</div>
              <div class="wf-node-summary">{{ paramSummary(node) }}</div>
            </div>
            <div class="wf-node-divider"></div>
            <div class="wf-node-foot">
              <span class="wf-node-tag">
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z"/></svg>
                {{ categoryMeta(node).cat }}
              </span>
              <span class="wf-node-tag">
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 9h6v6H9z"/></svg>
                {{ categoryMeta(node).sub }}
              </span>
            </div>

            <!-- 多规则判断：每条规则一个出口 + 默认出口 -->
            <div v-if="node.type === 'multi_rule'" class="wf-rule-outs">
              <div v-for="o in ruleOutlets(node)" :key="o.handle" class="wf-rule-out">
                <span class="wf-rule-out-label">{{ o.label }}</span>
                <button
                  type="button"
                  class="wf-node-plus rule"
                  :title="'「' + o.label + '」出口：单击选择下游模块；拖到已有节点直接连线，拖到空白处松手后选择模块'"
                  @pointerdown.stop="startConnect($event, node, o.handle)"
                  @click.stop="onPlusClick(node, o.handle)"
                >+</button>
              </div>
            </div>

            <!-- 右侧输出：只有一个蓝色 +，单击选择下游模块；拖到已有节点直接连线，拖到空白处松手后选择模块 -->
            <button
              v-if="!isTerminal(node.type) && node.type !== 'multi_rule'"
              type="button"
              class="wf-node-plus"
              title="单击选择下游模块；拖到已有节点直接连线，拖到空白处松手后选择模块"
              @pointerdown.stop="startConnect($event, node)"
              @click.stop="onPlusClick(node)"
            >+</button>
          </div>
        </div>
      </div>

      <!-- 右侧浮动「选择节点」抽屉 -->
      <aside v-if="pickerOpen" class="wf-right-drawer picker" @pointerdown.stop>
        <div class="wf-drawer-head">
          <span class="wf-drawer-title">选择节点</span>
          <button class="wf-icon-btn sm" type="button" @click="pickerOpen = false">×</button>
        </div>
        <div class="wf-picker-search">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="#9ca3af" stroke-width="2"><circle cx="11" cy="11" r="7"/><line x1="21" y1="21" x2="16.65" y2="16.65"/></svg>
          <input v-model="pickerQuery" placeholder="搜索节点" autofocus />
        </div>
        <div class="wf-picker-list">
          <button
            v-for="item in filteredPickerItems"
            :key="item.key"
            type="button"
            class="wf-picker-card"
            @click="addNodeFromCatalog(item, chainFromNodeId)"
          >
            <div class="wf-picker-card-main">
              <div class="wf-picker-card-title">{{ item.title }}</div>
              <div class="wf-picker-card-desc">{{ item.desc }}</div>
            </div>
            <span class="wf-picker-pill">{{ item.tabLabel }}</span>
          </button>
          <p v-if="!filteredPickerItems.length" class="wf-empty-hint">未找到匹配节点</p>
        </div>
        <div class="wf-picker-foot">
          <button class="wf-btn-ghost" type="button" @click="pickerOpen = false">取消</button>
        </div>
      </aside>

      <!-- 右侧浮动「节点配置抽屉」 -->
      <aside v-else-if="selectedNode" class="wf-right-drawer config" :class="{ wide: selectedNode.type === 'param_judge' || selectedNode.type === 'multi_rule' || selectedNode.type === 'python_post' || selectedNode.type === 'vllm_judge' || selectedNode.type === 'prompt_call' || selectedNode.type === 'metric_threshold' || selectedNode.type === 'severity_map' || selectedNode.type === 'silence_window' }" @pointerdown.stop>
        <div class="wf-drawer-head">
          <span class="wf-drawer-title">{{ displayTitle(selectedNode) }}</span>
          <button class="wf-icon-btn sm" type="button" @click="closeNodeParams">×</button>
        </div>
        <div class="wf-drawer-body">
          <NodeParamsForm
            ref="paramFormRef"
            :key="selectedNode.id"
            :type="selectedNode.type"
            v-model="selectedNode.params"
            :flow-kind="isServerFlow ? 'server' : 'video'"
            :show-fault-correlate="isServerFlow"
            @apply="onParamsApplied"
            @commit="onParamsApplied"
          />
          <div class="wf-node-meta-box">
            <label class="wf-meta-label">节点显示名称
              <input v-model="selectedNode.name" placeholder="留空使用默认组件名" />
            </label>
            <button
              v-if="!isInput(selectedNode.type)"
              class="wf-btn-danger-outline"
              type="button"
              @click="deleteNode(selectedNode.id)"
            >删除该节点</button>
          </div>
        </div>
      </aside>

      <!-- 右下角操作栏 -->
      <div class="wf-bottom-actions">
        <button class="wf-btn-subtle" type="button" :disabled="saving" @click="saveDraft">保存草稿</button>
        <button class="wf-btn-subtle" type="button" :disabled="saving" @click="publishFlow">发布</button>
        <button class="wf-btn-save-ver" type="button" :disabled="saving" @click="openSaveVersionModal">保存版本</button>
      </div>
    </div>

    <!-- 保存新版本弹窗 -->
    <div v-if="saveVerModalOpen" class="wf-modal-mask" @click.self="saveVerModalOpen = false">
      <div class="wf-modal sm" role="dialog" aria-modal="true">
        <div class="wf-modal-head">
          <h3>保存配置版本</h3>
          <button class="wf-icon-btn sm" type="button" @click="saveVerModalOpen = false">×</button>
        </div>
        <div class="wf-modal-body">
          <label class="wf-field">
            <span>版本名称</span>
            <input v-model="newVerName" placeholder="例如：视频版本 / 夜间参数版" />
          </label>
          <label class="wf-field">
            <span>版本说明（可选）</span>
            <textarea v-model="newVerDesc" rows="3" placeholder="记录本次编排或参数调整内容"></textarea>
          </label>
        </div>
        <div class="wf-modal-foot">
          <button class="wf-btn-ghost" type="button" @click="saveVerModalOpen = false">取消</button>
          <button class="wf-btn-primary" type="button" :disabled="saving" @click="confirmSaveVersion">保存版本</button>
        </div>
      </div>
    </div>

    <!-- 「配置版本管理」弹窗 -->
    <div v-if="versionModalOpen" class="wf-modal-mask" @click.self="versionModalOpen = false">
      <div class="wf-modal ver" role="dialog" aria-modal="true" aria-label="配置版本管理">
        <div class="wf-modal-head">
          <h3>配置版本管理</h3>
          <button class="wf-icon-btn sm" type="button" @click="versionModalOpen = false">×</button>
        </div>
        <div class="wf-ver-subhead">
          <span>历史版本</span>
          <span class="wf-ver-count">{{ versions.length }} 个版本</span>
        </div>
        <div class="wf-ver-list">
          <div v-if="versionsLoading" class="wf-empty-hint">加载版本中...</div>
          <div v-else-if="!versions.length" class="wf-empty-hint">暂无历史版本，可点击右下角「保存版本」创建</div>
          <div v-for="v in versions" :key="v.id" class="wf-ver-card">
            <div class="wf-ver-card-main">
              <div v-if="renamingVersionId === v.id" class="wf-ver-rename">
                <input v-model="renameName" placeholder="版本名称" />
                <input v-model="renameDesc" placeholder="版本说明（可选）" />
                <div class="wf-ver-rename-btns">
                  <button class="wf-btn-primary sm" type="button" @click="submitRenameVersion(v)">保存</button>
                  <button class="wf-btn-ghost sm" type="button" @click="renamingVersionId = null">取消</button>
                </div>
              </div>
              <template v-else>
                <div class="wf-ver-card-top">
                  <span class="wf-ver-name">{{ v.name || ('版本 v' + v.version) }}</span>
                  <span v-if="v.is_current" class="wf-ver-current">当前</span>
                  <button class="wf-ver-icon" type="button" title="重命名" @click="startRenameVersion(v)">
                    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>
                  </button>
                  <button
                    v-if="!v.is_current && versions.length > 1"
                    class="wf-ver-icon danger"
                    type="button"
                    title="删除版本"
                    @click="removeVersion(v)"
                  >
                    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/></svg>
                  </button>
                </div>
                <div v-if="v.description" class="wf-ver-desc">{{ v.description }}</div>
                <div class="wf-ver-time">创建于 {{ formatBeijingTime(v.published_at) }}</div>
              </template>
            </div>
            <div class="wf-ver-card-act">
              <button v-if="v.is_current" class="wf-btn-used" type="button" disabled>已使用</button>
              <button v-else class="wf-btn-switch" type="button" @click="switchToVersion(v)">切换</button>
            </div>
          </div>
        </div>
        <div class="wf-modal-foot">
          <button class="wf-btn-ghost" type="button" @click="versionModalOpen = false">关闭</button>
        </div>
      </div>
    </div>
    <!-- 快捷绑定设备弹窗 -->
    <div v-if="editorBindOpen" class="wf-modal-mask" @click.self="editorBindOpen = false">
      <div class="wf-modal">
        <div class="wf-modal-head">
          <span>管理流程绑定设备 · {{ deviceTypeLabel }}</span>
          <button class="wf-icon-btn sm" type="button" @click="editorBindOpen = false">×</button>
        </div>
        <div class="wf-modal-body">
          <p class="wf-bind-hint">通用流程不写死具体设备，通过中间表按设备类型绑定多台设备形成监控组合。</p>
          <div v-if="!editorBindCandidates.length" class="wf-empty-hint">
            当前没有匹配「{{ deviceTypeLabel }}」的设备，请先到设备管理页添加。
          </div>
          <label
            v-for="d in editorBindCandidates"
            :key="d.id"
            class="wf-bind-row"
            :class="{ on: editorBindSelected.includes(d.id) }"
          >
            <input type="checkbox" :value="d.id" v-model="editorBindSelected" />
            <span>{{ d.name }}</span>
            <span class="wf-bind-type">{{ d.type === 'camera' ? '摄像头' : d.type === 'drone' ? '无人机' : '服务器' }}</span>
          </label>
          <div class="wf-bind-footer">
            <button type="button" class="wf-btn-ghost" @click="editorBindOpen = false">取消</button>
            <button type="button" class="wf-btn-primary" :disabled="editorBindSaving" @click="saveEditorBindings">
              {{ editorBindSaving ? '保存中…' : '保存绑定' }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import NodeParamsForm from '../components/NodeParamsForm.vue'
import type { Workflow, WorkflowEdge, WorkflowNode, WorkflowVersion } from '../types'
import {
  type CatalogItem,
  type NodeTab,
  getCatalog,
  isInputNodeType,
  isTerminalNodeType,
  nodeCategoryMeta,
  nodeDisplayTitle,
  nodeParamSummary,
  nodePortColors,
} from '../types/nodeCatalog'

const props = defineProps<{ id: string }>()
const router = useRouter()

const NODE_W = 248
const NODE_H = 114

const wf = ref<Workflow>({
  id: props.id,
  name: '',
  device_type: 'drone',
  version: 1,
  status: 'draft',
  graph: { nodes: [], edges: [] },
})

const editingTitle = ref(false)
const saving = ref(false)
const toast = ref('')
const toastKind = ref<'ok' | 'err'>('ok')
let toastTimer: number | null = null

function showToast(msg: string, kind: 'ok' | 'err' = 'ok') {
  toast.value = msg
  toastKind.value = kind
  if (toastTimer) window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { toast.value = '' }, 3200)
}

// 场景：优先 graph.scene，其次输入节点 params.scene，最后按输入类型 / 设备类型推断（兼容老流程）
const sceneOverride = ref<'video' | 'server' | null>(null)
const scene = computed<'video' | 'server'>(() => {
  if (sceneOverride.value) return sceneOverride.value
  const g: any = wf.value.graph || {}
  if (g.scene === 'server' || g.scene === 'video') return g.scene
  const input = (g.nodes || []).find((n: WorkflowNode) => isInputNodeType(n.type))
  const ps = input?.params?.scene
  if (ps === 'server' || ps === 'video') return ps
  const kind = String(input?.params?.source_kind || '')
  if (kind === 'prometheus' || kind === 'log_collect' || input?.type === 'log_metric_in') return 'server'
  if (kind === 'video_stream' || kind === 'image_file') return 'video'
  return wf.value.device_type === 'server' ? 'server' : 'video'
})
const isServerFlow = computed(() => scene.value === 'server')

function switchScene(next: 'video' | 'server') {
  flushCurrentForm()
  sceneOverride.value = next
  ;(wf.value.graph as any).scene = next
  const input = wf.value.graph.nodes.find((n) => isInputNodeType(n.type))
  if (input) {
    if (!input.params) input.params = {}
    input.params.scene = next
  }
  selectedNodeId.value = null
  activeLibTab.value = 'input'
}
function selectDeviceType(next: 'camera' | 'drone' | 'server') {
  wf.value.device_type = next
  switchScene(next === 'server' ? 'server' : 'video')
}

const deviceTypeLabel = computed(() => {
  switch (wf.value.device_type) {
    case 'server': return '服务器'
    case 'camera': return '摄像头'
    case 'drone': return '无人机'
    default: return '未指定类型'
  }
})

const editorBindings = ref<any[]>([])
const editorDevices = ref<any[]>([])
const editorBindOpen = ref(false)
const editorBindSelected = ref<string[]>([])
const editorBindSaving = ref(false)

const editorBindSummary = computed(() => {
  if (!editorBindings.value.length) return ''
  const first = editorBindings.value[0]
  const name = first.device_name || editorDevices.value.find((d: any) => d.id === first.device_id)?.name || first.device_id?.slice(0, 8) || ''
  return editorBindings.value.length > 1 ? name + ' 等' : name
})
const editorBindTooltip = computed(() => {
  if (!editorBindings.value.length) return '点击为该流程绑定同类型设备'
  const names = editorBindings.value.map((b: any) => b.device_name || editorDevices.value.find((d: any) => d.id === b.device_id)?.name || b.device_id?.slice(0, 8))
  return '已绑定设备组合：' + names.join('、') + '（点击管理）'
})
const editorBindCandidates = computed(() => {
  const dt = wf.value.device_type || ''
  const boundSet = new Set(editorBindings.value.map((b: any) => b.device_id))
  return editorDevices.value.filter((d: any) => !dt || d.type === dt || boundSet.has(d.id))
})

async function loadEditorBindings() {
  try {
    const [bList, dList] = await Promise.all([api.listWorkflowBindings(props.id), api.listDevices()])
    editorBindings.value = Array.isArray(bList) ? bList : []
    editorDevices.value = Array.isArray(dList) ? dList : []
  } catch { /* ignore */ }
}

async function openEditorBind() {
  await loadEditorBindings()
  editorBindSelected.value = editorBindings.value.map((b: any) => b.device_id)
  editorBindOpen.value = true
}

async function saveEditorBindings() {
  editorBindSaving.value = true
  try {
    const want = new Set(editorBindSelected.value)
    const current = await api.listWorkflowBindings(props.id)
    for (const b of current) {
      if (!want.has(b.device_id)) await api.deleteWorkflowBinding(b.id)
    }
    const have = new Set(current.map((b: any) => b.device_id))
    for (const id of editorBindSelected.value) {
      if (!have.has(id)) await api.createWorkflowBinding(props.id, { device_id: id, enabled: true })
    }
    await loadEditorBindings()
    editorBindOpen.value = false
    showToast('绑定设备已更新', 'ok')
  } catch (e: any) {
    showToast(e?.message || '绑定保存失败', 'err')
  } finally {
    editorBindSaving.value = false
  }
}

// 视图与网格
const showGrid = ref(true)
const scale = ref(1)
const pan = reactive({ x: 80, y: 120 })
const canvasEl = ref<HTMLElement | null>(null)
const isPanning = ref(false)
let panStart = { x: 0, y: 0, panX: 0, panY: 0 }

const viewportStyle = computed(() => ({
  transform: `translate(${pan.x}px, ${pan.y}px) scale(${scale.value})`,
}))

// 选中状态
const selectedNodeId = ref<string | null>(null)
const selectedEdgeId = ref<string | null>(null)
const selectedNode = computed(() => wf.value.graph.nodes.find((n) => n.id === selectedNodeId.value) || null)
const canDeleteSelected = computed(() => {
  if (selectedEdgeId.value) return true
  if (selectedNode.value && !isInputNodeType(selectedNode.value.type)) return true
  return false
})

// 左侧浮动「添加节点」组件库
const leftLibOpen = ref(false)
const libSearchOpen = ref(false)
const libSearchQuery = ref('')
const activeLibTab = ref<NodeTab>('input')
const collapsedGroups = reactive<Record<string, boolean>>({})
const libTabs: { key: NodeTab; label: string }[] = [
  { key: 'input', label: '输入' },
  { key: 'infer', label: '推理' },
  { key: 'post', label: '后处理' },
  { key: 'output', label: '输出' },
]

const catalogItems = computed(() => getCatalog(isServerFlow.value))

const groupedLibItems = computed(() => {
  const q = libSearchQuery.value.trim().toLowerCase()
  const list = catalogItems.value.filter((item) => {
    if (q) return item.title.toLowerCase().includes(q) || item.desc.toLowerCase().includes(q)
    return item.tab === activeLibTab.value
  })
  const map = new Map<string, CatalogItem[]>()
  for (const item of list) {
    if (!map.has(item.group)) map.set(item.group, [])
    map.get(item.group)!.push(item)
  }
  return Array.from(map.entries()).map(([group, items]) => ({ group, items }))
})

function toggleGroup(g: string) {
  collapsedGroups[g] = !collapsedGroups[g]
}

// 右侧「选择节点」快捷抽屉
const pickerOpen = ref(false)
const pickerQuery = ref('')
const chainFromNodeId = ref<string | null>(null)
const chainFromHandle = ref<string>('')
const chainDropPos = ref<{ x: number; y: number } | null>(null)

function openPicker(fromId: string | null, handle = '', drop: { x: number; y: number } | null = null) {
  chainFromNodeId.value = fromId
  chainFromHandle.value = handle
  chainDropPos.value = drop
  pickerQuery.value = ''
  pickerOpen.value = true
}

const filteredPickerItems = computed(() => {
  const q = pickerQuery.value.trim().toLowerCase()
  return catalogItems.value.filter((item) => {
    if (item.tab === 'input') return false
    if (!q) return true
    return item.title.toLowerCase().includes(q) || item.desc.toLowerCase().includes(q) || item.tabLabel.includes(q)
  })
})

// 节点拖拽与连线
let draggingNode: WorkflowNode | null = null
let dragOrigin = { mx: 0, my: 0, nx: 0, ny: 0 }

function sanitizeRuleKey(s: string): string {
  return [...s].map((ch) => (ch.codePointAt(0)! > 127 || /[A-Za-z0-9_]/.test(ch) ? ch : '_')).join('')
}
function ruleOutlets(node: WorkflowNode): { handle: string; label: string }[] {
  const rules = Array.isArray(node.params?.rules) ? node.params.rules : []
  const outs = rules.map((r: any, i: number) => {
    const id = sanitizeRuleKey(String(r.id || `r${i + 1}`))
    return { handle: 'rule_' + id, label: `${r.name || '规则 ' + (i + 1)}（P${r.priority ?? 0}）` }
  })
  outs.push({ handle: 'default', label: '默认（都不命中）' })
  return outs
}
// 多规则判断的出口按正常文档流排在卡片内部：页脚底部约 109px，出口区上边框 1px + 内边距 6px，
// 每行 24px，行内端口 top 6px、高 11px，因此第 idx 行端口中心 = 116 + idx*24 + 11.5
const RULE_OUT_FIRST_CENTER = 127.5
const RULE_OUT_ROW_H = 24
function nodeHeight(node: WorkflowNode): number {
  if (node.type !== 'multi_rule') return NODE_H
  // 出口区结束位置 + 底部留白 8px（含下边框）
  return Math.max(NODE_H, 116 + ruleOutlets(node).length * RULE_OUT_ROW_H + 10)
}
function sourcePortY(node: WorkflowNode, handle?: string): number {
  if (node.type === 'multi_rule' && handle) {
    const idx = ruleOutlets(node).findIndex((o) => o.handle === handle)
    if (idx >= 0) return RULE_OUT_FIRST_CENTER + idx * RULE_OUT_ROW_H
  }
  return NODE_H / 2
}
const connectingHandle = ref<string>('')
const connectingFrom = ref<WorkflowNode | null>(null)
const connectMouse = reactive({ x: 0, y: 0 })

const connectingWirePath = computed(() => {
  if (!connectingFrom.value) return ''
  const sx = connectingFrom.value.position.x + NODE_W
  const sy = connectingFrom.value.position.y + sourcePortY(connectingFrom.value, connectingHandle.value)
  const tx = connectMouse.x
  const ty = connectMouse.y
  const dx = Math.max(50, Math.abs(tx - sx) * 0.45)
  return `M ${sx} ${sy} C ${sx + dx} ${sy}, ${tx - dx} ${ty}, ${tx} ${ty}`
})

function displayTitle(node: WorkflowNode) { return nodeDisplayTitle(node, isServerFlow.value) }
function paramSummary(node: WorkflowNode) { return nodeParamSummary(node, isServerFlow.value) }
function categoryMeta(node: WorkflowNode) { return nodeCategoryMeta(node, isServerFlow.value) }
function portColors(type: string) { return nodePortColors(type) }
function isInput(type: string) { return isInputNodeType(type) }
function isTerminal(type: string) { return isTerminalNodeType(type) }

function edgePath(edge: WorkflowEdge): string {
  const src = wf.value.graph.nodes.find((n) => n.id === edge.source)
  const dst = wf.value.graph.nodes.find((n) => n.id === edge.target)
  if (!src || !dst) return ''
  const sx = src.position.x + NODE_W
  const sy = src.position.y + sourcePortY(src, edge.source_handle)
  const tx = dst.position.x
  const ty = dst.position.y + (dst.type === 'label_detect' ? NODE_H * 0.42 : NODE_H / 2)
  const dx = Math.max(60, Math.abs(tx - sx) * 0.48)
  return `M ${sx} ${sy} C ${sx + dx} ${sy}, ${tx - dx} ${ty}, ${tx} ${ty}`
}

function screenToCanvas(clientX: number, clientY: number) {
  const rect = canvasEl.value?.getBoundingClientRect()
  if (!rect) return { x: 0, y: 0 }
  return {
    x: (clientX - rect.left - pan.x) / scale.value,
    y: (clientY - rect.top - pan.y) / scale.value,
  }
}

function onCanvasDown(ev: PointerEvent) {
  if (selectedNodeId.value) flushCurrentForm()
  selectedNodeId.value = null
  selectedEdgeId.value = null
  pickerOpen.value = false
  isPanning.value = true
  panStart = { x: ev.clientX, y: ev.clientY, panX: pan.x, panY: pan.y }
}

function onCanvasMove(ev: PointerEvent) {
  if (draggingNode) {
    draggingNode.position.x = Math.round(dragOrigin.nx + (ev.clientX - dragOrigin.mx) / scale.value)
    draggingNode.position.y = Math.round(dragOrigin.ny + (ev.clientY - dragOrigin.my) / scale.value)
    return
  }
  if (connectingFrom.value) {
    const pt = screenToCanvas(ev.clientX, ev.clientY)
    connectMouse.x = pt.x
    connectMouse.y = pt.y
    return
  }
  if (isPanning.value) {
    pan.x = panStart.panX + (ev.clientX - panStart.x)
    pan.y = panStart.panY + (ev.clientY - panStart.y)
  }
}

function onCanvasUp(ev: PointerEvent) {
  draggingNode = null
  isPanning.value = false
  const from = connectingFrom.value
  if (!from) return
  // 落在已有节点上时 onNodeUp 已经处理并清空 connectingFrom；走到这里说明松手在空白处
  const handle = connectingHandle.value
  const moved = Math.hypot(ev.clientX - connectStartClient.x, ev.clientY - connectStartClient.y)
  connectingFrom.value = null
  connectingLandedOnNode = false
  if (moved < 5) { connectingFrom.value = null; return } // 单击：交给 click 打开「选择节点」
  const pt = screenToCanvas(ev.clientX, ev.clientY)
  openPicker(from.id, handle, { x: pt.x, y: pt.y })
}

function onCanvasCancel() {
  draggingNode = null
  connectingFrom.value = null
  isPanning.value = false
}

function onCanvasWheel(ev: WheelEvent) {
  const delta = ev.deltaY < 0 ? 0.08 : -0.08
  zoomBy(delta)
}

function zoomBy(delta: number) {
  scale.value = Math.min(1.8, Math.max(0.45, Number((scale.value + delta).toFixed(2))))
}

function onNodeDown(ev: PointerEvent, node: WorkflowNode) {
  if (selectedNodeId.value && selectedNodeId.value !== node.id) flushCurrentForm()
  selectedEdgeId.value = null
  selectedNodeId.value = node.id
  pickerOpen.value = false
  draggingNode = node
  dragOrigin = { mx: ev.clientX, my: ev.clientY, nx: node.position.x, ny: node.position.y }
}

function onWindowPointerMove(ev: PointerEvent) {
  if (draggingNode || connectingFrom.value || isPanning.value) onCanvasMove(ev)
}
function onWindowPointerUp(ev: PointerEvent) {
  draggingNode = null
  isPanning.value = false
  if (!connectingFrom.value) return
  const target = ev.target as Node | null
  if (target && canvasEl.value && canvasEl.value.contains(target)) return
  onCanvasUp(ev)
}
function onWindowPointerCancel() {
  onCanvasCancel()
}

function onNodeUp(_ev: PointerEvent, target: WorkflowNode) {
  if (connectingFrom.value && connectingFrom.value.id !== target.id) {
    tryConnect(connectingFrom.value, target, connectingHandle.value)
    connectingLandedOnNode = true
    connectingFrom.value = null
  }
  draggingNode = null
}

let connectStartClient = { x: 0, y: 0 }
let connectingLandedOnNode = false

function onPlusClick(node: WorkflowNode, handle = '') {
  // 拖到已有节点完成连线后不再弹窗；拖到空白处已在 onCanvasUp 里弹窗
  if (connectingLandedOnNode) { connectingLandedOnNode = false; connectingFrom.value = null; return }
  connectingFrom.value = null
  if (pickerOpen.value && chainFromNodeId.value === node.id && (chainFromHandle.value || '') === (handle || '')) return
  openPicker(node.id, handle)
}

function startConnect(ev: PointerEvent, node: WorkflowNode, handle = '') {
  connectingFrom.value = node
  connectingHandle.value = handle
  connectingLandedOnNode = false
  connectStartClient = { x: ev.clientX, y: ev.clientY }
  const pt = screenToCanvas(ev.clientX, ev.clientY)
  connectMouse.x = pt.x
  connectMouse.y = pt.y
}

function hasAlgoUpstream(nodeId: string, seen = new Set<string>()): boolean {
  if (seen.has(nodeId)) return false
  seen.add(nodeId)
  const n = wf.value.graph.nodes.find((x) => x.id === nodeId)
  if (n?.type === 'label_detect') return true
  for (const e of wf.value.graph.edges) {
    if (e.target === nodeId && hasAlgoUpstream(e.source, seen)) return true
  }
  return false
}

function canReachNode(fromId: string, toId: string): boolean {
  if (fromId === toId) return true
  const seen = new Set<string>([fromId])
  const queue = [fromId]
  while (queue.length) {
    const cur = queue.shift()!
    for (const e of wf.value.graph.edges) {
      if (e.source !== cur) continue
      if (e.target === toId) return true
      if (!seen.has(e.target)) {
        seen.add(e.target)
        queue.push(e.target)
      }
    }
  }
  return false
}

function tryConnect(src: WorkflowNode, dst: WorkflowNode, handle = ''): boolean {
  if (isInputNodeType(dst.type)) { showToast('不能连线指向输入源', 'err'); return false }
  if (isTerminalNodeType(src.type)) { showToast('输出节点不能再连接下游', 'err'); return false }
  if (wf.value.graph.edges.some((e) => e.source === src.id && e.target === dst.id && (e.source_handle || '') === (handle || ''))) {
    showToast('重复连线：该出口到目标节点的连线已存在', 'err')
    return false
  }
  if (src.id === dst.id || canReachNode(dst.id, src.id)) {
    showToast('该连线会形成环路，流程图不允许循环连接', 'err')
    return false
  }
  if (dst.type === 'label_detect' && hasAlgoUpstream(src.id)) {
    showToast('推理节点后面不能再接推理节点，请从输入源分叉', 'err')
    return false
  }
  const edge: WorkflowEdge = {
    id: `e-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
    source: src.id,
    target: dst.id,
  }
  if (handle) edge.source_handle = handle
  wf.value.graph.edges.push(edge)
  return true
}

function addNodeFromCatalog(item: CatalogItem, fromNodeId: string | null) {
  if (isInputNodeType(item.type) && wf.value.graph.nodes.some((n) => isInputNodeType(n.type))) {
    showToast('一条流程只能有一个输入源节点', 'err')
    return
  }
  const fromNode = fromNodeId ? wf.value.graph.nodes.find((n) => n.id === fromNodeId) : null
  if (fromNode && item.type === 'label_detect' && hasAlgoUpstream(fromNode.id)) {
    showToast('推理节点后面不能再接推理节点，请从输入源分叉', 'err')
    return
  }

  let x = 360
  let y = 180
  if (fromNode && chainDropPos.value) {
    // 从 + 拖到空白处：新模块放在松手位置附近，左侧输入口对准松手点
    x = Math.round(chainDropPos.value.x + 6)
    y = Math.round(chainDropPos.value.y - 50)
  } else if (fromNode) {
    const siblings = wf.value.graph.edges.filter((e) => e.source === fromNode.id).length
    x = fromNode.position.x + 330
    y = fromNode.position.y + siblings * 150 - (siblings > 0 ? 60 : 0)
  } else if (wf.value.graph.nodes.length > 0) {
    const maxX = Math.max(...wf.value.graph.nodes.map((n) => n.position.x))
    const avgY = wf.value.graph.nodes.reduce((s, n) => s + n.position.y, 0) / wf.value.graph.nodes.length
    x = maxX + 320
    y = Math.round(avgY)
  }

  const newNode: WorkflowNode = {
    id: `n-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
    type: item.type,
    name: item.title,
    params: item.defaultParams(),
    position: { x, y },
  }
  wf.value.graph.nodes.push(newNode)
  if (fromNode) {
    const handle = chainFromHandle.value || (fromNode.type === 'multi_rule' ? 'default' : '')
    tryConnect(fromNode, newNode, handle)
  }
  chainDropPos.value = null
  pickerOpen.value = false
  if (selectedNodeId.value && selectedNodeId.value !== newNode.id) flushCurrentForm()
  selectedNodeId.value = newNode.id
  selectedEdgeId.value = null
}

function selectEdge(id: string) {
  if (selectedNodeId.value) flushCurrentForm()
  selectedEdgeId.value = id
  selectedNodeId.value = null
}

function deleteNode(id: string) {
  const n = wf.value.graph.nodes.find((x) => x.id === id)
  if (!n || isInputNodeType(n.type)) { showToast('输入源节点不可删除', 'err'); return }
  wf.value.graph.nodes = wf.value.graph.nodes.filter((x) => x.id !== id)
  wf.value.graph.edges = wf.value.graph.edges.filter((e) => e.source !== id && e.target !== id)
  if (selectedNodeId.value === id) selectedNodeId.value = null
}

function deleteSelected() {
  if (selectedEdgeId.value) {
    wf.value.graph.edges = wf.value.graph.edges.filter((e) => e.id !== selectedEdgeId.value)
    selectedEdgeId.value = null
    return
  }
  if (selectedNodeId.value) deleteNode(selectedNodeId.value)
}

function onDeleteKey(ev: KeyboardEvent) {
  const tag = (ev.target as HTMLElement)?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
  deleteSelected()
}

function autoLayout() {
  const nodes = wf.value.graph.nodes
  if (!nodes.length) return
  const edges = wf.value.graph.edges
  const indeg = new Map<string, number>()
  const adj = new Map<string, string[]>()
  for (const n of nodes) { indeg.set(n.id, 0); adj.set(n.id, []) }
  for (const e of edges) {
    if (adj.has(e.source) && indeg.has(e.target)) {
      adj.get(e.source)!.push(e.target)
      indeg.set(e.target, (indeg.get(e.target) || 0) + 1)
    }
  }
  const layer = new Map<string, number>()
  const queue = nodes.filter((n) => (indeg.get(n.id) || 0) === 0).map((n) => n.id)
  for (const id of queue) layer.set(id, 0)
  while (queue.length) {
    const u = queue.shift()!
    const lu = layer.get(u) || 0
    for (const v of adj.get(u) || []) {
      layer.set(v, Math.max(layer.get(v) || 0, lu + 1))
      indeg.set(v, (indeg.get(v) || 1) - 1)
      if ((indeg.get(v) || 0) <= 0) queue.push(v)
    }
  }
  for (let pass = 0; pass < nodes.length; pass++) {
    const pending = nodes.filter((n) => !layer.has(n.id))
    if (!pending.length) break
    let progressed = false
    for (const n of pending) {
      const predLayers = edges.filter((e) => e.target === n.id && layer.has(e.source)).map((e) => layer.get(e.source)!)
      if (predLayers.length) {
        layer.set(n.id, Math.max(...predLayers) + 1)
        progressed = true
      }
    }
    if (!progressed) layer.set(pending[0].id, 0)
  }
  const cols = new Map<number, WorkflowNode[]>()
  for (const n of nodes) {
    const c = layer.get(n.id) ?? 0
    if (!cols.has(c)) cols.set(c, [])
    cols.get(c)!.push(n)
  }
  const gapY = 48
  const colHeights = new Map<number, number>()
  for (const [c, list] of cols.entries()) {
    const totalH = list.reduce((sum, n) => sum + nodeHeight(n), 0) + gapY * Math.max(0, list.length - 1)
    colHeights.set(c, totalH)
  }
  const maxColH = Math.max(...Array.from(colHeights.values()), 1)
  for (const [c, list] of cols.entries()) {
    let y = 40 + (maxColH - (colHeights.get(c) || 0)) / 2
    for (const n of list) {
      n.position = {
        x: 60 + c * 330,
        y: Math.round(y),
      }
      y += nodeHeight(n) + gapY
    }
  }
  fitView()
}

function fitView() {
  const nodes = wf.value.graph.nodes
  const rect = canvasEl.value?.getBoundingClientRect()
  if (!nodes.length || !rect) return
  const minX = Math.min(...nodes.map((n) => n.position.x))
  const maxX = Math.max(...nodes.map((n) => n.position.x + NODE_W))
  const minY = Math.min(...nodes.map((n) => n.position.y))
  const maxY = Math.max(...nodes.map((n) => n.position.y + nodeHeight(n)))
  const gw = Math.max(1, maxX - minX)
  const gh = Math.max(1, maxY - minY)
  const padX = 120
  const padY = 120
  const s = Math.min(1.05, Math.max(0.55, Math.min((rect.width - padX * 2) / gw, (rect.height - padY * 2) / gh)))
  scale.value = Number(s.toFixed(2))
  pan.x = Math.round((rect.width - gw * scale.value) / 2 - minX * scale.value)
  pan.y = Math.round((rect.height - gh * scale.value) / 2 - minY * scale.value)
}

const paramFormRef = ref<{ apply: () => void } | null>(null)
let flushingForm = false

function flushCurrentForm() {
  if (!paramFormRef.value) return
  flushingForm = true
  try {
    paramFormRef.value.apply()
  } finally {
    flushingForm = false
  }
}
function closeNodeParams() {
  flushCurrentForm()
  selectedNodeId.value = null
}
function pruneStaleRuleEdges() {
  const nodesById = new Map(wf.value.graph.nodes.map((n) => [n.id, n]))
  wf.value.graph.edges = wf.value.graph.edges.filter((e) => {
    const src = nodesById.get(e.source)
    if (!src || src.type !== 'multi_rule') return true
    const h = e.source_handle || ''
    if (!h.startsWith('rule_')) return true
    const valid = new Set(ruleOutlets(src).map((o) => o.handle))
    return valid.has(h)
  })
}

let savedSnapshot = ''
function snapshotOf(w: Workflow): string {
  return JSON.stringify({ name: w.name, device_type: w.device_type, graph: w.graph })
}
function markSavedSnapshot() {
  savedSnapshot = snapshotOf(wf.value)
}

function onParamsApplied() {
  pruneStaleRuleEdges()
  if (!flushingForm) showToast('节点参数已更新（记得保存草稿或版本）')
}

async function saveDraft() {
  flushCurrentForm()
  saving.value = true
  try {
    const out = await api.saveWorkflow(wf.value)
    wf.value = out
    markSavedSnapshot()
    showToast('草稿已保存')
  } catch (e: any) {
    showToast(e?.message || '保存失败', 'err')
  } finally {
    saving.value = false
  }
}

async function publishFlow() {
  flushCurrentForm()
  saving.value = true
  try {
    await api.saveWorkflow(wf.value)
    const out = await api.publishWorkflow(props.id)
    wf.value = out
    markSavedSnapshot()
    await Promise.all([loadVersions(), loadEditorBindings()])
    showToast('流程已发布')
  } catch (e: any) {
    showToast(e?.message || '发布失败', 'err')
  } finally {
    saving.value = false
  }
}

// --- 配置版本管理 ---
const versions = ref<WorkflowVersion[]>([])
const versionsLoading = ref(false)
const versionModalOpen = ref(false)
const saveVerModalOpen = ref(false)
const newVerName = ref('')
const newVerDesc = ref('')
const renamingVersionId = ref<string | null>(null)
const renameName = ref('')
const renameDesc = ref('')

const currentVersionLabel = computed(() => {
  const pubVers = versions.value
    .filter((v: any) => v.published_at && !String(v.published_at).startsWith('0001'))
    .sort((a: any, b: any) => b.version - a.version)
  const latestPub = pubVers[0]
  if (wf.value.status === 'published' && latestPub) return `v${latestPub.version} · 已发布`
  if (latestPub) return `草稿 v${wf.value.version || 1}（线上 v${latestPub.version}）`
  return `v${wf.value.version || 1} · 草稿`
})

async function loadVersions() {
  versionsLoading.value = true
  try {
    const list = await api.listWorkflowVersions(props.id)
    versions.value = Array.isArray(list) ? list : []
  } catch {
    versions.value = []
  } finally {
    versionsLoading.value = false
  }
}

async function openVersionModal() {
  versionModalOpen.value = true
  await loadVersions()
}

function openSaveVersionModal() {
  const nextV = Math.max(wf.value.version || 0, ...versions.value.map((v) => v.version)) + 1
  newVerName.value = `版本 v${nextV}`
  newVerDesc.value = ''
  saveVerModalOpen.value = true
}

async function confirmSaveVersion() {
  flushCurrentForm()
  saving.value = true
  try {
    await api.createWorkflowVersion(props.id, {
      name: newVerName.value.trim() || `版本 v${(wf.value.version || 1) + 1}`,
      description: newVerDesc.value.trim(),
      graph: wf.value.graph,
    })
    saveVerModalOpen.value = false
    const latest = await api.getWorkflow(props.id)
    wf.value = latest
    markSavedSnapshot()
    await loadVersions()
    showToast('新版本已保存')
  } catch (e: any) {
    showToast(e?.message || '保存版本失败', 'err')
  } finally {
    saving.value = false
  }
}

async function switchToVersion(v: WorkflowVersion) {
  if (!window.confirm('切换版本会用所选历史版本覆盖当前画布草稿，未保存的修改将丢失。确认切换？')) return
  try {
    const res = await api.switchWorkflowVersion(props.id, v.id)
    sceneOverride.value = null
    if (res?.workflow) {
      wf.value = res.workflow
    } else {
      wf.value = await api.getWorkflow(props.id)
    }
    selectedNodeId.value = null
    selectedEdgeId.value = null
    markSavedSnapshot()
    await loadVersions()
    fitView()
    showToast(`已切换至「${v.name || 'v' + v.version}」`)
  } catch (e: any) {
    showToast(e?.message || '切换版本失败', 'err')
  }
}

function startRenameVersion(v: WorkflowVersion) {
  renamingVersionId.value = v.id
  renameName.value = v.name || `版本 v${v.version}`
  renameDesc.value = v.description || ''
}

async function submitRenameVersion(v: WorkflowVersion) {
  try {
    await api.updateWorkflowVersion(props.id, v.id, {
      name: renameName.value.trim(),
      description: renameDesc.value.trim(),
    })
    renamingVersionId.value = null
    await loadVersions()
    showToast('版本名称已更新')
  } catch (e: any) {
    showToast(e?.message || '修改失败', 'err')
  }
}

async function removeVersion(v: WorkflowVersion) {
  try {
    await api.deleteWorkflowVersion(props.id, v.id)
    await loadVersions()
    showToast('历史版本已删除')
  } catch (e: any) {
    showToast(e?.message || '删除失败', 'err')
  }
}

function formatBeijingTime(iso?: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const fmt = new Intl.DateTimeFormat('zh-CN', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
  return fmt.format(d).split('/').join('-')
}

function goBack() {
  flushCurrentForm()
  if (snapshotOf(wf.value) !== savedSnapshot && !window.confirm('当前有未保存的画布修改，离开后修改将丢失。确认返回列表？')) return
  router.push('/workflows')
}

onMounted(() => {
  window.addEventListener('pointermove', onWindowPointerMove)
  window.addEventListener('pointerup', onWindowPointerUp)
  window.addEventListener('pointercancel', onWindowPointerCancel)
})
onBeforeUnmount(() => {
  window.removeEventListener('pointermove', onWindowPointerMove)
  window.removeEventListener('pointerup', onWindowPointerUp)
  window.removeEventListener('pointercancel', onWindowPointerCancel)
})

onMounted(async () => {
  try {
    const data = await api.getWorkflow(props.id)
    if (!data.graph) data.graph = { nodes: [], edges: [] }
    if (!Array.isArray(data.graph.nodes)) data.graph.nodes = []
    if (!Array.isArray(data.graph.edges)) data.graph.edges = []
    for (const n of data.graph.nodes) {
      if (!n.position) n.position = { x: 100, y: 180 }
      if (!n.params) n.params = {}
    }
    wf.value = data
    markSavedSnapshot()
    await Promise.all([loadVersions(), loadEditorBindings()])
    requestAnimationFrame(() => fitView())
  } catch (e: any) {
    showToast(e?.message || '流程加载失败', 'err')
  }
})
</script>

<style scoped>
.wf-editor { display: flex; flex-direction: column; width: 100vw; height: 100vh; overflow: hidden; background: #f7f8fa; color: #111827; outline: none; font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif; }

/* 顶部面包屑栏 */
.wf-topbar { height: 46px; background: #ffffff; border-bottom: 1px solid #eef0f4; display: flex; align-items: center; justify-content: space-between; padding: 0 16px; flex-shrink: 0; z-index: 30; }
.wf-topbar-left { display: flex; align-items: center; gap: 8px; }
.wf-brand { font-size: 13px; font-weight: 600; color: #111827; cursor: pointer; }
.wf-brand:hover { color: #2563eb; }
.wf-sep { color: #cbd5e1; font-size: 13px; }
.wf-title { font-size: 13px; color: #374151; cursor: pointer; padding: 2px 6px; border-radius: 6px; }
.wf-title:hover { background: #f3f4f6; }
.wf-title-input { font-size: 13px; border: 1px solid #2563eb; border-radius: 6px; padding: 2px 8px; outline: none; width: 220px; }
.wf-ver-pill { font-size: 11px; color: #4b5563; background: #f3f4f6; border-radius: 999px; padding: 3px 10px; cursor: pointer; transition: background 0.15s; }
.wf-ver-pill:hover { background: #e5e7eb; }
.wf-device-pill { font-size: 11px; color: #2563eb; background: #eff6ff; border-radius: 999px; padding: 2px 8px; }
.wf-topbar-right { display: flex; align-items: center; gap: 10px; }
.wf-toast { font-size: 12px; padding: 4px 10px; border-radius: 8px; }
.wf-toast.ok { background: #ecfdf5; color: #059669; }
.wf-toast.err { background: #fef2f2; color: #dc2626; }
.wf-close-btn { border: none; background: transparent; font-size: 20px; color: #6b7280; cursor: pointer; width: 28px; height: 28px; border-radius: 6px; display: grid; place-items: center; }
.wf-close-btn:hover { background: #f3f4f6; color: #111827; }

/* 主画布容器 */
.wf-stage-wrap { position: relative; flex: 1; overflow: hidden; }

/* 顶部浮动工具栏 */
.wf-toolbar { position: absolute; top: 12px; left: 16px; right: 16px; display: flex; align-items: center; justify-content: space-between; pointer-events: none; z-index: 20; }
.wf-toolbar-group { display: flex; align-items: center; gap: 8px; pointer-events: auto; }
.wf-tool-btn { width: 32px; height: 32px; border: 1px solid transparent; border-radius: 8px; background: rgba(255,255,255,0.85); color: #3b82f6; display: grid; place-items: center; cursor: pointer; transition: all 0.15s; backdrop-filter: blur(4px); }
.wf-tool-btn:hover:not(:disabled) { background: #eff6ff; border-color: #bfdbfe; }
.wf-tool-btn.active { background: #dbeafe; color: #1d4ed8; border-color: #93c5fd; }
.wf-tool-btn:disabled { opacity: 0.35; cursor: not-allowed; }
.wf-tool-btn.primary-plus { background: #dbeafe; color: #2563eb; border-color: #bfdbfe; }
.wf-tool-btn.primary-plus:hover { background: #2563eb; color: #ffffff; border-color: #2563eb; }

/* 全屏画布 */
.wf-canvas { width: 100%; height: 100%; position: relative; overflow: hidden; cursor: grab; background-color: #f7f8fa; user-select: none; }
.wf-canvas.panning { cursor: grabbing; }
.wf-canvas.dotted { background-image: radial-gradient(#d5dce6 1.2px, transparent 1.2px); background-size: 20px 20px; }
.wf-viewport { position: absolute; top: 0; left: 0; transform-origin: 0 0; }
.wf-edges-svg { position: absolute; top: 0; left: 0; overflow: visible; pointer-events: none; }
.wf-edge-hit { fill: none; stroke: transparent; stroke-width: 14; pointer-events: stroke; cursor: pointer; }
.wf-edge-line { fill: none; stroke: #b8c2d1; stroke-width: 1.8; transition: stroke 0.15s; }
.wf-edge-line.selected { stroke: #2563eb; stroke-width: 2.4; }
.wf-edge-draft { fill: none; stroke: #3b82f6; stroke-width: 2; stroke-dasharray: 6 4; }

/* 三层精简节点卡片 */
.wf-node { position: absolute; width: 248px; min-height: 112px; background: #ffffff; border: 1.5px solid #e8ecf2; border-radius: 14px; box-shadow: 0 6px 20px rgba(15, 23, 42, 0.05); cursor: move; transition: border-color 0.15s, box-shadow 0.15s; }
.wf-node:hover { box-shadow: 0 8px 24px rgba(15, 23, 42, 0.09); }
.wf-node.selected { border-color: #2563eb; box-shadow: 0 0 0 3px rgba(37, 99, 235, 0.12), 0 8px 24px rgba(37, 99, 235, 0.08); }
.wf-node-head { padding: 14px 16px 11px; }
.wf-node-title { font-size: 15px; font-weight: 600; color: #111827; line-height: 1.35; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.wf-node-summary { font-size: 12px; color: #6b7280; margin-top: 4px; }
.wf-node-divider { height: 1px; background: #f1f3f7; }
.wf-node-foot { padding: 10px 16px 12px; display: flex; align-items: center; gap: 12px; }
.wf-node-tag { display: inline-flex; align-items: center; gap: 4px; font-size: 12px; color: #64748b; }

/* 分色类型化端口 */
.wf-port { position: absolute; width: 11px; height: 11px; border-radius: 50%; border: 2px solid #ffffff; box-shadow: 0 0 0 1px rgba(15,23,42,0.1); cursor: crosshair; }
.wf-port.purple { background: #4f46e5; }
.wf-port.green { background: #22c55e; }
.wf-port.left.primary { left: -6px; top: 44px; }
.wf-port.left.secondary { left: -6px; top: 68px; }
.wf-port.right { right: -6px; top: 51px; }
.wf-rule-outs { border-top: 1px dashed #e5e7eb; margin: 0; padding: 6px 0 0; }
.wf-rule-out { position: relative; height: 24px; display: flex; align-items: center; justify-content: flex-start; padding: 0 18px 0 16px; box-sizing: border-box; }
.wf-rule-out:nth-child(odd) { background: #f8fafc; }
.wf-rule-out-label { display: block; min-width: 0; flex: 1; font-size: 12px; color: #334155; background: transparent; padding: 0; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.wf-port.right.rule { top: 6px; right: -18px; }
.wf-port.gray { background: #94a3b8; }
/* 右侧唯一的蓝色 +：骑在卡片右边缘上，取代原来的绿色输出接点 */
.wf-node-plus { position: absolute; right: -11px; top: 46px; width: 20px; height: 20px; padding: 0; border-radius: 50%; border: 1.5px solid #2563eb; background: #2563eb; color: #ffffff; font-size: 14px; line-height: 1; display: grid; place-items: center; cursor: crosshair; opacity: 1; transition: background 0.15s, box-shadow 0.15s; box-shadow: 0 0 0 2px #ffffff, 0 2px 6px rgba(37,99,235,0.25); z-index: 3; touch-action: none; }
.wf-node-plus:hover { background: #1d4ed8; border-color: #1d4ed8; box-shadow: 0 0 0 2px #ffffff, 0 0 0 5px rgba(37,99,235,0.18); }
.wf-rule-out .wf-node-plus.rule { right: -11px; top: 2px; width: 20px; height: 20px; }

/* 左侧浮动「添加节点」组件库面板 */
.wf-left-panel { position: absolute; top: 54px; left: 16px; bottom: 16px; width: 256px; background: #ffffff; border: 1px solid #eef0f4; border-radius: 14px; box-shadow: 0 10px 30px rgba(15, 23, 42, 0.08); display: flex; flex-direction: column; z-index: 25; overflow: hidden; }
.wf-panel-head { display: flex; align-items: center; justify-content: space-between; padding: 14px 14px 8px; }
.wf-panel-title { font-size: 14px; font-weight: 600; color: #111827; }
.wf-panel-actions { display: flex; align-items: center; gap: 4px; }
.wf-lib-search { padding: 0 12px 8px; }
.wf-lib-search input { width: 100%; border: 1px solid #3b82f6; border-radius: 8px; padding: 6px 10px; font-size: 12px; outline: none; box-sizing: border-box; }
.wf-lib-tabs { display: flex; border-bottom: 1px solid #f1f3f7; padding: 0 10px; gap: 4px; }
.wf-lib-tab { flex: 1; border: none; background: transparent; padding: 8px 4px; font-size: 12px; color: #6b7280; cursor: pointer; border-bottom: 2px solid transparent; transition: all 0.15s; }
.wf-lib-tab.active { color: #2563eb; font-weight: 600; border-bottom-color: #2563eb; }
.wf-lib-body { flex: 1; overflow-y: auto; padding: 8px 12px 14px; }
.wf-lib-group { margin-bottom: 10px; }
.wf-lib-group-head { width: 100%; border: none; background: transparent; display: flex; align-items: center; justify-content: space-between; padding: 6px 2px; font-size: 12px; font-weight: 600; color: #374151; cursor: pointer; }
.wf-lib-chevron { font-size: 14px; color: #9ca3af; transition: transform 0.15s; }
.wf-lib-chevron.collapsed { transform: rotate(-90deg); }
.wf-lib-list { display: flex; flex-direction: column; gap: 8px; margin-top: 4px; }
.wf-lib-card { text-align: left; border: 1px solid transparent; background: #f5f6f8; border-radius: 10px; padding: 10px 12px; cursor: pointer; transition: all 0.15s; }
.wf-lib-card:hover { background: #eff6ff; border-color: #93c5fd; }
.wf-lib-card-title { font-size: 13px; font-weight: 600; color: #1f2937; }
.wf-lib-card-desc { font-size: 11px; color: #6b7280; margin-top: 3px; line-height: 1.4; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.wf-lib-badge { display: inline-block; margin-top: 6px; font-size: 10px; font-weight: 500; padding: 2px 7px; border-radius: 5px; }
.wf-lib-badge.blue { background: #dbeafe; color: #2563eb; }
.wf-lib-badge.purple { background: #f3e8ff; color: #7c3aed; }

/* 右侧浮动抽屉（选择节点 & 节点配置） */
.wf-right-drawer.wide { width: 560px; }
.wf-right-drawer { position: absolute; top: 54px; right: 16px; bottom: 58px; width: 356px; background: #ffffff; border: 1px solid #eef0f4; border-radius: 14px; box-shadow: 0 12px 32px rgba(15, 23, 42, 0.10); display: flex; flex-direction: column; z-index: 25; overflow: hidden; }
.wf-drawer-head { display: flex; align-items: center; justify-content: space-between; padding: 14px 16px 12px; border-bottom: 1px solid #f1f3f7; flex-shrink: 0; }
.wf-drawer-title { font-size: 14px; font-weight: 600; color: #111827; }
.wf-drawer-body { flex: 1; overflow-y: auto; padding: 14px 16px; }
.wf-node-meta-box { margin-top: 16px; padding-top: 14px; border-top: 1px solid #f1f3f7; display: flex; flex-direction: column; gap: 10px; }
.wf-meta-label { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: #6b7280; }
.wf-meta-label input { border: 1px solid #d1d5db; border-radius: 8px; padding: 7px 10px; font-size: 13px; color: #111827; }
.wf-btn-danger-outline { border: 1px solid #fecaca; background: #fff5f5; color: #dc2626; border-radius: 8px; padding: 7px 12px; font-size: 12px; cursor: pointer; }
.wf-btn-danger-outline:hover { background: #fee2e2; }

/* 选择节点抽屉 */
.wf-picker-search { margin: 12px 14px 8px; display: flex; align-items: center; gap: 8px; border: 1.5px solid #2563eb; border-radius: 10px; padding: 7px 10px; background: #ffffff; }
.wf-picker-search input { border: none; outline: none; flex: 1; font-size: 13px; color: #111827; }
.wf-picker-list { flex: 1; overflow-y: auto; padding: 6px 14px; display: flex; flex-direction: column; gap: 8px; }
.wf-picker-card { display: flex; align-items: center; justify-content: space-between; gap: 10px; text-align: left; background: #ffffff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 11px 12px; cursor: pointer; transition: all 0.15s; }
.wf-picker-card:hover { border-color: #2563eb; background: #f8fbff; }
.wf-picker-card-main { min-width: 0; flex: 1; }
.wf-picker-card-title { font-size: 13px; font-weight: 600; color: #111827; }
.wf-picker-card-desc { font-size: 11px; color: #9ca3af; margin-top: 2px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.wf-picker-pill { font-size: 11px; color: #6b7280; background: #f3f4f6; border-radius: 999px; padding: 3px 9px; flex-shrink: 0; }
.wf-picker-foot { padding: 10px 14px; border-top: 1px solid #f1f3f7; display: flex; justify-content: flex-end; }

/* 右下角按钮 */
.wf-bottom-actions { position: absolute; right: 16px; bottom: 14px; display: flex; align-items: center; gap: 8px; z-index: 20; }
.wf-btn-subtle { border: 1px solid #e2e8f0; background: #ffffff; color: #475569; border-radius: 8px; padding: 6px 14px; font-size: 12px; font-weight: 500; cursor: pointer; box-shadow: 0 2px 6px rgba(15,23,42,0.04); }
.wf-btn-subtle:hover { border-color: #cbd5e1; color: #111827; }
.wf-btn-save-ver { border: 1.5px solid #2563eb; background: #ffffff; color: #2563eb; border-radius: 8px; padding: 6px 16px; font-size: 12px; font-weight: 600; cursor: pointer; box-shadow: 0 2px 8px rgba(37,99,235,0.10); }
.wf-btn-save-ver:hover { background: #2563eb; color: #ffffff; }

/* 图标按钮 & 弹窗 */
.wf-icon-btn { border: none; background: transparent; color: #6b7280; cursor: pointer; border-radius: 6px; display: grid; place-items: center; }
.wf-icon-btn.sm { width: 26px; height: 26px; font-size: 17px; }
.wf-icon-btn:hover { background: #f3f4f6; color: #111827; }
.wf-empty-hint { text-align: center; font-size: 12px; color: #9ca3af; padding: 24px 12px; }

.wf-modal-mask { position: fixed; inset: 0; background: rgba(15, 23, 42, 0.35); display: grid; place-items: center; z-index: 100; }
.wf-modal { background: #ffffff; border-radius: 14px; box-shadow: 0 20px 50px rgba(15, 23, 42, 0.18); display: flex; flex-direction: column; max-height: 80vh; overflow: hidden; }
.wf-modal.sm { width: 420px; }
.wf-modal.ver { width: 520px; }
.wf-modal-head { display: flex; align-items: center; justify-content: space-between; padding: 16px 20px 12px; }
.wf-modal-head h3 { margin: 0; font-size: 15px; font-weight: 600; color: #111827; }
.wf-modal-body { padding: 4px 20px 16px; display: flex; flex-direction: column; gap: 12px; }
.wf-field { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: #374151; }
.wf-field input, .wf-field textarea { border: 1px solid #d1d5db; border-radius: 8px; padding: 8px 10px; font-size: 13px; color: #111827; outline: none; }
.wf-field input:focus, .wf-field textarea:focus { border-color: #2563eb; }
.wf-modal-foot { padding: 12px 20px 16px; display: flex; justify-content: flex-end; gap: 8px; }

.wf-btn-ghost { border: 1px solid #e5e7eb; background: #ffffff; color: #374151; border-radius: 8px; padding: 6px 14px; font-size: 12px; cursor: pointer; }
.wf-btn-ghost:hover { background: #f9fafb; }
.wf-btn-primary { border: none; background: #2563eb; color: #ffffff; border-radius: 8px; padding: 6px 16px; font-size: 12px; font-weight: 500; cursor: pointer; }
.wf-btn-primary:hover { background: #1d4ed8; }
.wf-btn-primary.sm, .wf-btn-ghost.sm { padding: 4px 10px; font-size: 11px; }

/* 配置版本管理列表 */
.wf-ver-subhead { display: flex; align-items: center; justify-content: space-between; padding: 4px 20px 10px; font-size: 13px; font-weight: 500; color: #374151; }
.wf-ver-count { font-size: 11px; color: #6b7280; background: #f3f4f6; border-radius: 999px; padding: 2px 9px; }
.wf-ver-list { flex: 1; overflow-y: auto; padding: 0 20px 8px; display: flex; flex-direction: column; gap: 10px; }
.wf-ver-card { display: flex; align-items: center; justify-content: space-between; gap: 12px; border: 1px solid #eef0f4; border-radius: 10px; padding: 12px 14px; background: #ffffff; }
.wf-ver-card-main { min-width: 0; flex: 1; }
.wf-ver-card-top { display: flex; align-items: center; gap: 6px; }
.wf-ver-name { font-size: 13px; font-weight: 600; color: #111827; }
.wf-ver-current { font-size: 10px; font-weight: 600; color: #059669; background: #d1fae5; border-radius: 999px; padding: 1px 7px; }
.wf-ver-icon { border: none; background: transparent; color: #9ca3af; cursor: pointer; padding: 2px; border-radius: 4px; display: grid; place-items: center; }
.wf-ver-icon:hover { color: #2563eb; background: #eff6ff; }
.wf-ver-icon.danger:hover { color: #ef4444; background: #fef2f2; }
.wf-ver-desc { font-size: 12px; color: #6b7280; margin-top: 4px; }
.wf-ver-time { font-size: 11px; color: #9ca3af; margin-top: 4px; }
.wf-ver-rename { display: flex; flex-direction: column; gap: 6px; }
.wf-ver-rename input { border: 1px solid #d1d5db; border-radius: 6px; padding: 5px 8px; font-size: 12px; }
.wf-ver-rename-btns { display: flex; gap: 6px; }
.wf-btn-switch { border: none; background: #2563eb; color: #ffffff; border-radius: 7px; padding: 6px 14px; font-size: 12px; font-weight: 500; cursor: pointer; }
.wf-btn-switch:hover { background: #1d4ed8; }
.wf-btn-used { border: none; background: #dbeafe; color: #60a5fa; border-radius: 7px; padding: 6px 12px; font-size: 12px; font-weight: 500; cursor: not-allowed; }
.wf-scene-switch { display: inline-flex; margin-left: 8px; padding: 2px; border-radius: 8px; background: #eef2ff; border: 1px solid #dbeafe; }
.wf-scene-btn { border: none; background: transparent; color: #475569; font-size: 12px; padding: 3px 10px; border-radius: 6px; cursor: pointer; }
.wf-scene-btn.active { background: #2563eb; color: #fff; font-weight: 600; }
</style>

<style scoped>
.wf-unset-pill { font-size: 11px; color: #b45309; background: #fffbeb; border: 1px dashed #fcd34d; border-radius: 999px; padding: 2px 8px; white-space: nowrap; }
.wf-bind-pill { font-size: 11.5px; color: #475569; background: #f8fafc; border: 1px solid #cbd5e1; border-radius: 999px; padding: 3px 10px; cursor: pointer; white-space: nowrap; transition: all 0.15s ease; }
.wf-bind-pill:hover { border-color: #3b82f6; color: #1d4ed8; background: #eff6ff; }
.wf-bind-pill.bound { color: #1d4ed8; background: #eff6ff; border-color: #bfdbfe; font-weight: 500; }
.wf-bind-hint { font-size: 12.5px; color: #64748b; margin: 0 0 12px; }
.wf-bind-row { display: flex; align-items: center; gap: 8px; padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 8px; margin-bottom: 6px; font-size: 13px; cursor: pointer; }
.wf-bind-row.on { background: #eff6ff; border-color: #93c5fd; }
.wf-bind-row input { width: auto; min-width: auto; }
.wf-bind-type { margin-left: auto; font-size: 11.5px; color: #64748b; }
.wf-bind-footer { display: flex; justify-content: flex-end; gap: 8px; margin-top: 14px; padding-top: 12px; border-top: 1px solid #e2e8f0; }
.wf-btn-ghost { background: #fff; border: 1px solid #cbd5e1; color: #334155; border-radius: 8px; padding: 6px 14px; font-size: 13px; cursor: pointer; }
.wf-btn-primary { background: #2563eb; border: 0; color: #fff; border-radius: 8px; padding: 6px 14px; font-size: 13px; cursor: pointer; }
.wf-btn-primary:disabled { opacity: 0.55; cursor: not-allowed; }
</style>

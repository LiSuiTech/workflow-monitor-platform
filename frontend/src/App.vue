<template>
  <div v-if="isFullscreenEditor" class="editor-shell">
    <RouterView />
  </div>
  <div v-else class="layout">
    <aside class="sidebar">
      <h1>Workflow 监控平台</h1>
      <nav>
        <RouterLink to="/workflows">Workflow 编排</RouterLink>
        <RouterLink to="/instances">运行实例</RouterLink>
        <RouterLink to="/live">实时监控</RouterLink>
        <RouterLink to="/alarms">告警记录</RouterLink>
        <RouterLink to="/algorithms">算法注册</RouterLink>
        <RouterLink to="/models">模型库</RouterLink>
        <RouterLink to="/devices">设备注册</RouterLink>
        <RouterLink to="/push-targets">推送地址</RouterLink>
        <RouterLink to="/platform">平台连接</RouterLink>
      </nav>
      <p class="muted" style="margin-top:24px;color:#94a3b8">
        频率只在 workflow 节点内配置；外部接口只做标签 / ROI / 范围 / 切换。
      </p>
    </aside>
    <main class="content">
      <RouterView />
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'

const route = useRoute()
const isFullscreenEditor = computed(() => route.path.startsWith('/workflows/') && route.path.length > 11)
</script>

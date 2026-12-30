<template>
  <div v-if="isFullscreenEditor" class="editor-shell">
    <RouterView />
  </div>
  <div v-else class="layout" :class="{ 'layout-dashboard': isDashboard }">
    <aside class="sidebar">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3 4 7v5c0 4.5 3.2 7.8 8 9 4.8-1.2 8-4.5 8-9V7l-8-4Z" />
            <path d="m9 12 2 2 4-4" />
          </svg>
        </span>
        <div>
          <h1>Workflow 监控平台</h1>
          <span class="brand-sub">视觉与运维智能编排</span>
        </div>
      </div>
      <nav>
        <RouterLink v-for="item in menu" :key="item.to" :to="item.to" :class="{ active: isActive(item) }">
          <svg class="nav-icon" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path v-for="(d, i) in item.icon" :key="i" :d="d" />
          </svg>
          <span>{{ item.label }}</span>
        </RouterLink>
      </nav>
      <div class="sidebar-footer">
        <span class="sidebar-dot" aria-hidden="true"></span>
        <span>平台运行正常</span>
      </div>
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
const isDashboard = computed(() => route.path === '/dashboard' || route.path === '/')

type MenuItem = { to: string; label: string; icon: string[]; match?: string[] }

const menu: MenuItem[] = [
  { to: '/dashboard', label: '数据看板', icon: ['M4 4h7v7H4z', 'M13 4h7v4h-7z', 'M13 10h7v10h-7z', 'M4 13h7v7H4z'] },
  { to: '/live', label: '实时预览', icon: ['M3 5h18v12H3z', 'M8 21h8', 'M12 17v4', 'm10 9 4 2-4 2z'] },
  { to: '/alarms', label: '事件告警', icon: ['M6 9a6 6 0 0 1 12 0c0 5 2 6 2 6H4s2-1 2-6', 'M10 19a2 2 0 0 0 4 0'] },
  { to: '/instances', label: '任务管理', icon: ['M9 6h11', 'M9 12h11', 'M9 18h11', 'm3.5 6 1 1 2-2', 'm3.5 12 1 1 2-2', 'm3.5 18 1 1 2-2'] },
  { to: '/workflows', label: '流程编排', icon: ['M4 4h6v5H4z', 'M14 15h6v5h-6z', 'M7 9v4a2 2 0 0 0 2 2h5', 'm12 13 2 2-2 2'] },
  { to: '/devices', label: '设备管理', icon: ['M3 7h12v10H3z', 'm15 10 6-3v10l-6-3', 'M6 17v3', 'M12 17v3'] },
  { to: '/algorithms', label: '算法管理', icon: ['M9 3v3', 'M15 3v3', 'M9 18v3', 'M15 18v3', 'M3 9h3', 'M3 15h3', 'M18 9h3', 'M18 15h3', 'M6 6h12v12H6z', 'M9.5 9.5h5v5h-5z'] },
  { to: '/models', label: '模型管理', icon: ['m12 3 8 4.5v9L12 21l-8-4.5v-9L12 3Z', 'm4 7.5 8 4.5 8-4.5', 'M12 12v9'] },
  { to: '/training', label: '模型微调', icon: ['M12 7a5 5 0 1 0 0 10 5 5 0 1 0 0-10', 'M12 2v3', 'M12 19v3', 'M2 12h3', 'M19 12h3'] },
  { to: '/push-targets', label: '推送管理', icon: ['m21 3-9.5 9.5', 'M21 3 14.5 21l-3-8.5L3 9.5 21 3Z'] },
  { to: '/settings', label: '系统配置', match: ['/settings', '/platform'], icon: ['M4 6h10', 'M18 6h2', 'M4 12h3', 'M11 12h9', 'M4 18h8', 'M16 18h4', 'M16 4v4', 'M9 10v4', 'M14 16v4'] },
]

function isActive(item: MenuItem) {
  const paths = item.match || [item.to]
  return paths.some(p => route.path === p || (p === '/workflows' && route.path.startsWith('/workflows')))
}
</script>

<style scoped>
.brand { display: flex; align-items: center; gap: 10px; margin: 0 0 22px; padding: 0 4px; }
.brand h1 { font-size: 15px; margin: 0; line-height: 1.25; }
.brand-sub { display: block; font-size: 11px; color: #64748b; margin-top: 2px; }
.brand-mark {
  display: inline-flex; align-items: center; justify-content: center;
  width: 34px; height: 34px; border-radius: 9px; flex-shrink: 0;
  background: linear-gradient(135deg, rgba(59, 130, 246, 0.25), rgba(37, 99, 235, 0.12));
  border: 1px solid rgba(96, 165, 250, 0.22);
  color: #60a5fa;
}
.nav-icon { flex: 0 0 18px; opacity: 0.8; }
.sidebar nav a.active .nav-icon { opacity: 1; color: #60a5fa; }
.sidebar-footer {
  margin-top: 16px;
  padding: 10px 12px 0;
  border-top: 1px solid rgba(148, 163, 184, 0.12);
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: #64748b;
}
.sidebar-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #22c55e;
  box-shadow: 0 0 0 3px rgba(34, 197, 94, 0.18);
}
</style>

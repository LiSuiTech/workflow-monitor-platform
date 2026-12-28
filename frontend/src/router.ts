import { createRouter, createWebHistory } from 'vue-router'
import AlgorithmsView from './views/AlgorithmsView.vue'
import DevicesView from './views/DevicesView.vue'
import PushTargetsView from './views/PushTargetsView.vue'
import PlatformSettingsView from './views/PlatformSettingsView.vue'
import ModelsView from './views/ModelsView.vue'
import WorkflowsView from './views/WorkflowsView.vue'
import WorkflowEditorView from './views/WorkflowEditorView.vue'
import InstancesView from './views/InstancesView.vue'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/workflows' },
    { path: '/models', component: ModelsView },
    { path: '/algorithms', component: AlgorithmsView },
    { path: '/devices', component: DevicesView },
    { path: '/push-targets', component: PushTargetsView },
    { path: '/platform', component: PlatformSettingsView },
    { path: '/workflows', component: WorkflowsView },
    { path: '/workflows/:id', component: WorkflowEditorView, props: true },
    { path: '/instances', component: InstancesView },
  ],
  linkActiveClass: 'active',
})

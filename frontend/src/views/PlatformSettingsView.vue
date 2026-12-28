<template>
  <div>
    <div class="page-header">
      <div>
        <h2>平台连接</h2>
        <p class="muted" style="margin:4px 0 0">Prometheus 作为平台统一连接；服务器设备只登记 instance 标识，workflow 里选采集项并设阈值。</p>
      </div>
    </div>
    <div v-if="banner" class="banner" :class="banner.type">{{ banner.text }}</div>

    <div class="card">
      <h3 style="margin-top:0">Prometheus</h3>
      <p class="muted">本平台不安装 Prometheus。未配置或连不上时，页面会如实显示，不会伪造成功采集。Prometheus 存数值指标，不能检索原始日志文本。</p>
      <div class="form-grid">
        <label class="full">访问地址
          <input v-model="form.base_url" placeholder="例如 http://127.0.0.1:9090" />
        </label>
        <label>启用
          <select v-model="form.enabled">
            <option :value="true">是</option>
            <option :value="false">否</option>
          </select>
        </label>
        <label class="full">备注 <input v-model="form.remark" placeholder="可选" /></label>
      </div>
      <div class="row" style="margin-top:12px">
        <button class="btn" :disabled="saving" @click="save">保存</button>
        <button class="btn secondary" :disabled="testing" @click="test">测试连接</button>
      </div>
      <div v-if="status" class="banner" :class="status.ok ? 'ok' : 'error'" style="margin-top:12px">
        {{ status.message }}
      </div>
      <div class="muted" style="margin-top:12px">
        <div>建议接入：up；主机 CPU/内存/磁盘/负载；网络错误与丢包；blackbox 的 probe_success / probe_duration_seconds。</div>
        <div>进程与应用指标仅在 Prometheus 已有对应采集或应用暴露时可选。</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'

const form = reactive({ base_url: '', enabled: false, remark: '' })
const saving = ref(false)
const testing = ref(false)
const banner = ref<{ type: string; text: string } | null>(null)
const status = ref<{ ok: boolean; message: string } | null>(null)

function show(type: string, text: string) {
  banner.value = { type, text }
  if (type === 'ok') setTimeout(() => { if (banner.value?.text === text) banner.value = null }, 3000)
}

async function load() {
  try {
    const cfg = await api.getPrometheusConfig()
    form.base_url = cfg?.base_url || ''
    form.enabled = !!cfg?.enabled
    form.remark = cfg?.remark || ''
    status.value = {
      ok: !!cfg?.reachable,
      message: cfg?.status_message || (cfg?.base_url ? '已保存，尚未测试' : '未配置 Prometheus'),
    }
  } catch (e: any) {
    status.value = { ok: false, message: e.message || String(e) }
  }
}

async function save() {
  saving.value = true
  try {
    const cfg = await api.savePrometheusConfig({
      base_url: form.base_url.trim(),
      enabled: form.enabled,
      remark: form.remark,
    })
    status.value = {
      ok: !!cfg?.reachable,
      message: cfg?.status_message || '已保存',
    }
    show('ok', '已保存')
  } catch (e: any) {
    show('error', e.message || String(e))
  } finally {
    saving.value = false
  }
}

async function test() {
  testing.value = true
  try {
    const cfg = await api.testPrometheusConfig({
      base_url: form.base_url.trim(),
      enabled: form.enabled,
      remark: form.remark,
    })
    status.value = {
      ok: !!cfg?.reachable,
      message: cfg?.status_message || (cfg?.reachable ? '连接成功' : '连接失败'),
    }
    if (cfg?.reachable) show('ok', '连接成功')
    else show('error', cfg?.status_message || '连接失败')
  } catch (e: any) {
    status.value = { ok: false, message: e.message || String(e) }
    show('error', e.message || String(e))
  } finally {
    testing.value = false
  }
}

onMounted(load)
</script>

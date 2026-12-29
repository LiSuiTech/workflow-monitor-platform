<template>
  <nav v-if="total > 0" class="list-pager" :class="{ compact }" aria-label="分页">
    <span class="muted pager-total">共 {{ total }} 条</span>
    <div class="pager-controls">
      <button type="button" class="btn ghost pager-btn" :disabled="page <= 1" @click="go(page - 1)">上一页</button>
      <template v-for="(p, i) in pageItems" :key="i">
        <span v-if="p === '…'" class="pager-ellipsis">…</span>
        <button
          v-else
          type="button"
          class="btn ghost pager-btn pager-num"
          :class="{ current: p === page }"
          :aria-current="p === page ? 'page' : undefined"
          @click="go(p as number)"
        >{{ p }}</button>
      </template>
      <button type="button" class="btn ghost pager-btn" :disabled="page >= pageCount" @click="go(page + 1)">下一页</button>
    </div>
    <div class="pager-size muted">每页
      <select :value="pageSize" @change="onSize">
        <option v-for="n in sizeOptions" :key="n" :value="n">{{ n }}</option>
      </select>
      条
    </div>
  </nav>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  page: number
  pageSize: number
  total: number
  sizes?: number[]
  compact?: boolean
}>(), { sizes: () => [5, 10, 20, 50], compact: false })

const emit = defineEmits<{
  (e: 'update:page', v: number): void
  (e: 'update:pageSize', v: number): void
}>()

const pageCount = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
const sizeOptions = computed(() => Array.from(new Set([...props.sizes, props.pageSize])).sort((a, b) => a - b))

const pageItems = computed<(number | '…')[]>(() => {
  const n = pageCount.value
  const cur = props.page
  if (n <= 7) return Array.from({ length: n }, (_, i) => i + 1)
  const set = new Set<number>([1, n, cur - 1, cur, cur + 1])
  if (cur <= 3) [2, 3, 4].forEach(x => set.add(x))
  if (cur >= n - 2) [n - 3, n - 2, n - 1].forEach(x => set.add(x))
  const nums = [...set].filter(x => x >= 1 && x <= n).sort((a, b) => a - b)
  const out: (number | '…')[] = []
  nums.forEach((x, i) => {
    if (i > 0 && x - nums[i - 1] > 1) out.push('…')
    out.push(x)
  })
  return out
})

function go(p: number) {
  const next = Math.min(Math.max(1, p), pageCount.value)
  if (next !== props.page) emit('update:page', next)
}
function onSize(e: Event) {
  const v = Number((e.target as HTMLSelectElement).value)
  if (v > 0) emit('update:pageSize', v)
}
</script>

<style scoped>
.list-pager {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid #e2e8f0;
}
.list-pager.compact { margin-top: 10px; padding-top: 8px; gap: 8px; }
.pager-total { margin-right: auto; }
.pager-controls { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.pager-btn { padding: 5px 10px; font-size: 13px; min-width: 34px; }
.pager-num.current { background: #2563eb; color: #fff; border-color: #2563eb; }
.pager-ellipsis { color: #94a3b8; padding: 0 2px; }
.pager-size { display: inline-flex; flex-direction: row; align-items: center; gap: 8px; white-space: nowrap; }
.pager-size select { width: auto; min-width: 76px; padding: 5px 26px 5px 10px; font-size: 13px; }
</style>

import { computed, ref, watch, type Ref, type ComputedRef } from 'vue'

/**
 * 前端分页：列表接口仍返回完整数组（编辑器下拉、绑定选择等仍拿到全部数据），
 * 列表页只渲染当前页。数据源（含搜索过滤结果）变化时自动回到第 1 页。
 */
export function usePagination<T>(source: Ref<T[]> | ComputedRef<T[]>, defaultSize = 10) {
  const page = ref(1)
  const pageSize = ref(defaultSize)
  const total = computed(() => source.value.length)
  const pageCount = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))
  const paged = computed(() => {
    const start = (page.value - 1) * pageSize.value
    return source.value.slice(start, start + pageSize.value)
  })
  // 过滤条件变化（结果集合的成员变化）时回到第 1 页
  watch(() => source.value.map((x: any, i) => (x && x.id != null ? x.id : i)).join('|'), () => { page.value = 1 })
  // 删除等导致页数减少时，收敛到最后一页
  watch(pageCount, (n) => { if (page.value > n) page.value = n })
  watch(pageSize, () => { page.value = 1 })
  function resetPage() { page.value = 1 }
  return { page, pageSize, total, pageCount, paged, resetPage }
}

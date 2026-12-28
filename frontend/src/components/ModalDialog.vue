<template>
  <Teleport to="body">
    <div v-if="open" class="modal-mask" @click.self="onCancel">
      <div class="modal-panel" role="dialog" aria-modal="true">
        <div class="modal-header">
          <h3>{{ title }}</h3>
          <button class="modal-close" type="button" @click="onCancel" aria-label="关闭">×</button>
        </div>
        <div class="modal-body">
          <slot />
        </div>
        <div class="modal-footer">
          <slot name="footer">
            <button class="btn secondary" type="button" @click="onCancel">取消</button>
            <button class="btn" type="button" :disabled="saving" @click="$emit('confirm')">
              {{ saving ? '保存中…' : confirmText }}
            </button>
          </slot>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
withDefaults(defineProps<{
  open: boolean
  title: string
  confirmText?: string
  saving?: boolean
}>(), {
  confirmText: '保存',
  saving: false,
})
const emit = defineEmits<{ cancel: []; confirm: [] }>()
function onCancel() { emit('cancel') }
</script>

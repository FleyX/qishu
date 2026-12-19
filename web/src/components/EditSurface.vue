<script setup lang="ts">
import { onUnmounted } from "vue";
import { ElDialog, ElDrawer } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-drawer.css";

const props = defineProps<{
  title: string;
  returnTo?: HTMLElement;
  drawer?: boolean;
  busy?: boolean;
}>();
const emit = defineEmits<{ cancel: [] }>();
// 父组件按次挂载，卸载后焦点陷阱可能已找不到原按钮。
const trigger = props.returnTo ?? document.activeElement;
onUnmounted(() => {
  if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus();
});
function cancel() {
  if (!props.busy) emit("cancel");
}
</script>
<template>
  <component
    :is="drawer ? ElDrawer : ElDialog"
    :model-value="true"
    :title="title"
    v-bind="
      drawer ? { size: 'min(880px, 90vw)' } : { width: 'min(640px, 90vw)' }
    "
    :close-on-click-modal="false"
    :show-close="false"
    :before-close="cancel"
  >
    <slot />
  </component>
</template>

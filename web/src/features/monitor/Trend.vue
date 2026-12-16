<script setup lang="ts">
defineProps<{
  lines: { path: string }[];
  label: string;
  max: string;
  cursor?: number;
  begin: string;
  end: string;
}>();
defineEmits<{ hover: [event: MouseEvent]; move: [delta: number]; reset: [] }>();
</script>
<template>
  <div class="axis">
    <small>{{ max }}</small>
    <svg
      viewBox="0 0 300 92"
      preserveAspectRatio="none"
      role="img"
      tabindex="0"
      @mousemove="$emit('hover', $event)"
      @mouseleave="$emit('reset')"
      @keydown.left.prevent="$emit('move', -1)"
      @keydown.right.prevent="$emit('move', 1)"
      @blur="$emit('reset')"
      :aria-label="label"
    >
      <path d="M0 2H300 M0 46H300 M0 90H300" stroke="var(--el-border-color)" />
      <path
        v-for="(line, i) in lines"
        :key="i"
        :d="line.path"
        fill="none"
        :stroke="i ? 'var(--q-second)' : 'var(--el-color-primary)'"
        :stroke-dasharray="i ? '5 3' : undefined"
        stroke-width="2"
        vector-effect="non-scaling-stroke"
        stroke-linecap="round"
      />
      <path
        v-if="cursor !== undefined"
        class="cursor"
        :d="'M' + cursor + ' 0V92'"
        stroke="currentColor"
        stroke-dasharray="3 2"
      />
    </svg>
    <div>
      <small>{{ begin }}</small><small>{{ end }}</small>
    </div>
  </div>
</template>
<style scoped>
.axis {
  color: var(--el-text-color-regular);
  font-size: 14px;
}
svg {
  display: block;
  width: 100%;
  height: clamp(75px, 6vw, 145px);
}
.axis div {
  display: flex;
  justify-content: space-between;
  margin-top: 4px;
}
</style>

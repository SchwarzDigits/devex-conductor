<script setup lang="ts">
withDefaults(
  defineProps<{
    size?: number;
    label?: string;
  }>(),
  {
    size: 36,
    label: 'DevEx Conductor DXC Logo',
  },
);
</script>

<template>
  <img
    class="dxc-logo"
    src="/icons/dxc-logo.svg"
    :width="size"
    :height="size"
    :alt="label"
    draggable="false"
  />
</template>

<style scoped>
.dxc-logo {
  display: block;
  flex-shrink: 0;
  filter: drop-shadow(0 2px 6px rgba(0, 195, 205, 0.2));
}
</style>

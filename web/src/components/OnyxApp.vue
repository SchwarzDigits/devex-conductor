<script setup lang="ts">
import { OnyxAppLayout } from 'sit-onyx';
</script>

<template>
  <OnyxAppLayout>
    <template #navBar v-if="$slots.navBar">
      <slot name="navBar" />
    </template>
    <slot />
  </OnyxAppLayout>
</template>

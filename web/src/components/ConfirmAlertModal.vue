<script setup lang="ts">
import {
  OnyxAlertModal,
  OnyxButton,
  type ButtonColor,
  type OnyxIconProps,
} from 'sit-onyx';
import { iconCircleAttention } from '@sit-onyx/icons';

const props = withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    message: string;
    confirmLabel?: string;
    cancelLabel?: string;
    confirmColor?: ButtonColor;
    icon?: Pick<OnyxIconProps, 'icon' | 'color'>;
    loading?: boolean;
    errorMessage?: string;
  }>(),
  {
    confirmLabel: 'Confirm',
    cancelLabel: 'Cancel',
    confirmColor: 'danger',
    icon: () => ({ icon: iconCircleAttention, color: 'danger' }),
    loading: false,
    errorMessage: '',
  }
);

const emit = defineEmits<{
  'update:open': [open: boolean];
  confirm: [];
  cancel: [];
}>();

function handleOpenChange(nextOpen: boolean) {
  if (!nextOpen && props.loading) {
    return;
  }
  emit('update:open', nextOpen);
  if (!nextOpen) {
    emit('cancel');
  }
}

function handleCancel() {
  if (props.loading) {
    return;
  }
  emit('update:open', false);
  emit('cancel');
}

function handleConfirm() {
  if (props.loading) {
    return;
  }
  emit('confirm');
}
</script>

<template>
  <OnyxAlertModal
    :open="open"
    :label="title"
    :icon="icon"
    :non-dismissible="loading"
    @update:open="handleOpenChange"
  >
    <p class="confirm-alert-message">{{ message }}</p>
    <p v-if="errorMessage" class="confirm-alert-error" role="alert">
      {{ errorMessage }}
    </p>

    <template #actions>
      <OnyxButton
        :label="cancelLabel"
        color="neutral"
        mode="outline"
        :disabled="loading"
        autofocus
        @click="handleCancel"
      />
      <OnyxButton
        :label="confirmLabel"
        :color="confirmColor"
        :loading="loading"
        @click="handleConfirm"
      />
    </template>
  </OnyxAlertModal>
</template>

<style scoped>
.confirm-alert-message {
  margin: 0;
  color: var(--onyx-color-text-icons-neutral-intense);
  line-height: 1.5;
}

.confirm-alert-error {
  margin: 0.75rem 0 0;
  padding: 0.5rem 0.75rem;
  border-radius: var(--onyx-radius-sm, 0.25rem);
  border: 1px solid var(--onyx-color-base-danger-400, #e5484d);
  background: var(--onyx-color-base-danger-100, rgba(229, 72, 77, 0.1));
  color: var(--onyx-color-text-icons-danger-intense, #c62a2f);
  font-size: 0.875rem;
  line-height: 1.4;
}
</style>

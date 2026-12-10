<script setup lang="ts">
import { ref } from 'vue';
import {
  OnyxBadge,
  OnyxButton,
  OnyxHeadline,
  OnyxIcon,
} from 'sit-onyx';
import { iconTriangleWarning, iconCopy, iconCheck } from '@sit-onyx/icons';
import type { WorkspaceStatus } from '../types';

defineProps<{
  status?: WorkspaceStatus | null;
}>();

const emit = defineEmits<{
  (e: 'refresh'): void;
}>();

const copiedSnippet = ref<string | null>(null);

function copyCommand(cmd: string, id: string) {
  navigator.clipboard.writeText(cmd);
  copiedSnippet.value = id;
  setTimeout(() => {
    if (copiedSnippet.value === id) {
      copiedSnippet.value = null;
    }
  }, 2000);
}
</script>

<template>
  <div class="workspace-guard-container">
    <div class="guard-card">
      <div class="guard-header">
        <div class="guard-icon-wrapper">
          <OnyxIcon :icon="iconTriangleWarning" class="warning-icon" />
        </div>
        <div class="guard-header-text">
          <div class="title-row">
            <OnyxHeadline is="h2">Invalid Workspace Directory</OnyxHeadline>
            <OnyxBadge color="danger" label="Guard Active" density="compact" />
          </div>
          <p class="guard-lead">
            DevEx Conductor was started in a directory that is neither a Git repository nor a multi-project parent directory containing Git repositories.
          </p>
        </div>
      </div>

      <div v-if="status?.path" class="current-path-section">
        <span class="path-label">Current Working Directory:</span>
        <code class="path-display">{{ status.path }}</code>
      </div>

      <div class="guard-guidance">
        <OnyxHeadline is="h3">How to Resolve</OnyxHeadline>
        <p class="guidance-desc">
          To manage branches, create isolated worktrees, and run workflows, DevEx Conductor requires a valid Git workspace. Choose one of the following options:
        </p>

        <div class="options-grid">
          <div class="option-card">
            <div class="option-title-row">
              <span class="option-number">1</span>
              <h4>Run inside an existing Git Repository</h4>
            </div>
            <p class="option-text">
              Navigate into any Git repository and start the DevEx Conductor server:
            </p>
            <div class="snippet-box">
              <code>cd /path/to/your/git-repo && dxc serve</code>
              <button
                type="button"
                class="copy-btn"
                title="Copy command"
                @click="copyCommand('cd /path/to/your/git-repo && dxc serve', 'opt1')"
              >
                <OnyxIcon :icon="copiedSnippet === 'opt1' ? iconCheck : iconCopy" />
              </button>
            </div>
          </div>

          <div class="option-card">
            <div class="option-title-row">
              <span class="option-number">2</span>
              <h4>Run at a Multi-Project Workspace Root</h4>
            </div>
            <p class="option-text">
              Navigate to a folder that contains one or more Git repositories as direct child directories:
            </p>
            <div class="snippet-box">
              <code>cd /path/to/multi-project-root && dxc serve</code>
              <button
                type="button"
                class="copy-btn"
                title="Copy command"
                @click="copyCommand('cd /path/to/multi-project-root && dxc serve', 'opt2')"
              >
                <OnyxIcon :icon="copiedSnippet === 'opt2' ? iconCheck : iconCopy" />
              </button>
            </div>
          </div>

          <div class="option-card">
            <div class="option-title-row">
              <span class="option-number">3</span>
              <h4>Initialize a New Git Repository Here</h4>
            </div>
            <p class="option-text">
              If you intended to turn this current directory into a new project, initialize Git:
            </p>
            <div class="snippet-box">
              <code>git init && dxc init</code>
              <button
                type="button"
                class="copy-btn"
                title="Copy command"
                @click="copyCommand('git init && dxc init', 'opt3')"
              >
                <OnyxIcon :icon="copiedSnippet === 'opt3' ? iconCheck : iconCopy" />
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="guard-footer">
        <div class="guard-notice">
          Workflows and run execution remain paused until DevEx Conductor is started in a valid workspace.
        </div>
        <OnyxButton
          label="Recheck Workspace Status"
          color="primary"
          mode="outline"
          density="compact"
          @click="emit('refresh')"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
.workspace-guard-container {
  padding: 32px 24px;
  max-width: 960px;
  margin: 0 auto;
  width: 100%;
}

.guard-card {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-danger);
  border-radius: 12px;
  padding: 32px;
  box-shadow: 0 4px 20px rgba(0, 0, 0, 0.25);
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.guard-header {
  display: flex;
  gap: 20px;
  align-items: flex-start;
}

.guard-icon-wrapper {
  background: var(--onyx-color-base-danger-100);
  border: 1px solid var(--onyx-color-component-border-danger);
  border-radius: 50%;
  width: 52px;
  height: 52px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.warning-icon {
  color: var(--onyx-color-base-danger-500, #ef4444);
  font-size: 26px;
}

.guard-header-text {
  display: flex;
  flex-direction: column;
  gap: 6px;
  flex: 1;
}

.title-row {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.guard-lead {
  font-size: 15px;
  color: var(--onyx-color-text-icons-neutral-intense);
  line-height: 1.5;
  margin: 0;
}

.current-path-section {
  display: flex;
  flex-direction: column;
  gap: 6px;
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 8px;
  padding: 12px 16px;
}

.path-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-soft);
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.path-display {
  font-family: monospace;
  font-size: 14px;
  color: var(--onyx-color-text-icons-neutral-intense);
  word-break: break-all;
}

.guard-guidance {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.guidance-desc {
  font-size: 14px;
  color: var(--onyx-color-text-icons-neutral-soft);
  margin: 0;
}

.options-grid {
  display: grid;
  grid-template-columns: 1fr;
  gap: 16px;
}

@media (min-width: 768px) {
  .options-grid {
    grid-template-columns: repeat(3, 1fr);
  }
}

.option-card {
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 8px;
  padding: 16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.option-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.option-number {
  background: var(--onyx-color-base-primary-500, #3b82f6);
  color: white;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  font-weight: 700;
  flex-shrink: 0;
}

.option-title-row h4 {
  font-size: 14px;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-intense);
  margin: 0;
}

.option-text {
  font-size: 13px;
  color: var(--onyx-color-text-icons-neutral-soft);
  line-height: 1.4;
  margin: 0;
  flex: 1;
}

.snippet-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 6px;
  padding: 6px 10px;
  gap: 8px;
}

.snippet-box code {
  font-family: monospace;
  font-size: 12px;
  color: var(--onyx-color-text-icons-neutral-intense);
  word-break: break-all;
  user-select: all;
}

.copy-btn {
  background: transparent;
  border: none;
  cursor: pointer;
  color: var(--onyx-color-text-icons-neutral-soft);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 4px;
  border-radius: 4px;
  transition: color 0.15s, background-color 0.15s;
  flex-shrink: 0;
}

.copy-btn:hover {
  color: var(--onyx-color-text-icons-neutral-intense);
  background: var(--onyx-color-base-neutral-200);
}

.guard-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  border-top: 1px solid var(--onyx-color-component-border-neutral);
  padding-top: 20px;
  gap: 16px;
  flex-wrap: wrap;
}

.guard-notice {
  font-size: 13px;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-style: italic;
}
</style>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onUnmounted } from 'vue';
import {
  OnyxButton,
  OnyxHeadline,
  OnyxInput,
  OnyxSelect,
} from 'sit-onyx';
import type { ProjectInfo, ProjectGitOptions, LocalBranchInfo } from '../types';
import MentionDropdown from './MentionDropdown.vue';
import { useMentionPicker } from '../composables/useMentionPicker';

const props = defineProps<{
  open: boolean;
  projects: ProjectInfo[];
  defaultProjectId?: string;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'run-created', runId: string): void;
}>();

const selectedProjectId = ref('');
const hasUserSelectedProject = ref(false);
const taskPrompt = ref('');
const branchName = ref('');
const targetMode = ref<'new_branch' | 'existing_worktree' | 'existing_branch'>('new_branch');
const selectedWorkDir = ref('');
const selectedFreeBranch = ref('');
const gitOptions = ref<ProjectGitOptions | null>(null);
const isLoadingGitOptions = ref(false);
const errorMessage = ref('');
const isSubmitting = ref(false);

const promptInputRef = ref<HTMLTextAreaElement | null>(null);

const mentionWorkDir = computed(() => {
  if (targetMode.value === 'existing_worktree' && selectedWorkDir.value) {
    return selectedWorkDir.value;
  }
  if (targetMode.value === 'existing_branch' && selectedBaseBranch.value && gitOptions.value?.worktrees) {
    const wt = gitOptions.value.worktrees.find((w) => w.branch === selectedBaseBranch.value);
    if (wt?.path) return wt.path;
  }
  return '';
});

const mention = useMentionPicker({
  textareaRef: promptInputRef,
  text: taskPrompt,
  enabled: computed(() => Boolean(selectedProjectId.value)),
  projects: computed(() => props.projects),
  excludeProjectId: selectedProjectId,
  fileSourceKey: computed(() =>
    selectedProjectId.value ? `proj:${selectedProjectId.value}:${mentionWorkDir.value}` : '',
  ),
  fetchFiles: async () => {
    if (!selectedProjectId.value) return [];
    const params = new URLSearchParams();
    if (mentionWorkDir.value) {
      params.set('work_dir', mentionWorkDir.value);
    }
    const qs = params.toString();
    const url = `/api/projects/${encodeURIComponent(selectedProjectId.value)}/files${qs ? `?${qs}` : ''}`;
    const res = await fetch(url);
    if (!res.ok) return [];
    const data = (await res.json()) as { files?: string[] };
    return Array.isArray(data.files) ? data.files : [];
  },
});
const fileInputRef = ref<HTMLInputElement | null>(null);
const isDraggingOver = ref(false);

interface AttachedContextFile {
  id: string;
  file: File;
  name: string;
  size: number;
  isImage: boolean;
  previewUrl?: string;
}

const MAX_CONTEXT_FILES = 10;
const MAX_CONTEXT_FILE_SIZE = 10 * 1024 * 1024;
const MAX_CONTEXT_TOTAL_SIZE = 25 * 1024 * 1024;
const REJECTED_BINARY_EXTS = new Set([
  '.exe', '.dll', '.so', '.dylib', '.zip', '.tar', '.gz',
  '.7z', '.rar', '.bin', '.dmg', '.iso', '.db', '.sqlite',
]);
const attachedFiles = ref<AttachedContextFile[]>([]);

function formatFileSize(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${bytes} B`;
}

function makeScreenshotName(mimeType: string): string {
  const now = new Date();
  const pad = (n: number) => String(n).padStart(2, '0');
  const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
  const extMap: Record<string, string> = {
    'image/png': '.png',
    'image/jpeg': '.jpg',
    'image/webp': '.webp',
    'image/gif': '.gif',
  };
  return `screenshot-${stamp}${extMap[mimeType] || '.png'}`;
}

function addContextFiles(files: File[]) {
  if (!files.length) return;
  const nextList = [...attachedFiles.value];
  let totalSize = nextList.reduce((acc, item) => acc + item.size, 0);

  for (const rawFile of files) {
    if (nextList.length >= MAX_CONTEXT_FILES) {
      errorMessage.value = `Maximum of ${MAX_CONTEXT_FILES} context files allowed.`;
      break;
    }
    if (rawFile.size <= 0) {
      errorMessage.value = `File "${rawFile.name || 'unnamed'}" is empty.`;
      continue;
    }
    if (rawFile.size > MAX_CONTEXT_FILE_SIZE) {
      errorMessage.value = `File "${rawFile.name}" exceeds the 10 MiB per-file limit.`;
      continue;
    }
    if (totalSize + rawFile.size > MAX_CONTEXT_TOTAL_SIZE) {
      errorMessage.value = 'Total context attachment size exceeds 25 MiB.';
      break;
    }
    const lowerName = (rawFile.name || '').toLowerCase();
    const dotIdx = lowerName.lastIndexOf('.');
    const ext = dotIdx >= 0 ? lowerName.slice(dotIdx) : '';
    if (REJECTED_BINARY_EXTS.has(ext)) {
      errorMessage.value = `Unsupported binary/archive file "${rawFile.name}".`;
      continue;
    }

    const isImage = rawFile.type.startsWith('image/');
    let fileToStore = rawFile;
    let displayName = rawFile.name || 'context-file';
    if (isImage && (!rawFile.name || ['image.png', 'image', 'blob', 'pasted-image.png'].includes(lowerName))) {
      displayName = makeScreenshotName(rawFile.type);
      fileToStore = new File([rawFile], displayName, { type: rawFile.type });
    }

    const previewUrl = isImage ? URL.createObjectURL(fileToStore) : undefined;
    nextList.push({
      id: `${Date.now()}-${Math.random().toString(36).slice(2)}`,
      file: fileToStore,
      name: displayName,
      size: fileToStore.size,
      isImage,
      previewUrl,
    });
    totalSize += fileToStore.size;
  }

  attachedFiles.value = nextList;
}

function removeContextFile(id: string) {
  const idx = attachedFiles.value.findIndex((f) => f.id === id);
  if (idx >= 0) {
    const [removed] = attachedFiles.value.splice(idx, 1);
    if (removed?.previewUrl) {
      URL.revokeObjectURL(removed.previewUrl);
    }
  }
}

function clearContextFiles() {
  for (const item of attachedFiles.value) {
    if (item.previewUrl) {
      URL.revokeObjectURL(item.previewUrl);
    }
  }
  attachedFiles.value = [];
}

function handleFileInputChange(event: Event) {
  const input = event.target as HTMLInputElement;
  if (input.files && input.files.length > 0) {
    addContextFiles(Array.from(input.files));
    input.value = '';
  }
}

function handleDrop(event: DragEvent) {
  isDraggingOver.value = false;
  if (event.dataTransfer?.files && event.dataTransfer.files.length > 0) {
    addContextFiles(Array.from(event.dataTransfer.files));
  }
}

function handlePaste(event: ClipboardEvent) {
  const items = event.clipboardData?.items;
  if (!items) return;
  const imageFiles: File[] = [];
  for (const item of Array.from(items)) {
    if (item.kind === 'file' && item.type.startsWith('image/')) {
      const file = item.getAsFile();
      if (file) {
        imageFiles.push(file);
      }
    }
  }
  if (imageFiles.length > 0) {
    event.preventDefault();
    addContextFiles(imageFiles);
  }
}

onUnmounted(() => {
  clearContextFiles();
});

// Favorited projects pinned to the top of the selector list
const sortedProjects = computed(() => {
  const favs = props.projects.filter((p) => p.is_favorite);
  const others = props.projects.filter((p) => !p.is_favorite);
  return [...favs, ...others];
});

const selectedProject = computed(() =>
  props.projects.find((p) => p.id === selectedProjectId.value) || null
);

const selectedProjectHasCommits = computed(() => {
  if (!selectedProject.value) return true;
  if (gitOptions.value) return gitOptions.value.has_commits;
  return selectedProject.value.has_commits;
});

const projectOptions = computed(() => [
  { value: '', label: 'Select a project...' },
  ...sortedProjects.value.map((p) => ({
    value: p.id,
    label: `${p.is_favorite ? '★ ' : ''}${p.name}${p.is_favorite ? ' (Favorite)' : ''}${!p.has_commits ? ' (no commits)' : ''}`,
  })),
]);

function worktreeName(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] || path;
}

const worktreeOptions = computed(() => [
  { value: '', label: 'Select a linked worktree...' },
  ...(gitOptions.value?.worktrees || []).map((wt) => ({
    value: wt.path,
    label: `${worktreeName(wt.path)} (${wt.branch || 'detached'})${wt.in_use ? ' [In Use]' : ''}`,
    disabled: wt.in_use,
  })),
]);

const localBranches = computed<LocalBranchInfo[]>(() => {
  if (gitOptions.value?.local_branches) {
    return gitOptions.value.local_branches;
  }
  return (gitOptions.value?.free_branches || []).map((name) => ({ name }));
});

const localBranchOptions = computed(() => [
  { value: '', label: 'Select a local branch...' },
  ...localBranches.value.map((br) => {
    if (br.checked_out_in === 'primary') {
      return {
        value: br.name,
        label: `${br.name} (checked out in main repo)`,
        disabled: true,
      };
    }
    if (br.checked_out_in === 'worktree') {
      return {
        value: br.name,
        label: `${br.name} (worktree: ${worktreeName(br.worktree_path || '')})${br.in_use ? ' [In Use]' : ''}`,
        disabled: Boolean(br.in_use),
      };
    }
    return {
      value: br.name,
      label: br.name,
      disabled: false,
    };
  }),
]);

function applyDefaultProjectSelection() {
  selectedProjectId.value = '';
  if (props.defaultProjectId && props.projects.some((p) => p.id === props.defaultProjectId)) {
    selectedProjectId.value = props.defaultProjectId;
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      errorMessage.value = '';
      taskPrompt.value = '';
      branchName.value = '';
      targetMode.value = 'new_branch';
      selectedWorkDir.value = '';
      selectedFreeBranch.value = '';
      gitOptions.value = null;
      isSubmitting.value = false;
      hasUserSelectedProject.value = false;

      applyDefaultProjectSelection();
      if (selectedProjectId.value) {
        fetchGitOptions(selectedProjectId.value);
      }

      nextTick(() => {
        promptInputRef.value?.focus();
      });
    } else {
      clearContextFiles();
    }
  },
  { immediate: true }
);

watch([() => props.projects, () => props.defaultProjectId], () => {
  if (props.open && !hasUserSelectedProject.value) {
    applyDefaultProjectSelection();
  }
});

async function fetchGitOptions(id: string) {
  gitOptions.value = null;
  selectedWorkDir.value = '';
  selectedFreeBranch.value = '';
  targetMode.value = 'new_branch';
  if (!id) return;
  const proj = props.projects.find((p) => p.id === id);
  if (proj && !proj.has_commits) {
    return;
  }
  isLoadingGitOptions.value = true;
  try {
    const res = await fetch(`/api/projects/${encodeURIComponent(id)}/git-options`);
    if (res.ok) {
      gitOptions.value = await res.json();
    }
  } catch {
    // ignore fetch error; fallback to New Branch mode
  } finally {
    isLoadingGitOptions.value = false;
  }
}

watch(selectedProjectId, (id) => {
  fetchGitOptions(id);
});

async function handleSubmit() {
  if (!selectedProjectId.value) {
    errorMessage.value = 'Please select a target project.';
    return;
  }
  if (!selectedProjectHasCommits.value) {
    errorMessage.value = 'Selected project has no commits yet. Create an initial commit first.';
    return;
  }
  const prompt = taskPrompt.value.trim();
  if (!prompt) {
    errorMessage.value = 'Task description cannot be empty.';
    return;
  }
  if (targetMode.value === 'existing_worktree' && !selectedWorkDir.value) {
    errorMessage.value = 'Please select an existing linked worktree.';
    return;
  }
  if (targetMode.value === 'existing_branch') {
    if (!selectedFreeBranch.value) {
      errorMessage.value = 'Please select a local branch.';
      return;
    }
    const branchInfo = localBranches.value.find((b) => b.name === selectedFreeBranch.value);
    if (branchInfo?.checked_out_in === 'primary') {
      errorMessage.value = 'The branch checked out in the main repository cannot be used in a separate worktree.';
      return;
    }
    if (branchInfo?.in_use) {
      errorMessage.value = 'The worktree for the selected branch is currently locked by an active run.';
      return;
    }
  }

  isSubmitting.value = true;
  errorMessage.value = '';

  try {
    const selectedBranchInfo =
      targetMode.value === 'existing_branch'
        ? localBranches.value.find((b) => b.name === selectedFreeBranch.value)
        : undefined;

    let res: Response;
    if (attachedFiles.value.length > 0) {
      const formData = new FormData();
      formData.append('project_id', selectedProjectId.value);
      formData.append('prompt', prompt);
      if (targetMode.value === 'existing_worktree') {
        formData.append('work_dir', selectedWorkDir.value);
      } else if (targetMode.value === 'existing_branch') {
        if (selectedBranchInfo?.checked_out_in === 'worktree' && selectedBranchInfo.worktree_path) {
          formData.append('work_dir', selectedBranchInfo.worktree_path);
        }
        formData.append('branch', selectedFreeBranch.value);
      } else if (branchName.value.trim()) {
        formData.append('branch', branchName.value.trim());
      }
      for (const item of attachedFiles.value) {
        formData.append('files', item.file, item.name);
      }
      res = await fetch('/api/runs', {
        method: 'POST',
        body: formData,
      });
    } else {
      const payload: { project_id: string; prompt: string; branch?: string; work_dir?: string } = {
        project_id: selectedProjectId.value,
        prompt,
      };
      if (targetMode.value === 'existing_worktree') {
        payload.work_dir = selectedWorkDir.value;
      } else if (targetMode.value === 'existing_branch') {
        if (selectedBranchInfo?.checked_out_in === 'worktree' && selectedBranchInfo.worktree_path) {
          payload.work_dir = selectedBranchInfo.worktree_path;
        }
        payload.branch = selectedFreeBranch.value;
      } else if (branchName.value.trim()) {
        payload.branch = branchName.value.trim();
      }

      res = await fetch('/api/runs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
    }

    if (!res.ok) {
      const errText = await res.text();
      throw new Error(errText || `Failed to create run: HTTP ${res.status}`);
    }

    const data = await res.json();
    clearContextFiles();
    emit('run-created', data.id);
    emit('close');
  } catch (err: any) {
    errorMessage.value = err.message || 'An error occurred while launching the run.';
  } finally {
    isSubmitting.value = false;
  }
}
</script>

<template>
  <div v-if="open" class="modal-backdrop" @click.self="emit('close')">
    <div class="modal-dialog">
      <div class="modal-header">
        <OnyxHeadline is="h3">New Pipeline Run</OnyxHeadline>
        <button class="close-btn" @click="emit('close')">&times;</button>
      </div>

      <div class="modal-body">
        <div v-if="errorMessage" class="error-banner">
          {{ errorMessage }}
        </div>

        <div class="form-group">
          <OnyxSelect
            v-model="selectedProjectId"
            label="Target Project"
            list-label="Target Projects"
            :options="projectOptions"
            hide-clear-icon
            @update:model-value="hasUserSelectedProject = true"
          />
          <span class="field-hint">
            Favorited projects appear at the top with a star (★).
          </span>
        </div>

        <div class="form-group">
          <div class="label-row">
            <label class="form-label" for="task-prompt">Task Requirements &amp; Scope</label>
            <span class="char-count">{{ taskPrompt.length }} characters</span>
          </div>
          <div class="mention-input-wrapper">
            <textarea
              id="task-prompt"
              ref="promptInputRef"
              v-model="taskPrompt"
              class="native-textarea"
              rows="8"
              placeholder="Describe the feature, bugfix, or task you want to implement... (Enter to newline, Ctrl+V to paste screenshots)"
              @paste="handlePaste"
              @input="mention.syncTrigger"
              @click="mention.syncTrigger"
              @keyup="mention.syncTrigger"
              @blur="mention.onBlur"
              @keydown="mention.handleKeydown"
            ></textarea>
            <MentionDropdown
              :open="mention.isOpen.value"
              :kind="mention.trigger.value?.kind ?? null"
              :items="mention.items.value"
              :active-index="mention.activeIndex.value"
              :loading="mention.loadingFiles.value"
              placement="bottom"
              @select="mention.selectItem"
            />
          </div>
        </div>

        <div class="form-group">
          <div class="label-row">
            <label class="form-label">Context Attachments</label>
            <span class="char-count">{{ attachedFiles.length }} / {{ MAX_CONTEXT_FILES }} files</span>
          </div>
          <div
            class="context-dropzone"
            :class="{ 'is-dragging': isDraggingOver }"
            @dragenter.prevent="isDraggingOver = true"
            @dragover.prevent="isDraggingOver = true"
            @dragleave.prevent="isDraggingOver = false"
            @drop.prevent="handleDrop"
          >
            <input
              ref="fileInputRef"
              type="file"
              multiple
              class="hidden-file-input"
              @change="handleFileInputChange"
            />
            <div class="dropzone-row">
              <span class="dropzone-text">Drag &amp; drop files, paste screenshots, or</span>
              <button type="button" class="attach-btn" @click="fileInputRef?.click()">Attach Files</button>
            </div>
            <div v-if="attachedFiles.length > 0" class="context-chip-list">
              <div v-for="item in attachedFiles" :key="item.id" class="context-chip">
                <img v-if="item.isImage && item.previewUrl" :src="item.previewUrl" :alt="item.name" class="context-chip-thumb" />
                <span v-else class="context-chip-badge">FILE</span>
                <span class="context-chip-name" :title="item.name">{{ item.name }}</span>
                <span class="context-chip-size">{{ formatFileSize(item.size) }}</span>
                <button type="button" class="context-chip-remove" title="Remove attachment" @click="removeContextFile(item.id)">&times;</button>
              </div>
            </div>
            <p class="context-hint">Stored in <code>.dxc/context/</code> for Specify and excluded from Finalize commits.</p>
          </div>
        </div>

        <div v-if="selectedProject && !selectedProjectHasCommits" class="commit-warning-banner">
          This repository has no commits yet. Create an initial commit before starting a run.
        </div>

        <div class="form-group">
          <label class="form-label">Target Worktree / Branch</label>
          <div class="mode-tabs">
            <button
              type="button"
              class="mode-tab"
              :class="{ active: targetMode === 'new_branch' }"
              @click="targetMode = 'new_branch'"
            >
              New Branch
            </button>
            <button
              type="button"
              class="mode-tab"
              :class="{ active: targetMode === 'existing_worktree' }"
              :disabled="!gitOptions || gitOptions.worktrees.length === 0"
              @click="targetMode = 'existing_worktree'"
            >
              Existing Worktree ({{ gitOptions?.worktrees.length ?? 0 }})
            </button>
            <button
              type="button"
              class="mode-tab"
              :class="{ active: targetMode === 'existing_branch' }"
              :disabled="!gitOptions || localBranches.length === 0"
              @click="targetMode = 'existing_branch'"
            >
              Existing Branch ({{ localBranches.length }})
            </button>
          </div>
        </div>

        <div v-if="targetMode === 'new_branch'" class="form-group">
          <OnyxInput
            id="branch-name"
            v-model="branchName"
            label="Branch Name (Optional)"
            placeholder="e.g. feat/add-oauth-flow (auto-derived if blank)"
          />
          <span class="field-hint">
            Leave blank to automatically derive from the task prompt.
          </span>
        </div>

        <div v-else-if="targetMode === 'existing_worktree'" class="form-group">
          <OnyxSelect
            id="existing-worktree"
            v-model="selectedWorkDir"
            label="Linked Worktree"
            list-label="Linked Worktrees"
            :options="worktreeOptions"
            hide-clear-icon
          />
          <span class="field-hint">
            Adopts an existing linked worktree. Worktrees marked [In Use] are locked by an active run.
          </span>
        </div>

        <div v-else-if="targetMode === 'existing_branch'" class="form-group">
          <OnyxSelect
            id="existing-branch"
            v-model="selectedFreeBranch"
            label="Local Branch"
            list-label="Local Branches"
            :options="localBranchOptions"
            hide-clear-icon
          />
          <span class="field-hint">
            All local branches are listed. Free branches create a &lt;REPO&gt;--&lt;BRANCH&gt; worktree; branches with a linked worktree reuse it. The branch checked out in the main repo cannot be selected.
          </span>
        </div>
      </div>

      <div class="modal-footer">
        <OnyxButton
          label="Cancel"
          color="neutral"
          mode="outline"
          @click="emit('close')"
        />
        <OnyxButton
          label="Launch Run"
          color="primary"
          :loading="isSubmitting"
          :disabled="selectedProject !== null && !selectedProjectHasCommits"
          @click="handleSubmit"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
.modal-backdrop {
  position: fixed;
  inset: 0;
  background: var(--onyx-color-component-opacity-backdrop-medium, rgba(0, 0, 0, 0.7));
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1000;
  padding: 16px;
}

.modal-dialog {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 12px;
  width: 100%;
  max-width: 560px;
  box-shadow: 0 20px 25px -5px rgba(0, 0, 0, 0.5), 0 8px 10px -6px rgba(0, 0, 0, 0.5);
  display: flex;
  flex-direction: column;
}

.modal-header {
  padding: 18px 20px;
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.close-btn {
  background: transparent;
  border: none;
  font-size: 1.5rem;
  color: var(--onyx-color-text-icons-neutral-soft);
  cursor: pointer;
  padding: 0 4px;
}

.close-btn:hover {
  color: var(--onyx-color-text-icons-neutral-intense);
}

.modal-body {
  padding: 20px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.error-banner {
  background: var(--onyx-color-base-danger-100);
  border: 1px solid var(--onyx-color-component-border-danger);
  color: var(--onyx-color-text-icons-danger-intense);
  padding: 10px 14px;
  border-radius: 6px;
  font-size: 0.85rem;
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.label-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.form-label {
  font-size: 0.85rem;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-intense);
}

.char-count {
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.field-hint {
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.commit-warning-banner {
  padding: 10px 12px;
  border-radius: 6px;
  background: var(--onyx-color-base-warning-100, #fef3c7);
  border: 1px solid var(--onyx-color-base-warning-300, #fcd34d);
  color: var(--onyx-color-text-icons-warning-intense, #b45309);
  font-size: 0.85rem;
}

.mode-tabs {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.mode-tab {
  padding: 6px 12px;
  border-radius: 6px;
  border: 1px solid var(--onyx-color-component-border-neutral);
  background: var(--onyx-color-base-background-tinted);
  color: var(--onyx-color-text-icons-neutral-medium);
  font-size: 0.85rem;
  cursor: pointer;
}

.mode-tab.active {
  border-color: var(--onyx-color-base-primary-500, #3b82f6);
  background: var(--onyx-color-base-primary-100, rgba(59, 130, 246, 0.12));
  color: var(--onyx-color-text-icons-primary-intense, #1d4ed8);
  font-weight: 600;
}

.mode-tab:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.mention-input-wrapper {
  position: relative;
  width: 100%;
}

.native-select,
.native-input,
.native-textarea {
  width: 100%;
  box-sizing: border-box;
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 6px;
  color: var(--onyx-color-text-icons-neutral-intense);
  padding: 8px 12px;
  font-family: inherit;
  font-size: 0.9rem;
}

.native-textarea {
  display: block;
}

.native-select:focus,
.native-input:focus,
.native-textarea:focus {
  outline: none;
  border-color: var(--onyx-color-component-border-primary);
}

.native-textarea {
  resize: vertical;
  line-height: 1.4;
  min-height: 176px;
}

.modal-footer {
  padding: 14px 20px;
  border-top: 1px solid var(--onyx-color-component-border-neutral);
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}
.hidden-file-input {
  display: none;
}

.context-dropzone {
  border: 1px dashed var(--onyx-color-base-neutral-400, #475569);
  border-radius: 0.375rem;
  padding: 0.625rem 0.75rem;
  background: var(--onyx-color-base-background-tinted, rgba(255, 255, 255, 0.02));
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.context-dropzone.is-dragging {
  border-color: var(--onyx-color-base-primary-500, #3b82f6);
  background: var(--onyx-color-base-primary-100);
}

.dropzone-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
}

.dropzone-text {
  font-size: 0.8125rem;
  color: var(--onyx-color-text-icons-neutral-medium, #94a3b8);
}

.attach-btn {
  padding: 0.25rem 0.625rem;
  font-size: 0.8125rem;
  font-weight: 500;
  border-radius: 0.25rem;
  border: 1px solid var(--onyx-color-base-neutral-400, #475569);
  background: transparent;
  color: inherit;
  cursor: pointer;
}

.attach-btn:hover {
  border-color: var(--onyx-color-base-primary-500, #3b82f6);
}

.context-chip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-top: 0.625rem;
}

.context-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.25rem 0.5rem;
  border-radius: 0.375rem;
  border: 1px solid var(--onyx-color-component-border-neutral);
  background: var(--onyx-color-base-background-blank);
  font-size: 0.75rem;
  max-width: 100%;
}

.context-chip-thumb {
  width: 1.5rem;
  height: 1.5rem;
  object-fit: cover;
  border-radius: 0.25rem;
}

.context-chip-badge {
  font-size: 0.625rem;
  font-weight: 600;
  padding: 0.125rem 0.25rem;
  border-radius: 0.25rem;
  background: var(--onyx-color-base-neutral-200);
}

.context-chip-name {
  max-width: 11rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.context-chip-size {
  color: var(--onyx-color-text-icons-neutral-medium, #94a3b8);
}

.context-chip-remove {
  background: transparent;
  border: none;
  color: var(--onyx-color-text-icons-neutral-medium, #94a3b8);
  cursor: pointer;
  font-size: 1rem;
  line-height: 1;
  padding: 0 0.125rem;
}

.context-chip-remove:hover {
  color: #ef4444;
}

.context-hint {
  margin: 0.5rem 0 0;
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-medium, #94a3b8);
}
</style>

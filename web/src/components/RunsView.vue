<script setup lang="ts">
import { ref, computed } from 'vue';
import {
  OnyxBadge,
  OnyxHeadline,
  OnyxIconButton,
  OnyxInput,
  OnyxSelect,
  OnyxTooltip,
} from 'sit-onyx';
import { iconCircleX, iconTrash, iconTriangleWarning } from '@sit-onyx/icons';
import ConfirmAlertModal from './ConfirmAlertModal.vue';
import type { RunState, ProjectInfo } from '../types';

const props = defineProps<{
  runs: RunState[];
  projects: ProjectInfo[];
  selectedRunId?: string;
}>();

const emit = defineEmits<{
  (e: 'select-run', runId: string): void;
  (e: 'run-updated'): void;
  (e: 'run-deleted', runId: string): void;
}>();

const targetRun = ref<RunState | null>(null);
const isCancelDialogOpen = ref(false);
const isCancelling = ref(false);
const cancelError = ref('');
const isDeleteDialogOpen = ref(false);
const isDeleting = ref(false);
const deleteError = ref('');

function requestCancelRun(run: RunState) {
  targetRun.value = run;
  cancelError.value = '';
  isCancelDialogOpen.value = true;
}

async function confirmCancelRun() {
  if (!targetRun.value) return;
  isCancelling.value = true;
  cancelError.value = '';
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(targetRun.value.id)}/cancel`, {
      method: 'POST',
    });
    if (res.ok) {
      isCancelDialogOpen.value = false;
      emit('run-updated');
    } else {
      const text = await res.text().catch(() => '');
      cancelError.value = text.trim() || `Failed to cancel run (HTTP ${res.status}).`;
    }
  } catch (err) {
    cancelError.value = err instanceof Error ? err.message : 'Network error while cancelling run.';
  } finally {
    isCancelling.value = false;
  }
}

function requestDeleteRun(run: RunState) {
  targetRun.value = run;
  deleteError.value = '';
  isDeleteDialogOpen.value = true;
}

async function confirmDeleteRun() {
  if (!targetRun.value) return;
  const deletedId = targetRun.value.id;
  isDeleting.value = true;
  deleteError.value = '';
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(deletedId)}`, {
      method: 'DELETE',
    });
    if (res.ok) {
      isDeleteDialogOpen.value = false;
      emit('run-deleted', deletedId);
    } else {
      const text = await res.text().catch(() => '');
      deleteError.value = text.trim() || `Failed to delete run (HTTP ${res.status}).`;
    }
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : 'Network error while deleting run.';
  } finally {
    isDeleting.value = false;
  }
}

const filterProject = ref('');
const filterStatus = ref('');
const searchQuery = ref('');

const projectOptions = computed(() => [
  { value: '', label: 'All Projects' },
  ...props.projects.map((p) => ({
    value: p.id,
    label: `${p.is_favorite ? '★ ' : ''}${p.name}`,
  })),
]);

const statusOptions = [
  { value: '', label: 'All Statuses' },
  { value: 'running', label: 'Running' },
  { value: 'waiting_approval', label: 'Waiting Approval' },
  { value: 'completed', label: 'Completed' },
  { value: 'failed', label: 'Failed' },
  { value: 'pending', label: 'Pending' },
];

const filteredRuns = computed(() => {
  return props.runs.filter((r) => {
    if (filterProject.value && r.project_id !== filterProject.value && r.project_name !== filterProject.value) {
      return false;
    }
    if (filterStatus.value && r.status !== filterStatus.value) {
      return false;
    }
    const q = searchQuery.value.trim().toLowerCase();
    if (q) {
      const matchTitle = (r.title || '').toLowerCase().includes(q);
      const matchId = (r.id || '').toLowerCase().includes(q);
      const matchBranch = (r.branch || '').toLowerCase().includes(q);
      const matchProject = (r.project_name || r.project_id || '').toLowerCase().includes(q);
      if (!matchTitle && !matchId && !matchBranch && !matchProject) {
        return false;
      }
    }
    return true;
  });
});

function isCancellable(status: string): boolean {
  return status === 'pending' || status === 'running' || status === 'waiting_approval';
}

function getStatusColor(status: string) {
  switch (status) {
    case 'completed':
      return 'success';
    case 'failed':
      return 'danger';
    case 'waiting_approval':
      return 'warning';
    case 'running':
      return 'primary';
    default:
      return 'neutral';
  }
}
</script>

<template>
  <div class="runs-view">
    <div class="view-header">
      <div>
        <OnyxHeadline is="h2">Global Runs Dashboard</OnyxHeadline>
        <span class="subtext">
          {{ filteredRuns.length }} of {{ runs.length }} runs
        </span>
      </div>

      <div class="filter-toolbar">
        <div class="filter-select-wrap">
          <OnyxSelect
            v-model="filterProject"
            label="Filter by project"
            list-label="Projects"
            :options="projectOptions"
            hide-label
            hide-clear-icon
          />
        </div>

        <div class="filter-select-wrap">
          <OnyxSelect
            v-model="filterStatus"
            label="Filter by status"
            list-label="Statuses"
            :options="statusOptions"
            hide-label
            hide-clear-icon
          />
        </div>

        <div class="search-input-wrap">
          <OnyxInput
            v-model="searchQuery"
            label="Search runs"
            placeholder="Search by title, run ID, or branch..."
            hide-label
          />
        </div>
      </div>
    </div>

    <!-- Runs Table Card -->
    <div class="runs-table-card">
      <div class="table-container">
        <table class="runs-table">
          <colgroup>
            <col style="width: 22%" />
            <col style="width: 13%" />
            <col style="width: 20%" />
            <col style="width: 10%" />
            <col style="width: 19%" />
            <col style="width: 7%" />
            <col style="width: 9%" />
          </colgroup>
          <thead>
            <tr>
              <th>Run &amp; Task Title</th>
              <th>Project</th>
              <th>Branch / Worktree</th>
              <th>Phase</th>
              <th>Status</th>
              <th>Iter</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in filteredRuns"
              :key="r.id"
              :class="{ 'row-selected': r.id === selectedRunId }"
              @click="emit('select-run', r.id)"
            >
              <td class="cell-title">
                <div class="run-title-text" :title="r.title || r.id">{{ r.title || r.id }}</div>
                <div class="run-id-subtext" :title="r.id">{{ r.id }}</div>
              </td>
              <td>
                <span class="project-tag" :title="r.project_name || r.project_id || 'Workspace'">{{ r.project_name || r.project_id || 'Workspace' }}</span>
              </td>
              <td class="cell-branch">
                <div class="branch-cell">
                  <code :title="r.branch">{{ r.branch }}</code>
                  <OnyxBadge
                    v-if="r.worktree_exists === false"
                    class="worktree-missing-badge"
                    color="warning"
                    density="compact"
                  >
                    Worktree missing
                  </OnyxBadge>
                </div>
              </td>
              <td class="cell-phase">
                <span class="phase-text" :title="r.phase">
                  {{ r.phase }}
                  <span
                    v-if="(r.phase_iterations?.[r.phase] ?? 0) > 0"
                    class="phase-iter-badge"
                    :title="`Phase retries: ${r.phase_iterations?.[r.phase]}/${r.max_iterations}`"
                  >({{ r.phase_iterations?.[r.phase] }}/{{ r.max_iterations }})</span>
                </span>
              </td>
              <td>
                <div class="status-cell">
                  <span
                    v-if="r.current_activity && (r.status === 'running' || r.status === 'waiting_approval')"
                    class="activity-badge"
                  >
                    <span class="mini-spinner"></span>
                    <span
                      class="activity-label"
                      :title="r.current_activity.label || r.current_activity.kind"
                    >{{ r.current_activity.label || r.current_activity.kind }}</span>
                  </span>
                  <OnyxBadge v-else class="status-badge" density="compact" :color="getStatusColor(r.status)">
                    {{ r.status }}
                  </OnyxBadge>
                </div>
              </td>
              <td>
                <span class="iter-text" :title="`Iteration ${r.iteration}`">{{ r.iteration }}</span>
              </td>
              <td class="cell-actions">
                <div class="actions-row">
                  <OnyxTooltip
                    :text="isCancellable(r.status) ? 'Cancel run' : 'Cancel run (run already finished)'"
                    position="top"
                  >
                    <template #default="{ trigger }">
                      <span class="action-tooltip-wrap" v-bind="trigger">
                        <OnyxIconButton
                          label="Cancel run"
                          title=""
                          :icon="iconCircleX"
                          color="danger"
                          density="compact"
                          :disabled="!isCancellable(r.status)"
                          @click.stop="requestCancelRun(r)"
                        />
                      </span>
                    </template>
                  </OnyxTooltip>
                  <OnyxTooltip text="Delete run" position="top">
                    <template #default="{ trigger }">
                      <span class="action-tooltip-wrap" v-bind="trigger">
                        <OnyxIconButton
                          label="Delete run"
                          title=""
                          :icon="iconTrash"
                          color="danger"
                          density="compact"
                          @click.stop="requestDeleteRun(r)"
                        />
                      </span>
                    </template>
                  </OnyxTooltip>
                </div>
              </td>
            </tr>
            <tr v-if="filteredRuns.length === 0">
              <td colspan="7" class="empty-table">
                No runs match the selected filters.
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <ConfirmAlertModal
      v-model:open="isCancelDialogOpen"
      title="Cancel Run?"
      :message="`Are you sure you want to cancel '${targetRun?.title || targetRun?.id || ''}'?`"
      :icon="{ icon: iconTriangleWarning, color: 'warning' }"
      cancel-label="Keep Run"
      confirm-label="Cancel Run"
      confirm-color="danger"
      :loading="isCancelling"
      :error-message="cancelError"
      @confirm="confirmCancelRun"
      @cancel="cancelError = ''"
    />

    <ConfirmAlertModal
      v-model:open="isDeleteDialogOpen"
      title="Delete Run Permanently?"
      message="Are you sure you want to permanently delete this run and its isolated worktree? This action cannot be undone."
      :icon="{ icon: iconTrash, color: 'danger' }"
      cancel-label="Cancel"
      confirm-label="Delete Run"
      confirm-color="danger"
      :loading="isDeleting"
      :error-message="deleteError"
      @confirm="confirmDeleteRun"
      @cancel="deleteError = ''"
    />
  </div>
</template>

<style scoped>
.runs-view {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 16px;
}

.subtext {
  font-size: 0.85rem;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.filter-toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.filter-select-wrap {
  min-width: 180px;
}

.search-input-wrap {
  min-width: 240px;
}

.runs-table-card {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 12px;
  overflow: hidden;
}

.table-container {
  overflow-x: auto;
}

.runs-table {
  table-layout: fixed;
  width: 100%;
  min-width: 1060px;
  border-collapse: collapse;
  text-align: left;
  font-size: 0.85rem;
}

.runs-table th {
  background: var(--onyx-color-base-background-tinted);
  padding: 12px 16px;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-soft);
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
  white-space: nowrap;
}

.runs-table td {
  padding: 12px 16px;
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
  color: var(--onyx-color-text-icons-neutral-medium);
}

.runs-table tbody tr {
  cursor: pointer;
  transition: background 0.15s;
}

.runs-table tbody tr:hover {
  background: var(--onyx-color-base-background-tinted);
}

.runs-table tbody tr.row-selected {
  background: var(--onyx-color-base-background-tinted);
  outline: 1px solid var(--onyx-color-component-border-primary);
}

.cell-title {
  min-width: 0;
}

.run-title-text {
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-intense);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.run-id-subtext {
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-family: var(--onyx-font-family-mono);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.project-tag {
  display: inline-block;
  max-width: 100%;
  background: var(--onyx-color-base-background-tinted);
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 0.75rem;
  line-height: 1.35;
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.branch-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.cell-branch code {
  min-width: 0;
  font-family: var(--onyx-font-family-mono);
  color: var(--onyx-color-text-icons-primary-intense);
  font-size: 0.75rem;
  line-height: 1.35;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.worktree-missing-badge {
  flex-shrink: 0;
}

.cell-actions {
  white-space: nowrap;
}

.actions-row {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.action-tooltip-wrap {
  display: inline-flex;
}

.cell-phase {
  text-transform: capitalize;
}

.phase-text,
.iter-text {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.phase-iter-badge {
  margin-left: 4px;
  font-size: 0.78em;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-variant-numeric: tabular-nums;
}

.status-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: nowrap;
  min-width: 0;
}

.status-badge {
  flex-shrink: 0;
}

.activity-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  max-width: 100%;
  overflow: hidden;
  font-size: 0.75rem;
  line-height: 1.35;
  color: var(--onyx-color-text-icons-primary-intense);
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-primary);
  padding: 2px 8px;
  border-radius: 999px;
}

.activity-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mini-spinner {
  flex-shrink: 0;
  width: 8px;
  height: 8px;
  border: 2px solid var(--onyx-color-base-primary-200);
  border-top-color: var(--onyx-color-base-primary-500);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

@keyframes spin {
  to { transform: rotate(360deg); }
}

.iter-text {
  font-family: var(--onyx-font-family-mono);
  font-size: 0.8rem;
  color: var(--onyx-color-text-icons-neutral-medium);
}

.empty-table {
  text-align: center;
  padding: 40px;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-style: italic;
}
</style>

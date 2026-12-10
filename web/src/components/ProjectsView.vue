<script setup lang="ts">
import { ref, computed } from 'vue';
import {
  OnyxBadge,
  OnyxButton,
  OnyxHeadline,
  OnyxIcon,
  OnyxIconButton,
  OnyxInput,
} from 'sit-onyx';
import { iconCircleAttention, iconStar, iconStarFilled } from '@sit-onyx/icons';
import type { ProjectInfo } from '../types';

const props = defineProps<{
  projects: ProjectInfo[];
  loading?: boolean;
}>();

const emit = defineEmits<{
  (e: 'create-run', projectId: string): void;
  (e: 'edit-config', projectId: string): void;
  (e: 'favorite-toggled', projectId: string, isFavorite: boolean): void;
}>();

const searchQuery = ref('');

const filteredProjects = computed(() => {
  const list = props.projects || [];
  const q = searchQuery.value.trim().toLowerCase();
  if (!q) return list;

  return list.filter((p) => {
    if (p.name.toLowerCase().includes(q)) return true;
    if (p.path.toLowerCase().includes(q)) return true;
    if (
      p.worktrees &&
      p.worktrees.some((wt) => wt.branch && wt.branch.toLowerCase().includes(q))
    ) {
      return true;
    }
    return false;
  });
});

async function toggleFavorite(project: ProjectInfo) {
  const previousState = project.is_favorite;
  project.is_favorite = !previousState;
  emit('favorite-toggled', project.id, project.is_favorite);

  try {
    const res = await fetch(`/api/projects/${encodeURIComponent(project.id)}/favorite`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ favorite: project.is_favorite }),
    });
    if (!res.ok) {
      throw new Error(`Failed to update favorite: ${res.statusText}`);
    }
    const data = await res.json();
    project.is_favorite = data.is_favorite;
  } catch (err) {
    project.is_favorite = previousState;
    console.error('Failed to toggle project favorite:', err);
  }
}
</script>

<template>
  <div class="projects-view">
    <div class="view-header">
      <div>
        <OnyxHeadline is="h2">Primary Projects &amp; Worktrees</OnyxHeadline>
        <span class="subtext">
          {{ filteredProjects.length }} of {{ projects.length }} projects shown
        </span>
      </div>

      <div class="filter-controls">
        <div class="search-wrapper">
          <OnyxInput
            v-model="searchQuery"
            label="Search projects"
            placeholder="Search by name, path, or branch..."
            density="compact"
            hide-label
          />
        </div>
      </div>
    </div>

    <!-- Empty State -->
    <div v-if="filteredProjects.length === 0" class="empty-state">
      <OnyxHeadline is="h3">No matching projects found</OnyxHeadline>
      <p>
        No repositories match the query "{{ searchQuery }}".
      </p>
    </div>

    <!-- Projects Grid -->
    <div v-else class="project-grid">
      <div
        v-for="project in filteredProjects"
        :key="project.id"
        class="project-card"
        :class="{ 'is-favorite': project.is_favorite }"
      >
        <div class="card-header">
          <div class="header-left">
            <div class="title-row">
              <OnyxIconButton
                :label="project.is_favorite ? 'Remove Favorite' : 'Mark as Favorite'"
                :icon="project.is_favorite ? iconStarFilled : iconStar"
                :color="project.is_favorite ? 'primary' : 'neutral'"
                density="compact"
                class="favorite-btn"
                @click="toggleFavorite(project)"
              />
              <span class="project-title">{{ project.name }}</span>
            </div>
            <div class="project-path" :title="project.path">{{ project.path }}</div>
          </div>

          <div class="header-badges">
            <OnyxBadge
              v-if="project.active_run_count > 0"
              color="warning"
              density="compact"
              :label="`${project.active_run_count} running`"
            />
            <OnyxBadge v-else color="neutral" density="compact" label="idle" />
          </div>
        </div>

        <!-- Worktrees Section -->
        <div class="worktrees-section">
          <div class="worktrees-header">
            <span>Worktrees ({{ (project.worktrees || []).length }})</span>
          </div>
          <div class="worktrees-list">
            <template v-if="project.worktrees && project.worktrees.length > 0">
              <div
                v-for="wt in project.worktrees"
                :key="wt.path"
                class="worktree-item"
              >
                <span class="branch-name" :title="wt.path">
                  {{ wt.branch || 'detached' }}
                </span>
                <OnyxBadge
                  :color="wt.is_active ? 'success' : 'neutral'"
                  :label="wt.is_active ? 'active' : 'idle'"
                  density="compact"
                />
              </div>
            </template>
            <div v-else class="no-worktrees">No linked worktrees</div>
          </div>
        </div>

        <!-- Commit Warning -->
        <div v-if="!project.has_commits" class="commit-warning-notice">
          No commits yet. Create an initial commit before starting a run.
        </div>

        <!-- Config Error -->
        <div v-if="project.config_error" class="config-error-notice">
          {{ project.config_error }}
        </div>

        <!-- Project Actions -->
        <div class="card-actions">
          <OnyxButton
            label="+ New Run"
            color="primary"
            density="compact"
            :disabled="!project.has_commits"
            @click="emit('create-run', project.id)"
          />
          <OnyxButton
            label="Edit Config"
            :color="project.config_error ? 'danger' : 'neutral'"
            mode="outline"
            density="compact"
            :icon="project.config_error ? iconCircleAttention : undefined"
            :title="project.config_error || 'Edit Config'"
            @click="emit('edit-config', project.id)"
          />
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.projects-view {
  display: flex;
  flex-direction: column;
  gap: 14px;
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

.filter-controls {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.search-wrapper {
  min-width: 280px;
}

.empty-state {
  text-align: center;
  padding: 48px 24px;
  background: var(--onyx-color-base-background-blank);
  border: 1px dashed var(--onyx-color-component-border-neutral);
  border-radius: 12px;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.project-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(310px, 1fr));
  gap: 12px;
}

.project-card {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 10px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  transition: border-color 0.15s, box-shadow 0.15s;
}

.project-card:hover {
  border-color: var(--onyx-color-component-border-primary);
}

.project-card.is-favorite {
  border-color: var(--onyx-color-base-warning-500);
}

.card-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 10px;
}

.header-left {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.title-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.project-title {
  font-size: 1.05rem;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-intense);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.project-path {
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-family: var(--onyx-font-family-mono);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.favorite-btn {
  flex-shrink: 0;
}

.worktrees-section {
  background: var(--onyx-color-base-background-tinted);
  border-radius: 6px;
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.worktrees-header {
  font-size: 0.7rem;
  font-weight: 600;
  text-transform: uppercase;
  color: var(--onyx-color-text-icons-neutral-soft);
  letter-spacing: 0.05em;
}

.worktrees-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 92px;
  overflow-y: auto;
}

.worktree-item {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 0.76rem;
  padding: 3px 6px;
  border-radius: 4px;
  background: var(--onyx-color-base-background-blank);
}

.branch-name {
  font-family: var(--onyx-font-family-mono);
  color: var(--onyx-color-text-icons-neutral-medium);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.no-worktrees {
  font-size: 0.8rem;
  font-style: italic;
  color: var(--onyx-color-text-icons-neutral-soft);
  padding: 4px;
}

.commit-warning-notice {
  font-size: 0.8rem;
  color: var(--onyx-color-text-icons-warning-intense, #b45309);
  background: var(--onyx-color-base-warning-100, #fef3c7);
  border: 1px solid var(--onyx-color-base-warning-300, #fcd34d);
  border-radius: 6px;
  padding: 6px 10px;
}

.config-error-notice {
  font-size: 0.8rem;
  color: var(--onyx-color-text-icons-danger-intense, #b91c1c);
  background: var(--onyx-color-base-danger-100, #fee2e2);
  border: 1px solid var(--onyx-color-base-danger-300, #fca5a5);
  border-radius: 6px;
  padding: 6px 10px;
}

.card-actions {
  display: flex;
  gap: 10px;
  margin-top: auto;
}
</style>

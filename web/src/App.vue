<script setup lang="ts">
import { ref, onMounted, onUnmounted, computed, watch, nextTick } from 'vue';
import {
  OnyxBadge,
  OnyxButton,
  OnyxHeadline,
  OnyxIconButton,
} from 'sit-onyx';
import {
  iconBell,
  iconBellDisabled,
  iconBellRing,
  iconCircleAttention,
  iconCircleContrast,
  iconMoon,
  iconSunny,
} from '@sit-onyx/icons';
import OnyxApp from './components/OnyxApp.vue';
import DxcLogo from './components/DxcLogo.vue';
import ProjectsView from './components/ProjectsView.vue';
import RunsView from './components/RunsView.vue';
import RunDetailsView from './components/RunDetailsView.vue';
import NewRunModal from './components/NewRunModal.vue';
import ConfigModal from './components/ConfigModal.vue';
import WorkspaceGuardView from './components/WorkspaceGuardView.vue';
import { useRunNotifications } from './composables/useRunNotifications';
import { usePwa } from './composables/usePwa';
import { useColorScheme } from './composables/useColorScheme';
import { clearChatDraft, pruneChatDrafts } from './utils/chatDrafts';
import type { ProjectInfo, RunState, WorkspaceStatus } from './types';

const { canInstall, isOffline, promptInstall } = usePwa();
const { preference: colorSchemePreference, resolvedScheme, cyclePreference: cycleColorScheme } = useColorScheme();

const themeButtonIcon = computed(() => {
  if (colorSchemePreference.value === 'light') return iconSunny;
  if (colorSchemePreference.value === 'dark') return iconMoon;
  return iconCircleContrast;
});

const themeButtonTitle = computed(() => {
  if (colorSchemePreference.value === 'auto') {
    return `Theme: Auto (following OS: ${resolvedScheme.value}). Click to switch to Light.`;
  }
  if (colorSchemePreference.value === 'light') {
    return 'Theme: Light. Click to switch to Dark.';
  }
  return 'Theme: Dark. Click to switch to Auto.';
});

const activeTab = ref<'runs' | 'projects'>('runs');
const projects = ref<ProjectInfo[]>([]);
const runs = ref<RunState[]>([]);
const selectedRunId = ref<string>('');
const selectedRun = computed<RunState | null>(() => runs.value.find((r) => r.id === selectedRunId.value) ?? null);
const runSwitcherBarRef = ref<HTMLElement | null>(null);
const canScrollLeft = ref(false);
const canScrollRight = ref(false);
const runSwitcherScrollbarHeight = ref(0);
const isNewRunModalOpen = ref(false);
const newRunDefaultProjectId = ref('');
const isConfigModalOpen = ref(false);
const configVersion = ref(0);
const editingProjectId = ref('');
const workspaceNotice = ref('');
const workspaceStatus = ref<WorkspaceStatus | null>(null);
const isWorkspaceValid = computed(() => workspaceStatus.value?.is_valid ?? true);

const {
  permission: notificationPermission,
  enabled: notificationsEnabled,
  connect: connectNotifications,
  disconnect: disconnectNotifications,
  toggleNotifications,
} = useRunNotifications({
  onRunAttention: () => {
    void refreshAllSilent();
  },
  onSelectRun: (runId: string) => {
    activeTab.value = 'runs';
    selectedRunId.value = runId;
  },
  onBlocked: (reason) => {
    workspaceNotice.value =
      reason === 'unsupported'
        ? 'Browser OS notifications are unavailable in this context (requires a modern browser on localhost or HTTPS).'
        : 'Browser OS notifications are blocked. Allow notifications for this site in your browser settings.';
    setTimeout(() => (workspaceNotice.value = ''), 6000);
  },
});

const notificationButtonLabel = computed(() => {
  if (notificationPermission.value === 'unsupported') return 'Alerts Unavailable';
  if (notificationPermission.value === 'denied') return 'Alerts Blocked';
  if (notificationPermission.value === 'default') return 'Enable Alerts';
  return notificationsEnabled.value ? 'Alerts On' : 'Alerts Off';
});

const notificationButtonIcon = computed(() => {
  if (notificationPermission.value === 'granted' && notificationsEnabled.value) {
    return iconBellRing;
  }
  if (
    notificationPermission.value === 'denied' ||
    notificationPermission.value === 'unsupported' ||
    (notificationPermission.value === 'granted' && !notificationsEnabled.value)
  ) {
    return iconBellDisabled;
  }
  return iconBell;
});

const notificationButtonTitle = computed(() => {
  if (notificationPermission.value === 'unsupported') {
    return 'Browser Notification API is not supported in this context';
  }
  if (notificationPermission.value === 'denied') {
    return 'Browser notifications are blocked; update site permissions to enable';
  }
  if (notificationPermission.value === 'default') {
    return 'Enable OS notifications for run handoffs and completion';
  }
  return notificationsEnabled.value
    ? 'OS notifications enabled (click to mute)'
    : 'OS notifications muted (click to resume)';
});

let refreshTimer: ReturnType<typeof setInterval> | null = null;

const runningCount = computed(() => {
  return runs.value.filter((r) => r.status === 'running' || r.status === 'waiting_approval').length;
});

const isVerifyModalOpen = ref(false);
let isApplyingUrlState = false;

function readUrlState() {
  const params = new URLSearchParams(window.location.search);
  const tab = params.get('tab');
  const runId = params.get('run') || '';
  const newRun = params.get('newRun') === '1';
  const project = params.get('project') || '';
  const configProject = params.get('config') || '';
  const logs = params.get('logs') === '1';

  isApplyingUrlState = true;
  activeTab.value = tab === 'projects' ? 'projects' : 'runs';
  selectedRunId.value = runId;
  isVerifyModalOpen.value = Boolean(runId && logs);
  isNewRunModalOpen.value = newRun;
  newRunDefaultProjectId.value = project;
  if (configProject === 'workspace') {
    editingProjectId.value = '';
    isConfigModalOpen.value = true;
  } else {
    editingProjectId.value = configProject;
    isConfigModalOpen.value = Boolean(configProject);
  }
  isApplyingUrlState = false;
}

function syncUrlState() {
  if (isApplyingUrlState) return;
  const params = new URLSearchParams();
  if (activeTab.value !== 'runs') {
    params.set('tab', activeTab.value);
  }
  if (selectedRunId.value) {
    params.set('run', selectedRunId.value);
    if (isVerifyModalOpen.value) {
      params.set('logs', '1');
    }
  }
  if (isNewRunModalOpen.value) {
    params.set('newRun', '1');
    if (newRunDefaultProjectId.value) {
      params.set('project', newRunDefaultProjectId.value);
    }
  }
  if (isConfigModalOpen.value) {
    params.set('config', editingProjectId.value || 'workspace');
  }
  const qs = params.toString();
  const nextUrl = qs ? `${window.location.pathname}?${qs}` : window.location.pathname;
  const currentUrl = `${window.location.pathname}${window.location.search}`;
  if (nextUrl !== currentUrl) {
    window.history.pushState(null, '', nextUrl);
  }
}

watch(
  [activeTab, selectedRunId, isVerifyModalOpen, isNewRunModalOpen, newRunDefaultProjectId, isConfigModalOpen, editingProjectId],
  () => {
    if (!selectedRunId.value && isVerifyModalOpen.value) {
      isVerifyModalOpen.value = false;
    }
    syncUrlState();
  }
);

onMounted(async () => {
  readUrlState();
  window.addEventListener('popstate', readUrlState);
  window.addEventListener('keydown', handleGlobalKeydown);
  await refreshAll();
  if (isNewRunModalOpen.value && !newRunDefaultProjectId.value) {
    newRunDefaultProjectId.value = resolveActiveRunProjectId();
  }
  refreshTimer = setInterval(refreshAllSilent, 4000);
  connectNotifications();
});

onUnmounted(() => {
  window.removeEventListener('popstate', readUrlState);
  window.removeEventListener('keydown', handleGlobalKeydown);
  if (refreshTimer) clearInterval(refreshTimer);
  disconnectNotifications();
});

async function refreshAll() {
  await Promise.all([loadWorkspaceStatus(), loadProjects(), loadRuns()]);
}

async function refreshAllSilent() {
  await Promise.all([loadWorkspaceStatus(), loadProjects(), loadRuns()]);
}

async function loadWorkspaceStatus() {
  try {
    const res = await fetch('/api/workspace/status');
    if (!res.ok) return;
    workspaceStatus.value = await res.json();
  } catch (_) {}
}

async function loadProjects() {
  try {
    const res = await fetch('/api/projects');
    if (!res.ok) return;
    projects.value = await res.json();
  } catch (_) {}
}

async function loadRuns() {
  try {
    const res = await fetch('/api/runs');
    if (!res.ok) return;
    runs.value = await res.json();
    pruneChatDrafts(runs.value.map((r) => r.id));
    if (!selectedRunId.value && runs.value.length > 0) {
      // Don't auto-open details by default unless desired
    }
  } catch (_) {}
}

function normalizePath(path?: string): string {
  return path ? path.replace(/\/+$/, '') : '';
}

function resolveActiveRunProjectId(): string {
  if (activeTab.value !== 'runs' || !selectedRunId.value) {
    return '';
  }
  const run = runs.value.find((r) => r.id === selectedRunId.value);
  if (!run) {
    return '';
  }
  if (projects.value.length === 0) {
    return run.project_id || '';
  }

  if (run.project_id) {
    const byId = projects.value.find((p) => p.id === run.project_id);
    if (byId) return byId.id;
  }

  const normalizedRepoDir = normalizePath(run.repo_dir);
  if (normalizedRepoDir) {
    const byPath = projects.value.find((p) => normalizePath(p.path) === normalizedRepoDir);
    if (byPath) return byPath.id;
  }

  if (run.project_name) {
    const byName = projects.value.find((p) => p.name === run.project_name);
    if (byName) return byName.id;
  }

  return '';
}

function handleOpenNewRun(projectId?: string) {
  newRunDefaultProjectId.value = projectId || resolveActiveRunProjectId();
  isNewRunModalOpen.value = true;
}

function handleRunCreated(newRunId: string) {
  selectedRunId.value = newRunId;
  activeTab.value = 'runs';
  refreshAll();
}

function handleOpenConfig(projectId: string) {
  editingProjectId.value = projectId;
  isConfigModalOpen.value = true;
}

function handleOpenWorkspaceConfig() {
  editingProjectId.value = '';
  isConfigModalOpen.value = true;
}

const selectedRunHasConfigError = computed(() => {
  const run = selectedRun.value;
  const workspaceError = Boolean(workspaceStatus.value?.config_error);
  if (!run) return workspaceError;

  const normalizedRepoDir = normalizePath(run.repo_dir);
  const normalizedWorkspacePath = normalizePath(workspaceStatus.value?.path);
  if (normalizedRepoDir && normalizedWorkspacePath && normalizedRepoDir === normalizedWorkspacePath) {
    return workspaceError;
  }

  const proj = projects.value.find(
    (p) => (run.project_id && p.id === run.project_id) || (normalizedRepoDir && normalizePath(p.path) === normalizedRepoDir)
  );
  if (proj) return Boolean(proj.config_error);
  return workspaceError;
});

function handleEditRunProjectConfig(repoDir: string) {
  const normalizedRepoDir = normalizePath(repoDir);
  const normalizedWorkspacePath = normalizePath(workspaceStatus.value?.path);
  if (normalizedRepoDir && normalizedRepoDir !== normalizedWorkspacePath) {
    const proj =
      projects.value.find((p) => normalizePath(p.path) === normalizedRepoDir) ??
      (selectedRun.value?.project_id
        ? projects.value.find((p) => p.id === selectedRun.value?.project_id)
        : undefined);
    if (proj) {
      handleOpenConfig(proj.id);
      return;
    }
  }
  handleOpenWorkspaceConfig();
}

function handleConfigSaved() {
  configVersion.value++;
  refreshAll();
}

function handleSelectRun(runId: string) {
  if (selectedRunId.value === runId) {
    selectedRunId.value = ''; // Toggle close if clicked again
  } else {
    selectedRunId.value = runId;
  }
}

function handleRunDeleted(deletedId: string) {
  clearChatDraft(deletedId);
  if (selectedRunId.value === deletedId) {
    selectedRunId.value = '';
  }
  refreshAll();
}

function updateRunSwitcherOverflow() {
  const el = runSwitcherBarRef.value;
  if (!el) {
    canScrollLeft.value = false;
    canScrollRight.value = false;
    runSwitcherScrollbarHeight.value = 0;
    return;
  }
  const maxScroll = el.scrollWidth - el.clientWidth;
  canScrollLeft.value = el.scrollLeft > 1;
  canScrollRight.value = maxScroll > 1 && el.scrollLeft < maxScroll - 1;
  runSwitcherScrollbarHeight.value = Math.max(0, el.offsetHeight - el.clientHeight);
}

function scrollActiveRunPillIntoView() {
  nextTick(() => {
    const activePill = runSwitcherBarRef.value?.querySelector('.run-switcher-pill.is-active');
    if (activePill instanceof HTMLElement) {
      activePill.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
    updateRunSwitcherOverflow();
  });
}

let runSwitcherResizeObserver: ResizeObserver | null = null;
watch(runSwitcherBarRef, (el) => {
  runSwitcherResizeObserver?.disconnect();
  runSwitcherResizeObserver = null;
  if (el && typeof ResizeObserver !== 'undefined') {
    runSwitcherResizeObserver = new ResizeObserver(() => {
      updateRunSwitcherOverflow();
    });
    runSwitcherResizeObserver.observe(el);
  }
  nextTick(updateRunSwitcherOverflow);
});

watch([() => runs.value.length, selectedRunId], () => {
  nextTick(updateRunSwitcherOverflow);
});

onUnmounted(() => {
  runSwitcherResizeObserver?.disconnect();
  runSwitcherResizeObserver = null;
});

function switchRelativeRun(delta: 1 | -1) {
  if (runs.value.length <= 1) return;
  const currentIndex = runs.value.findIndex((r) => r.id === selectedRunId.value);
  const nextIndex =
    currentIndex === -1
      ? 0
      : (currentIndex + delta + runs.value.length) % runs.value.length;
  selectedRunId.value = runs.value[nextIndex].id;
  scrollActiveRunPillIntoView();
}

function handleGlobalKeydown(e: KeyboardEvent) {
  if (e.key !== 'Tab' || !e.ctrlKey || e.metaKey || e.altKey) {
    return;
  }
  if (!isWorkspaceValid.value || activeTab.value !== 'runs' || !selectedRunId.value) {
    return;
  }
  if (
    isNewRunModalOpen.value ||
    isConfigModalOpen.value ||
    isVerifyModalOpen.value ||
    document.querySelector('dialog[open], [aria-modal="true"]')
  ) {
    return;
  }
  e.preventDefault();
  switchRelativeRun(e.shiftKey ? -1 : 1);
}

async function initWorkspace() {
  try {
    const res = await fetch('/api/workspace/init', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ force: false }),
    });
    if (res.ok) {
      workspaceNotice.value = 'Workspace initialized successfully with .dxc.yaml template and harness files.';
      setTimeout(() => (workspaceNotice.value = ''), 4000);
      await Promise.all([loadWorkspaceStatus(), loadProjects()]);
    }
  } catch (_) {}
}
</script>

<template>
  <OnyxApp>
    <div class="app-shell" :class="{ 'is-run-detail': activeTab === 'runs' && Boolean(selectedRunId) }">
      <!-- Top Navigation Bar -->
      <header class="app-header">
        <div class="header-branding">
          <DxcLogo :size="36" />
          <div>
            <h1 class="brand-title">DevEx Conductor</h1>
            <span class="brand-subtext">Deterministic Engineering Workflows</span>
          </div>
        </div>

        <nav v-if="isWorkspaceValid" class="nav-tabs">
          <button
            class="tab-btn"
            :class="{ active: activeTab === 'runs' }"
            @click="activeTab = 'runs'; selectedRunId = ''"
          >
            Global Runs
            <OnyxBadge
              v-if="runningCount > 0"
              color="warning"
              :label="`${runningCount} active`"
              density="compact"
            />
          </button>
          <button
            class="tab-btn"
            :class="{ active: activeTab === 'projects' }"
            @click="activeTab = 'projects'"
          >
            Projects &amp; Worktrees
            <OnyxBadge
              color="neutral"
              :label="`${projects.length}`"
              density="compact"
            />
          </button>
        </nav>
        <div v-else class="header-guard-badge">
          <OnyxBadge color="danger" label="Workspace Guard Active" density="compact" />
        </div>

        <div class="header-actions">
          <OnyxIconButton
            :label="themeButtonTitle"
            :icon="themeButtonIcon"
            color="neutral"
            density="compact"
            @click="cycleColorScheme"
          />
          <OnyxButton
            v-if="canInstall"
            label="Install App"
            color="primary"
            mode="outline"
            density="compact"
            @click="promptInstall"
          />
          <OnyxButton
            :label="notificationButtonLabel"
            :icon="notificationButtonIcon"
            :title="notificationButtonTitle"
            :color="notificationPermission === 'granted' && notificationsEnabled ? 'primary' : 'neutral'"
            mode="outline"
            density="compact"
            @click="toggleNotifications"
          />
          <OnyxButton
            v-if="workspaceStatus?.needs_setup"
            label="Setup Workspace"
            color="neutral"
            mode="outline"
            density="compact"
            @click="initWorkspace"
          />
          <OnyxButton
            label="Workspace Config"
            :color="workspaceStatus?.config_error ? 'danger' : 'neutral'"
            mode="outline"
            density="compact"
            :icon="workspaceStatus?.config_error ? iconCircleAttention : undefined"
            :title="workspaceStatus?.config_error || 'Workspace Config'"
            @click="handleOpenWorkspaceConfig()"
          />
          <OnyxButton
            label="+ New Run"
            color="primary"
            density="compact"
            :disabled="!isWorkspaceValid || (projects.length > 0 && projects.every((p) => !p.has_commits))"
            @click="handleOpenNewRun()"
          />
        </div>
      </header>

      <div v-if="isOffline" class="offline-banner" role="status">
        Offline mode: UI shell cached locally, server API unreachable.
      </div>

      <!-- Workspace notice banner -->
      <div v-if="workspaceNotice" class="workspace-notice">
        {{ workspaceNotice }}
      </div>

      <!-- Main Body Content -->
      <main class="app-main">
        <!-- Guard View if workspace is invalid -->
        <WorkspaceGuardView
          v-if="!isWorkspaceValid"
          :status="workspaceStatus"
          @refresh="refreshAll"
        />

        <template v-else>
          <!-- Global Runs Tab -->
          <div v-show="activeTab === 'runs'" class="tab-content">
            <!-- Selected Run Details Section -->
            <div v-if="selectedRunId" class="details-section">
              <div
                v-if="runs.length > 0"
                ref="runSwitcherBarRef"
                class="run-switcher-bar"
                :class="{ 'can-scroll-left': canScrollLeft, 'can-scroll-right': canScrollRight }"
                :style="{ '--run-switcher-scrollbar-h': `${runSwitcherScrollbarHeight}px` }"
                aria-label="Switch run"
                @scroll="updateRunSwitcherOverflow"
              >
                <button
                  v-for="r in runs"
                  :key="r.id"
                  type="button"
                  class="run-switcher-pill"
                  :class="{ 'is-active': r.id === selectedRunId, 'is-missing-worktree': r.worktree_exists === false }"
                  :title="`${r.title || r.id} (${r.status}${r.branch ? ' · ' + r.branch : ''}${r.worktree_exists === false ? ' · Worktree missing' : ''})`"
                  @click="selectedRunId = r.id; scrollActiveRunPillIntoView()"
                >
                  <span class="run-dot" :class="`dot-${r.status}`"></span>
                  <span class="run-pill-label">{{ r.title || r.id }}</span>
                  <span v-if="r.worktree_exists === false" class="run-pill-missing" title="Worktree missing">!</span>
                </button>
              </div>

              <RunDetailsView
                :run-id="selectedRunId"
                :initial-run="selectedRun"
                :projects="projects"
                :verify-modal-open="isVerifyModalOpen"
                :has-config-error="selectedRunHasConfigError"
                :config-version="configVersion"
                @update:verify-modal-open="isVerifyModalOpen = $event"
                @close="selectedRunId = ''"
                @run-updated="refreshAll"
                @run-deleted="handleRunDeleted"
                @edit-project-config="handleEditRunProjectConfig"
              />
            </div>

            <!-- Runs Table View -->
            <RunsView
              v-else
              :runs="runs"
              :projects="projects"
              :selected-run-id="selectedRunId"
              @select-run="handleSelectRun"
              @run-updated="refreshAll"
              @run-deleted="handleRunDeleted"
            />
          </div>

          <!-- Projects & Worktrees Tab -->
          <div v-show="activeTab === 'projects'" class="tab-content">
            <ProjectsView
              :projects="projects"
              @create-run="handleOpenNewRun"
              @edit-config="handleOpenConfig"
              @favorite-toggled="refreshAll"
            />
          </div>
        </template>
      </main>

      <!-- Modals -->
      <NewRunModal
        :open="isNewRunModalOpen"
        :projects="projects"
        :default-project-id="newRunDefaultProjectId"
        @close="isNewRunModalOpen = false"
        @run-created="handleRunCreated"
      />

      <ConfigModal
        :open="isConfigModalOpen"
        :project-id="editingProjectId"
        @close="isConfigModalOpen = false"
        @saved="handleConfigSaved"
      />
    </div>
  </OnyxApp>
</template>

<style>
* {
  box-sizing: border-box;
  scrollbar-width: thin;
  scrollbar-color: var(--onyx-color-component-border-neutral, rgba(148, 163, 184, 0.3)) transparent;
}

.onyx-app__page,
.onyx-page__main {
  overflow-y: scroll !important;
  scrollbar-gutter: stable;
  overflow-x: hidden !important;
}

::-webkit-scrollbar {
  width: 8px;
  height: 8px;
}

::-webkit-scrollbar-track {
  background: transparent;
}

::-webkit-scrollbar-thumb {
  background-color: var(--onyx-color-component-border-neutral, rgba(148, 163, 184, 0.3));
  border-radius: var(--onyx-radius-full, 9999px);
  border: 2px solid transparent;
  background-clip: content-box;
  transition: background-color 0.2s ease-in-out;
}

::-webkit-scrollbar-thumb:hover {
  background-color: var(--onyx-color-text-icons-primary-intense);
}

::-webkit-scrollbar-corner {
  background: transparent;
}

.onyx-badge:not(.onyx-badge--dot):not(:has(.onyx-badge__icon)) {
  font-size: 0.75rem;
  line-height: 1.35;
  padding: 2px 8px;
  font-weight: 500;
}
</style>

<style scoped>
.app-shell {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  padding: 8px 24px 24px;
  max-width: 1400px;
  margin: 0 auto;
  gap: 14px;
}

.app-shell.is-run-detail {
  height: 100dvh;
  min-height: 0;
  overflow: hidden;
  padding-bottom: 14px;
}

@media (max-width: 900px) {
  .app-shell.is-run-detail {
    height: auto;
    min-height: 100vh;
    overflow: visible;
    padding-bottom: 24px;
  }
}

.app-header {
  display: flex;
  justify-content: space-between;
  align-items: stretch;
  flex-wrap: wrap;
  gap: 16px;
  padding-bottom: 0;
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
  flex-shrink: 0;
}

.header-branding {
  display: flex;
  align-items: center;
  gap: 10px;
  padding-bottom: 8px;
}

.offline-banner {
  background: var(--onyx-color-base-warning-200, #3a2b10);
  color: var(--onyx-color-text-icons-warning-intense, #ffd166);
  border-bottom: 1px solid var(--onyx-color-base-warning-400, #8a6518);
  padding: 6px 16px;
  font-size: 0.8rem;
  font-weight: 500;
  text-align: center;
}

.brand-title {
  margin: 0;
  font-size: 1.15rem;
  font-weight: 700;
  line-height: 1.15;
  color: var(--onyx-color-text-icons-neutral-intense);
}

.brand-subtext {
  font-size: 0.72rem;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.nav-tabs {
  display: flex;
  align-items: flex-end;
  gap: 8px;
}

.header-guard-badge {
  display: flex;
  align-items: center;
}

.tab-btn {
  background: transparent;
  border: none;
  border-bottom: 2px solid transparent;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-size: 0.88rem;
  font-weight: 600;
  padding: 6px 14px 10px;
  margin-bottom: -1px;
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 8px;
  transition: color 0.15s, border-color 0.15s;
}

.tab-btn:hover {
  color: var(--onyx-color-text-icons-neutral-intense);
}

.tab-btn.active {
  color: var(--onyx-color-text-icons-primary-intense);
  border-bottom-color: var(--onyx-color-base-primary-500);
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  padding-bottom: 8px;
}

.workspace-notice {
  background: var(--onyx-color-base-success-100);
  border: 1px solid var(--onyx-color-component-border-success);
  color: var(--onyx-color-text-icons-success-intense);
  padding: 10px 16px;
  border-radius: 8px;
  font-size: 0.85rem;
}

.app-main {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.tab-content {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.details-section {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
  animation: fadeIn 0.2s ease-out;
}

.run-switcher-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
  padding-bottom: 4px;
  scroll-padding-inline: 28px;
  flex-shrink: 0;
}

.run-switcher-bar.can-scroll-left {
  -webkit-mask-image:
    linear-gradient(to right, transparent 0, #000 24px, #000 100%),
    linear-gradient(
      to bottom,
      transparent 0,
      transparent calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 100%
    );
  -webkit-mask-composite: source-over;
  mask-image:
    linear-gradient(to right, transparent 0, #000 24px, #000 100%),
    linear-gradient(
      to bottom,
      transparent 0,
      transparent calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 100%
    );
  mask-composite: add;
}

.run-switcher-bar.can-scroll-right {
  -webkit-mask-image:
    linear-gradient(to right, #000 0, #000 calc(100% - 24px), transparent 100%),
    linear-gradient(
      to bottom,
      transparent 0,
      transparent calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 100%
    );
  -webkit-mask-composite: source-over;
  mask-image:
    linear-gradient(to right, #000 0, #000 calc(100% - 24px), transparent 100%),
    linear-gradient(
      to bottom,
      transparent 0,
      transparent calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 100%
    );
  mask-composite: add;
}

.run-switcher-bar.can-scroll-left.can-scroll-right {
  -webkit-mask-image:
    linear-gradient(to right, transparent 0, #000 24px, #000 calc(100% - 24px), transparent 100%),
    linear-gradient(
      to bottom,
      transparent 0,
      transparent calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 100%
    );
  -webkit-mask-composite: source-over;
  mask-image:
    linear-gradient(to right, transparent 0, #000 24px, #000 calc(100% - 24px), transparent 100%),
    linear-gradient(
      to bottom,
      transparent 0,
      transparent calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 calc(100% - var(--run-switcher-scrollbar-h, 0px)),
      #000 100%
    );
  mask-composite: add;
}

.run-switcher-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--onyx-color-component-border-neutral);
  background: var(--onyx-color-base-background-blank);
  color: var(--onyx-color-text-icons-neutral-soft);
  font-family: inherit;
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  max-width: 200px;
  flex-shrink: 0;
}

.run-switcher-pill:hover {
  border-color: var(--onyx-color-component-border-primary);
  color: var(--onyx-color-text-icons-neutral-intense);
}

.run-switcher-pill.is-active {
  border-color: var(--onyx-color-component-border-primary);
  color: var(--onyx-color-text-icons-primary-intense);
  font-weight: 600;
}

.run-pill-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.run-pill-missing {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  background: var(--onyx-color-base-warning-500, #f59e0b);
  color: #111827;
  font-size: 10px;
  font-weight: 700;
  line-height: 1;
  flex-shrink: 0;
}

.run-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
  background: var(--onyx-color-text-icons-neutral-soft);
}

.dot-completed {
  background: var(--onyx-color-base-success-500);
}

.dot-failed {
  background: var(--onyx-color-base-danger-500);
}

.dot-waiting_approval {
  background: var(--onyx-color-base-warning-500);
}

.dot-running {
  background: var(--onyx-color-base-primary-500);
}

@keyframes fadeIn {
  from { opacity: 0; transform: translateY(-4px); }
  to { opacity: 1; transform: translateY(0); }
}
</style>

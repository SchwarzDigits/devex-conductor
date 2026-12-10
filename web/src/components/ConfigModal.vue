<script setup lang="ts">
import { ref, reactive, computed, watch } from 'vue';
import {
  OnyxBadge,
  OnyxButton,
  OnyxHeadline,
  OnyxIcon,
  OnyxInput,
  OnyxSelect,
  OnyxSwitch,
  OnyxTooltip,
  type SelectOption,
} from 'sit-onyx';
import { iconCircleHelp } from '@sit-onyx/icons';
import type { AppConfig, ConfigResponse, StructuredConfigDTO, PhaseOverrideConfig } from '../types';

const props = defineProps<{
  open: boolean;
  projectId?: string;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'saved'): void;
}>();

const isWorkspaceScope = computed(() => !props.projectId);

const modalTitle = computed(() => {
  return isWorkspaceScope.value
    ? 'Workspace Configuration (.dxc.yaml)'
    : `Project Configuration: ${props.projectId}`;
});

const modalSubtitle = computed(() => {
  return isWorkspaceScope.value
    ? 'Central workspace settings. Values left at default inherit system defaults.'
    : `Overrides for project ${props.projectId}. Values left at default inherit workspace settings.`;
});

const isLoading = ref(false);
const isSaving = ref(false);
const errorMessage = ref('');
const successMessage = ref('');

const defaultsConfig = ref<AppConfig | null>(null);
const effectiveConfig = ref<AppConfig | null>(null);

const maxIterationsState = reactive({
  isOverridden: false,
  value: 5,
});

const cleanupArtifactsOverride = ref<boolean | null>(null);

interface PhaseFormState {
  enabledOverride: boolean | null;
  harness: string;
  agent: string;
  model: string;
  effort: string;
  mode: string;
  commandsOverride: boolean;
  commandsText: string;
}

const availableAgents = ref<Record<string, string[]>>({});

const phasesState = reactive<Record<string, PhaseFormState>>({
  metadata: createDefaultPhaseState(),
  spec: createDefaultPhaseState(),
  implement: createDefaultPhaseState(),
  review: createDefaultPhaseState(),
  verify: createDefaultPhaseState(),
  coverage: createDefaultPhaseState(),
  finalize: createDefaultPhaseState(),
});

function createDefaultPhaseState(): PhaseFormState {
  return {
    enabledOverride: null,
    harness: '',
    agent: '',
    model: '',
    effort: '',
    mode: '',
    commandsOverride: false,
    commandsText: '',
  };
}

const PHASES = ['metadata', 'spec', 'implement', 'review', 'verify', 'coverage', 'finalize'] as const;

watch(
  [() => props.open, () => props.projectId],
  async ([isOpen]) => {
    if (isOpen) {
      await loadConfig();
    }
  },
  { immediate: true }
);

async function loadConfig() {
  errorMessage.value = '';
  successMessage.value = '';
  isLoading.value = true;

  try {
    const endpoint = isWorkspaceScope.value
      ? '/api/workspace/config'
      : `/api/projects/${encodeURIComponent(props.projectId!)}/config`;

    const res = await fetch(endpoint);
    if (!res.ok) {
      throw new Error(`Failed to load configuration: HTTP ${res.status}`);
    }
    const data: ConfigResponse = await res.json();
    defaultsConfig.value = data.defaults;
    effectiveConfig.value = data.effective;

    // Initialize Max Iterations
    const overrides = data.overrides;
    if (overrides?.max_iterations != null) {
      maxIterationsState.isOverridden = true;
      maxIterationsState.value = overrides.max_iterations;
    } else {
      maxIterationsState.isOverridden = false;
      maxIterationsState.value = data.defaults?.max_iterations ?? 5;
    }

    if (overrides?.cleanup_artifacts != null) {
      cleanupArtifactsOverride.value = overrides.cleanup_artifacts;
    } else {
      cleanupArtifactsOverride.value = null;
    }

    // Initialize Phase states
    for (const p of PHASES) {
      const state = phasesState[p];
      const pOverride = overrides?.phases?.[p];
      const pDefaults = data.defaults?.phases?.[p];

      if (pOverride?.enabled != null) {
        state.enabledOverride = pOverride.enabled;
      } else {
        state.enabledOverride = null;
      }

      state.harness = pOverride?.harness ?? '';
      state.agent = pOverride?.agent ?? '';
      state.model = pOverride?.model ?? '';
      state.effort = pOverride?.effort ?? '';
      state.mode = pOverride?.mode ?? '';

      if (p === 'verify') {
        if (pOverride?.commands != null) {
          state.commandsOverride = true;
          state.commandsText = pOverride.commands.join('\n');
        } else {
          state.commandsOverride = false;
          state.commandsText = (pDefaults?.commands ?? []).join('\n');
        }
      }
    }
    availableAgents.value = data.available_agents ?? {};
    if (data.config_error) {
      errorMessage.value = data.config_error;
    }
  } catch (err: any) {
    errorMessage.value = err.message || 'Failed to load configuration.';
  } finally {
    isLoading.value = false;
  }
}

function resetMaxIterationsToDefault() {
  maxIterationsState.isOverridden = false;
  maxIterationsState.value = defaultsConfig.value?.max_iterations ?? 5;
  cleanupArtifactsOverride.value = null;
}

function resetPhaseToDefault(phase: string) {
  const state = phasesState[phase];
  const pDefaults = defaultsConfig.value?.phases?.[phase];
  state.enabledOverride = null;
  state.harness = '';
  state.agent = '';
  state.model = '';
  state.effort = '';
  state.mode = '';
  state.commandsOverride = false;
  state.commandsText = (pDefaults?.commands ?? []).join('\n');
}

type PhaseKey = 'metadata' | 'spec' | 'implement' | 'review' | 'verify' | 'coverage' | 'finalize';

function isPhaseOverridden(phase: string): boolean {
  const state = phasesState[phase];
  if (phase !== 'metadata' && state.enabledOverride !== null) return true;
  if (state.harness !== '') return true;
  if (state.agent !== '') return true;
  if (state.model.trim() !== '') return true;
  if (state.effort !== '') return true;
  if (phase === 'finalize' && state.mode !== '') return true;
  if (phase === 'verify' && state.commandsOverride) return true;
  return false;
}

function effectiveHarness(phase: string): string {
  return phasesState[phase].harness || defaultsConfig.value?.phases?.[phase]?.harness || 'opencode';
}

function discoveredAgentsForPhase(phase: string): string[] {
  return availableAgents.value[effectiveHarness(phase)] ?? [];
}

function isStaleInvalidAgent(phase: string): boolean {
  const a = phasesState[phase].agent;
  if (!a) return false;
  return !discoveredAgentsForPhase(phase).includes(a);
}

function onHarnessChange(phase: string) {
  phasesState[phase].agent = '';
}

function isPhaseDefaultEnabled(phase: PhaseKey): boolean {
  const pDef = defaultsConfig.value?.phases?.[phase];
  if (pDef?.enabled != null) {
    return pDef.enabled;
  }
  return phase !== 'coverage';
}

function isPhaseEnabled(phase: PhaseKey): boolean {
  const ov = phasesState[phase].enabledOverride;
  if (ov !== null) return ov;
  return isPhaseDefaultEnabled(phase);
}

function getPhaseSwitchLabel(phase: PhaseKey): string {
  const enabled = isPhaseEnabled(phase);
  const defEnabled = isPhaseDefaultEnabled(phase);
  const statusText = enabled ? 'Enabled' : 'Disabled';
  if (phasesState[phase].enabledOverride === null) {
    return `${statusText} (Default)`;
  }
  return `${statusText} (Default: ${defEnabled ? 'Enabled' : 'Disabled'})`;
}

function togglePhaseEnabled(phase: PhaseKey, val: boolean) {
  phasesState[phase].enabledOverride = val;
}

const PHASE_DESCRIPTIONS: Record<PhaseKey, string> = {
  metadata: 'Derives run title, branch name, and worktree slug before execution starts.',
  spec: 'Analyzes the task and produces a structured specification before implementation.',
  implement: 'Writes and modifies code according to the specification and review feedback.',
  review: 'Evaluates the implementation for correctness, code quality, and requirement adherence.',
  verify: 'Runs deterministic shell commands (e.g. tests, linters, builds) to validate changes.',
  coverage: 'Analyzes test coverage and adds missing tests for changed code.',
  finalize: 'Completes the workflow by creating a summary message, git commit, or pull request.',
};

const MODEL_OVERRIDE_TOOLTIP =
  'Append "#effort" to the model name (e.g. "provider/model#high") to override the effort level directly; the Effort Level dropdown is ignored when "#effort" is specified.';

function getDefaultHarness(phase: string): string {
  return (
    defaultsConfig.value?.phases?.[phase]?.harness ||
    effectiveConfig.value?.phases?.[phase]?.harness ||
    'opencode'
  );
}

function getDefaultAgent(phase: string): string {
  return (
    defaultsConfig.value?.phases?.[phase]?.agent ||
    effectiveConfig.value?.phases?.[phase]?.agent ||
    'harness default'
  );
}

function getDefaultEffort(phase: string): string {
  return (
    defaultsConfig.value?.phases?.[phase]?.effort ||
    effectiveConfig.value?.phases?.[phase]?.effort ||
    'medium'
  );
}

function getDefaultModel(phase: string): string {
  return (
    defaultsConfig.value?.phases?.[phase]?.model ||
    effectiveConfig.value?.phases?.[phase]?.model ||
    'harness default'
  );
}

function getDefaultFinalizeMode(): string {
  return (
    defaultsConfig.value?.phases?.finalize?.mode ||
    effectiveConfig.value?.phases?.finalize?.mode ||
    'message'
  );
}

function getHarnessOptions(phase: string): SelectOption<string>[] {
  const opts: SelectOption<string>[] = [
    { value: '', label: `Default (${getDefaultHarness(phase)})` },
    { value: 'opencode', label: 'OpenCode' },
    { value: 'claude', label: 'Claude' },
    { value: 'codex', label: 'Codex' },
    { value: 'pi', label: 'Pi' },
  ];
  return opts;
}

function getAgentOptions(phase: string): SelectOption<string>[] {
  const opts: SelectOption<string>[] = [
    { value: '', label: `Default (${getDefaultAgent(phase)})` },
  ];
  if (isStaleInvalidAgent(phase)) {
    opts.push({
      value: phasesState[phase].agent,
      label: `${phasesState[phase].agent} (not found)`,
      disabled: true,
    });
  }
  for (const ag of discoveredAgentsForPhase(phase)) {
    opts.push({ value: ag, label: ag });
  }
  return opts;
}

function getEffortOptions(phase: string): SelectOption<string>[] {
  return [
    { value: '', label: `Default (${getDefaultEffort(phase)})` },
    { value: 'low', label: 'Low' },
    { value: 'medium', label: 'Medium' },
    { value: 'high', label: 'High' },
  ];
}

const finalizeModeOptions = computed<SelectOption<string>[]>(() => [
  { value: '', label: `Default (${getDefaultFinalizeMode()})` },
  { value: 'message', label: 'Message (Handoff summary)' },
  { value: 'commit', label: 'Commit (Create git commit)' },
  { value: 'pr', label: 'PR (Create pull request)' },
  { value: 'none', label: 'None (Skip)' },
]);

function onMaxIterationsInput(val: string | undefined) {
  const parsed = Number(val);
  if (!Number.isNaN(parsed)) {
    maxIterationsState.value = parsed;
    maxIterationsState.isOverridden = true;
  }
}

async function handleSave() {
  isSaving.value = true;
  errorMessage.value = '';
  successMessage.value = '';

  try {
    const dto: StructuredConfigDTO = {
      phases: {},
    };

    if (maxIterationsState.isOverridden) {
      dto.max_iterations = Number(maxIterationsState.value);
    }

    if (cleanupArtifactsOverride.value !== null) {
      dto.cleanup_artifacts = cleanupArtifactsOverride.value;
    }

    for (const p of PHASES) {
      const state = phasesState[p];
      const pOverride: PhaseOverrideConfig = {};
      let hasOverride = false;

      if (p !== 'metadata' && state.enabledOverride !== null) {
        pOverride.enabled = state.enabledOverride;
        hasOverride = true;
      }

      if (state.harness) {
        pOverride.harness = state.harness;
        hasOverride = true;
      }

      if (state.agent) {
        pOverride.agent = state.agent;
        hasOverride = true;
      }

      if (state.model.trim()) {
        pOverride.model = state.model.trim();
        hasOverride = true;
      }

      if (state.effort) {
        pOverride.effort = state.effort;
        hasOverride = true;
      }

      if (p === 'finalize' && state.mode) {
        pOverride.mode = state.mode;
        hasOverride = true;
      }

      if (p === 'verify' && state.commandsOverride) {
        pOverride.commands = state.commandsText
          .split('\n')
          .map((l) => l.trim())
          .filter((l) => l.length > 0);
        hasOverride = true;
      }

      if (hasOverride) {
        dto.phases![p] = pOverride;
      }
    }

    const endpoint = isWorkspaceScope.value
      ? '/api/workspace/config'
      : `/api/projects/${encodeURIComponent(props.projectId!)}/config`;

    const res = await fetch(endpoint, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(dto),
    });

    if (!res.ok) {
      const errText = await res.text();
      throw new Error(errText || `Failed to save configuration: HTTP ${res.status}`);
    }

    successMessage.value = 'Configuration saved successfully!';
    emit('saved');
    setTimeout(() => {
      emit('close');
    }, 700);
  } catch (err: any) {
    errorMessage.value = err.message || 'Failed to save configuration.';
  } finally {
    isSaving.value = false;
  }
}
</script>

<template>
  <div v-if="open" class="modal-backdrop" @click.self="emit('close')">
    <div class="modal-dialog">
      <div class="modal-header">
        <div class="modal-title-col">
          <OnyxHeadline is="h3">{{ modalTitle }}</OnyxHeadline>
          <span class="modal-subtitle">{{ modalSubtitle }}</span>
        </div>
        <button class="close-btn" aria-label="Close" @click="emit('close')">&times;</button>
      </div>

      <div class="modal-body">
        <div v-if="errorMessage" class="error-banner">{{ errorMessage }}</div>
        <div v-if="successMessage" class="success-banner">{{ successMessage }}</div>

        <div v-if="isLoading" class="loading-state">
          Loading configuration...
        </div>

        <div v-else class="config-form">
          <!-- General Workspace / Project Settings Card -->
          <div class="settings-card">
            <div class="card-header">
              <div class="card-title-group">
                <span class="card-title">General Settings</span>
                <OnyxBadge
                  v-if="maxIterationsState.isOverridden || cleanupArtifactsOverride !== null"
                  color="primary"
                  density="compact"
                >
                  Override
                </OnyxBadge>
                <OnyxBadge
                  v-else
                  color="neutral"
                  density="compact"
                >
                  Default
                </OnyxBadge>
              </div>
              <OnyxButton
                :class="{ 'is-hidden-action': !maxIterationsState.isOverridden && cleanupArtifactsOverride === null }"
                :aria-hidden="!maxIterationsState.isOverridden && cleanupArtifactsOverride === null"
                :tabindex="maxIterationsState.isOverridden || cleanupArtifactsOverride !== null ? 0 : -1"
                label="Reset to Default"
                color="neutral"
                mode="plain"
                density="compact"
                @click="resetMaxIterationsToDefault"
              />
            </div>

            <div class="form-row">
              <label class="form-label" for="max-iter-input">
                Max Iterations
                <span class="inherited-hint">
                  (Inherited default: {{ defaultsConfig?.max_iterations ?? 5 }})
                </span>
              </label>
              <div class="input-with-actions">
                <OnyxInput
                  id="max-iter-input"
                  :model-value="String(maxIterationsState.value)"
                  label="Max Iterations"
                  hide-label
                  hide-clear-icon
                  type="number"
                  density="compact"
                  class="num-input"
                  @update:model-value="onMaxIterationsInput"
                />
              </div>
            </div>

            <div class="form-row">
              <label class="form-label" for="cleanup-artifacts-switch">
                Cleanup Plans &amp; Reviews
                <span class="inherited-hint">
                  (Inherited default: {{ (defaultsConfig?.cleanup_artifacts ?? true) ? 'enabled' : 'disabled' }})
                </span>
              </label>
              <div class="input-with-actions">
                <OnyxSwitch
                  id="cleanup-artifacts-switch"
                  :model-value="cleanupArtifactsOverride !== null ? cleanupArtifactsOverride : (defaultsConfig?.cleanup_artifacts ?? true)"
                  label="Cleanup Plans &amp; Reviews"
                  hide-label
                  density="compact"
                  @update:model-value="cleanupArtifactsOverride = $event"
                />
              </div>
            </div>
          </div>

          <!-- Phase Configuration Cards -->
          <div class="phases-section-title">
            <OnyxHeadline is="h4">Workflow Phases</OnyxHeadline>
            <span class="section-desc">
              Select "Default" on any property to dynamically inherit from upstream settings.
            </span>
          </div>

          <div class="phase-cards-stack">
            <!-- METADATA PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('metadata') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">0. Metadata (Title, Branch &amp; Worktree)</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.metadata" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Metadata phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('metadata')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('metadata') }"
                    :aria-hidden="!isPhaseOverridden('metadata')"
                    :tabindex="isPhaseOverridden('metadata') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('metadata')"
                  />
                </div>
              </div>

              <div class="phase-fields-grid">
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.metadata.harness"
                    label="Harness"
                    list-label="Metadata Harness"
                    :options="getHarnessOptions('metadata')"
                    density="compact"
                    hide-clear-icon
                    @update:model-value="onHarnessChange('metadata')"
                  />
                </div>
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.metadata.agent"
                    label="Agent"
                    list-label="Metadata Agent"
                    :options="getAgentOptions('metadata')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.metadata.effort"
                    label="Effort Level"
                    list-label="Metadata Effort"
                    :options="getEffortOptions('metadata')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>
                <div
                  class="field-item field-item-full"
                  :title="phasesState.metadata.model || `Default (${getDefaultModel('metadata')})`"
                >
                  <div class="field-label-row">
                    <label class="field-label" for="model-override-metadata">Model Override</label>
                    <OnyxTooltip :text="MODEL_OVERRIDE_TOOLTIP" position="top">
                      <template #default="{ trigger }">
                        <button
                          type="button"
                          class="phase-help-btn"
                          v-bind="trigger"
                          aria-label="Model override format help"
                        >
                          <OnyxIcon :icon="iconCircleHelp" size="16px" />
                        </button>
                      </template>
                    </OnyxTooltip>
                  </div>
                  <OnyxInput
                    id="model-override-metadata"
                    v-model="phasesState.metadata.model"
                    label="Model Override"
                    hide-label
                    density="compact"
                    :placeholder="`Default (${getDefaultModel('metadata')})`"
                  />
                </div>
              </div>
            </div>

            <!-- SPEC PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('spec'), 'is-disabled': !isPhaseEnabled('spec') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">1. Specify (spec)</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.spec" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Specify phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('spec')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('spec') }"
                    :aria-hidden="!isPhaseOverridden('spec')"
                    :tabindex="isPhaseOverridden('spec') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('spec')"
                  />
                  <OnyxSwitch
                    :model-value="isPhaseEnabled('spec')"
                    :label="getPhaseSwitchLabel('spec')"
                    @update:model-value="togglePhaseEnabled('spec', $event)"
                  />
                </div>
              </div>

              <div v-if="isPhaseEnabled('spec')" class="phase-fields-grid">
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.spec.harness"
                    label="Harness"
                    list-label="Harness"
                    :options="getHarnessOptions('spec')"
                    density="compact"
                    hide-clear-icon
                    @update:model-value="onHarnessChange('spec')"
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.spec.agent"
                    label="Agent"
                    list-label="Agent"
                    :options="getAgentOptions('spec')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.spec.effort"
                    label="Effort Level"
                    list-label="Effort Level"
                    :options="getEffortOptions('spec')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div
                  class="field-item field-item-full"
                  :title="phasesState.spec.model || `Default (${getDefaultModel('spec')})`"
                >
                  <div class="field-label-row">
                    <label class="field-label" for="model-override-spec">Model Override</label>
                    <OnyxTooltip :text="MODEL_OVERRIDE_TOOLTIP" position="top">
                      <template #default="{ trigger }">
                        <button
                          type="button"
                          class="phase-help-btn"
                          v-bind="trigger"
                          aria-label="Model override format help"
                        >
                          <OnyxIcon :icon="iconCircleHelp" size="16px" />
                        </button>
                      </template>
                    </OnyxTooltip>
                  </div>
                  <OnyxInput
                    id="model-override-spec"
                    v-model="phasesState.spec.model"
                    label="Model Override"
                    hide-label
                    density="compact"
                    :placeholder="`Default (${getDefaultModel('spec')})`"
                  />
                </div>
              </div>
            </div>

            <!-- IMPLEMENT PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('implement'), 'is-disabled': !isPhaseEnabled('implement') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">2. Implement</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.implement" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Implement phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('implement')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('implement') }"
                    :aria-hidden="!isPhaseOverridden('implement')"
                    :tabindex="isPhaseOverridden('implement') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('implement')"
                  />
                  <OnyxSwitch
                    :model-value="isPhaseEnabled('implement')"
                    :label="getPhaseSwitchLabel('implement')"
                    @update:model-value="togglePhaseEnabled('implement', $event)"
                  />
                </div>
              </div>

              <div v-if="isPhaseEnabled('implement')" class="phase-fields-grid">
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.implement.harness"
                    label="Harness"
                    list-label="Harness"
                    :options="getHarnessOptions('implement')"
                    density="compact"
                    hide-clear-icon
                    @update:model-value="onHarnessChange('implement')"
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.implement.agent"
                    label="Agent"
                    list-label="Agent"
                    :options="getAgentOptions('implement')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.implement.effort"
                    label="Effort Level"
                    list-label="Effort Level"
                    :options="getEffortOptions('implement')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div
                  class="field-item field-item-full"
                  :title="phasesState.implement.model || `Default (${getDefaultModel('implement')})`"
                >
                  <div class="field-label-row">
                    <label class="field-label" for="model-override-implement">Model Override</label>
                    <OnyxTooltip :text="MODEL_OVERRIDE_TOOLTIP" position="top">
                      <template #default="{ trigger }">
                        <button
                          type="button"
                          class="phase-help-btn"
                          v-bind="trigger"
                          aria-label="Model override format help"
                        >
                          <OnyxIcon :icon="iconCircleHelp" size="16px" />
                        </button>
                      </template>
                    </OnyxTooltip>
                  </div>
                  <OnyxInput
                    id="model-override-implement"
                    v-model="phasesState.implement.model"
                    label="Model Override"
                    hide-label
                    density="compact"
                    :placeholder="`Default (${getDefaultModel('implement')})`"
                  />
                </div>
              </div>
            </div>

            <!-- REVIEW PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('review'), 'is-disabled': !isPhaseEnabled('review') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">3. Review</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.review" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Review phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('review')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('review') }"
                    :aria-hidden="!isPhaseOverridden('review')"
                    :tabindex="isPhaseOverridden('review') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('review')"
                  />
                  <OnyxSwitch
                    :model-value="isPhaseEnabled('review')"
                    :label="getPhaseSwitchLabel('review')"
                    @update:model-value="togglePhaseEnabled('review', $event)"
                  />
                </div>
              </div>

              <div v-if="isPhaseEnabled('review')" class="phase-fields-grid">
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.review.harness"
                    label="Harness"
                    list-label="Harness"
                    :options="getHarnessOptions('review')"
                    density="compact"
                    hide-clear-icon
                    @update:model-value="onHarnessChange('review')"
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.review.agent"
                    label="Agent"
                    list-label="Agent"
                    :options="getAgentOptions('review')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.review.effort"
                    label="Effort Level"
                    list-label="Effort Level"
                    :options="getEffortOptions('review')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div
                  class="field-item field-item-full"
                  :title="phasesState.review.model || `Default (${getDefaultModel('review')})`"
                >
                  <div class="field-label-row">
                    <label class="field-label" for="model-override-review">Model Override</label>
                    <OnyxTooltip :text="MODEL_OVERRIDE_TOOLTIP" position="top">
                      <template #default="{ trigger }">
                        <button
                          type="button"
                          class="phase-help-btn"
                          v-bind="trigger"
                          aria-label="Model override format help"
                        >
                          <OnyxIcon :icon="iconCircleHelp" size="16px" />
                        </button>
                      </template>
                    </OnyxTooltip>
                  </div>
                  <OnyxInput
                    id="model-override-review"
                    v-model="phasesState.review.model"
                    label="Model Override"
                    hide-label
                    density="compact"
                    :placeholder="`Default (${getDefaultModel('review')})`"
                  />
                </div>
              </div>
            </div>

            <!-- VERIFY PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('verify'), 'is-disabled': !isPhaseEnabled('verify') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">4. Verify (Deterministic Tests &amp; Lint)</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.verify" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Verify phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('verify')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('verify') }"
                    :aria-hidden="!isPhaseOverridden('verify')"
                    :tabindex="isPhaseOverridden('verify') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('verify')"
                  />
                  <OnyxSwitch
                    :model-value="isPhaseEnabled('verify')"
                    :label="getPhaseSwitchLabel('verify')"
                    @update:model-value="togglePhaseEnabled('verify', $event)"
                  />
                </div>
              </div>

              <div v-if="isPhaseEnabled('verify')" class="phase-fields single-col">
                <div class="field-item">
                  <div class="label-with-reset">
                    <label class="field-label">Verification Commands (one per line)</label>
                    <button
                      v-if="phasesState.verify.commandsOverride"
                      type="button"
                      class="mini-link-btn"
                      @click="phasesState.verify.commandsOverride = false; phasesState.verify.commandsText = (defaultsConfig?.phases?.verify?.commands ?? []).join('\n')"
                    >
                      Use Default Commands
                    </button>
                  </div>
                  <textarea
                    v-model="phasesState.verify.commandsText"
                    class="form-textarea"
                    rows="3"
                    :placeholder="(defaultsConfig?.phases?.verify?.commands ?? []).join('\n') || 'go vet ./...\ngo test ./...'"
                    @input="phasesState.verify.commandsOverride = true"
                  ></textarea>
                </div>
              </div>
            </div>

            <!-- COVERAGE PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('coverage'), 'is-disabled': !isPhaseEnabled('coverage') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">5. Coverage</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.coverage" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Coverage phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('coverage')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('coverage') }"
                    :aria-hidden="!isPhaseOverridden('coverage')"
                    :tabindex="isPhaseOverridden('coverage') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('coverage')"
                  />
                  <OnyxSwitch
                    :model-value="isPhaseEnabled('coverage')"
                    :label="getPhaseSwitchLabel('coverage')"
                    @update:model-value="togglePhaseEnabled('coverage', $event)"
                  />
                </div>
              </div>

              <div v-if="isPhaseEnabled('coverage')" class="phase-fields-grid">
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.coverage.harness"
                    label="Harness"
                    list-label="Harness"
                    :options="getHarnessOptions('coverage')"
                    density="compact"
                    hide-clear-icon
                    @update:model-value="onHarnessChange('coverage')"
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.coverage.agent"
                    label="Agent"
                    list-label="Agent"
                    :options="getAgentOptions('coverage')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.coverage.effort"
                    label="Effort Level"
                    list-label="Effort Level"
                    :options="getEffortOptions('coverage')"
                    density="compact"
                    hide-clear-icon
                  />
                </div>

                <div
                  class="field-item field-item-full"
                  :title="phasesState.coverage.model || `Default (${getDefaultModel('coverage')})`"
                >
                  <div class="field-label-row">
                    <label class="field-label" for="model-override-coverage">Model Override</label>
                    <OnyxTooltip :text="MODEL_OVERRIDE_TOOLTIP" position="top">
                      <template #default="{ trigger }">
                        <button
                          type="button"
                          class="phase-help-btn"
                          v-bind="trigger"
                          aria-label="Model override format help"
                        >
                          <OnyxIcon :icon="iconCircleHelp" size="16px" />
                        </button>
                      </template>
                    </OnyxTooltip>
                  </div>
                  <OnyxInput
                    id="model-override-coverage"
                    v-model="phasesState.coverage.model"
                    label="Model Override"
                    hide-label
                    density="compact"
                    :placeholder="`Default (${getDefaultModel('coverage')})`"
                  />
                </div>
              </div>
            </div>

            <!-- FINALIZE PHASE -->
            <div class="settings-card phase-card" :class="{ 'is-overridden': isPhaseOverridden('finalize'), 'is-disabled': !isPhaseEnabled('finalize') }">
              <div class="card-header">
                <div class="card-title-group">
                  <span class="phase-name">6. Finalize</span>
                  <OnyxTooltip :text="PHASE_DESCRIPTIONS.finalize" position="top">
                    <template #default="{ trigger }">
                      <button type="button" class="phase-help-btn" v-bind="trigger" aria-label="Finalize phase description">
                        <OnyxIcon :icon="iconCircleHelp" size="16px" />
                      </button>
                    </template>
                  </OnyxTooltip>
                  <OnyxBadge
                    v-if="isPhaseOverridden('finalize')"
                    color="primary"
                    density="compact"
                  >
                    Overridden
                  </OnyxBadge>
                  <OnyxBadge v-else color="neutral" density="compact">Default</OnyxBadge>
                </div>
                <div class="card-header-actions">
                  <OnyxButton
                    :class="{ 'is-hidden-action': !isPhaseOverridden('finalize') }"
                    :aria-hidden="!isPhaseOverridden('finalize')"
                    :tabindex="isPhaseOverridden('finalize') ? 0 : -1"
                    label="Reset Phase"
                    color="neutral"
                    mode="plain"
                    density="compact"
                    @click="resetPhaseToDefault('finalize')"
                  />
                  <OnyxSwitch
                    :model-value="isPhaseEnabled('finalize')"
                    :label="getPhaseSwitchLabel('finalize')"
                    @update:model-value="togglePhaseEnabled('finalize', $event)"
                  />
                </div>
              </div>

              <div v-if="isPhaseEnabled('finalize')" class="phase-fields">
                <div class="field-item">
                  <OnyxSelect
                    v-model="phasesState.finalize.mode"
                    label="Finalize Mode"
                    list-label="Finalize Mode"
                    :options="finalizeModeOptions"
                    density="compact"
                    hide-clear-icon
                  />
                </div>
                <div class="phase-fields-grid">
                  <div class="field-item">
                    <OnyxSelect
                      v-model="phasesState.finalize.harness"
                      label="Harness"
                      list-label="Finalize Harness"
                      :options="getHarnessOptions('finalize')"
                      density="compact"
                      hide-clear-icon
                      @update:model-value="onHarnessChange('finalize')"
                    />
                  </div>
                  <div class="field-item">
                    <OnyxSelect
                      v-model="phasesState.finalize.agent"
                      label="Agent"
                      list-label="Finalize Agent"
                      :options="getAgentOptions('finalize')"
                      density="compact"
                      hide-clear-icon
                    />
                  </div>
                  <div class="field-item">
                    <OnyxSelect
                      v-model="phasesState.finalize.effort"
                      label="Effort Level"
                      list-label="Finalize Effort"
                      :options="getEffortOptions('finalize')"
                      density="compact"
                      hide-clear-icon
                    />
                  </div>
                  <div
                    class="field-item field-item-full"
                    :title="phasesState.finalize.model || `Default (${getDefaultModel('finalize')})`"
                  >
                    <div class="field-label-row">
                      <label class="field-label" for="model-override-finalize">Model Override</label>
                      <OnyxTooltip :text="MODEL_OVERRIDE_TOOLTIP" position="top">
                        <template #default="{ trigger }">
                          <button
                            type="button"
                            class="phase-help-btn"
                            v-bind="trigger"
                            aria-label="Model override format help"
                          >
                            <OnyxIcon :icon="iconCircleHelp" size="16px" />
                          </button>
                        </template>
                      </OnyxTooltip>
                    </div>
                    <OnyxInput
                      id="model-override-finalize"
                      v-model="phasesState.finalize.model"
                      label="Model Override"
                      hide-label
                      density="compact"
                      :placeholder="`Default (${getDefaultModel('finalize')})`"
                    />
                  </div>
                </div>
              </div>
            </div>
        </div>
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
          label="Save Settings"
          color="primary"
          :loading="isSaving"
          @click="handleSave"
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
  max-width: 860px;
  max-height: 90vh;
  display: flex;
  flex-direction: column;
  box-shadow: 0 10px 30px rgba(0, 0, 0, 0.5);
}

.modal-header {
  padding: 18px 24px;
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 16px;
}

.modal-title-col {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.modal-subtitle {
  font-size: 13px;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.close-btn {
  background: transparent;
  border: none;
  font-size: 24px;
  line-height: 1;
  color: var(--onyx-color-text-icons-neutral-soft);
  cursor: pointer;
  padding: 0;
}

.close-btn:hover {
  color: var(--onyx-color-text-icons-neutral-intense);
}

.modal-body {
  padding: 24px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.error-banner {
  background: var(--onyx-color-base-danger-100);
  border: 1px solid var(--onyx-color-component-border-danger);
  color: var(--onyx-color-text-icons-danger-intense);
  padding: 10px 14px;
  border-radius: 8px;
  font-size: 13px;
}

.success-banner {
  background: var(--onyx-color-base-success-100);
  border: 1px solid var(--onyx-color-component-border-success, #22c55e);
  color: var(--onyx-color-text-icons-success-intense);
  padding: 10px 14px;
  border-radius: 8px;
  font-size: 13px;
}

.loading-state {
  text-align: center;
  padding: 40px;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-size: 14px;
}

.config-form {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.settings-card {
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 8px;
  padding: 16px 18px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  min-height: 32px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
}

.is-hidden-action {
  visibility: hidden;
  pointer-events: none;
}

.card-title-group {
  display: flex;
  align-items: center;
  gap: 10px;
}

.card-title,
.phase-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-intense);
}

.form-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.form-label {
  font-size: 13px;
  font-weight: 500;
  color: var(--onyx-color-text-icons-neutral-intense);
}

.inherited-hint {
  font-size: 12px;
  font-weight: 400;
  color: var(--onyx-color-text-icons-neutral-soft);
  margin-left: 4px;
}

.num-input {
  width: 90px;
}

.phases-section-title {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-top: 8px;
}

.section-desc {
  font-size: 13px;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.phase-cards-stack {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.phase-card {
  transition: opacity 0.15s ease;
}

.phase-card.is-disabled {
  opacity: 0.72;
}

.phase-card.is-disabled .card-header {
  border-bottom: none;
  padding-bottom: 0;
}

.phase-help-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: transparent;
  border: none;
  padding: 0;
  color: var(--onyx-color-text-icons-neutral-soft);
  cursor: help;
}

.phase-help-btn:hover,
.phase-help-btn:focus-visible {
  color: var(--onyx-color-text-icons-neutral-intense);
}

.card-header-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.phase-fields-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

@media (max-width: 640px) {
  .phase-fields-grid {
    grid-template-columns: 1fr;
  }
}

.phase-card.is-overridden {
  border-color: var(--onyx-color-base-primary-500, #3b82f6);
}

.phase-fields {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.phase-fields.single-col {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.field-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.field-item-full {
  grid-column: 1 / -1;
}

.field-label-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.field-label {
  font-size: 12px;
  font-weight: 500;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.label-with-reset {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.mini-link-btn {
  background: transparent;
  border: none;
  font-size: 11px;
  color: var(--onyx-color-base-primary-500, #3b82f6);
  cursor: pointer;
  padding: 0;
  text-decoration: underline;
}

.form-textarea {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 6px;
  padding: 6px 10px;
  color: var(--onyx-color-text-icons-neutral-intense);
  width: 100%;
  font-family: monospace;
  font-size: 12px;
  resize: vertical;
}

.modal-footer {
  padding: 16px 24px;
  border-top: 1px solid var(--onyx-color-component-border-neutral);
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}
</style>

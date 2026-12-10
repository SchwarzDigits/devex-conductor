export interface WorktreeInfo {
  path: string;
  branch: string;
  is_active: boolean;
  in_use?: boolean;
  active_run_id?: string;
  parent_repo_path: string;
}

export interface LocalBranchInfo {
  name: string;
  checked_out_in?: 'primary' | 'worktree' | '';
  worktree_path?: string;
  in_use?: boolean;
  active_run_id?: string;
}

export interface ProjectGitOptions {
  has_commits: boolean;
  worktrees: WorktreeInfo[];
  free_branches: string[];
  local_branches?: LocalBranchInfo[];
}

export interface ActivityState {
  kind: 'thinking' | 'tool' | 'idle' | string;
  label: string;
  tool_name?: string;
  phase?: string;
  updated_at?: string;
}

export interface StepConfig {
  harness?: string;
  agent?: string;
  model?: string;
  effort?: string;
  mode?: string;
  commands?: string[];
}

export interface ActiveStepState {
  phase: string;
  started_at: string;
  config?: StepConfig | null;
}

export interface ContextFileInfo {
  name: string;
  rel_path: string;
  size: number;
  content_type: string;
  is_image: boolean;
}

export interface RunState {
  id: string;
  title?: string;
  project_id?: string;
  project_name?: string;
  repo_dir: string;
  work_dir: string;
  branch: string;
  plan_path: string;
  spec_refining?: boolean;
  phase: string;
  status: string;
  iteration: number;
  phase_iterations?: Record<string, number>;
  max_iterations: number;
  feedback: string;
  last_error: string;
  created_at?: string;
  updated_at?: string;
  current_activity?: ActivityState;
  active_step?: ActiveStepState | null;
  active_phases?: string[];
  worktree_exists?: boolean;
  context_files?: ContextFileInfo[];
}

export interface ProjectInfo {
  id: string;
  name: string;
  path: string;
  has_config: boolean;
  config_error?: string;
  has_commits: boolean;
  is_favorite: boolean;
  worktrees: WorktreeInfo[];
  active_run_count: number;
  latest_run?: RunState;
}

export interface TokenUsage {
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
  cost_usd?: number;
}

export interface TokenSummary {
  total: TokenUsage;
  by_phase: Record<string, TokenUsage>;
  by_harness: Record<string, TokenUsage>;
}

export interface StepRecord {
  id: number;
  run_id: string;
  phase: string;
  harness?: string;
  agent?: string;
  model?: string;
  effort?: string;
  mode?: string;
  commands?: string[];
  iteration: number;
  status: string;
  feedback?: string;
  log_path?: string;
  output_tail?: string;
  started_at: string;
  duration_ms: number;
}

export interface HarnessEvent {
  type: string;
  phase?: string;
  harness?: string;
  timestamp?: string;
  text?: string;
  tool_name?: string;
  tool_call_id?: string;
  tool_args?: string;
  tool_out?: string;
  error?: string;
  tokens?: TokenUsage;
  config?: StepConfig;
}

export type GlobalNotificationKind =
  | 'spec_question'
  | 'plan_ready'
  | 'run_completed'
  | 'run_failed';

export interface GlobalNotificationEvent {
  type: 'notification';
  kind: GlobalNotificationKind;
  run_id: string;
  run_title?: string;
  project_id?: string;
  project_name?: string;
  branch?: string;
  phase?: string;
  status?: string;
  plan_path?: string;
  message?: string;
  timestamp: string;
}

export interface WorkspaceStatus {
  path: string;
  is_valid: boolean;
  is_git_repo: boolean;
  project_count: number;
  has_global_config: boolean;
  has_harness_files: boolean;
  needs_setup: boolean;
  config_error?: string;
}

export interface PhaseConfig {
  enabled?: boolean;
  harness?: string;
  agent?: string;
  model?: string;
  effort?: string;
  commands?: string[];
  mode?: string;
}

export interface AppConfig {
  max_iterations: number;
  cleanup_artifacts?: boolean;
  phases: Record<string, PhaseConfig>;
}

export interface PhaseOverrideConfig {
  enabled?: boolean;
  harness?: string;
  agent?: string;
  model?: string;
  effort?: string;
  commands?: string[];
  mode?: string;
}

export interface StructuredConfigDTO {
  max_iterations?: number;
  cleanup_artifacts?: boolean;
  phases?: Record<string, PhaseOverrideConfig>;
}

export interface ConfigResponse {
  project_id?: string;
  path: string;
  config: string;
  defaults: AppConfig;
  effective: AppConfig;
  overrides?: StructuredConfigDTO;
  available_agents?: Record<string, string[]>;
  config_error?: string;
}


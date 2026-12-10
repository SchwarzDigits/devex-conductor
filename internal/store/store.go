package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

type StepRecord struct {
	ID         int64            `json:"id"`
	RunID      string           `json:"run_id"`
	Phase      config.PhaseName `json:"phase"`
	Harness    string           `json:"harness,omitempty"`
	Agent      string           `json:"agent,omitempty"`
	Model      string           `json:"model,omitempty"`
	Effort     string           `json:"effort,omitempty"`
	Mode       string           `json:"mode,omitempty"`
	Commands   []string         `json:"commands,omitempty"`
	Iteration  int              `json:"iteration"`
	Status     string           `json:"status"`
	Feedback   string           `json:"feedback,omitempty"`
	LogPath    string           `json:"log_path,omitempty"`
	OutputTail string           `json:"output_tail,omitempty"`
	StartedAt  time.Time        `json:"started_at"`
	DurationMs int64            `json:"duration_ms"`
}

type TokenSummary struct {
	Total     harness.TokenUsage            `json:"total"`
	ByPhase   map[string]harness.TokenUsage `json:"by_phase"`
	ByHarness map[string]harness.TokenUsage `json:"by_harness"`
}

type Store struct {
	mu sync.Mutex
	db *sql.DB
}

func New(repoDir string) (*Store, error) {
	dxcDir := filepath.Join(repoDir, ".dxc")
	if err := os.MkdirAll(dxcDir, 0o755); err != nil {
		return nil, fmt.Errorf("create store dir: %w", err)
	}

	dbPath := filepath.Join(dxcDir, "dxc.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}

	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()

		return nil, err
	}

	return s, nil
}

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}

	return s.db.Close()
}

func (s *Store) migrate() error {
	pragmas := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA foreign_keys=ON;`,
		`PRAGMA busy_timeout=5000;`,
	}
	for _, p := range pragmas {
		if _, err := s.db.Exec(p); err != nil {
			return fmt.Errorf("sqlite pragma %q: %w", p, err)
		}
	}

	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 1`).Scan(&count); err != nil {
		return err
	}

	if count == 0 {
		stmts := []string{
			`CREATE TABLE IF NOT EXISTS runs (
				id TEXT PRIMARY KEY,
				project_id TEXT NOT NULL DEFAULT '',
				project_name TEXT NOT NULL DEFAULT '',
				repo_dir TEXT NOT NULL DEFAULT '',
				work_dir TEXT NOT NULL DEFAULT '',
				branch TEXT NOT NULL DEFAULT '',
				plan_path TEXT NOT NULL DEFAULT '',
				adr_paths_json TEXT NOT NULL DEFAULT '[]',
				phase TEXT NOT NULL,
				status TEXT NOT NULL,
				iteration INTEGER NOT NULL DEFAULT 1,
				phase_iteration INTEGER NOT NULL DEFAULT 0,
				max_iterations INTEGER NOT NULL DEFAULT 5,
				feedback TEXT NOT NULL DEFAULT '',
				last_error TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS steps (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
				phase TEXT NOT NULL,
				harness TEXT NOT NULL DEFAULT '',
				iteration INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL,
				feedback TEXT NOT NULL DEFAULT '',
				log_path TEXT NOT NULL DEFAULT '',
				output_tail TEXT NOT NULL DEFAULT '',
				started_at TEXT NOT NULL,
				duration_ms INTEGER NOT NULL DEFAULT 0
			);`,
			`CREATE TABLE IF NOT EXISTS events (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
				type TEXT NOT NULL,
				phase TEXT NOT NULL DEFAULT '',
				harness TEXT NOT NULL DEFAULT '',
				timestamp TEXT NOT NULL,
				text TEXT NOT NULL DEFAULT '',
				tool_name TEXT NOT NULL DEFAULT '',
				tool_args TEXT NOT NULL DEFAULT '',
				tool_out TEXT NOT NULL DEFAULT '',
				error TEXT NOT NULL DEFAULT '',
				payload_json TEXT NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS tokens (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
				phase TEXT NOT NULL DEFAULT '',
				harness TEXT NOT NULL DEFAULT '',
				input_tokens INTEGER NOT NULL DEFAULT 0,
				output_tokens INTEGER NOT NULL DEFAULT 0,
				cache_read INTEGER NOT NULL DEFAULT 0,
				cache_write INTEGER NOT NULL DEFAULT 0,
				cost_usd REAL NOT NULL DEFAULT 0,
				recorded_at TEXT NOT NULL
			);`,
			`CREATE INDEX IF NOT EXISTS idx_runs_project_id ON runs(project_id);`,
			`CREATE INDEX IF NOT EXISTS idx_events_run_id ON events(run_id, id);`,
			`CREATE INDEX IF NOT EXISTS idx_steps_run_id ON steps(run_id, id);`,
			`CREATE INDEX IF NOT EXISTS idx_tokens_run_id ON tokens(run_id);`,
		}
		for _, stmt := range stmts {
			if _, err := s.db.Exec(stmt); err != nil {
				return fmt.Errorf("migrate v1: %w", err)
			}
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (1, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v2Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 2`).Scan(&v2Count); err != nil {
		return err
	}

	if v2Count == 0 {
		_, _ = s.db.Exec(`ALTER TABLE runs ADD COLUMN project_id TEXT NOT NULL DEFAULT '';`)
		_, _ = s.db.Exec(`ALTER TABLE runs ADD COLUMN project_name TEXT NOT NULL DEFAULT '';`)

		_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_runs_project_id ON runs(project_id);`)
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (2, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v3Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 3`).Scan(&v3Count); err != nil {
		return err
	}

	if v3Count == 0 {
		_, _ = s.db.Exec(`ALTER TABLE runs ADD COLUMN title TEXT NOT NULL DEFAULT '';`)
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (3, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v4Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 4`).Scan(&v4Count); err != nil {
		return err
	}

	if v4Count == 0 {
		_, _ = s.db.Exec(`ALTER TABLE runs ADD COLUMN phase_iteration INTEGER NOT NULL DEFAULT 0;`)
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (4, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v5Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 5`).Scan(&v5Count); err != nil {
		return err
	}

	if v5Count == 0 {
		stmts := []string{
			`CREATE TABLE IF NOT EXISTS project_favorites (
				project_id TEXT PRIMARY KEY,
				created_at TEXT NOT NULL
			);`,
			`CREATE INDEX IF NOT EXISTS idx_project_favorites_id ON project_favorites(project_id);`,
		}
		for _, stmt := range stmts {
			if _, err := s.db.Exec(stmt); err != nil {
				return fmt.Errorf("migrate v5: %w", err)
			}
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (5, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v6Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 6`).Scan(&v6Count); err != nil {
		return err
	}

	if v6Count == 0 {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN spec_refining INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("migrate v6: %w", err)
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (6, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v7Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 7`).Scan(&v7Count); err != nil {
		return err
	}

	if v7Count == 0 {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN created_artifacts_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return fmt.Errorf("migrate v7: %w", err)
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (7, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v8Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 8`).Scan(&v8Count); err != nil {
		return err
	}

	if v8Count == 0 {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN phase_iterations_json TEXT NOT NULL DEFAULT '{}'`); err != nil {
			return fmt.Errorf("migrate v8: %w", err)
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (8, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v9Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 9`).Scan(&v9Count); err != nil {
		return err
	}

	if v9Count == 0 {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN last_verify_fingerprint TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("migrate v9: %w", err)
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (9, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v10Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 10`).Scan(&v10Count); err != nil {
		return err
	}

	if v10Count == 0 {
		for _, stmt := range []string{
			`ALTER TABLE steps ADD COLUMN agent TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE steps ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE steps ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE steps ADD COLUMN mode TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE steps ADD COLUMN commands_json TEXT NOT NULL DEFAULT '[]'`,
		} {
			if _, err := s.db.Exec(stmt); err != nil {
				return fmt.Errorf("migrate v10: %w", err)
			}
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (10, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	var v11Count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 11`).Scan(&v11Count); err != nil {
		return err
	}

	if v11Count == 0 {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN user_prompt_sample TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}

		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (11, ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) SaveRun(run engine.RunState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	adrJSON, err := json.Marshal(run.ADRPaths)
	if err != nil {
		return err
	}

	if run.ADRPaths == nil {
		adrJSON = []byte("[]")
	}

	createdArtifactsJSON, err := json.Marshal(run.CreatedArtifacts)
	if err != nil {
		return err
	}

	if run.CreatedArtifacts == nil {
		createdArtifactsJSON = []byte("[]")
	}

	phaseIterationsJSON, err := json.Marshal(run.PhaseIterations)
	if err != nil {
		return err
	}

	if len(run.PhaseIterations) == 0 {
		phaseIterationsJSON = []byte("{}")
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)

	specRefiningInt := 0
	if run.SpecRefining {
		specRefiningInt = 1
	}

	_, err = s.db.Exec(`
		INSERT INTO runs (id, title, project_id, project_name, repo_dir, work_dir, branch, plan_path, spec_refining, adr_paths_json, created_artifacts_json, phase, status, iteration, phase_iterations_json, max_iterations, feedback, last_error, last_verify_fingerprint, user_prompt_sample, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = CASE WHEN excluded.title != '' THEN excluded.title ELSE runs.title END,
			project_id = CASE WHEN excluded.project_id != '' THEN excluded.project_id ELSE runs.project_id END,
			project_name = CASE WHEN excluded.project_name != '' THEN excluded.project_name ELSE runs.project_name END,
			repo_dir = excluded.repo_dir,
			work_dir = excluded.work_dir,
			branch = excluded.branch,
			plan_path = excluded.plan_path,
			spec_refining = excluded.spec_refining,
			adr_paths_json = excluded.adr_paths_json,
			created_artifacts_json = excluded.created_artifacts_json,
			phase = excluded.phase,
			status = excluded.status,
			iteration = excluded.iteration,
			phase_iterations_json = excluded.phase_iterations_json,
			max_iterations = excluded.max_iterations,
			feedback = excluded.feedback,
			last_error = excluded.last_error,
			last_verify_fingerprint = excluded.last_verify_fingerprint,
			user_prompt_sample = CASE WHEN excluded.user_prompt_sample != '' THEN excluded.user_prompt_sample ELSE runs.user_prompt_sample END,
			updated_at = excluded.updated_at
	`, run.ID, run.Title, run.ProjectID, run.ProjectName, run.RepoDir, run.WorkDir, run.Branch, run.PlanPath, specRefiningInt, string(adrJSON), string(createdArtifactsJSON), string(run.Phase), string(run.Status), run.Iteration, string(phaseIterationsJSON), run.MaxIterations, run.Feedback, run.LastError, run.LastVerifyFingerprint, run.UserPromptSample, now, now)

	return err
}

func (s *Store) GetRun(runID string) (engine.RunState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		run                                                               engine.RunState
		adrJSON, createdArtifactsJSON, phaseIterationsJSON, phase, status string
		specRefiningInt                                                   int
	)

	err := s.db.QueryRow(`
		SELECT id, title, project_id, project_name, repo_dir, work_dir, branch, plan_path, spec_refining, adr_paths_json, created_artifacts_json, phase, status, iteration, phase_iterations_json, max_iterations, feedback, last_error, last_verify_fingerprint, user_prompt_sample
		FROM runs WHERE id = ?
	`, runID).Scan(&run.ID, &run.Title, &run.ProjectID, &run.ProjectName, &run.RepoDir, &run.WorkDir, &run.Branch, &run.PlanPath, &specRefiningInt, &adrJSON, &createdArtifactsJSON, &phase, &status, &run.Iteration, &phaseIterationsJSON, &run.MaxIterations, &run.Feedback, &run.LastError, &run.LastVerifyFingerprint, &run.UserPromptSample)
	if err != nil {
		return engine.RunState{}, err
	}

	run.SpecRefining = specRefiningInt != 0
	run.Phase = config.PhaseName(phase)
	run.Status = engine.Status(status)
	_ = json.Unmarshal([]byte(adrJSON), &run.ADRPaths)
	_ = json.Unmarshal([]byte(createdArtifactsJSON), &run.CreatedArtifacts)

	_ = json.Unmarshal([]byte(phaseIterationsJSON), &run.PhaseIterations)
	if len(run.PhaseIterations) == 0 {
		run.PhaseIterations = nil
	}

	return run, nil
}

func (s *Store) ListRuns() ([]engine.RunState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`
		SELECT id, title, project_id, project_name, repo_dir, work_dir, branch, plan_path, spec_refining, adr_paths_json, created_artifacts_json, phase, status, iteration, phase_iterations_json, max_iterations, feedback, last_error, last_verify_fingerprint, user_prompt_sample
		FROM runs ORDER BY id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []engine.RunState

	for rows.Next() {
		var (
			run                                                               engine.RunState
			adrJSON, createdArtifactsJSON, phaseIterationsJSON, phase, status string
			specRefiningInt                                                   int
		)
		if err := rows.Scan(&run.ID, &run.Title, &run.ProjectID, &run.ProjectName, &run.RepoDir, &run.WorkDir, &run.Branch, &run.PlanPath, &specRefiningInt, &adrJSON, &createdArtifactsJSON, &phase, &status, &run.Iteration, &phaseIterationsJSON, &run.MaxIterations, &run.Feedback, &run.LastError, &run.LastVerifyFingerprint, &run.UserPromptSample); err != nil {
			return nil, err
		}

		run.SpecRefining = specRefiningInt != 0
		run.Phase = config.PhaseName(phase)
		run.Status = engine.Status(status)
		_ = json.Unmarshal([]byte(adrJSON), &run.ADRPaths)
		_ = json.Unmarshal([]byte(createdArtifactsJSON), &run.CreatedArtifacts)

		_ = json.Unmarshal([]byte(phaseIterationsJSON), &run.PhaseIterations)
		if len(run.PhaseIterations) == 0 {
			run.PhaseIterations = nil
		}

		runs = append(runs, run)
	}

	return runs, rows.Err()
}

func (s *Store) ListRunsByProject(projectID string) ([]engine.RunState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`
		SELECT id, title, project_id, project_name, repo_dir, work_dir, branch, plan_path, spec_refining, adr_paths_json, created_artifacts_json, phase, status, iteration, phase_iterations_json, max_iterations, feedback, last_error, last_verify_fingerprint, user_prompt_sample
		FROM runs WHERE project_id = ? ORDER BY id DESC
	`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []engine.RunState

	for rows.Next() {
		var (
			run                                                               engine.RunState
			adrJSON, createdArtifactsJSON, phaseIterationsJSON, phase, status string
			specRefiningInt                                                   int
		)
		if err := rows.Scan(&run.ID, &run.Title, &run.ProjectID, &run.ProjectName, &run.RepoDir, &run.WorkDir, &run.Branch, &run.PlanPath, &specRefiningInt, &adrJSON, &createdArtifactsJSON, &phase, &status, &run.Iteration, &phaseIterationsJSON, &run.MaxIterations, &run.Feedback, &run.LastError, &run.LastVerifyFingerprint, &run.UserPromptSample); err != nil {
			return nil, err
		}

		run.SpecRefining = specRefiningInt != 0
		run.Phase = config.PhaseName(phase)
		run.Status = engine.Status(status)
		_ = json.Unmarshal([]byte(adrJSON), &run.ADRPaths)
		_ = json.Unmarshal([]byte(createdArtifactsJSON), &run.CreatedArtifacts)

		_ = json.Unmarshal([]byte(phaseIterationsJSON), &run.PhaseIterations)
		if len(run.PhaseIterations) == 0 {
			run.PhaseIterations = nil
		}

		runs = append(runs, run)
	}

	return runs, rows.Err()
}

// DeleteRun deletes records from events, steps, tokens, and runs within a single SQLite transaction.
func (s *Store) DeleteRun(runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM events WHERE run_id = ?`, runID); err != nil {
		return fmt.Errorf("delete events for run %s: %w", runID, err)
	}

	if _, err := tx.Exec(`DELETE FROM steps WHERE run_id = ?`, runID); err != nil {
		return fmt.Errorf("delete steps for run %s: %w", runID, err)
	}

	if _, err := tx.Exec(`DELETE FROM tokens WHERE run_id = ?`, runID); err != nil {
		return fmt.Errorf("delete tokens for run %s: %w", runID, err)
	}

	if _, err := tx.Exec(`DELETE FROM runs WHERE id = ?`, runID); err != nil {
		return fmt.Errorf("delete run %s: %w", runID, err)
	}

	return tx.Commit()
}

func (s *Store) AppendEvent(runID string, ev harness.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Ensure run row exists if AppendEvent is called before SaveRun.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(`INSERT OR IGNORE INTO runs (id, phase, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		runID, string(ev.Phase), string(engine.StatusPending), now, now); err != nil {
		return err
	}

	if _, err := tx.Exec(`
		INSERT INTO events (run_id, type, phase, harness, timestamp, text, tool_name, tool_args, tool_out, error, payload_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, runID, string(ev.Type), string(ev.Phase), ev.Harness, ev.Timestamp.Format(time.RFC3339Nano), ev.Text, ev.ToolName, ev.ToolArgs, ev.ToolOut, ev.Error, string(payload)); err != nil {
		return err
	}

	if ev.Type == harness.EventTokenUsage && ev.Tokens != nil {
		if _, err := tx.Exec(`
			INSERT INTO tokens (run_id, phase, harness, input_tokens, output_tokens, cache_read, cache_write, cost_usd, recorded_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, runID, string(ev.Phase), ev.Harness, ev.Tokens.Input, ev.Tokens.Output, ev.Tokens.CacheRead, ev.Tokens.CacheWrite, ev.Tokens.CostUSD, ev.Timestamp.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) ListEvents(runID string) ([]harness.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT payload_json FROM events WHERE run_id = ? ORDER BY id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []harness.Event

	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}

		var ev harness.Event
		if err := json.Unmarshal([]byte(payload), &ev); err == nil {
			events = append(events, ev)
		}
	}

	return events, rows.Err()
}

func (s *Store) SaveStep(step StepRecord) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if step.StartedAt.IsZero() {
		step.StartedAt = time.Now().UTC()
	}

	cmdsJSON := []byte("[]")

	if len(step.Commands) > 0 {
		var err error

		cmdsJSON, err = json.Marshal(step.Commands)
		if err != nil {
			return 0, err
		}
	}

	res, err := s.db.Exec(`
		INSERT INTO steps (run_id, phase, harness, agent, model, effort, mode, commands_json, iteration, status, feedback, log_path, output_tail, started_at, duration_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, step.RunID, string(step.Phase), step.Harness, step.Agent, step.Model, step.Effort, step.Mode, string(cmdsJSON), step.Iteration, step.Status, step.Feedback, step.LogPath, step.OutputTail, step.StartedAt.Format(time.RFC3339Nano), step.DurationMs)
	if err != nil {
		return 0, err
	}

	return res.LastInsertId()
}

func (s *Store) ListSteps(runID string) ([]StepRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`
		SELECT id, run_id, phase, harness, agent, model, effort, mode, commands_json, iteration, status, feedback, log_path, output_tail, started_at, duration_ms
		FROM steps WHERE run_id = ? ORDER BY id ASC
	`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var steps []StepRecord

	for rows.Next() {
		var (
			st                         StepRecord
			phase, startedAt, cmdsJSON string
		)
		if err := rows.Scan(&st.ID, &st.RunID, &phase, &st.Harness, &st.Agent, &st.Model, &st.Effort, &st.Mode, &cmdsJSON, &st.Iteration, &st.Status, &st.Feedback, &st.LogPath, &st.OutputTail, &startedAt, &st.DurationMs); err != nil {
			return nil, err
		}

		st.Phase = config.PhaseName(phase)

		st.StartedAt, _ = time.Parse(time.RFC3339Nano, startedAt)
		if cmdsJSON != "" && cmdsJSON != "[]" {
			_ = json.Unmarshal([]byte(cmdsJSON), &st.Commands)
		}

		steps = append(steps, st)
	}

	return steps, rows.Err()
}

func (s *Store) GetTokenSummary(runID string) (TokenSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	summary := TokenSummary{
		ByPhase:   make(map[string]harness.TokenUsage),
		ByHarness: make(map[string]harness.TokenUsage),
	}

	rows, err := s.db.Query(`
		SELECT phase, harness, input_tokens, output_tokens, cache_read, cache_write, cost_usd
		FROM tokens WHERE run_id = ?
	`, runID)
	if err != nil {
		return summary, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			phase, hName string
			u            harness.TokenUsage
		)
		if err := rows.Scan(&phase, &hName, &u.Input, &u.Output, &u.CacheRead, &u.CacheWrite, &u.CostUSD); err != nil {
			return summary, err
		}

		summary.Total.Input += u.Input
		summary.Total.Output += u.Output
		summary.Total.CacheRead += u.CacheRead
		summary.Total.CacheWrite += u.CacheWrite
		summary.Total.CostUSD += u.CostUSD

		if phase != "" {
			p := summary.ByPhase[phase]
			p.Input += u.Input
			p.Output += u.Output
			p.CacheRead += u.CacheRead
			p.CacheWrite += u.CacheWrite
			p.CostUSD += u.CostUSD
			summary.ByPhase[phase] = p
		}

		if hName != "" {
			h := summary.ByHarness[hName]
			h.Input += u.Input
			h.Output += u.Output
			h.CacheRead += u.CacheRead
			h.CacheWrite += u.CacheWrite
			h.CostUSD += u.CostUSD
			summary.ByHarness[hName] = h
		}
	}

	return summary, rows.Err()
}

// SetProjectFavorite adds or removes a project favorite entry in SQLite.
func (s *Store) SetProjectFavorite(projectID string, isFavorite bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isFavorite {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, err := s.db.Exec(`
			INSERT INTO project_favorites (project_id, created_at)
			VALUES (?, ?)
			ON CONFLICT(project_id) DO NOTHING
		`, projectID, now)

		return err
	}

	_, err := s.db.Exec(`DELETE FROM project_favorites WHERE project_id = ?`, projectID)

	return err
}

// IsProjectFavorite returns whether a project is currently favorited.
func (s *Store) IsProjectFavorite(projectID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var count int

	err := s.db.QueryRow(`SELECT COUNT(*) FROM project_favorites WHERE project_id = ?`, projectID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// ListProjectFavorites returns a set of all favorited project IDs.
func (s *Store) ListProjectFavorites() (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT project_id FROM project_favorites`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	favs := make(map[string]bool)

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}

		favs[id] = true
	}

	return favs, rows.Err()
}

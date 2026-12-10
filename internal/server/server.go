package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/SchwarzDigits/devex-conductor/internal/adapters"
	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
	"github.com/SchwarzDigits/devex-conductor/internal/pipeline"
	"github.com/SchwarzDigits/devex-conductor/internal/store"
	"github.com/SchwarzDigits/devex-conductor/internal/workspace"
	"github.com/SchwarzDigits/devex-conductor/internal/worktree"
	"github.com/SchwarzDigits/devex-conductor/web"
)

type runningInfo struct {
	cancel  context.CancelFunc
	workDir string
}

type ActivityState struct {
	Kind      string    `json:"kind"`
	Label     string    `json:"label"`
	ToolName  string    `json:"tool_name,omitempty"`
	Phase     string    `json:"phase,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type RunListItem struct {
	engine.RunState
	CurrentActivity *ActivityState `json:"current_activity,omitempty"`
	WorktreeExists  bool           `json:"worktree_exists"`
}

type ProjectGitOptionsResponse struct {
	HasCommits    bool                        `json:"has_commits"`
	Worktrees     []workspace.WorktreeInfo    `json:"worktrees"`
	FreeBranches  []string                    `json:"free_branches"`
	LocalBranches []workspace.LocalBranchInfo `json:"local_branches"`
}

type ActiveStepState struct {
	Phase     string              `json:"phase"`
	StartedAt time.Time           `json:"started_at"`
	Config    *harness.StepConfig `json:"config,omitempty"`
}

type GlobalNotificationEvent struct {
	Type        string    `json:"type"`
	Kind        string    `json:"kind"`
	RunID       string    `json:"run_id"`
	RunTitle    string    `json:"run_title"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Branch      string    `json:"branch"`
	Phase       string    `json:"phase"`
	Status      string    `json:"status"`
	PlanPath    string    `json:"plan_path"`
	Message     string    `json:"message"`
	Timestamp   time.Time `json:"timestamp"`
}

type WorkspaceStatusResponse struct {
	Path            string `json:"path"`
	IsValid         bool   `json:"is_valid"`
	IsGitRepo       bool   `json:"is_git_repo"`
	ProjectCount    int    `json:"project_count"`
	HasGlobalConfig bool   `json:"has_global_config"`
	HasHarnessFiles bool   `json:"has_harness_files"`
	NeedsSetup      bool   `json:"needs_setup"`
	ConfigError     string `json:"config_error,omitempty"`
}

type PhaseOverrideConfig struct {
	Enabled  *bool    `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Harness  *string  `json:"harness,omitempty" yaml:"harness,omitempty"`
	Agent    *string  `json:"agent,omitempty" yaml:"agent,omitempty"`
	Model    *string  `json:"model,omitempty" yaml:"model,omitempty"`
	Effort   *string  `json:"effort,omitempty" yaml:"effort,omitempty"`
	Commands []string `json:"commands,omitempty" yaml:"commands,omitempty"`
	Mode     *string  `json:"mode,omitempty" yaml:"mode,omitempty"`
}

type StructuredConfigDTO struct {
	MaxIterations    *int                                      `json:"max_iterations,omitempty" yaml:"max_iterations,omitempty"`
	CleanupArtifacts *bool                                     `json:"cleanup_artifacts,omitempty" yaml:"cleanup_artifacts,omitempty"`
	Phases           map[config.PhaseName]*PhaseOverrideConfig `json:"phases,omitempty" yaml:"phases,omitempty"`
}

func (dto *StructuredConfigDTO) Clean() {
	if dto == nil || dto.Phases == nil {
		return
	}

	for phaseName, p := range dto.Phases {
		if p == nil {
			delete(dto.Phases, phaseName)

			continue
		}

		if p.Enabled == nil && p.Harness == nil && p.Agent == nil && p.Model == nil && p.Effort == nil && len(p.Commands) == 0 && p.Mode == nil {
			delete(dto.Phases, phaseName)
		}
	}

	if len(dto.Phases) == 0 {
		dto.Phases = nil
	}
}

func parseOverrides(yamlContent string) *StructuredConfigDTO {
	if strings.TrimSpace(yamlContent) == "" {
		return nil
	}

	var raw struct {
		MaxIterations    *int                                      `yaml:"max_iterations"`
		CleanupArtifacts *bool                                     `yaml:"cleanup_artifacts"`
		Phases           map[config.PhaseName]*PhaseOverrideConfig `yaml:"phases"`
	}
	if err := yaml.Unmarshal([]byte(yamlContent), &raw); err != nil {
		return nil
	}

	dto := &StructuredConfigDTO{
		MaxIterations:    raw.MaxIterations,
		CleanupArtifacts: raw.CleanupArtifacts,
		Phases:           raw.Phases,
	}
	dto.Clean()

	return dto
}

func serializeSparseYAML(dto *StructuredConfigDTO) ([]byte, error) {
	dto.Clean()

	if dto.MaxIterations == nil && dto.CleanupArtifacts == nil && len(dto.Phases) == 0 {
		return []byte("{}\n"), nil
	}

	raw, err := yaml.Marshal(dto)
	if err != nil {
		return nil, err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}

	if len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
		root := doc.Content[0]
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "phases" {
				config.OrderPhasesMappingNode(root.Content[i+1])

				break
			}
		}
	}

	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)

	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}

	_ = enc.Close()

	return buf.Bytes(), nil
}

type ConfigResponse struct {
	ProjectID       string               `json:"project_id,omitempty"`
	Path            string               `json:"path"`
	Config          string               `json:"config"`
	Defaults        config.Config        `json:"defaults"`
	Effective       config.Config        `json:"effective"`
	Overrides       *StructuredConfigDTO `json:"overrides,omitempty"`
	AvailableAgents map[string][]string  `json:"available_agents,omitempty"`
	ConfigError     string               `json:"config_error,omitempty"`
}

type Server struct {
	store             *store.Store
	cfg               config.Config
	reg               *harness.Registry
	workspaceDir      string
	repoDir           string
	mux               *http.ServeMux
	mu                sync.Mutex
	subscribers       map[string]map[chan harness.Event]struct{}
	globalSubscribers map[chan GlobalNotificationEvent]struct{}
	specSessions      map[string]string
	specSessionLocks  map[string]*sync.Mutex
	running           map[string]*runningInfo
	activities        map[string]*ActivityState
	activeSteps       map[string]*ActiveStepState
	executeWorkflow   pipeline.ExecuteWorkflowFunc

	maxConcurrency int
	concurrencySem chan struct{}
	worktreeLocks  sync.Map
}

func New(st *store.Store, cfg config.Config) *Server {
	return NewWithRegistry(st, cfg, harness.NewRegistry(), "")
}

func NewWithRegistry(st *store.Store, cfg config.Config, reg *harness.Registry, repoDir string) *Server {
	return NewServer(st, cfg, reg, repoDir, 4)
}

func NewServer(st *store.Store, cfg config.Config, reg *harness.Registry, workspaceDir string, maxConcurrency int) *Server {
	if reg == nil {
		reg = harness.NewRegistry()
	}

	if maxConcurrency <= 0 {
		maxConcurrency = 4
	}

	s := &Server{
		store:             st,
		cfg:               cfg,
		reg:               reg,
		workspaceDir:      workspaceDir,
		repoDir:           workspaceDir,
		mux:               http.NewServeMux(),
		subscribers:       make(map[string]map[chan harness.Event]struct{}),
		globalSubscribers: make(map[chan GlobalNotificationEvent]struct{}),
		specSessions:      make(map[string]string),
		specSessionLocks:  make(map[string]*sync.Mutex),
		running:           make(map[string]*runningInfo),
		activities:        make(map[string]*ActivityState),
		activeSteps:       make(map[string]*ActiveStepState),
		executeWorkflow:   adapters.NewExecuteWorkflowUseCase(st, reg).Execute,
		maxConcurrency:    maxConcurrency,
		concurrencySem:    make(chan struct{}, maxConcurrency),
	}
	s.routes()

	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("/api/config", s.handleConfig)
	s.mux.HandleFunc("/api/projects", s.handleProjects)
	s.mux.HandleFunc("/api/projects/", s.handleProjectsRouter)
	s.mux.HandleFunc("/api/workspace/init", s.handleWorkspaceInit)
	s.mux.HandleFunc("/api/workspace/status", s.handleWorkspaceStatus)
	s.mux.HandleFunc("/api/workspace/config", s.handleWorkspaceConfig)
	s.mux.HandleFunc("/api/runs", s.handleRuns)
	s.mux.HandleFunc("/api/runs/", s.handleRunSubroutes)
	s.mux.HandleFunc("/api/events", s.handleGlobalEvents)

	distFS, err := fs.Sub(web.Assets, "dist")
	if err == nil {
		fileServer := http.FileServer(http.FS(distFS))

		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.NotFound(w, r)

				return
			}

			cleanPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
			if cleanPath == "" || cleanPath == "." {
				cleanPath = "index.html"
			}

			if f, err := distFS.Open(cleanPath); err == nil {
				_ = f.Close()

				switch {
				case strings.HasSuffix(cleanPath, ".webmanifest"):
					w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
					w.Header().Set("Cache-Control", "no-cache")
				case cleanPath == "sw.js":
					w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
					w.Header().Set("Cache-Control", "no-cache")
					w.Header().Set("Service-Worker-Allowed", "/")
				}

				fileServer.ServeHTTP(w, r)

				return
			}

			r2 := new(http.Request)
			*r2 = *r
			r2.URL = new(url.URL)
			*r2.URL = *r.URL
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
		})
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	writeJSON(w, http.StatusOK, s.cfg)
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	projects, err := workspace.ScanWorkspace(root)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if len(projects) == 0 {
		if fi, err := os.Stat(filepath.Join(root, ".git")); err == nil && fi.IsDir() {
			hasConfig := false
			if _, err := os.Stat(filepath.Join(root, ".dxc.yaml")); err == nil {
				hasConfig = true
			}

			pName := filepath.Base(root)

			wts, _ := workspace.InspectRepoWorktrees(root)
			if wts == nil {
				wts = []workspace.WorktreeInfo{}
			}

			projects = []workspace.ProjectInfo{{
				ID:         pName,
				Name:       pName,
				Path:       root,
				HasConfig:  hasConfig,
				HasCommits: workspace.HasCommits(root),
				Worktrees:  wts,
			}}
		}
	}

	favorites, _ := s.store.ListProjectFavorites()

	for i := range projects {
		p := &projects[i]
		if favorites != nil && favorites[p.ID] {
			p.IsFavorite = true
		}

		p.ConfigError = s.validateProjectConfig(p.Path)

		runs, err := s.store.ListRunsByProject(p.ID)
		if err != nil || len(runs) == 0 {
			allRuns, _ := s.store.ListRuns()
			for _, r := range allRuns {
				if r.ProjectID == p.ID || filepath.Clean(r.RepoDir) == filepath.Clean(p.Path) {
					runs = append(runs, r)
				}
			}
		}

		activeCount := 0
		activeByWorktree := make(map[string]string)

		for _, r := range runs {
			if r.Status == engine.StatusRunning || r.Status == engine.StatusWaiting {
				activeCount++

				if r.WorkDir != "" {
					activeByWorktree[filepath.Clean(r.WorkDir)] = r.ID
				}
			}
		}

		for j := range p.Worktrees {
			cleanWT := filepath.Clean(p.Worktrees[j].Path)
			if runID, ok := activeByWorktree[cleanWT]; ok {
				p.Worktrees[j].InUse = true
				p.Worktrees[j].ActiveRunID = runID
			} else if s.isWorktreeRunning(p.Worktrees[j].Path) {
				p.Worktrees[j].InUse = true
			}
		}

		p.ActiveRunCount = activeCount
		if len(runs) > 0 {
			p.LatestRun = &runs[0]
		}
	}

	sort.SliceStable(projects, func(i, j int) bool {
		if projects[i].IsFavorite != projects[j].IsFavorite {
			return projects[i].IsFavorite
		}

		return strings.ToLower(projects[i].Name) < strings.ToLower(projects[j].Name)
	})

	writeJSON(w, http.StatusOK, projects)
}

func (s *Server) handleProjectsRouter(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/projects/")

	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, r)

		return
	}

	projectID, action := parts[0], parts[1]
	switch action {
	case "favorite":
		if r.Method == http.MethodPut {
			s.handleProjectFavorite(w, r, projectID)

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "config":
		if r.Method == http.MethodGet {
			s.handleProjectConfigGet(w, r, projectID)

			return
		}

		if r.Method == http.MethodPut {
			s.handleProjectConfigPut(w, r, projectID)

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "runs":
		if r.Method == http.MethodGet {
			s.handleProjectRuns(w, r, projectID)

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "git-options":
		if r.Method == http.MethodGet {
			s.handleProjectGitOptions(w, r, projectID)

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "files":
		if r.Method == http.MethodGet {
			s.handleProjectFiles(w, r, projectID)

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleProjectFiles(w http.ResponseWriter, r *http.Request, projectID string) {
	projDir, err := s.resolveProjectPath(projectID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	info, err := os.Stat(projDir)
	if err != nil || !info.IsDir() {
		http.Error(w, "project directory not found", http.StatusNotFound)

		return
	}

	targetDir := projDir
	if workDir := strings.TrimSpace(r.URL.Query().Get("work_dir")); workDir != "" {
		if err := worktree.ValidateLinkedWorktree(projDir, workDir); err != nil {
			http.Error(w, fmt.Sprintf("invalid work_dir: %v", err), http.StatusBadRequest)

			return
		}

		targetDir = filepath.Clean(workDir)
	}

	files, err := workspace.ListProjectFiles(targetDir)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to list project files: %v", err), http.StatusInternalServerError)

		return
	}

	writeJSON(w, http.StatusOK, map[string][]string{"files": files})
}

func (s *Server) handleRunFiles(w http.ResponseWriter, r *http.Request, runID string) {
	run, err := s.store.GetRun(runID)
	if err != nil {
		http.Error(w, "run not found", http.StatusNotFound)

		return
	}

	targetDir := run.WorkDir
	if targetDir == "" {
		targetDir = run.RepoDir
	}

	if targetDir == "" {
		http.Error(w, "run directory not available", http.StatusNotFound)

		return
	}

	info, err := os.Stat(targetDir)
	if err != nil || !info.IsDir() {
		http.Error(w, "run directory not found", http.StatusNotFound)

		return
	}

	files, err := workspace.ListProjectFiles(targetDir)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to list run files: %v", err), http.StatusInternalServerError)

		return
	}

	writeJSON(w, http.StatusOK, map[string][]string{"files": files})
}

func (s *Server) handleProjectGitOptions(w http.ResponseWriter, r *http.Request, projectID string) {
	projDir, err := s.resolveProjectPath(projectID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	hasCommits := workspace.HasCommits(projDir)

	wts, err := workspace.InspectRepoWorktrees(projDir)
	if err != nil || wts == nil {
		wts = []workspace.WorktreeInfo{}
	}

	runs, _ := s.store.ListRunsByProject(projectID)
	if len(runs) == 0 {
		allRuns, _ := s.store.ListRuns()
		for _, run := range allRuns {
			if run.ProjectID == projectID || filepath.Clean(run.RepoDir) == filepath.Clean(projDir) {
				runs = append(runs, run)
			}
		}
	}

	activeByWorktree := make(map[string]string)

	for _, run := range runs {
		if (run.Status == engine.StatusRunning || run.Status == engine.StatusWaiting) && run.WorkDir != "" {
			activeByWorktree[filepath.Clean(run.WorkDir)] = run.ID
		}
	}

	for i := range wts {
		cleanWT := filepath.Clean(wts[i].Path)
		if runID, ok := activeByWorktree[cleanWT]; ok {
			wts[i].InUse = true
			wts[i].ActiveRunID = runID
		} else if s.isWorktreeRunning(wts[i].Path) {
			wts[i].InUse = true
		}
	}

	var (
		localBranches []workspace.LocalBranchInfo
		freeBranches  []string
	)

	if hasCommits {
		localBranches, _ = workspace.ListLocalBranches(projDir)
		for i := range localBranches {
			if localBranches[i].CheckedOutIn == "worktree" && localBranches[i].WorktreePath != "" {
				cleanWT := filepath.Clean(localBranches[i].WorktreePath)
				if runID, ok := activeByWorktree[cleanWT]; ok {
					localBranches[i].InUse = true
					localBranches[i].ActiveRunID = runID
				} else if s.isWorktreeRunning(localBranches[i].WorktreePath) {
					localBranches[i].InUse = true
				}
			} else if localBranches[i].CheckedOutIn == "" {
				freeBranches = append(freeBranches, localBranches[i].Name)
			}
		}
	}

	if localBranches == nil {
		localBranches = []workspace.LocalBranchInfo{}
	}

	if freeBranches == nil {
		freeBranches = []string{}
	}

	writeJSON(w, http.StatusOK, ProjectGitOptionsResponse{
		HasCommits:    hasCommits,
		Worktrees:     wts,
		FreeBranches:  freeBranches,
		LocalBranches: localBranches,
	})
}

func (s *Server) handleProjectFavorite(w http.ResponseWriter, r *http.Request, projectID string) {
	var req struct {
		Favorite *bool `json:"favorite"`
	}

	body, err := io.ReadAll(r.Body)
	if err == nil && len(bytes.TrimSpace(body)) > 0 {
		_ = json.Unmarshal(body, &req)
	}

	var targetFav bool
	if req.Favorite != nil {
		targetFav = *req.Favorite
	} else {
		isFav, err := s.store.IsProjectFavorite(projectID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		targetFav = !isFav
	}

	if err := s.store.SetProjectFavorite(projectID, targetFav); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"project_id":  projectID,
		"is_favorite": targetFav,
	})
}

func (s *Server) resolveProjectPath(projectID string) (string, error) {
	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	candidate := filepath.Join(root, projectID)
	if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
		return candidate, nil
	}

	if filepath.Base(root) == projectID {
		return root, nil
	}

	projects, _ := workspace.ScanWorkspace(root)
	for _, p := range projects {
		if p.ID == projectID || p.Name == projectID {
			return p.Path, nil
		}
	}

	return candidate, nil
}

func (s *Server) handleWorkspaceStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	isValid, _ := workspace.CheckWorkspaceValidity(root)

	isGitRepo := false
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		isGitRepo = true
	}

	projectCount := 0

	projects, _ := workspace.ScanWorkspace(root)
	if len(projects) > 0 {
		projectCount = len(projects)
	} else if isGitRepo {
		projectCount = 1
	}

	hasGlobalConfig := workspace.HasGlobalConfig(root)
	hasHarnessFiles := workspace.HasHarnessFiles(root)
	needsSetup := !hasGlobalConfig || !hasHarnessFiles

	resp := WorkspaceStatusResponse{
		Path:            root,
		IsValid:         isValid,
		IsGitRepo:       isGitRepo,
		ProjectCount:    projectCount,
		HasGlobalConfig: hasGlobalConfig,
		HasHarnessFiles: hasHarnessFiles,
		NeedsSetup:      needsSetup,
		ConfigError:     s.validateWorkspaceConfig(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWorkspaceConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleWorkspaceConfigGet(w, r)
	case http.MethodPut:
		s.handleWorkspaceConfigPut(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleWorkspaceConfigGet(w http.ResponseWriter, r *http.Request) {
	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	cfgPath := filepath.Join(root, ".dxc.yaml")
	defaults := config.Default()
	effective := s.effectiveWorkspaceConfig()

	rawContent := ""
	if data, err := os.ReadFile(cfgPath); err == nil {
		rawContent = string(data)
	}

	overrides := parseOverrides(rawContent)

	writeJSON(w, http.StatusOK, ConfigResponse{
		Path:            cfgPath,
		Config:          rawContent,
		Defaults:        defaults,
		Effective:       effective,
		Overrides:       overrides,
		AvailableAgents: workspace.DiscoverAgents(root, ""),
		ConfigError:     s.validateWorkspaceConfig(),
	})
}

func (s *Server) handleWorkspaceConfigPut(w http.ResponseWriter, r *http.Request) {
	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	var (
		yamlToWrite string
		jsonMap     map[string]any
	)
	if err := json.Unmarshal(bodyBytes, &jsonMap); err == nil {
		if cfgStr, ok := jsonMap["config"].(string); ok {
			yamlToWrite = cfgStr
		} else {
			var dto StructuredConfigDTO

			_ = json.Unmarshal(bodyBytes, &dto)

			if ov, ok := jsonMap["overrides"]; ok {
				ovBytes, _ := json.Marshal(ov)
				_ = json.Unmarshal(ovBytes, &dto)
			}

			b, err := serializeSparseYAML(&dto)
			if err != nil {
				http.Error(w, fmt.Sprintf("serialize config: %v", err), http.StatusBadRequest)

				return
			}

			yamlToWrite = string(b)
		}
	} else {
		yamlToWrite = string(bodyBytes)
	}

	validationCfg := config.Default()
	if err := config.ParseYAML(yamlToWrite, &validationCfg); err != nil {
		http.Error(w, fmt.Sprintf("invalid .dxc.yaml syntax or configuration: %v", err), http.StatusBadRequest)

		return
	}

	if agentErr := validateConfigAndAgents(yamlToWrite, validationCfg, workspace.DiscoverAgents(root, "")); agentErr != "" {
		http.Error(w, agentErr, http.StatusBadRequest)

		return
	}

	cfgPath := filepath.Join(root, ".dxc.yaml")
	if err := os.WriteFile(cfgPath, []byte(yamlToWrite), 0o644); err != nil {
		http.Error(w, fmt.Sprintf("write .dxc.yaml: %v", err), http.StatusInternalServerError)

		return
	}

	s.cfg = validationCfg

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"path":   cfgPath,
	})
}

func (s *Server) handleProjectConfigGet(w http.ResponseWriter, r *http.Request, projectID string) {
	projDir, err := s.resolveProjectPath(projectID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	cfgPath := filepath.Join(projDir, ".dxc.yaml")
	workspaceDefaults := s.effectiveWorkspaceConfig()
	effective := s.effectiveProjectConfig(projDir)

	rawContent := ""
	if data, err := os.ReadFile(cfgPath); err == nil {
		rawContent = string(data)
	} else if !os.IsNotExist(err) {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	overrides := parseOverrides(rawContent)

	writeJSON(w, http.StatusOK, ConfigResponse{
		ProjectID:       projectID,
		Path:            cfgPath,
		Config:          rawContent,
		Defaults:        workspaceDefaults,
		Effective:       effective,
		Overrides:       overrides,
		AvailableAgents: workspace.DiscoverAgents(s.workspaceDir, projDir),
		ConfigError:     s.validateProjectConfig(projDir),
	})
}

func (s *Server) handleProjectConfigPut(w http.ResponseWriter, r *http.Request, projectID string) {
	projDir, err := s.resolveProjectPath(projectID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	var (
		yamlToWrite string
		jsonMap     map[string]any
	)
	if err := json.Unmarshal(bodyBytes, &jsonMap); err == nil {
		if cfgStr, ok := jsonMap["config"].(string); ok {
			yamlToWrite = cfgStr
		} else {
			var dto StructuredConfigDTO

			_ = json.Unmarshal(bodyBytes, &dto)

			if ov, ok := jsonMap["overrides"]; ok {
				ovBytes, _ := json.Marshal(ov)
				_ = json.Unmarshal(ovBytes, &dto)
			}

			b, err := serializeSparseYAML(&dto)
			if err != nil {
				http.Error(w, fmt.Sprintf("serialize config: %v", err), http.StatusBadRequest)

				return
			}

			yamlToWrite = string(b)
		}
	} else {
		yamlToWrite = string(bodyBytes)
	}

	wsCfg := s.effectiveWorkspaceConfig()

	validationCfg := s.effectiveWorkspaceConfig()
	if err := config.ParseYAML(yamlToWrite, &validationCfg); err != nil {
		http.Error(w, fmt.Sprintf("invalid .dxc.yaml syntax or configuration: %v", err), http.StatusBadRequest)

		return
	}

	var projOnly config.Config
	if err := config.ParseYAML(yamlToWrite, &projOnly); err == nil {
		for phase, projPhase := range projOnly.Phases {
			wsPhase := wsCfg.Phases[phase]
			if projPhase.Harness != "" && projPhase.Harness != wsPhase.Harness && projPhase.Agent == "" {
				merged := validationCfg.Phases[phase]
				merged.Agent = ""
				validationCfg.Phases[phase] = merged
			}
		}
	}

	if agentErr := validateConfigAndAgents(yamlToWrite, validationCfg, workspace.DiscoverAgents(s.workspaceDir, projDir)); agentErr != "" {
		http.Error(w, agentErr, http.StatusBadRequest)

		return
	}

	cfgPath := filepath.Join(projDir, ".dxc.yaml")
	if err := os.WriteFile(cfgPath, []byte(yamlToWrite), 0o644); err != nil {
		http.Error(w, fmt.Sprintf("write .dxc.yaml: %v", err), http.StatusInternalServerError)

		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":     "ok",
		"project_id": projectID,
		"path":       cfgPath,
	})
}

func (s *Server) handleProjectRuns(w http.ResponseWriter, r *http.Request, projectID string) {
	runs, err := s.store.ListRunsByProject(projectID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if len(runs) == 0 {
		projDir, _ := s.resolveProjectPath(projectID)

		allRuns, _ := s.store.ListRuns()
		for _, run := range allRuns {
			if run.ProjectID == projectID || (projDir != "" && filepath.Clean(run.RepoDir) == filepath.Clean(projDir)) {
				runs = append(runs, run)
			}
		}
	}

	if runs == nil {
		runs = []engine.RunState{}
	}

	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleWorkspaceInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	var req struct {
		Force bool `json:"force"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	if err := workspace.InitWorkspace(root, req.Force); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if loadedCfg, err := config.Load(root); err == nil {
		s.mu.Lock()
		s.cfg = loadedCfg
		s.mu.Unlock()
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
}

func (s *Server) isWorktreeRunning(workDir string, excludeRunID ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.isWorktreeRunningLocked(workDir, excludeRunID...)
}

func (s *Server) isWorktreeRunningLocked(workDir string, excludeRunID ...string) bool {
	if workDir == "" {
		return false
	}

	cleanTarget := filepath.Clean(workDir)

	var skipID string
	if len(excludeRunID) > 0 {
		skipID = excludeRunID[0]
	}

	for runID, info := range s.running {
		if runID == skipID {
			continue
		}

		if filepath.Clean(info.workDir) == cleanTarget {
			return true
		}
	}

	return false
}

func (s *Server) getWorktreeLock(workDir string) *sync.Mutex {
	clean := filepath.Clean(workDir)
	val, _ := s.worktreeLocks.LoadOrStore(clean, &sync.Mutex{})

	return val.(*sync.Mutex)
}

func activePhases(cfg config.Config) []config.PhaseName {
	phases := make([]config.PhaseName, 0, 6)
	if cfg.Phases[config.PhaseSpec].IsEnabled(true) {
		phases = append(phases, config.PhaseSpec)
	}

	if cfg.Phases[config.PhaseImplement].IsEnabled(true) {
		phases = append(phases, config.PhaseImplement)
	}

	if cfg.Phases[config.PhaseReview].IsEnabled(true) {
		phases = append(phases, config.PhaseReview)
	}

	if cfg.Phases[config.PhaseVerify].IsEnabled(true) {
		phases = append(phases, config.PhaseVerify)
	}

	if cfg.Phases[config.PhaseCoverage].IsEnabled(false) {
		phases = append(phases, config.PhaseCoverage)
	}

	finalizeCfg := cfg.Phases[config.PhaseFinalize]
	if finalizeCfg.IsEnabled(true) && finalizeCfg.Mode != "none" {
		phases = append(phases, config.PhaseFinalize)
	}

	return phases
}

func cloneConfig(c config.Config) config.Config {
	copied := c
	if c.Phases != nil {
		copied.Phases = make(map[config.PhaseName]config.PhaseConfig, len(c.Phases))
		maps.Copy(copied.Phases, c.Phases)
	}

	return copied
}

func (s *Server) effectiveWorkspaceConfig() config.Config {
	root := s.workspaceDir
	if root == "" {
		root, _ = os.Getwd()
	}

	cfg := cloneConfig(s.cfg)
	if data, err := os.ReadFile(filepath.Join(root, ".dxc.yaml")); err == nil {
		_ = config.ParseYAML(string(data), &cfg)
	}

	return cfg
}

func (s *Server) effectiveProjectConfig(repoDir string) config.Config {
	wsCfg := s.effectiveWorkspaceConfig()

	cfg := s.effectiveWorkspaceConfig()
	if repoDir != "" && filepath.Clean(repoDir) != filepath.Clean(s.workspaceDir) {
		if data, err := os.ReadFile(filepath.Join(repoDir, ".dxc.yaml")); err == nil {
			var projOnly config.Config
			if err := config.ParseYAML(string(data), &projOnly); err == nil {
				_ = config.ParseYAML(string(data), &cfg)

				for phase, projPhase := range projOnly.Phases {
					wsPhase := wsCfg.Phases[phase]
					if projPhase.Harness != "" && projPhase.Harness != wsPhase.Harness && projPhase.Agent == "" {
						merged := cfg.Phases[phase]
						merged.Agent = ""
						cfg.Phases[phase] = merged
					}
				}
			}
		}
	}

	return cfg
}

func validateConfigAndAgents(rawYAML string, effectiveCfg config.Config, availableAgents map[string][]string) string {
	if strings.TrimSpace(rawYAML) != "" {
		tmp := config.Default()
		if err := config.ParseYAML(rawYAML, &tmp); err != nil {
			return err.Error()
		}
	}

	if err := config.Validate(effectiveCfg); err != nil {
		return err.Error()
	}

	llmPhases := []config.PhaseName{
		config.PhaseMetadata,
		config.PhaseSpec,
		config.PhaseImplement,
		config.PhaseReview,
		config.PhaseCoverage,
		config.PhaseFinalize,
	}
	for _, phase := range llmPhases {
		pc, ok := effectiveCfg.Phases[phase]
		if !ok || pc.Agent == "" {
			continue
		}

		allowed := availableAgents[pc.Harness]
		if !slices.Contains(allowed, pc.Agent) {
			return fmt.Sprintf("phase %s: agent %q not found for harness %s", phase, pc.Agent, pc.Harness)
		}
	}

	return ""
}

func (s *Server) validateWorkspaceConfig() string {
	raw := ""
	if data, err := os.ReadFile(filepath.Join(s.workspaceDir, ".dxc.yaml")); err == nil {
		raw = string(data)
	}

	eff := s.effectiveWorkspaceConfig()
	agents := workspace.DiscoverAgents(s.workspaceDir, "")

	return validateConfigAndAgents(raw, eff, agents)
}

func (s *Server) validateProjectConfig(projDir string) string {
	raw := ""
	if data, err := os.ReadFile(filepath.Join(projDir, ".dxc.yaml")); err == nil {
		raw = string(data)
	}

	eff := s.effectiveProjectConfig(projDir)
	agents := workspace.DiscoverAgents(s.workspaceDir, projDir)

	return validateConfigAndAgents(raw, eff, agents)
}

func worktreeExistsForRun(run engine.RunState) bool {
	if run.WorkDir == "" || run.RepoDir == "" {
		return false
	}

	return worktree.ValidateLinkedWorktree(run.RepoDir, run.WorkDir) == nil
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		runs, err := s.store.ListRuns()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		items := make([]RunListItem, 0, len(runs))
		for _, run := range runs {
			items = append(items, RunListItem{
				RunState:        run,
				CurrentActivity: s.getActivity(run.ID),
				WorktreeExists:  worktreeExistsForRun(run),
			})
		}

		writeJSON(w, http.StatusOK, items)

		return
	}

	if r.Method == http.MethodPost {
		var (
			req struct {
				ID        string `json:"id"`
				Title     string `json:"title"`
				ProjectID string `json:"project_id"`
				RepoDir   string `json:"repo_dir"`
				WorkDir   string `json:"work_dir"`
				Branch    string `json:"branch"`
				PlanPath  string `json:"plan_path"`
				Prompt    string `json:"prompt"`
				Task      string `json:"task"`
			}
			pendingFiles []workspace.PendingContextFile
		)

		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType == "multipart/form-data" {
			r.Body = http.MaxBytesReader(w, r.Body, 30<<20)
			if err := r.ParseMultipartForm(26 << 20); err != nil {
				http.Error(w, fmt.Sprintf("invalid multipart form: %v", err), http.StatusBadRequest)

				return
			}

			req.ID = r.FormValue("id")
			req.Title = r.FormValue("title")
			req.ProjectID = r.FormValue("project_id")
			req.RepoDir = r.FormValue("repo_dir")
			req.WorkDir = r.FormValue("work_dir")
			req.Branch = r.FormValue("branch")
			req.PlanPath = r.FormValue("plan_path")
			req.Prompt = r.FormValue("prompt")
			req.Task = r.FormValue("task")

			var uploads []workspace.RawContextUpload

			if r.MultipartForm != nil {
				for _, key := range []string{"files", "files[]"} {
					for _, fh := range r.MultipartForm.File[key] {
						f, err := fh.Open()
						if err != nil {
							http.Error(w, fmt.Sprintf("failed to open uploaded file %q: %v", fh.Filename, err), http.StatusBadRequest)

							return
						}

						data, readErr := io.ReadAll(f)
						_ = f.Close()

						if readErr != nil {
							http.Error(w, fmt.Sprintf("failed to read uploaded file %q: %v", fh.Filename, readErr), http.StatusBadRequest)

							return
						}

						uploads = append(uploads, workspace.RawContextUpload{
							Filename: fh.Filename,
							Data:     data,
						})
					}
				}
			}

			var err error

			pendingFiles, err = workspace.ValidateAndPrepareContextFiles(uploads)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)

				return
			}
		} else {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)

				return
			}
		}

		if req.ID == "" {
			req.ID = fmt.Sprintf("run-%d", time.Now().UnixNano())
		}

		prompt := strings.TrimSpace(req.Prompt)
		if prompt == "" {
			prompt = strings.TrimSpace(req.Task)
		}

		if req.ProjectID != "" && req.RepoDir == "" {
			pDir, _ := s.resolveProjectPath(req.ProjectID)
			req.RepoDir = pDir
		}

		if req.RepoDir == "" {
			req.RepoDir = s.repoDir
		}

		if req.RepoDir == "" {
			http.Error(w, "repo_dir or project_id is required to create an isolated worktree", http.StatusBadRequest)

			return
		}

		if !workspace.HasCommits(req.RepoDir) {
			http.Error(w, "repository has no commits yet; create an initial commit before starting a run", http.StatusBadRequest)

			return
		}

		pCfg := s.effectiveProjectConfig(req.RepoDir)
		if req.WorkDir != "" {
			if filepath.Clean(req.WorkDir) == filepath.Clean(req.RepoDir) {
				http.Error(w, "isolated git worktree required: work_dir cannot equal repo_dir", http.StatusBadRequest)

				return
			}

			if err := worktree.ValidateLinkedWorktree(req.RepoDir, req.WorkDir); err != nil {
				http.Error(w, fmt.Sprintf("isolated git worktree required: %v", err), http.StatusBadRequest)

				return
			}

			if req.Branch == "" {
				if resolvedBranch, attached := worktree.ResolveBranch(req.WorkDir); attached {
					req.Branch = resolvedBranch
				}
			}

			if prompt != "" && req.Title == "" {
				_, derivedTitle, err := s.deriveBranchAndTitle(r.Context(), pCfg, req.RepoDir, prompt)
				if err != nil {
					http.Error(w, fmt.Sprintf("failed to derive run metadata: %v", err), http.StatusBadGateway)

					return
				}

				req.Title = derivedTitle
			}
		} else {
			if prompt != "" && (req.Branch == "" || req.Title == "") {
				derivedBranch, derivedTitle, err := s.deriveBranchAndTitle(r.Context(), pCfg, req.RepoDir, prompt)
				if err != nil {
					http.Error(w, fmt.Sprintf("failed to derive run metadata: %v", err), http.StatusBadGateway)

					return
				}

				if req.Branch == "" {
					uniqueBranch, err := worktree.ResolveUniqueBranch(req.RepoDir, derivedBranch)
					if err != nil {
						http.Error(w, fmt.Sprintf("failed to resolve unique branch name: %v", err), http.StatusInternalServerError)

						return
					}

					req.Branch = uniqueBranch
				}

				if req.Title == "" {
					req.Title = derivedTitle
				}
			}

			if req.Branch == "" {
				http.Error(w, "branch or task prompt is required to create an isolated worktree", http.StatusBadRequest)

				return
			}

			if wt, ok := worktree.FindBranchWorktree(req.RepoDir, req.Branch); ok {
				req.WorkDir = wt
				if err := worktree.ValidateLinkedWorktree(req.RepoDir, req.WorkDir); err != nil {
					http.Error(w, fmt.Sprintf("isolated git worktree required: %v", err), http.StatusBadRequest)

					return
				}
			} else {
				if wt, err := worktree.Discover(req.RepoDir, req.Branch); err == nil {
					req.WorkDir = wt
				} else if wt, err := worktree.Ensure(req.RepoDir, req.Branch); err == nil {
					req.WorkDir = wt
				} else {
					http.Error(w, fmt.Sprintf("failed to ensure isolated git worktree: %v", err), http.StatusBadRequest)

					return
				}

				if err := worktree.ValidateGitWorktree(req.WorkDir); err != nil {
					http.Error(w, fmt.Sprintf("isolated git worktree required: %v", err), http.StatusBadRequest)

					return
				}
			}
		}

		if s.isWorktreeRunning(req.WorkDir) {
			http.Error(w, fmt.Sprintf("worktree %q is currently locked by another active run", req.WorkDir), http.StatusConflict)

			return
		}

		if len(pendingFiles) > 0 {
			if _, err := workspace.SaveContextFiles(req.WorkDir, pendingFiles); err != nil {
				http.Error(w, fmt.Sprintf("failed to save context files: %v", err), http.StatusInternalServerError)

				return
			}
		}

		projID := req.ProjectID
		if projID == "" && req.RepoDir != "" {
			projID = filepath.Base(req.RepoDir)
		}

		run := engine.RunState{
			ID:               req.ID,
			Title:            req.Title,
			ProjectID:        projID,
			ProjectName:      projID,
			RepoDir:          req.RepoDir,
			WorkDir:          req.WorkDir,
			Branch:           req.Branch,
			PlanPath:         req.PlanPath,
			Phase:            config.PhaseSpec,
			Status:           engine.StatusWaiting,
			Iteration:        1,
			MaxIterations:    pCfg.MaxIterations,
			UserPromptSample: engine.SummarizePromptSample(prompt),
		}
		if err := s.store.SaveRun(run); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		if prompt != "" {
			pc := pCfg.Phases[config.PhaseSpec]

			hName := pc.Harness
			if hName == "" {
				hName = "opencode"
			}

			if adapter, err := s.reg.Get(hName); err == nil {
				s.emitAndStore(run.ID, harness.Event{
					Type:      harness.EventTextDelta,
					Phase:     config.PhaseSpec,
					Timestamp: time.Now().UTC(),
					Text:      "User: " + prompt + "\n",
				})
				go s.runSpecTurn(run, adapter, pc, prompt)
			} else {
				s.emitAndStore(run.ID, harness.Event{
					Type:      harness.EventTextDelta,
					Phase:     config.PhaseSpec,
					Timestamp: time.Now().UTC(),
					Text:      "User: " + prompt + "\n",
				})
				s.emitAndStore(run.ID, harness.Event{
					Type:      harness.EventError,
					Phase:     config.PhaseSpec,
					Timestamp: time.Now().UTC(),
					Error:     fmt.Sprintf("harness %q unavailable: %v", hName, err),
				})
				s.emitAndStore(run.ID, harness.Event{
					Type:      harness.EventStepCompleted,
					Phase:     config.PhaseSpec,
					Timestamp: time.Now().UTC(),
				})
			}
		}

		writeJSON(w, http.StatusCreated, run)

		return
	}

	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func (s *Server) handleRunSubroutes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/runs/")

	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 1 && parts[0] != "" {
		if r.Method == http.MethodGet {
			s.handleGetRun(w, r, parts[0])

			return
		}

		if r.Method == http.MethodDelete {
			s.handleRunDelete(w, r, parts[0])

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	if len(parts) < 2 {
		http.NotFound(w, r)

		return
	}

	runID, action := parts[0], parts[1]

	switch action {
	case "events":
		s.handleEvents(w, r, runID)
	case "chat":
		s.handleChat(w, r, runID)
	case "approve":
		s.handleApprove(w, r, runID)
	case "cancel":
		s.handleRunCancel(w, r, runID)
	case "verify-log":
		s.handleGetVerifyLog(w, r, runID)
	case "files":
		if r.Method == http.MethodGet {
			s.handleRunFiles(w, r, runID)

			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "context":
		if len(parts) < 3 || parts[2] == "" {
			http.NotFound(w, r)

			return
		}

		s.handleGetRunContextFile(w, r, runID, strings.Join(parts[2:], "/"))
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleGetVerifyLog(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	run, err := s.store.GetRun(runID)
	if err != nil {
		http.Error(w, "run not found", http.StatusNotFound)

		return
	}

	steps, err := s.store.ListSteps(runID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	var targetStep *store.StepRecord

	iterParam := r.URL.Query().Get("iteration")

	var wantIter int

	hasIter := false

	if iterParam != "" {
		if parsed, convErr := strconv.Atoi(iterParam); convErr == nil {
			wantIter = parsed
			hasIter = true
		}
	}

	for i := range steps {
		st := &steps[i]
		if st.Phase != config.PhaseVerify {
			continue
		}

		if hasIter {
			if st.Iteration == wantIter {
				targetStep = st
			}
		} else {
			targetStep = st
		}
	}

	if targetStep == nil {
		http.Error(w, "no verify step found", http.StatusNotFound)

		return
	}

	if targetStep.LogPath != "" {
		baseDir := filepath.Clean(filepath.Join(run.WorkDir, ".dxc", "runs"))
		cleanLog := filepath.Clean(targetStep.LogPath)

		rel, relErr := filepath.Rel(baseDir, cleanLog)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			http.Error(w, "invalid verify log path", http.StatusForbidden)

			return
		}

		if data, readErr := os.ReadFile(cleanLog); readErr == nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(data)

			return
		}
	}

	fallback := targetStep.OutputTail
	if fallback == "" {
		fallback = targetStep.Feedback
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, fallback)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	run, err := s.store.GetRun(runID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	tokens, err := s.store.GetTokenSummary(runID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	steps, err := s.store.ListSteps(runID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	var verifyLogs []store.StepRecord

	for _, st := range steps {
		if st.Phase == config.PhaseVerify {
			verifyLogs = append(verifyLogs, st)
		}
	}

	pCfg := s.effectiveProjectConfig(run.RepoDir)
	writeJSON(w, http.StatusOK, map[string]any{
		"run":              run,
		"tokens":           tokens,
		"steps":            steps,
		"verify_logs":      verifyLogs,
		"current_activity": s.getActivity(runID),
		"active_step":      s.getActiveStep(runID),
		"active_phases":    activePhases(pCfg),
		"effective_phases": effectivePhasesForRun(run, pCfg),
		"worktree_exists":  worktreeExistsForRun(run),
		"context_files":    workspace.ListContextFiles(run.WorkDir),
	})
}

func effectivePhasesForRun(run engine.RunState, pCfg config.Config) map[config.PhaseName]config.PhaseConfig {
	phases := activePhases(pCfg)
	out := make(map[config.PhaseName]config.PhaseConfig, len(phases))

	workDir := run.WorkDir
	if workDir == "" {
		workDir = run.RepoDir
	}

	for _, phase := range phases {
		pc := pCfg.Phases[phase]
		switch phase {
		case config.PhaseVerify:
			if len(pc.Commands) == 0 && workDir != "" {
				pc.Commands = config.DetectVerifyCommands(workDir)
			}
		case config.PhaseFinalize, config.PhaseDeliver:
			if pc.Mode == "" {
				pc.Mode = "message"
			}

			if pc.Mode != "none" && pc.Harness == "" {
				pc.Harness = "opencode"
			}
		case config.PhaseMetadata, config.PhaseSpec, config.PhaseImplement, config.PhaseReview, config.PhaseCoverage:
			if pc.Harness == "" {
				pc.Harness = "opencode"
			}
		default:
			if pc.Harness == "" {
				pc.Harness = "opencode"
			}
		}

		out[phase] = pc
	}

	return out
}

func (s *Server) handleGetRunContextFile(w http.ResponseWriter, r *http.Request, runID, filename string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	run, err := s.store.GetRun(runID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	decoded, err := url.PathUnescape(filename)
	if err != nil {
		http.Error(w, "invalid context filename", http.StatusBadRequest)

		return
	}

	targetPath, err := workspace.ResolveContextFilePath(run.WorkDir, decoded)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "context file not found", http.StatusNotFound)

			return
		}

		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline")
	http.ServeFile(w, r, targetPath)
}

func (s *Server) handleRunCancel(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	s.mu.Lock()

	run, err := s.store.GetRun(runID)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	if run.IsTerminal() {
		s.mu.Unlock()

		if run.Status == engine.StatusFailed && run.LastError == "Cancelled by user" {
			writeJSON(w, http.StatusOK, run)

			return
		}

		http.Error(w, "run is already in a terminal state", http.StatusConflict)

		return
	}

	if info, ok := s.running[runID]; ok && info.cancel != nil {
		info.cancel()
		delete(s.running, runID)
	}

	delete(s.activities, runID)
	delete(s.activeSteps, runID)
	s.mu.Unlock()

	s.closeSpecSession(runID, run.RepoDir)

	run.Status = engine.StatusFailed
	run.LastError = "Cancelled by user"

	s.mu.Lock()
	_ = s.store.SaveRun(run)
	s.mu.Unlock()

	s.emitAndStore(run.ID, harness.Event{
		Type:      harness.EventError,
		Phase:     run.Phase,
		Timestamp: time.Now().UTC(),
		Error:     "Cancelled by user",
	})

	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleRunDelete(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	s.mu.Lock()

	run, err := s.store.GetRun(runID)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	if info, ok := s.running[runID]; ok && info.cancel != nil {
		info.cancel()
		delete(s.running, runID)
	}

	delete(s.activities, runID)
	delete(s.activeSteps, runID)
	s.mu.Unlock()

	s.closeSpecSession(runID, run.RepoDir)

	if run.RepoDir != "" && run.WorkDir != "" && filepath.Clean(run.WorkDir) != filepath.Clean(run.RepoDir) {
		_ = worktree.Remove(run.RepoDir, run.WorkDir)
	}

	if err := s.store.DeleteRun(runID); err != nil {
		http.Error(w, fmt.Sprintf("failed to delete run: %v", err), http.StatusInternalServerError)

		return
	}

	s.mu.Lock()
	if subs, ok := s.subscribers[runID]; ok {
		for ch := range subs {
			close(ch)
		}

		delete(s.subscribers, runID)
	}

	delete(s.specSessionLocks, runID)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) subscribe(runID string) chan harness.Event {
	ch := make(chan harness.Event, 64)

	s.mu.Lock()
	if s.subscribers[runID] == nil {
		s.subscribers[runID] = make(map[chan harness.Event]struct{})
	}

	s.subscribers[runID][ch] = struct{}{}
	s.mu.Unlock()

	return ch
}

func (s *Server) unsubscribe(runID string, ch chan harness.Event) {
	s.mu.Lock()

	var found bool

	if subs := s.subscribers[runID]; subs != nil {
		if _, ok := subs[ch]; ok {
			found = true

			delete(subs, ch)

			if len(subs) == 0 {
				delete(s.subscribers, runID)
			}
		}
	}
	s.mu.Unlock()

	if found {
		close(ch)
	}
}

func (s *Server) broadcast(runID string, ev harness.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for ch := range s.subscribers[runID] {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) subscribeGlobal() chan GlobalNotificationEvent {
	ch := make(chan GlobalNotificationEvent, 64)

	s.mu.Lock()
	if s.globalSubscribers == nil {
		s.globalSubscribers = make(map[chan GlobalNotificationEvent]struct{})
	}

	s.globalSubscribers[ch] = struct{}{}
	s.mu.Unlock()

	return ch
}

func (s *Server) unsubscribeGlobal(ch chan GlobalNotificationEvent) {
	s.mu.Lock()

	var found bool
	if _, ok := s.globalSubscribers[ch]; ok {
		found = true

		delete(s.globalSubscribers, ch)
	}
	s.mu.Unlock()

	if found {
		close(ch)
	}
}

func (s *Server) broadcastGlobal(ev GlobalNotificationEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for ch := range s.globalSubscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) emitGlobalNotification(run engine.RunState, kind, message string) {
	s.broadcastGlobal(GlobalNotificationEvent{
		Type:        "notification",
		Kind:        kind,
		RunID:       run.ID,
		RunTitle:    run.Title,
		ProjectID:   run.ProjectID,
		ProjectName: run.ProjectName,
		Branch:      run.Branch,
		Phase:       string(run.Phase),
		Status:      string(run.Status),
		PlanPath:    run.PlanPath,
		Message:     message,
		Timestamp:   time.Now().UTC(),
	})
}

func (s *Server) updateActivity(runID string, ev harness.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.activities == nil {
		s.activities = make(map[string]*ActivityState)
	}

	if s.activeSteps == nil {
		s.activeSteps = make(map[string]*ActiveStepState)
	}

	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	switch ev.Type {
	case harness.EventToolCall:
		label := "Running tool"

		if ev.ToolName != "" {
			if ev.Phase == config.PhaseVerify {
				label = ev.ToolName
				if ev.ToolArgs != "" {
					label += " " + ev.ToolArgs
				}

				if len(label) > 120 {
					label = label[:117] + "..."
				}
			} else {
				label = "tool: " + ev.ToolName
			}
		}

		s.activities[runID] = &ActivityState{
			Kind:      "tool",
			Label:     label,
			ToolName:  ev.ToolName,
			Phase:     string(ev.Phase),
			UpdatedAt: ts,
		}
	case harness.EventThinking:
		s.activities[runID] = &ActivityState{
			Kind:      "thinking",
			Label:     "thinking...",
			Phase:     string(ev.Phase),
			UpdatedAt: ts,
		}
	case harness.EventStepStarted:
		s.activities[runID] = &ActivityState{
			Kind:      "step",
			Label:     "running " + string(ev.Phase),
			Phase:     string(ev.Phase),
			UpdatedAt: ts,
		}

		cur := s.activeSteps[runID]
		if cur == nil || cur.Phase != string(ev.Phase) {
			s.activeSteps[runID] = &ActiveStepState{
				Phase:     string(ev.Phase),
				StartedAt: ts,
				Config:    ev.Config,
			}
		} else {
			if ts.Before(cur.StartedAt) {
				cur.StartedAt = ts
			}

			if ev.Config != nil {
				cur.Config = ev.Config
			}
		}
	case harness.EventToolResult, harness.EventTextDelta:
		if cur, ok := s.activities[runID]; ok && (cur.Kind == "tool" || cur.Kind == "thinking") {
			s.activities[runID] = &ActivityState{
				Kind:      "step",
				Label:     "running " + string(ev.Phase),
				Phase:     string(ev.Phase),
				UpdatedAt: ts,
			}
		}
	case harness.EventStepCompleted:
		delete(s.activities, runID)
		delete(s.activeSteps, runID)
	case harness.EventMessageComplete:
		delete(s.activities, runID)
	case harness.EventTokenUsage, harness.EventError:
	}
}

func (s *Server) getActivity(runID string) *ActivityState {
	s.mu.Lock()
	defer s.mu.Unlock()

	act, ok := s.activities[runID]
	if !ok || act == nil {
		return nil
	}

	cp := *act

	return &cp
}

func (s *Server) clearActivity(runID string) {
	s.mu.Lock()
	delete(s.activities, runID)
	s.mu.Unlock()
}

func (s *Server) getActiveStep(runID string) *ActiveStepState {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.activeSteps == nil {
		return nil
	}

	step, ok := s.activeSteps[runID]
	if !ok || step == nil {
		return nil
	}

	cp := *step

	return &cp
}

func (s *Server) clearActiveStep(runID string) {
	s.mu.Lock()
	delete(s.activeSteps, runID)
	s.mu.Unlock()
}

func (s *Server) emitAndStore(runID string, ev harness.Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	s.updateActivity(runID, ev)
	_ = s.store.AppendEvent(runID, ev)
	s.broadcast(runID, ev)
}

func (s *Server) emitAndBroadcast(runID string, ev harness.Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	s.updateActivity(runID, ev)
	s.broadcast(runID, ev)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, runID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	sub := s.subscribe(runID)
	defer s.unsubscribe(runID, sub)

	events, err := s.store.ListEvents(runID)
	if err == nil {
		for _, ev := range events {
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}

		flusher.Flush()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub:
			if !ok {
				return
			}

			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func (s *Server) handleGlobalEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	sub := s.subscribeGlobal()
	defer s.unsubscribeGlobal(sub)

	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case ev, ok := <-sub:
			if !ok {
				return
			}

			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	run, err := s.store.GetRun(runID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	if run.Phase != config.PhaseSpec || run.Status != engine.StatusWaiting {
		http.Error(w, "chat is only allowed during spec waiting_approval", http.StatusConflict)

		return
	}

	var req struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	if strings.TrimSpace(req.Prompt) == "" {
		http.Error(w, "prompt is required", http.StatusBadRequest)

		return
	}

	pCfg := s.effectiveProjectConfig(run.RepoDir)
	pc := pCfg.Phases[config.PhaseSpec]

	hName := pc.Harness
	if hName == "" {
		hName = "opencode"
	}

	adapter, err := s.reg.Get(hName)
	if err != nil {
		http.Error(w, fmt.Sprintf("harness %q unavailable: %v", hName, err), http.StatusInternalServerError)

		return
	}

	if sample := engine.SummarizePromptSample(req.Prompt); sample != "" {
		run.UserPromptSample = sample
		_ = s.store.SaveRun(run)
	}

	userEv := harness.Event{
		Type:      harness.EventTextDelta,
		Phase:     config.PhaseSpec,
		Timestamp: time.Now().UTC(),
		Text:      "User: " + req.Prompt + "\n",
	}
	s.emitAndStore(runID, userEv)

	go s.runSpecTurn(run, adapter, pc, req.Prompt)

	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) getSpecSessionLock(runID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.specSessionLocks == nil {
		s.specSessionLocks = make(map[string]*sync.Mutex)
	}

	l, ok := s.specSessionLocks[runID]
	if !ok {
		l = &sync.Mutex{}
		s.specSessionLocks[runID] = l
	}

	return l
}

func (s *Server) buildSpecHistoryPrefix(runID, currentPrompt string) string {
	events, err := s.store.ListEvents(runID)
	if err != nil || len(events) == 0 {
		return ""
	}

	type chatTurn struct {
		role string
		text string
	}

	var (
		turns        []chatTurn
		assistantBuf strings.Builder
	)

	flushAssistant := func() {
		if text := strings.TrimSpace(assistantBuf.String()); text != "" {
			turns = append(turns, chatTurn{role: "Assistant", text: text})
		}

		assistantBuf.Reset()
	}

	for _, ev := range events {
		if ev.Phase != config.PhaseSpec {
			continue
		}

		switch ev.Type {
		case harness.EventTextDelta:
			if ev.Harness == "" && strings.HasPrefix(ev.Text, "User: ") {
				flushAssistant()

				userText := strings.TrimSpace(strings.TrimPrefix(ev.Text, "User: "))
				if userText != "" {
					turns = append(turns, chatTurn{role: "User", text: userText})
				}
			} else if ev.Text != "" {
				assistantBuf.WriteString(ev.Text)
			}
		case harness.EventStepCompleted:
			flushAssistant()
		case harness.EventStepStarted, harness.EventThinking, harness.EventMessageComplete, harness.EventToolCall, harness.EventToolResult, harness.EventTokenUsage, harness.EventError:
		}
	}

	flushAssistant()

	trimmedCurrent := strings.TrimSpace(currentPrompt)
	if len(turns) > 0 && turns[len(turns)-1].role == "User" && turns[len(turns)-1].text == trimmedCurrent {
		turns = turns[:len(turns)-1]
	}

	if len(turns) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("Previous conversation history (session was restarted; continue from this context):\n\n")

	for _, t := range turns {
		fmt.Fprintf(&b, "%s:\n%s\n\n", t.role, t.text)
	}

	b.WriteString("Current user message:\n")

	return b.String()
}

func (s *Server) runSpecTurn(run engine.RunState, adapter harness.Adapter, pc config.PhaseConfig, prompt string) {
	ctx, cancel := context.WithCancel(context.Background())
	info := &runningInfo{cancel: cancel}

	s.mu.Lock()
	if s.running == nil {
		s.running = make(map[string]*runningInfo)
	}

	if prev, ok := s.running[run.ID]; ok && prev != nil {
		prev.cancel()
	}

	s.running[run.ID] = info
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		if s.running[run.ID] == info {
			delete(s.running, run.ID)
		}

		delete(s.activities, run.ID)
		delete(s.activeSteps, run.ID)
		s.mu.Unlock()
	}()

	turnStart := time.Now().UTC()
	beforeWorkDir := run.WorkDir
	beforeArtifacts := pipeline.SnapshotArtifacts(beforeWorkDir)

	hName := pc.Harness
	if hName == "" {
		hName = "opencode"
	}

	stepCfg := &harness.StepConfig{
		Harness: hName,
		Agent:   pc.Agent,
		Model:   pc.Model,
		Effort:  pc.Effort,
	}
	saveSpecStep := func(status, feedback string) {
		_, _ = s.store.SaveStep(store.StepRecord{
			RunID:      run.ID,
			Phase:      config.PhaseSpec,
			Harness:    hName,
			Agent:      pc.Agent,
			Model:      pc.Model,
			Effort:     pc.Effort,
			Iteration:  run.Iteration,
			Status:     status,
			Feedback:   feedback,
			StartedAt:  turnStart,
			DurationMs: time.Since(turnStart).Milliseconds(),
		})
	}

	s.emitAndStore(run.ID, harness.Event{
		Type:      harness.EventStepStarted,
		Phase:     config.PhaseSpec,
		Harness:   hName,
		Timestamp: turnStart,
		Config:    stepCfg,
	})

	sessLock := s.getSpecSessionLock(run.ID)
	sessLock.Lock()
	s.mu.Lock()
	sessID := s.specSessions[run.ID]
	s.mu.Unlock()

	isNewSession := sessID == ""
	if isNewSession {
		sess, err := adapter.StartSession(ctx, harness.SessionRequest{
			Phase:   config.PhaseSpec,
			Agent:   pc.Agent,
			WorkDir: run.WorkDir,
			Model:   pc.Model,
			Effort:  pc.Effort,
		})
		if err != nil {
			sessLock.Unlock()

			if ctx.Err() != nil {
				saveSpecStep("failed", "Cancelled by user")
				s.emitAndStore(run.ID, harness.Event{
					Type:      harness.EventStepCompleted,
					Phase:     config.PhaseSpec,
					Harness:   hName,
					Timestamp: time.Now().UTC(),
				})

				return
			}

			saveSpecStep("failed", err.Error())
			s.emitAndStore(run.ID, harness.Event{
				Type:      harness.EventError,
				Phase:     config.PhaseSpec,
				Harness:   hName,
				Timestamp: time.Now().UTC(),
				Error:     err.Error(),
			})
			s.emitAndStore(run.ID, harness.Event{
				Type:      harness.EventStepCompleted,
				Phase:     config.PhaseSpec,
				Harness:   hName,
				Timestamp: time.Now().UTC(),
			})

			if latest, getErr := s.store.GetRun(run.ID); getErr == nil && latest.Status == engine.StatusWaiting && latest.Phase == config.PhaseSpec {
				s.emitGlobalNotification(latest, "run_failed", err.Error())
			}

			return
		}

		sessID = sess.ID

		s.mu.Lock()
		s.specSessions[run.ID] = sessID
		s.mu.Unlock()
	}
	sessLock.Unlock()

	effectivePrompt := s.resolvePromptMentions(run, prompt)
	usedFeedback := false

	if run.SpecRefining && run.PlanPath != "" {
		effectivePrompt = fmt.Sprintf("Existing plan file to refine: %s\nUpdate or replace this plan file once requirements are clear.\n\nUser request:\n%s", run.PlanPath, effectivePrompt)
	}

	if run.Feedback != "" {
		effectivePrompt = fmt.Sprintf("Feedback from previous phase/review:\n%s\n\n%s", run.Feedback, effectivePrompt)
		usedFeedback = true
	}

	if ctxFiles := workspace.ListContextFiles(run.WorkDir); len(ctxFiles) > 0 {
		var ctxBuf strings.Builder
		ctxBuf.WriteString("\n\nAttached Context Files (.dxc/context/):\n")

		for _, cf := range ctxFiles {
			fmt.Fprintf(&ctxBuf, "- %s (%s, %s)\n", cf.RelPath, cf.ContentType, formatHumanSize(cf.Size))
		}

		ctxBuf.WriteString("Inspect relevant files above using your file-reading tools during specification and planning so downstream phases have complete requirements in `docs/plans/`.\n")
		ctxBuf.WriteString("Note: `.dxc/` is excluded from Finalize commits (`:!.dxc`) and may appear untracked in `git status` if `.dxc/` is not in `.gitignore`.")
		effectivePrompt += ctxBuf.String()
	}

	if isNewSession {
		if historyPrefix := s.buildSpecHistoryPrefix(run.ID, prompt); historyPrefix != "" {
			effectivePrompt = historyPrefix + effectivePrompt
		}
	}

	beforePlans := snapshotPlanFiles(run.WorkDir)

	evCh, err := adapter.SendMessage(ctx, sessID, effectivePrompt)
	if err != nil {
		if ctx.Err() != nil {
			saveSpecStep("failed", "Cancelled by user")
			s.emitAndStore(run.ID, harness.Event{
				Type:      harness.EventStepCompleted,
				Phase:     config.PhaseSpec,
				Harness:   hName,
				Timestamp: time.Now().UTC(),
			})

			return
		}

		saveSpecStep("failed", err.Error())
		s.emitAndStore(run.ID, harness.Event{
			Type:      harness.EventError,
			Phase:     config.PhaseSpec,
			Harness:   hName,
			Timestamp: time.Now().UTC(),
			Error:     err.Error(),
		})
		s.emitAndStore(run.ID, harness.Event{
			Type:      harness.EventStepCompleted,
			Phase:     config.PhaseSpec,
			Harness:   hName,
			Timestamp: time.Now().UTC(),
		})

		if latest, getErr := s.store.GetRun(run.ID); getErr == nil && latest.Status == engine.StatusWaiting && latest.Phase == config.PhaseSpec {
			s.emitGlobalNotification(latest, "run_failed", err.Error())
		}

		return
	}

	var completedEvents []harness.Event

	hadError := false

	var errMsg string

	for ev := range evCh {
		if ev.Type == harness.EventStepStarted {
			continue
		}

		if ctx.Err() != nil && ev.Type == harness.EventError {
			continue
		}

		if ev.Type == harness.EventError && ev.ToolName == "" {
			hadError = true

			if ev.Error != "" {
				errMsg = ev.Error
			}
		}

		if ev.Type == harness.EventStepCompleted {
			completedEvents = append(completedEvents, ev)

			continue
		}

		s.emitAndStore(run.ID, ev)
	}

	if ctx.Err() != nil {
		saveSpecStep("failed", "Cancelled by user")
		s.emitAndStore(run.ID, harness.Event{
			Type:      harness.EventStepCompleted,
			Phase:     config.PhaseSpec,
			Harness:   hName,
			Timestamp: time.Now().UTC(),
		})

		return
	}

	discoveredWorkDir := run.WorkDir

	discoveredBranch := run.Branch
	if run.RepoDir != "" {
		if run.Branch != "" {
			if wt, err := worktree.Discover(run.RepoDir, run.Branch); err == nil {
				discoveredWorkDir = wt
			}
		} else if wt, br, err := worktree.DiscoverAny(run.RepoDir); err == nil {
			discoveredWorkDir = wt

			if br != "" {
				discoveredBranch = br
			}
		}
	}

	var (
		plan string
		adrs []string
	)

	if !hadError {
		plan = discoverWorktreePlan(discoveredWorkDir)
		_, adrs = pipeline.DiscoverArtifacts(discoveredWorkDir)
	}

	s.mu.Lock()

	latest, err := s.store.GetRun(run.ID)
	if err == nil && !latest.IsTerminal() {
		if discoveredWorkDir != "" && (latest.WorkDir == "" || latest.WorkDir == latest.RepoDir) {
			latest.WorkDir = discoveredWorkDir
		}

		if discoveredBranch != "" && latest.Branch == "" {
			latest.Branch = discoveredBranch
		}

		if plan != "" {
			latest.PlanPath = plan
		}

		if len(adrs) > 0 {
			latest.ADRPaths = adrs
		}

		if latest.WorkDir != beforeWorkDir {
			latest.AddCreatedArtifacts(pipeline.DiscoverUntrackedArtifacts(latest.WorkDir)...)
		} else {
			latest.AddCreatedArtifacts(pipeline.DiffNewArtifacts(beforeArtifacts, pipeline.SnapshotArtifacts(latest.WorkDir))...)
		}

		if usedFeedback {
			latest.Feedback = ""
		}

		if latest.SpecRefining {
			workDirExists := false

			if latest.WorkDir != "" {
				if info, statErr := os.Stat(latest.WorkDir); statErr == nil && info.IsDir() {
					workDirExists = true
				}
			}

			if !workDirExists && !hadError {
				latest.SpecRefining = false
			} else if workDirExists {
				afterPlans := snapshotPlanFiles(latest.WorkDir)
				if hasPlanFilesChanged(beforePlans, afterPlans) {
					latest.SpecRefining = false
				}
			}
		}

		_ = s.store.SaveRun(latest)
	}
	s.mu.Unlock()

	status := "passed"
	if hadError {
		status = "failed"
	}

	saveSpecStep(status, errMsg)

	if len(completedEvents) == 0 {
		s.emitAndStore(run.ID, harness.Event{
			Type:      harness.EventStepCompleted,
			Phase:     config.PhaseSpec,
			Harness:   hName,
			Timestamp: time.Now().UTC(),
		})
	} else {
		for _, ev := range completedEvents {
			s.emitAndStore(run.ID, ev)
		}
	}

	if latest, getErr := s.store.GetRun(run.ID); getErr == nil && latest.Status == engine.StatusWaiting && latest.Phase == config.PhaseSpec {
		switch {
		case hadError:
			s.emitGlobalNotification(latest, "run_failed", errMsg)
		case latest.PlanPath != "" && !latest.SpecRefining:
			s.emitGlobalNotification(latest, "plan_ready", "")
		default:
			s.emitGlobalNotification(latest, "spec_question", "")
		}
	}
}

// discoverWorktreePlan returns the path of a plan file created or modified in the worktree's docs/plans/ directory.
func snapshotPlanFiles(workDir string) map[string]time.Time {
	out := make(map[string]time.Time)
	if workDir == "" {
		return out
	}

	plansDir := filepath.Join(workDir, "docs", "plans")

	entries, err := os.ReadDir(plansDir)
	if err != nil {
		return out
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}

		if info, err := entry.Info(); err == nil {
			out[entry.Name()] = info.ModTime()
		}
	}

	return out
}

func hasPlanFilesChanged(before, after map[string]time.Time) bool {
	for name, afterMod := range after {
		beforeMod, existed := before[name]
		if !existed || !afterMod.Equal(beforeMod) {
			return true
		}
	}

	return false
}

func discoverWorktreePlan(workDir string) string {
	if workDir == "" {
		return ""
	}

	out, err := exec.Command("git", "-C", workDir, "status", "--porcelain", "-uall", "--", "docs/plans").Output()
	if err != nil {
		return ""
	}

	bestPath := ""

	var bestMod time.Time

	for line := range strings.SplitSeq(string(out), "\n") {
		if len(line) < 4 {
			continue
		}

		path := strings.TrimSpace(line[3:])

		path = strings.Trim(path, `"`)
		if !strings.HasSuffix(path, ".md") {
			continue
		}

		full := filepath.Join(workDir, filepath.FromSlash(path))

		info, statErr := os.Stat(full)
		if statErr != nil {
			if bestPath == "" {
				bestPath = filepath.ToSlash(path)
			}

			continue
		}

		if bestPath == "" || info.ModTime().After(bestMod) {
			bestPath = filepath.ToSlash(path)
			bestMod = info.ModTime()
		}
	}

	return bestPath
}

func (s *Server) closeSpecSession(runID string, repoDir ...string) {
	s.mu.Lock()
	sessID := s.specSessions[runID]
	delete(s.specSessions, runID)
	s.mu.Unlock()

	if sessID == "" {
		return
	}

	rDir := ""
	if len(repoDir) > 0 {
		rDir = repoDir[0]
	}

	pCfg := s.effectiveProjectConfig(rDir)
	pc := pCfg.Phases[config.PhaseSpec]

	hName := pc.Harness
	if hName == "" {
		hName = "opencode"
	}

	if adapter, err := s.reg.Get(hName); err == nil {
		_ = adapter.Close(context.Background(), sessID)
	}
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	var req struct {
		From string `json:"from"`
		Note string `json:"note"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	s.mu.Lock()

	run, err := s.store.GetRun(runID)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	if req.From != "" {
		s.mu.Unlock()
		s.closeSpecSession(runID)
		s.mu.Lock()

		run = engine.PrepareResume(run, config.PhaseName(req.From), req.Note)
		if config.PhaseName(req.From) == config.PhaseSpec {
			if old, ok := s.running[runID]; ok {
				if old.cancel != nil {
					old.cancel()
				}

				delete(s.running, runID)
			}

			run.Status = engine.StatusWaiting
			run.SpecRefining = true
		}
	} else {
		if run.Phase != config.PhaseSpec || run.Status != engine.StatusWaiting {
			s.mu.Unlock()
			http.Error(w, "approve is only allowed during spec waiting_approval", http.StatusConflict)

			return
		}

		if old, ok := s.running[runID]; ok {
			if old.cancel != nil {
				old.cancel()
			}

			delete(s.running, runID)
		}

		run.SpecRefining = false
		if run.RepoDir != "" && (run.WorkDir == "" || worktree.ValidateLinkedWorktree(run.RepoDir, run.WorkDir) != nil) {
			if run.Branch != "" {
				if wt, err := worktree.Discover(run.RepoDir, run.Branch); err == nil {
					run.WorkDir = wt
				}
			} else if wt, br, err := worktree.DiscoverAny(run.RepoDir); err == nil {
				run.WorkDir = wt
				if br != "" {
					run.Branch = br
				}
			}
		}

		if run.PlanPath == "" {
			if plan := discoverWorktreePlan(run.WorkDir); plan != "" {
				run.PlanPath = plan
			} else if plan, _ := pipeline.DiscoverArtifacts(run.WorkDir); plan != "" {
				run.PlanPath = plan
			}
		}

		if len(run.ADRPaths) == 0 {
			_, adrs := pipeline.DiscoverArtifacts(run.WorkDir)
			if len(adrs) > 0 {
				run.ADRPaths = adrs
			}
		}

		if run.PlanPath == "" {
			s.mu.Unlock()
			http.Error(w, "cannot approve spec: no plan file found in worktree", http.StatusBadRequest)

			return
		}
		s.mu.Unlock()
		s.closeSpecSession(runID)
		s.mu.Lock()
		pCfg := s.effectiveProjectConfig(run.RepoDir)

		next, err := engine.Advance(run, engine.StepOutcome{Passed: true}, pCfg)
		if err != nil {
			s.mu.Unlock()
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		run = next
	}

	if run.Status == engine.StatusRunning && run.Phase != config.PhaseSpec {
		if s.isWorktreeRunningLocked(run.WorkDir, run.ID) {
			s.mu.Unlock()
			http.Error(w, fmt.Sprintf("worktree %q is currently locked by another active run", run.WorkDir), http.StatusConflict)

			return
		}
	}

	if err := s.store.SaveRun(run); err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}
	s.mu.Unlock()

	if config.PhaseName(req.From) == config.PhaseSpec {
		s.clearActivity(runID)
		s.clearActiveStep(runID)
	}

	if run.Status == engine.StatusRunning && run.Phase != config.PhaseSpec {
		s.launchPipeline(run)
	}

	writeJSON(w, http.StatusOK, run)
}

func (s *Server) deriveBranchAndTitle(ctx context.Context, cfg config.Config, repoDir, prompt string) (string, string, error) {
	if s.reg == nil {
		return "", "", fmt.Errorf("harness registry is not configured")
	}

	pc := cfg.Phases[config.PhaseMetadata]

	harnessName := strings.TrimSpace(pc.Harness)
	if harnessName == "" {
		harnessName = "opencode"
	}

	adapter, err := s.reg.Get(harnessName)
	if err != nil {
		return "", "", fmt.Errorf("metadata harness %q is not registered: %w", harnessName, err)
	}

	effort := strings.TrimSpace(pc.Effort)
	if effort == "" {
		effort = "low"
	}

	deriveCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	sess, err := adapter.StartSession(deriveCtx, harness.SessionRequest{
		Phase:   config.PhaseMetadata,
		Agent:   pc.Agent,
		Model:   pc.Model,
		Effort:  effort,
		WorkDir: repoDir,
	})
	if err != nil {
		return "", "", fmt.Errorf("failed to start metadata session: %w", err)
	}
	defer func() {
		_ = adapter.Close(context.Background(), sess.ID)
	}()

	ch, err := adapter.SendMessage(deriveCtx, sess.ID, workspace.BuildBranchAndTitlePrompt(prompt))
	if err != nil {
		return "", "", fmt.Errorf("failed to send spec metadata prompt: %w", err)
	}

	var (
		buf       strings.Builder
		streamErr error
	)

	for ev := range ch {
		switch ev.Type {
		case harness.EventTextDelta:
			buf.WriteString(ev.Text)
		case harness.EventError:
			if ev.ToolName == "" && streamErr == nil {
				msg := strings.TrimSpace(ev.Text)
				if msg == "" {
					msg = "harness stream error"
				}

				streamErr = fmt.Errorf("%s", msg)
			}
		case harness.EventStepStarted, harness.EventStepCompleted, harness.EventThinking, harness.EventMessageComplete, harness.EventToolCall, harness.EventToolResult, harness.EventTokenUsage:
		}
	}

	if streamErr != nil {
		return "", "", streamErr
	}

	if err := deriveCtx.Err(); err != nil {
		return "", "", fmt.Errorf("spec metadata derivation aborted: %w", err)
	}

	return workspace.ParseBranchAndTitleJSON(buf.String())
}

func formatHumanSize(size int64) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(size)/float64(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(size)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

func (s *Server) launchPipeline(run engine.RunState) {
	s.mu.Lock()
	if old, ok := s.running[run.ID]; ok && old.cancel != nil {
		old.cancel()
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.running[run.ID] = &runningInfo{
		cancel:  cancel,
		workDir: run.WorkDir,
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			s.clearActivity(run.ID)
			s.clearActiveStep(run.ID)
			s.mu.Lock()
			delete(s.running, run.ID)
			s.mu.Unlock()
		}()

		wtLock := s.getWorktreeLock(run.WorkDir)
		wtLock.Lock()
		defer wtLock.Unlock()

		select {
		case s.concurrencySem <- struct{}{}:
			defer func() { <-s.concurrencySem }()
		case <-ctx.Done():
			return
		}

		cfg := s.effectiveProjectConfig(run.RepoDir)

		finalRun, err := s.executeWorkflow(ctx, run, cfg, func(ev harness.Event) {
			s.emitAndBroadcast(run.ID, ev)
		})
		if ctx.Err() != nil {
			return
		}

		if err != nil {
			if latest, getErr := s.store.GetRun(run.ID); getErr == nil && !latest.IsTerminal() {
				latest.Status = engine.StatusFailed
				latest.LastError = err.Error()
				_ = s.store.SaveRun(latest)
				s.emitGlobalNotification(latest, "run_failed", err.Error())
			}

			return
		}

		switch finalRun.Status {
		case engine.StatusCompleted:
			s.emitGlobalNotification(finalRun, "run_completed", "")
		case engine.StatusFailed:
			if finalRun.LastError != "Cancelled by user" {
				s.emitGlobalNotification(finalRun, "run_failed", finalRun.LastError)
			}
		case engine.StatusWaiting:
			if finalRun.PlanPath != "" {
				s.emitGlobalNotification(finalRun, "plan_ready", "")
			} else {
				s.emitGlobalNotification(finalRun, "spec_question", "")
			}
		case engine.StatusPending, engine.StatusRunning:
		}
	}()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

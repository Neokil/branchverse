package preview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Neokil/branchverse/internal/stack"
)

const (
	maxMessageLength = 1000
	parallelDeploys  = 4
)

// Config are the settings of the service.
type Config struct {
	// Domain serves the overview page; previews use subdomains of it.
	Domain       string
	PublicScheme string
	ComposeFile  string
	// Persistent lists the previews that always exist.
	Persistent    Persistent
	Interval      time.Duration
	DeployTimeout time.Duration
}

// SyncState describes the last attempts to read the repository.
type SyncState struct {
	LastSuccess *time.Time
	Error       string
}

// Service keeps the running previews in line with the repository.
type Service struct {
	config  Config
	source  Source
	engine  Engine
	repo    Repository
	logger  *slog.Logger
	now     func() time.Time
	trigger chan struct{}

	// reconciling prevents two overlapping runs.
	reconciling sync.Mutex

	mu    sync.Mutex
	state SyncState
}

// NewService wires the service to its adapters.
func NewService(config Config, source Source, engine Engine, repo Repository, logger *slog.Logger) *Service {
	return &Service{
		config: config, source: source, engine: engine, repo: repo, logger: logger,
		now: time.Now, trigger: make(chan struct{}, 1),
	}
}

// Project is the Compose project name of a preview.
func Project(name string) string { return "bv-" + name }

func edgeNetwork(name string) string { return Project(name) + "-edge" }

// Run reconciles periodically and on demand until the context is cancelled.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.config.Interval)
	defer ticker.Stop()
	s.reconnect(ctx)
	for {
		if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("sync failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.trigger:
		}
	}
}

// reconnect restores the routes to previews that are already running. A new
// Branchverse container has lost them, and they must not depend on the
// repository being readable.
func (s *Service) reconnect(ctx context.Context) {
	previews, err := s.repo.List(ctx)
	if err != nil {
		s.logger.Error("list previews", "error", err)
		return
	}
	for _, p := range previews {
		if p.WebPort == 0 || p.Status == StatusRemoving {
			continue
		}
		opCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := s.engine.Attach(opCtx, edgeNetwork(p.Name)); err != nil {
			s.logger.Warn("reconnect preview", "preview", p.Name, "error", err)
		}
		cancel()
	}
}

// Reconcile reads the repository once and deploys, updates and removes
// previews accordingly. Failures of single previews are recorded on them.
func (s *Service) Reconcile(ctx context.Context) error {
	s.reconciling.Lock()
	defer s.reconciling.Unlock()

	snapshot, err := s.snapshot(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.setSyncError(err)
		}
		return fmt.Errorf("read repository: %w", err)
	}
	existing, err := s.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("list previews: %w", err)
	}
	s.setSyncSuccess()

	byName := map[string]Preview{}
	for _, p := range existing {
		byName[p.Name] = p
	}

	var jobs []func()
	for _, target := range Plan(snapshot, s.config.Persistent) {
		p, known := byName[target.Name]
		delete(byName, target.Name)
		if !known || p.Commit != target.Commit || p.Status == StatusRemoving {
			p.Status, p.Message = StatusPending, ""
		}
		p.Target = target
		if err := s.repo.Save(ctx, p); err != nil {
			return fmt.Errorf("save preview %s: %w", p.Name, err)
		}
		jobs = append(jobs, func() { s.deploy(ctx, target.Name, p) })
	}

	// Remaining previews are no longer wanted. They go first, which frees
	// resources before new previews start.
	var removals []func()
	for _, p := range byName {
		removals = append(removals, func() { s.remove(ctx, p) })
	}
	runBounded(removals)
	runBounded(jobs)
	return ctx.Err()
}

func (s *Service) snapshot(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return s.source.Snapshot(ctx, s.config.Persistent)
}

func runBounded(jobs []func()) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, parallelDeploys)
	for _, job := range jobs {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			job()
		})
	}
	wg.Wait()
}

func (s *Service) deploy(ctx context.Context, name string, p Preview) {
	// A reset may have been requested since the list was read.
	if current, err := s.repo.Get(ctx, name); err == nil {
		p.ResetRequested = current.ResetRequested
	}

	switch {
	case p.Conflict != "":
		s.finish(ctx, p, StatusFailed, p.Conflict)
		return
	case p.Waiting != "":
		s.finish(ctx, p, StatusWaiting, p.Waiting)
		return
	}

	opCtx, cancel := context.WithTimeout(ctx, s.config.DeployTimeout)
	defer cancel()

	raw, err := s.source.File(opCtx, p.Commit, s.config.ComposeFile)
	if errors.Is(err, ErrFileNotFound) {
		s.finish(ctx, p, StatusWaiting, fmt.Sprintf("%s does not contain %s.", p.Ref, s.config.ComposeFile))
		return
	}
	if err != nil {
		s.finish(ctx, p, p.Status, fmt.Sprintf("Could not read %s: %v", s.config.ComposeFile, err))
		return
	}

	project := Project(p.Name)
	host := p.Name + "." + s.config.Domain
	model, err := stack.Render(raw, stack.Options{
		Variables: map[string]string{
			stack.TagVariable:  p.Tag,
			"BRANCHVERSE_NAME": p.Name,
			"BRANCHVERSE_HOST": host,
			"BRANCHVERSE_URL":  s.URL(p.Name),
		},
		Alias:       project,
		EdgeNetwork: edgeNetwork(p.Name),
	})
	if err != nil {
		s.finish(ctx, p, StatusFailed, fmt.Sprintf("Invalid %s: %v", s.config.ComposeFile, err))
		return
	}

	if p.ResetRequested || p.Status == StatusPending {
		s.finish(ctx, p, StatusDeploying, "")
		p.Status = StatusDeploying
	}
	if p.ResetRequested {
		if err := s.engine.Remove(opCtx, project, edgeNetwork(p.Name)); err != nil {
			s.finish(ctx, p, StatusFailed, "Reset failed: "+err.Error())
			return
		}
		p.WebPort, p.ImageID, p.DeployedCommit, p.DeployedAt = 0, "", "", nil
		s.finish(ctx, p, StatusDeploying, "")
		if err := s.repo.SetResetRequested(ctx, p.Name, false); err != nil {
			s.logger.Error("clear reset request", "preview", p.Name, "error", err)
			return
		}
		p.ResetRequested = false
	}

	if err := s.engine.Write(project, model.Config); err != nil {
		s.finish(ctx, p, StatusFailed, err.Error())
		return
	}
	pullErr := s.engine.Pull(opCtx, project, model.AppServices)
	if pullErr != nil && p.DeployedAt == nil {
		if errors.Is(pullErr, ErrImageNotFound) {
			s.finish(ctx, p, StatusWaiting, fmt.Sprintf("Waiting for the image tagged %q to be pushed.", p.Tag))
		} else {
			s.finish(ctx, p, StatusFailed, "Pulling the image failed: "+pullErr.Error())
		}
		return
	}
	if p.Status == StatusWaiting {
		s.finish(ctx, p, StatusDeploying, "")
	}
	if err := s.engine.Up(opCtx, project); err != nil {
		s.finish(ctx, p, StatusFailed, "Starting failed: "+err.Error())
		return
	}
	if err := s.engine.Attach(opCtx, edgeNetwork(p.Name)); err != nil {
		s.finish(ctx, p, StatusFailed, "Connecting to the preview failed: "+err.Error())
		return
	}
	imageID, err := s.engine.ImageIDs(opCtx, project)
	if err != nil {
		s.logger.Warn("read image ids", "preview", p.Name, "error", err)
		imageID = p.ImageID
	}

	if p.DeployedAt == nil || p.DeployedCommit != p.Commit || p.ImageID != imageID {
		now := s.now().UTC()
		p.DeployedAt = &now
	}
	p.DeployedCommit, p.ImageID, p.WebPort = p.Commit, imageID, model.WebPort
	message := ""
	if pullErr != nil {
		message = "Running, but checking for a newer image failed: " + pullErr.Error()
	}
	s.finish(ctx, p, StatusRunning, message)
}

// finish records the outcome of a step. Results caused by a shutdown are
// discarded, so that an interrupted deployment does not look like a failure.
func (s *Service) finish(ctx context.Context, p Preview, status Status, message string) {
	if ctx.Err() != nil {
		return
	}
	if status == StatusFailed && (p.Status != StatusFailed || p.Message != truncate(message)) {
		s.logger.Warn("preview failed", "preview", p.Name, "reason", message)
	}
	p.Status, p.Message = status, truncate(message)
	if err := s.repo.Save(ctx, p); err != nil {
		s.logger.Error("save preview", "preview", p.Name, "error", err)
	}
}

func truncate(message string) string {
	if len(message) <= maxMessageLength {
		return message
	}
	cut := maxMessageLength
	for !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut] + "…"
}

func (s *Service) remove(ctx context.Context, p Preview) {
	s.finish(ctx, p, StatusRemoving, "")
	p.Status = StatusRemoving
	opCtx, cancel := context.WithTimeout(ctx, s.config.DeployTimeout)
	defer cancel()
	if err := s.engine.Remove(opCtx, Project(p.Name), edgeNetwork(p.Name)); err != nil {
		s.finish(ctx, p, StatusRemoving, "Removal failed and will be retried: "+err.Error())
		return
	}
	if err := s.repo.Delete(ctx, p.Name); err != nil {
		s.logger.Error("delete preview", "preview", p.Name, "error", err)
		return
	}
	s.logger.Info("preview removed", "preview", p.Name)
}

// List returns latest, edge, the persistent branches and then the pull
// requests, newest first.
func (s *Service) List(ctx context.Context) ([]Preview, error) {
	previews, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list previews: %w", err)
	}
	rank := map[Kind]int{KindLatest: 0, KindEdge: 1, KindBranch: 2, KindPullRequest: 3}
	slices.SortFunc(previews, func(a, b Preview) int {
		newestFirst := 0
		if a.Kind == KindPullRequest {
			newestFirst = cmp.Compare(b.PullRequest, a.PullRequest)
		}
		return cmp.Or(cmp.Compare(rank[a.Kind], rank[b.Kind]), newestFirst, cmp.Compare(a.Name, b.Name))
	})
	return previews, nil
}

// RequestReset deletes the data of a preview and deploys it again.
func (s *Service) RequestReset(ctx context.Context, name string) error {
	p, err := s.repo.Get(ctx, name)
	if err != nil {
		return err
	}
	if p.Status == StatusRemoving {
		return ErrRemoving
	}
	if err := s.repo.SetResetRequested(ctx, name, true); err != nil {
		return fmt.Errorf("request reset: %w", err)
	}
	select {
	case s.trigger <- struct{}{}:
	default:
	}
	return nil
}

// Logs returns the last lines written by the containers of a preview.
func (s *Service) Logs(ctx context.Context, name string, tail int) (string, error) {
	if _, err := s.repo.Get(ctx, name); err != nil {
		return "", err
	}
	return s.engine.Logs(ctx, Project(name), tail)
}

// Upstream returns the address of the web service of a preview. The address is
// empty while a known preview cannot serve requests.
func (s *Service) Upstream(ctx context.Context, name string) (string, error) {
	p, err := s.repo.Get(ctx, name)
	if err != nil {
		return "", err
	}
	if p.WebPort == 0 || p.Status == StatusRemoving {
		return "", nil
	}
	return Project(name) + ":" + strconv.Itoa(p.WebPort), nil
}

// URL is the public address of a preview.
func (s *Service) URL(name string) string {
	return s.config.PublicScheme + "://" + name + "." + s.config.Domain
}

// SyncState reports whether the repository can currently be read.
func (s *Service) SyncState() SyncState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Service) setSyncError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Error = truncate(err.Error())
}

func (s *Service) setSyncSuccess() {
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = SyncState{LastSuccess: &now}
}

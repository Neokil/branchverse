package preview

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	parallelDeploys = 8
	cleanupInterval = time.Hour
)

// Config are the settings of the service.
type Config struct {
	// Hosts names the public hosts of the previews.
	Hosts        Hosts
	PublicScheme string
	ComposeFile  string
	// Image is the application image without a tag.
	Image string
	// SharedVariables can be used by the Compose files of all previews. Their
	// values may be secrets and must not appear in messages or logs.
	SharedVariables map[string]string
	// Persistent lists the previews that always exist.
	Persistent Persistent
	// ManualPullRequests leaves the new preview of a pull request stopped until a
	// user starts it.
	ManualPullRequests bool
	Interval           time.Duration
	DeployTimeout      time.Duration
	// ImageCleanupAfter is the age from which unused images are deleted; zero
	// keeps them.
	ImageCleanupAfter time.Duration
}

// Service keeps the running previews in line with the repository.
type Service struct {
	// ctx ends the work that continues after a call has returned.
	ctx    context.Context
	config Config
	source Source
	engine Engine
	repo   Repository
	logger *slog.Logger
	now    func() time.Time
	// redactor hides the values of the shared variables.
	redactor *strings.Replacer

	// queue runs everything that changes previews.
	queue *queue
	// reading is held from reading the repository until the result is queued,
	// so that an older state never replaces a newer one.
	reading     sync.Mutex
	lastCleanup time.Time

	// attempts guards failedAttempts.
	attempts       sync.Mutex
	failedAttempts []time.Time

	// mu guards state.
	mu    sync.Mutex
	state SyncState
}

// NewService wires the service to its adapters. Deployments are interrupted
// when the context ends.
func NewService(
	ctx context.Context, config Config, source Source, engine Engine, repo Repository, logger *slog.Logger,
) *Service {
	return &Service{
		ctx: ctx, config: config, source: source, engine: engine, repo: repo, logger: logger,
		now: time.Now, queue: newQueue(parallelDeploys), redactor: newRedactor(config.SharedVariables),
	}
}

// Project is the Compose project name of a preview.
func Project(name string) string { return "bv-" + name }

func edgeNetwork(name string) string { return Project(name) + "-edge" }

// Run syncs periodically until the context of the service ends, and then waits
// for the running deployments.
func (s *Service) Run() {
	ticker := time.NewTicker(s.config.Interval)
	defer ticker.Stop()
	defer s.queue.close()
	s.reconnect()
	for {
		if err := s.Sync(s.ctx); err != nil && s.ctx.Err() == nil {
			s.logger.Error("sync failed", "error", err)
		}
		s.cleanImages()
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reconnect restores the routes to previews that are already running. A new
// Branchverse container has lost them, and they must not depend on the
// repository being readable.
func (s *Service) reconnect() {
	previews, err := s.repo.List(s.ctx)
	if err != nil {
		s.logger.Error("list previews", "error", err)
		return
	}
	for _, p := range previews {
		if !p.Available() {
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
		if err := s.engine.Attach(ctx, edgeNetwork(p.Name)); err != nil {
			s.logger.Warn("reconnect preview", "preview", p.Name, "error", err)
		}
		cancel()
	}
}

// cleanImages deletes old unused images, at most once per interval. An image
// that a deployment has just pulled may be among them; Docker then pulls it
// again when starting.
func (s *Service) cleanImages() {
	now := s.now()
	if s.config.ImageCleanupAfter <= 0 || s.ctx.Err() != nil || now.Sub(s.lastCleanup) < cleanupInterval {
		return
	}
	s.lastCleanup = now
	ctx, cancel := context.WithTimeout(s.ctx, s.config.DeployTimeout)
	defer cancel()
	if err := s.engine.PruneImages(ctx, s.config.ImageCleanupAfter); err != nil && s.ctx.Err() == nil {
		s.logger.Warn("delete unused images", "error", err)
	}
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

// Request does what a user asked for, without waiting for the next sync or for
// the result.
func (s *Service) Request(ctx context.Context, name string, action Action) error {
	p, err := s.repo.Get(ctx, name)
	if err != nil {
		return err
	}
	if p.Status == StatusRemoving || p.Requested == ActionDelete {
		return ErrRemoving
	}
	if action == ActionStart {
		action = ActionNone
	}
	if err := s.repo.SetRequested(ctx, name, action); err != nil {
		return fmt.Errorf("request %q: %w", action, err)
	}
	// A task that is already waiting reads the request when it runs.
	s.queue.addIfIdle(name, func() { s.resume(name) })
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
// empty while a known preview cannot serve requests, and ErrStopped reports one
// that is stopped.
func (s *Service) Upstream(ctx context.Context, name string) (string, error) {
	p, err := s.repo.Get(ctx, name)
	if err != nil {
		return "", err
	}
	if p.Status == StatusStopped {
		return "", ErrStopped
	}
	if !p.Available() {
		return "", nil
	}
	return Project(name) + ":" + strconv.Itoa(p.WebPort), nil
}

// URL is the public address of a preview.
func (s *Service) URL(name string) string {
	return s.config.PublicScheme + "://" + s.config.Hosts.Host(name)
}

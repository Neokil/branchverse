package preview

import (
	"context"
	"fmt"
	"time"
)

// SyncState describes the last attempts to read the repository.
type SyncState struct {
	LastSuccess *time.Time
	Error       string
}

// Sync reads the repository and queues the deployment, update or removal of
// every preview, without waiting for them. Failures of single previews are
// recorded on them.
func (s *Service) Sync(ctx context.Context) error {
	s.reading.Lock()
	defer s.reading.Unlock()

	targets, err := s.targets(ctx)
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

	wanted := map[string]bool{}
	for _, target := range targets {
		wanted[target.Name] = true
	}
	// Removals are queued first, which frees resources before new previews start.
	for _, p := range existing {
		if !wanted[p.Name] {
			s.queue.add(p.Name, func() { s.retire(p.Name) })
		}
	}
	return s.schedule(ctx, targets)
}

// RequestRefresh reads the repository and queues the previews of one branch,
// without waiting for the next sync. "latest" and "edge" name these two
// previews. It returns the names of the previews being refreshed.
func (s *Service) RequestRefresh(ctx context.Context, branch string) ([]string, error) {
	s.reading.Lock()
	defer s.reading.Unlock()

	targets, err := s.targets(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
	}
	var matching []Target
	var names []string
	for _, target := range targets {
		if belongsTo(target, branch) {
			matching = append(matching, target)
			names = append(names, target.Name)
		}
	}
	if len(matching) == 0 {
		return nil, ErrUnknownBranch
	}
	if err := s.schedule(ctx, matching); err != nil {
		return nil, err
	}
	return names, nil
}

// belongsTo reports whether a push to the branch concerns the preview.
func belongsTo(target Target, branch string) bool {
	switch target.Kind {
	case KindLatest:
		return branch == target.Name
	case KindEdge:
		return branch == target.Name || branch == target.Ref
	default:
		return branch == target.Ref
	}
}

// targets returns the previews that should exist now.
func (s *Service) targets(ctx context.Context) ([]Target, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	snapshot, err := s.source.Snapshot(ctx, s.config.Persistent)
	if err != nil {
		return nil, err
	}
	return Plan(snapshot, s.config.Persistent, s.config.Hosts), nil
}

// schedule queues a deployment per target. New previews are listed at once,
// also while they wait for their turn.
func (s *Service) schedule(ctx context.Context, targets []Target) error {
	for _, target := range targets {
		// Add never overwrites, so it cannot interfere with a running task.
		if err := s.repo.Add(ctx, s.newPreview(target)); err != nil {
			return fmt.Errorf("add preview %s: %w", target.Name, err)
		}
		s.queue.add(target.Name, func() { s.apply(target) })
	}
	return nil
}

// newPreview is the state in which the preview of a target begins.
func (s *Service) newPreview(target Target) Preview {
	if s.config.ManualPullRequests && target.Kind == KindPullRequest {
		return Preview{Target: target, Status: StatusStopped, Requested: ActionStop}
	}
	return Preview{Target: target, Status: StatusPending}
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

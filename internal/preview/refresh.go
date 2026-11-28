package preview

import (
	"context"
	"fmt"
)

// maxPendingRefreshes bounds the previews waiting for a refresh.
const maxPendingRefreshes = 64

type refreshJob struct {
	target   Target
	sequence uint64
}

// RequestRefresh reads the repository and deploys the previews of one branch in
// the background, without waiting for the next round. "latest" and "edge" name
// these two previews. It returns the names of the previews being refreshed.
func (s *Service) RequestRefresh(ctx context.Context, branch string) ([]string, error) {
	sequence := s.snapshots.Add(1)
	snapshot, err := s.snapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
	}
	var jobs []refreshJob
	var names []string
	for _, target := range Plan(snapshot, s.config.Persistent) {
		if belongsTo(target, branch) {
			jobs = append(jobs, refreshJob{target: target, sequence: sequence})
			names = append(names, target.Name)
		}
	}
	if len(jobs) == 0 {
		return nil, ErrUnknownBranch
	}
	if err := s.enqueue(jobs); err != nil {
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

// enqueue hands the jobs to the workers, all of them or none. A preview that is
// already waiting is not queued again; the newer job replaces the older one.
func (s *Service) enqueue(jobs []refreshJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	added := 0
	for _, job := range jobs {
		if _, waiting := s.pending[job.target.Name]; !waiting {
			added++
		}
	}
	// Only this method sends, so the free space cannot shrink meanwhile.
	if added > cap(s.queue)-len(s.queue) {
		return ErrBusy
	}
	for _, job := range jobs {
		name := job.target.Name
		previous, waiting := s.pending[name]
		if waiting && previous.sequence > job.sequence {
			continue
		}
		s.pending[name] = job
		if !waiting {
			s.queue <- name
		}
	}
	return nil
}

func (s *Service) refreshWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case name := <-s.queue:
			s.mu.Lock()
			job := s.pending[name]
			delete(s.pending, name)
			s.mu.Unlock()
			s.apply(ctx, job.target, job.sequence)
		}
	}
}

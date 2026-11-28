package preview

import "time"

// SetClock replaces the clock of the service in tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Wait waits for the queued deployments and removals.
func (s *Service) Wait() { s.queue.workers.Wait() }

// CleanImages deletes old unused images if that is due.
func (s *Service) CleanImages() { s.cleanImages() }

package preview_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neokil/branchverse/internal/preview"
)

func manualPullRequests(config *preview.Config) { config.ManualPullRequests = true }

func (f fixture) expectUnstarted(t *testing.T, name string) {
	t.Helper()
	p := f.get(t, name)
	if p.Status != preview.StatusStopped || p.Requested != preview.ActionStop || p.DeployedAt != nil {
		t.Errorf("preview = %+v, want one that was never started", p)
	}
	if _, err := f.service.Upstream(context.Background(), name); !errors.Is(err, preview.ErrStopped) {
		t.Errorf("Upstream(%s) = %v, want ErrStopped", name, err)
	}
	if calls := f.engine.callsFor("bv-" + name); slices.Contains(calls, "pull") || slices.Contains(calls, "up") {
		t.Errorf("calls for %s = %v, want no start", name, calls)
	}
}

func TestNewPullRequestWaitsToBeStarted(t *testing.T) {
	f := newFixture(t, manualPullRequests)
	f.sync(t)
	f.expectUnstarted(t, "feat")
	// Persistent previews start as always.
	for _, name := range []string{"latest", "edge"} {
		if p := f.get(t, name); p.Status != preview.StatusRunning {
			t.Errorf("%s = %+v", name, p)
		}
	}

	// Neither a new commit nor a refresh starts it.
	f.source.push("c2")
	f.sync(t)
	f.refresh(t, "feat", "feat")
	f.service.Wait()
	f.expectUnstarted(t, "feat")

	f.engine.reset()
	f.request(t, "feat", preview.ActionStart)
	f.expectCalls(t, "bv-feat", "write", "pull", "up")
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning || p.DeployedCommit != "c2" {
		t.Errorf("preview = %+v", p)
	}

	// Once started, it is updated like any other.
	f.source.push("c3")
	f.sync(t)
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning || p.DeployedCommit != "c3" {
		t.Errorf("preview = %+v", p)
	}
}

func TestRefreshListsANewPullRequestWithoutStartingIt(t *testing.T) {
	f := newFixture(t, manualPullRequests)
	f.refresh(t, "feat", "feat")
	f.service.Wait()
	f.expectUnstarted(t, "feat")
}

func TestPersistentBranchWithAPullRequestStarts(t *testing.T) {
	f := newFixture(t, manualPullRequests, func(config *preview.Config) {
		config.Persistent.Branches = []string{"feat"}
	})
	f.source.snapshot.Branches = map[string]string{"feat": "c1"}
	f.sync(t)
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning {
		t.Errorf("preview = %+v", p)
	}
}

// A sync during a deletion queues the preview again. It then comes back as a new
// one.
func TestDeletedPullRequestComesBackUnstarted(t *testing.T) {
	f := newFixture(t, manualPullRequests)
	f.sync(t)
	f.request(t, "feat", preview.ActionStart)

	release := make(chan struct{})
	f.engine.onRemove = func(string) { <-release }
	if err := f.service.Request(context.Background(), "feat", preview.ActionDelete); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return slices.Contains(f.engine.callsFor("bv-feat"), "remove") })
	f.engine.reset()
	if err := f.service.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(release)
	f.service.Wait()

	f.expectUnstarted(t, "feat")
}

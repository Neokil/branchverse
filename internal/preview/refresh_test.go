package preview_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

func TestRefreshDeploysOnlyTheBranch(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	waitFor(t, f.isRunning("feat", "c1"))
	waitFor(t, f.isRunning("edge", "e1"))
	waitFor(t, f.isRunning("latest", "r1"))
	f.engine.reset()

	f.source.push("c2")
	// The interval is an hour, so only the request can deploy the new commit.
	f.refresh(t, "feat", "feat")
	waitFor(t, f.isRunning("feat", "c2"))

	if calls := len(f.engine.callsFor("bv-edge")) + len(f.engine.callsFor("bv-latest")); calls != 0 {
		t.Errorf("other previews were touched: %v", f.engine.calls)
	}
	if slices.Contains(f.engine.callsFor("bv-feat"), "remove") {
		t.Error("a refresh must keep the data")
	}
}

func TestRefreshCreatesThePreviewOfANewPullRequest(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	waitFor(t, f.isRunning("feat", "c1"))

	f.source.mu.Lock()
	f.source.snapshot.PullRequests = append(f.source.snapshot.PullRequests,
		preview.PullRequest{Number: 2, Branch: "fresh", Commit: "f1"})
	f.source.mu.Unlock()
	f.refresh(t, "fresh", "fresh")
	waitFor(t, f.isRunning("fresh", "f1"))
}

func TestRefreshDoesNotWaitForOtherPreviews(t *testing.T) {
	f := newFixture(t)
	g := hold(t, f.engine, "bv-edge")
	f.run(t)
	waitFor(t, func() bool { return f.ups("bv-edge") == 1 })
	waitFor(t, f.isRunning("feat", "c1"))

	f.source.push("c2")
	f.refresh(t, "feat", "feat")
	// edge is still being deployed.
	waitFor(t, f.isRunning("feat", "c2"))
	g.open()
}

func TestOperationsOnOnePreviewDoNotOverlap(t *testing.T) {
	f := newFixture(t)
	g := hold(t, f.engine, "bv-feat")
	f.run(t)
	waitFor(t, func() bool { return f.ups("bv-feat") == 1 })

	f.source.push("c2")
	f.refresh(t, "feat", "feat")
	time.Sleep(100 * time.Millisecond)
	if got := f.ups("bv-feat"); got != 1 {
		t.Fatalf("%d starts while the first one is running", got)
	}
	g.open()
	waitFor(t, f.isRunning("feat", "c2"))
}

func TestRefreshSelectsPreviews(t *testing.T) {
	f := newFixture(t, func(c *preview.Config) { c.Persistent.Branches = []string{"main"} })
	f.source.snapshot.Branches = map[string]string{"main": "e1"}
	f.source.snapshot.PullRequests = append(f.source.snapshot.PullRequests,
		preview.PullRequest{Number: 2, Branch: "forked", Commit: "x", FromFork: true})

	// A push to the default branch also moves edge.
	f.refresh(t, "main", "edge", "main")
	f.refresh(t, "edge", "edge")
	f.refresh(t, "latest", "latest")
	f.refresh(t, "feat", "feat")
	for _, branch := range []string{"nope", "v1", "forked", ""} {
		if _, err := f.service.RequestRefresh(context.Background(), branch); !errors.Is(err, preview.ErrUnknownBranch) {
			t.Errorf("RequestRefresh(%q) = %v, want ErrUnknownBranch", branch, err)
		}
	}
	f.source.err = errors.New("rate limited")
	_, err := f.service.RequestRefresh(context.Background(), "feat")
	if !errors.Is(err, preview.ErrSourceUnavailable) {
		t.Errorf("RequestRefresh = %v, want ErrSourceUnavailable", err)
	}
}

package preview_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

// run starts the service until the test ends.
func (f fixture) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.service.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run did not stop")
		}
	})
}

func (f fixture) isRunning(name, commit string) func() bool {
	return func() bool {
		p, err := f.store.Get(context.Background(), name)
		return err == nil && p.Status == preview.StatusRunning && p.DeployedCommit == commit
	}
}

func (f fixture) refresh(t *testing.T, branch string, want ...string) {
	t.Helper()
	names, err := f.service.RequestRefresh(context.Background(), branch)
	if err != nil || !slices.Equal(names, want) {
		t.Fatalf("RequestRefresh(%s) = %v, %v; want %v", branch, names, err, want)
	}
}

func (f fixture) ups(project string) int {
	count := 0
	for _, call := range f.engine.callsFor(project) {
		if call == "up" {
			count++
		}
	}
	return count
}

// gate holds back the first start of the given projects until it is opened.
type gate struct {
	release chan struct{}
	once    sync.Once

	mu   sync.Mutex
	held map[string]bool
}

func hold(t *testing.T, engine *fakeEngine, projects ...string) *gate {
	t.Helper()
	g := &gate{release: make(chan struct{}), held: map[string]bool{}}
	for _, project := range projects {
		g.held[project] = true
	}
	engine.onUp = func(project string) {
		g.mu.Lock()
		held := g.held[project]
		delete(g.held, project)
		g.mu.Unlock()
		if held {
			<-g.release
		}
	}
	// A failing test must not leave the service blocked.
	t.Cleanup(g.open)
	return g
}

func (g *gate) open() { g.once.Do(func() { close(g.release) }) }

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

func TestRefreshDoesNotWaitForARound(t *testing.T) {
	f := newFixture(t)
	g := hold(t, f.engine, "bv-edge")
	f.run(t)
	waitFor(t, func() bool { return f.ups("bv-edge") == 1 })
	waitFor(t, f.isRunning("feat", "c1"))

	f.source.push("c2")
	f.refresh(t, "feat", "feat")
	// The round is still waiting for edge.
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

func TestOlderRoundDoesNotUndoARefresh(t *testing.T) {
	f := newFixture(t)
	f.source.snapshot.PullRequests = []preview.PullRequest{
		{Number: 1, Branch: "feat", Commit: "c1"},
		{Number: 2, Branch: "a", Commit: "a1"},
		{Number: 3, Branch: "b", Commit: "b1"},
	}
	// Four previews fill the round, so "b" waits for its turn.
	g := hold(t, f.engine, "bv-latest", "bv-edge", "bv-feat", "bv-a")
	f.run(t)
	for _, project := range []string{"bv-latest", "bv-edge", "bv-feat", "bv-a"} {
		waitFor(t, func() bool { return f.ups(project) == 1 })
	}

	f.source.mu.Lock()
	f.source.snapshot.PullRequests[2].Commit = "b2"
	f.source.mu.Unlock()
	f.refresh(t, "b", "b")
	waitFor(t, f.isRunning("b", "b2"))
	g.open()

	// Waits for the first round to end and runs a second one.
	f.sync(t)
	if p := f.get(t, "b"); p.Commit != "b2" || p.DeployedCommit != "b2" {
		t.Errorf("preview = %+v", p)
	}
	// One start by the refresh and one by the second round, none by the first.
	if got := f.ups("bv-b"); got != 2 {
		t.Errorf("%d starts of b, want 2", got)
	}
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

func TestWaitingRefreshesAreBounded(t *testing.T) {
	// Nothing processes the queue, because the service does not run.
	f := newFixture(t)
	f.source.snapshot.PullRequests = nil
	for i := range 65 {
		f.source.snapshot.PullRequests = append(f.source.snapshot.PullRequests,
			preview.PullRequest{Number: i + 1, Branch: fmt.Sprintf("b%d", i), Commit: "c"})
	}
	for i := range 64 {
		f.refresh(t, fmt.Sprintf("b%d", i), fmt.Sprintf("b%d", i))
	}
	if _, err := f.service.RequestRefresh(context.Background(), "b64"); !errors.Is(err, preview.ErrBusy) {
		t.Errorf("RequestRefresh = %v, want ErrBusy", err)
	}
	// A preview that is waiting already takes no further space.
	f.refresh(t, "b0", "b0")
}

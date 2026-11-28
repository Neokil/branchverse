package preview_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neokil/branchverse/internal/preview"
)

// request asks for an action and waits for it to be carried out.
func (f fixture) request(t *testing.T, name string, action preview.Action) {
	t.Helper()
	if err := f.service.Request(context.Background(), name, action); err != nil {
		t.Fatalf("Request(%s, %s): %v", name, action, err)
	}
	f.service.Wait()
}

// deployed returns a fixture whose previews are running, without recorded calls.
func deployed(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.sync(t)
	f.engine.reset()
	return f
}

func (f fixture) expectCalls(t *testing.T, project string, want ...string) {
	t.Helper()
	if got := f.engine.callsFor(project); !slices.Equal(got, want) {
		t.Errorf("calls for %s = %v, want %v", project, got, want)
	}
	f.engine.reset()
}

func (f fixture) expectGone(t *testing.T, name string) {
	t.Helper()
	if _, err := f.store.Get(context.Background(), name); !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("Get(%s) = %v, want ErrNotFound", name, err)
	}
}

func TestStoppedPreviewStaysStopped(t *testing.T) {
	f := deployed(t)

	f.request(t, "feat", preview.ActionStop)
	f.expectCalls(t, "bv-feat", "stop")
	if p := f.get(t, "feat"); p.Status != preview.StatusStopped || p.Requested != preview.ActionStop || p.Available() {
		t.Errorf("preview = %+v", p)
	}
	if _, err := f.service.Upstream(context.Background(), "feat"); !errors.Is(err, preview.ErrStopped) {
		t.Errorf("Upstream = %v, want ErrStopped", err)
	}

	// Neither a new commit nor a refresh starts it, but both are noted.
	f.source.push("c2")
	f.sync(t)
	f.expectCalls(t, "bv-feat", "stop")
	if _, err := f.service.RequestRefresh(context.Background(), "feat"); err != nil {
		t.Fatal(err)
	}
	f.service.Wait()
	f.expectCalls(t, "bv-feat", "stop")
	if p := f.get(t, "feat"); p.Status != preview.StatusStopped || p.Commit != "c2" || p.DeployedCommit != "c1" {
		t.Errorf("preview = %+v", p)
	}
}

func TestStartDeploysTheNewestVersion(t *testing.T) {
	f := deployed(t)
	f.request(t, "feat", preview.ActionStop)
	f.source.push("c2")
	f.sync(t)
	f.engine.reset()

	f.request(t, "feat", preview.ActionStart)

	f.expectCalls(t, "bv-feat", "write", "pull", "up")
	p := f.get(t, "feat")
	if p.Status != preview.StatusRunning || p.Requested != preview.ActionNone || p.DeployedCommit != "c2" {
		t.Errorf("preview = %+v", p)
	}
	if got := f.upstream(t, "feat"); got != "bv-feat:3000" {
		t.Errorf("upstream = %q", got)
	}
}

func TestFailedStopIsRetried(t *testing.T) {
	f := deployed(t)
	f.engine.stopErr["bv-feat"] = errors.New("daemon is busy")
	f.request(t, "feat", preview.ActionStop)
	if p := f.get(t, "feat"); p.Status != preview.StatusFailed || p.Requested != preview.ActionStop {
		t.Errorf("preview = %+v", p)
	}
	delete(f.engine.stopErr, "bv-feat")
	f.sync(t)
	if p := f.get(t, "feat"); p.Status != preview.StatusStopped {
		t.Errorf("preview = %+v", p)
	}
}

func TestRestartReplacesTheContainersOnce(t *testing.T) {
	f := deployed(t)

	f.request(t, "feat", preview.ActionRestart)
	f.expectCalls(t, "bv-feat", "write", "pull", "recreate")
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning || p.Requested != preview.ActionNone {
		t.Errorf("preview = %+v", p)
	}
	f.sync(t)
	f.expectCalls(t, "bv-feat", "write", "pull", "up")

	f.engine.upErr["bv-feat"] = errors.New("unhealthy")
	f.request(t, "feat", preview.ActionRestart)
	if p := f.get(t, "feat"); p.Status != preview.StatusFailed || p.Requested != preview.ActionNone {
		t.Errorf("preview after a failed restart = %+v", p)
	}
}

func TestRestartWaitsUntilThePreviewCanBeDeployed(t *testing.T) {
	f := deployed(t)
	f.source.files = map[string]string{"c2": "services: {}"}
	f.source.push("c2")
	f.sync(t)
	f.request(t, "feat", preview.ActionRestart)
	if p := f.get(t, "feat"); p.Requested != preview.ActionRestart {
		t.Errorf("preview = %+v", p)
	}
	f.engine.reset()

	f.source.push("c3")
	f.sync(t)
	f.expectCalls(t, "bv-feat", "write", "pull", "recreate")
}

func TestInterruptedRestartStaysRequested(t *testing.T) {
	f := deployed(t)
	f.engine.onUp = func(string) { f.shutdown() }
	f.request(t, "feat", preview.ActionRestart)
	if p := f.get(t, "feat"); p.Requested != preview.ActionRestart {
		t.Errorf("preview = %+v", p)
	}
}

func TestDeletedPreviewStartsFromScratchAtTheNextSync(t *testing.T) {
	f := deployed(t)
	// Deleting does not need the repository.
	f.source.err = errors.New("GitHub is down")

	f.request(t, "feat", preview.ActionDelete)
	f.expectGone(t, "feat")
	if got := f.engine.callsFor("bv-edge"); len(got) != 0 {
		t.Errorf("another preview was touched: %v", got)
	}
	f.expectCalls(t, "bv-feat", "remove")

	f.source.err = nil
	f.sync(t)
	f.expectCalls(t, "bv-feat", "write", "pull", "up")
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning || p.Requested != preview.ActionNone {
		t.Errorf("preview = %+v", p)
	}
}

func TestFailedDeletionIsRetried(t *testing.T) {
	f := deployed(t)
	f.engine.rmErr["bv-feat"] = errors.New("volume in use")
	f.request(t, "feat", preview.ActionDelete)
	if p := f.get(t, "feat"); p.Status != preview.StatusRemoving || p.Requested != preview.ActionDelete {
		t.Errorf("preview = %+v", p)
	}
	for _, action := range []preview.Action{preview.ActionStart, preview.ActionStop, preview.ActionDelete} {
		if err := f.service.Request(context.Background(), "feat", action); !errors.Is(err, preview.ErrRemoving) {
			t.Errorf("Request(%s) = %v, want ErrRemoving", action, err)
		}
	}
	f.engine.reset()

	delete(f.engine.rmErr, "bv-feat")
	f.sync(t)
	f.expectCalls(t, "bv-feat", "remove")
	f.expectGone(t, "feat")
}

func TestRequestDuringADeploymentIsCarriedOutAfterIt(t *testing.T) {
	f := newFixture(t)
	g := hold(t, f.engine, "bv-feat")
	f.run(t)
	waitFor(t, func() bool { return f.ups("bv-feat") == 1 })

	if err := f.service.Request(context.Background(), "feat", preview.ActionStop); err != nil {
		t.Fatal(err)
	}
	if got := f.engine.callsFor("bv-feat"); slices.Contains(got, "stop") {
		t.Fatalf("stopped during the deployment: %v", got)
	}
	g.open()
	waitFor(t, func() bool {
		p, err := f.store.Get(context.Background(), "feat")
		return err == nil && p.Status == preview.StatusStopped
	})
}

func TestStoppedPreviewIsRemovedWithItsPullRequest(t *testing.T) {
	f := deployed(t)
	f.request(t, "feat", preview.ActionStop)
	f.source.snapshot.PullRequests = nil
	f.sync(t)
	f.expectGone(t, "feat")
}

func TestRequestForAnUnknownPreview(t *testing.T) {
	f := deployed(t)
	err := f.service.Request(context.Background(), "missing", preview.ActionStop)
	if !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("Request = %v, want ErrNotFound", err)
	}
}

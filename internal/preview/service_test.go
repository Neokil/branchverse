package preview_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

func TestDeploysEveryTarget(t *testing.T) {
	f := newFixture(t)
	f.sync(t)

	for _, name := range []string{"latest", "edge", "feat"} {
		p := f.get(t, name)
		if p.Status != preview.StatusRunning || p.DeployedAt == nil || p.WebPort != 3000 {
			t.Errorf("%s = %+v", name, p)
		}
	}
	if got := f.upstream(t, "feat"); got != "bv-feat:3000" {
		t.Errorf("upstream = %q", got)
	}
	if model := f.engine.models["bv-feat"]; !strings.Contains(model, `"image": "acme/app:feat"`) {
		t.Errorf("model = %s", model)
	}
	want := []string{"write", "pull", "up"}
	if got := f.engine.callsFor("bv-feat"); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	list, err := f.service.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if names := []string{list[0].Name, list[1].Name, list[2].Name}; !slices.Equal(names, []string{"latest", "edge", "feat"}) {
		t.Errorf("order = %v", names)
	}
	if state := f.service.SyncState(); state.LastSuccess == nil || state.Error != "" {
		t.Errorf("state = %+v", state)
	}
}

func TestNewPreviewsAreListedBeforeTheyDeploy(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.engine.onUp = func(string) { <-release }
	defer close(release)

	if err := f.service.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"latest", "edge", "feat"} {
		if p := f.get(t, name); p.Status == preview.StatusRunning {
			t.Errorf("%s = %+v", name, p)
		}
	}
}

func TestPersistentBranches(t *testing.T) {
	f := newFixture(t, func(c *preview.Config) {
		c.Persistent = preview.Persistent{Branches: []string{"develop", "staging"}}
	})
	f.source.snapshot.Branches = map[string]string{"develop": "d1", "staging": "s1"}
	f.source.snapshot.PullRequests = []preview.PullRequest{
		{Number: 1, Branch: "feat", Commit: "c1"},
		{Number: 2, Branch: "zzz", Commit: "c2"},
	}
	f.sync(t)

	list, err := f.service.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	if want := []string{"develop", "staging", "zzz", "feat"}; !slices.Equal(names, want) {
		t.Errorf("previews = %v, want %v", names, want)
	}

	// A deleted branch keeps its running preview and data.
	f.engine.reset()
	delete(f.source.snapshot.Branches, "staging")
	f.sync(t)
	p := f.get(t, "staging")
	if p.Status != preview.StatusWaiting || f.upstream(t, "staging") == "" {
		t.Errorf("preview = %+v", p)
	}
	if calls := f.engine.callsFor("bv-staging"); len(calls) != 0 {
		t.Errorf("calls = %v", calls)
	}
}

func TestDeploymentTimeOnlyChangesWithTheDeployment(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	first := *f.get(t, "feat").DeployedAt

	time.Sleep(5 * time.Millisecond)
	f.sync(t)
	if got := *f.get(t, "feat").DeployedAt; !got.Equal(first) {
		t.Error("an unchanged preview got a new deployment time")
	}

	f.engine.imageID = "img2"
	f.sync(t)
	p := f.get(t, "feat")
	if !p.DeployedAt.After(first) || p.ImageID != "img2" {
		t.Errorf("a new image was not recorded: %+v", p)
	}
}

func TestImageRevision(t *testing.T) {
	f := newFixture(t)
	const built = "0123456789abcdef0123456789abcdef01234567"
	f.source.snapshot.PullRequests[0].Commit = built
	f.engine.revisions = map[string]string{
		"acme/app:feat": built,
		"acme/app:edge": "not a commit",
	}
	f.sync(t)
	if p := f.get(t, "feat"); p.ImageRevision != built || p.ImageOutdated() {
		t.Errorf("preview = %+v", p)
	}
	for _, name := range []string{"edge", "latest"} {
		if p := f.get(t, name); p.ImageRevision != "" || p.ImageOutdated() {
			t.Errorf("%s without a usable label = %+v", name, p)
		}
	}

	// A new commit whose image CI has not built yet.
	f.source.push("fedcba9876543210")
	f.sync(t)
	if p := f.get(t, "feat"); !p.ImageOutdated() {
		t.Errorf("preview = %+v", p)
	}

	// An unreadable label keeps what was known.
	f.engine.revisionErr = errors.New("daemon busy")
	f.sync(t)
	if p := f.get(t, "feat"); p.ImageRevision != built || p.Status != preview.StatusRunning {
		t.Errorf("preview = %+v", p)
	}
}

func TestImageOutdatedAcceptsShortCommits(t *testing.T) {
	for revision, want := range map[string]bool{"": false, "ABCDEF1": false, "abcdef123456": false, "abcdef2": true} {
		p := preview.Preview{Target: preview.Target{Commit: "abcdef123456"}, ImageRevision: revision}
		if p.ImageOutdated() != want {
			t.Errorf("ImageOutdated(%q) = %v, want %v", revision, !want, want)
		}
	}
}

func TestUnusedImagesAreCleanedUp(t *testing.T) {
	f := newFixture(t, func(c *preview.Config) { c.ImageCleanupAfter = 48 * time.Hour })
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	f.service.SetClock(func() time.Time { return now })

	f.engine.pruneErr = errors.New("daemon busy")
	f.service.CleanImages()
	now = now.Add(59 * time.Minute)
	f.service.CleanImages()
	if want := []time.Duration{48 * time.Hour}; !slices.Equal(f.engine.prunes, want) {
		t.Errorf("prunes = %v, want %v", f.engine.prunes, want)
	}
	now = now.Add(time.Minute)
	f.service.CleanImages()
	if len(f.engine.prunes) != 2 {
		t.Errorf("prunes after an hour = %v", f.engine.prunes)
	}
}

func TestImageCleanupCanBeDisabled(t *testing.T) {
	f := newFixture(t)
	f.service.CleanImages()
	if len(f.engine.prunes) != 0 {
		t.Errorf("prunes = %v", f.engine.prunes)
	}
}

func TestNewCommitKeepsData(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.engine.reset()

	f.source.snapshot.PullRequests[0].Commit = "c2"
	f.sync(t)

	if slices.Contains(f.engine.callsFor("bv-feat"), "remove") {
		t.Error("a new commit must not remove the stack")
	}
	if p := f.get(t, "feat"); p.DeployedCommit != "c2" || p.Status != preview.StatusRunning {
		t.Errorf("preview = %+v", p)
	}
}

func TestClosedPullRequestIsRemoved(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.source.snapshot.PullRequests = nil

	f.engine.rmErr["bv-feat"] = errors.New("daemon busy")
	f.sync(t)
	p := f.get(t, "feat")
	if p.Status != preview.StatusRemoving || !strings.Contains(p.Message, "daemon busy") {
		t.Errorf("preview = %+v", p)
	}
	if got := f.upstream(t, "feat"); got != "" {
		t.Errorf("a preview being removed must not be routed, got %q", got)
	}
	if err := f.service.RequestReset(context.Background(), "feat"); !errors.Is(err, preview.ErrRemoving) {
		t.Errorf("RequestReset = %v, want ErrRemoving", err)
	}

	delete(f.engine.rmErr, "bv-feat")
	f.sync(t)
	if _, err := f.store.Get(context.Background(), "feat"); !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("Get = %v, want ErrNotFound", err)
	}
}

func TestSourceFailureRemovesNothing(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.engine.reset()
	f.source.err = errors.New("rate limited")

	if err := f.service.Sync(context.Background()); err == nil {
		t.Fatal("Sync hid the error")
	}
	if len(f.engine.calls) != 0 {
		t.Errorf("engine was called: %v", f.engine.calls)
	}
	state := f.service.SyncState()
	if state.Error == "" || state.LastSuccess == nil {
		t.Errorf("state = %+v", state)
	}

	f.source.err = nil
	f.sync(t)
	if state := f.service.SyncState(); state.Error != "" {
		t.Errorf("error not cleared: %+v", state)
	}
}

func TestWaitsForImage(t *testing.T) {
	f := newFixture(t)
	f.engine.pullErr["bv-feat"] = fmt.Errorf("%w: manifest unknown", preview.ErrImageNotFound)
	f.sync(t)

	p := f.get(t, "feat")
	if p.Status != preview.StatusWaiting || !strings.Contains(p.Message, `"feat"`) {
		t.Errorf("preview = %+v", p)
	}
	if slices.Contains(f.engine.callsFor("bv-feat"), "up") {
		t.Error("must not start without an image")
	}
	if f.upstream(t, "feat") != "" {
		t.Error("must not be routed")
	}

	delete(f.engine.pullErr, "bv-feat")
	f.sync(t)
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning {
		t.Errorf("preview = %+v", p)
	}
}

func TestOtherPullFailure(t *testing.T) {
	f := newFixture(t)
	f.engine.pullErr["bv-feat"] = errors.New("unauthorized")
	f.sync(t)
	if p := f.get(t, "feat"); p.Status != preview.StatusFailed || !strings.Contains(p.Message, "unauthorized") {
		t.Errorf("preview = %+v", p)
	}

	// Once deployed, an unreachable registry does not take a preview down.
	delete(f.engine.pullErr, "bv-feat")
	f.sync(t)
	f.engine.pullErr["bv-feat"] = errors.New("registry unreachable")
	f.sync(t)
	p := f.get(t, "feat")
	if p.Status != preview.StatusRunning || !strings.Contains(p.Message, "registry unreachable") {
		t.Errorf("preview = %+v", p)
	}
}

func TestStartFailureIsolatedAndRetried(t *testing.T) {
	f := newFixture(t)
	f.engine.upErr["bv-feat"] = errors.New("unhealthy " + strings.Repeat("ä", 2000))
	f.sync(t)

	p := f.get(t, "feat")
	if p.Status != preview.StatusFailed || len(p.Message) > 1010 {
		t.Errorf("status = %s, message length %d", p.Status, len(p.Message))
	}
	if f.get(t, "edge").Status != preview.StatusRunning {
		t.Error("one failure affected another preview")
	}
	delete(f.engine.upErr, "bv-feat")
	f.sync(t)
	if p := f.get(t, "feat"); p.Status != preview.StatusRunning || p.Message != "" {
		t.Errorf("preview = %+v", p)
	}
}

func TestInvalidOrMissingComposeFile(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.engine.reset()
	f.source.files = map[string]string{
		"c2": "services: {web: {image: '${BRANCHVERSE_APP_IMAGE}', privileged: true, labels: {branchverse.port: 1}}}",
		"e2": "",
	}
	f.source.snapshot.PullRequests[0].Commit = "c2"
	f.source.snapshot.Edge.Commit = "e2"
	f.sync(t)

	invalid := f.get(t, "feat")
	if invalid.Status != preview.StatusFailed || !strings.Contains(invalid.Message, "privileged") {
		t.Errorf("preview = %+v", invalid)
	}
	missing := f.get(t, "edge")
	if missing.Status != preview.StatusWaiting || !strings.Contains(missing.Message, "does not contain") {
		t.Errorf("preview = %+v", missing)
	}
	if len(f.engine.callsFor("bv-feat"))+len(f.engine.callsFor("bv-edge")) != 0 {
		t.Errorf("engine was called: %v", f.engine.calls)
	}
	// The previously started containers keep serving.
	if f.upstream(t, "feat") == "" {
		t.Error("running containers should stay routed")
	}
}

func TestUnreadableComposeFileKeepsStatus(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.source.fileErr = errors.New("timeout")
	f.sync(t)
	p := f.get(t, "feat")
	if p.Status != preview.StatusRunning || !strings.Contains(p.Message, "timeout") {
		t.Errorf("preview = %+v", p)
	}
}

func TestReset(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.engine.reset()
	ctx := context.Background()

	if err := f.service.RequestReset(ctx, "missing"); !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("RequestReset(missing) = %v", err)
	}
	if err := f.service.RequestReset(ctx, "feat"); err != nil {
		t.Fatal(err)
	}
	f.sync(t)

	want := []string{"remove", "write", "pull", "up"}
	if got := f.engine.callsFor("bv-feat"); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if slices.Contains(f.engine.callsFor("bv-edge"), "remove") {
		t.Error("reset affected another preview")
	}
	if p := f.get(t, "feat"); p.ResetRequested || p.Status != preview.StatusRunning {
		t.Errorf("preview = %+v", p)
	}
}

func TestFailedResetStaysRequested(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.engine.rmErr["bv-feat"] = errors.New("volume in use")
	if err := f.service.RequestReset(context.Background(), "feat"); err != nil {
		t.Fatal(err)
	}
	f.sync(t)
	if p := f.get(t, "feat"); !p.ResetRequested || p.Status != preview.StatusFailed {
		t.Errorf("preview = %+v", p)
	}
}

func TestShutdownIsNotRecordedAsFailure(t *testing.T) {
	f := newFixture(t)
	f.engine.onUp = func(string) { f.shutdown() }
	for _, project := range []string{"bv-latest", "bv-edge", "bv-feat"} {
		f.engine.upErr[project] = context.Canceled
	}

	f.sync(t)

	if p := f.get(t, "feat"); p.Status == preview.StatusFailed {
		t.Errorf("preview = %+v", p)
	}
}

func TestRunStopsAndHandlesTriggers(t *testing.T) {
	f := newFixture(t)
	done := f.start()

	waitFor(t, func() bool { return slices.Contains(f.engine.callsFor("bv-feat"), "up") })
	if err := f.service.RequestReset(context.Background(), "feat"); err != nil {
		t.Fatal(err)
	}
	// The interval is an hour, so only the trigger can cause the reset.
	waitFor(t, func() bool { return slices.Contains(f.engine.callsFor("bv-feat"), "remove") })

	f.stop(t, done)
}

func TestRunReconnectsWithoutTheRepository(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	f.engine.reset()
	f.source.err = errors.New("GitHub is down")

	done := f.start()
	waitFor(t, func() bool { return slices.Contains(f.engine.callsFor("bv-feat-edge"), "attach") })
	f.stop(t, done)
}

func TestLogsAndURL(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	logs, err := f.service.Logs(context.Background(), "feat", 50)
	if err != nil || logs != "bv-feat 50" {
		t.Errorf("Logs = %q, %v", logs, err)
	}
	if _, err := f.service.Logs(context.Background(), "../etc", 50); !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("Logs for unknown preview = %v", err)
	}
	if got := f.service.URL("feat"); got != "https://feat.example.com" {
		t.Errorf("URL = %q", got)
	}
}

package preview_test

// The fakes and helpers shared by the tests of the service.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
	"github.com/Neokil/branchverse/internal/preview/storage"
)

const composeFile = `
services:
  web:
    image: ${BRANCHVERSE_APP_IMAGE}
    labels: {branchverse.port: 3000}
`

type fakeSource struct {
	// mu allows changes while the service runs.
	mu       sync.Mutex
	snapshot preview.Snapshot
	err      error
	files    map[string]string // by commit; commits not listed use composeFile
	fileErr  error
}

func (f *fakeSource) Snapshot(context.Context, preview.Persistent) (preview.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snapshot := f.snapshot
	snapshot.PullRequests = slices.Clone(snapshot.PullRequests)
	snapshot.Branches = maps.Clone(snapshot.Branches)
	return snapshot, f.err
}

// push moves the first pull request to a new commit.
func (f *fakeSource) push(commit string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot.PullRequests[0].Commit = commit
}

func (f *fakeSource) File(_ context.Context, commit, _ string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fileErr != nil {
		return nil, f.fileErr
	}
	content, ok := f.files[commit]
	if !ok {
		content = composeFile
	}
	if content == "" {
		return nil, preview.ErrFileNotFound
	}
	return []byte(content), nil
}

type fakeEngine struct {
	mu    sync.Mutex
	calls []string
	// models are the written Compose models by project.
	models  map[string]string
	pullErr map[string]error
	upErr   map[string]error
	rmErr   map[string]error
	stopErr map[string]error
	imageID string
	// revisions are the revision labels by image; revisionErr fails reading them.
	revisions   map[string]string
	revisionErr error
	// prunes are the ages given to PruneImages.
	prunes   []time.Duration
	pruneErr error
	onUp     func(project string)
	onRemove func(project string)
}

func (f *fakeEngine) record(call, project string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call+" "+project)
}

func (f *fakeEngine) callsFor(project string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []string
	for _, call := range f.calls {
		if verb, target, _ := strings.Cut(call, " "); target == project {
			result = append(result, verb)
		}
	}
	return result
}

func (f *fakeEngine) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *fakeEngine) Write(project string, model []byte) error {
	f.mu.Lock()
	if f.models == nil {
		f.models = map[string]string{}
	}
	f.models[project] = string(model)
	f.mu.Unlock()
	f.record("write", project)
	return nil
}

func (f *fakeEngine) Pull(_ context.Context, project string, _ []string) error {
	f.record("pull", project)
	return f.pullErr[project]
}

func (f *fakeEngine) Up(_ context.Context, project string, recreate bool) error {
	if recreate {
		f.record("recreate", project)
	} else {
		f.record("up", project)
	}
	if f.onUp != nil {
		f.onUp(project)
	}
	return f.upErr[project]
}

func (f *fakeEngine) Stop(_ context.Context, project string) error {
	f.record("stop", project)
	return f.stopErr[project]
}

func (f *fakeEngine) Attach(_ context.Context, network string) error {
	f.record("attach", network)
	return nil
}

func (f *fakeEngine) Remove(_ context.Context, project, _ string) error {
	f.record("remove", project)
	if f.onRemove != nil {
		f.onRemove(project)
	}
	return f.rmErr[project]
}

func (f *fakeEngine) ImageIDs(context.Context, string) (string, error) { return f.imageID, nil }

func (f *fakeEngine) ImageRevision(_ context.Context, image string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revisions[image], f.revisionErr
}

func (f *fakeEngine) PruneImages(_ context.Context, olderThan time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prunes = append(f.prunes, olderThan)
	f.calls = append(f.calls, "prune images")
	return f.pruneErr
}

func (f *fakeEngine) Logs(_ context.Context, project string, tail int) (string, error) {
	return fmt.Sprintf("%s %d", project, tail), nil
}

type fixture struct {
	service *preview.Service
	source  *fakeSource
	engine  *fakeEngine
	store   *storage.Store
	// shutdown ends the context of the service.
	shutdown context.CancelFunc
}

func newFixture(t *testing.T, change ...func(*preview.Config)) fixture {
	t.Helper()
	store, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	source := &fakeSource{snapshot: preview.Snapshot{
		Release:      &preview.Revision{Ref: "v1", Commit: "r1"},
		Edge:         preview.Revision{Ref: "main", Commit: "e1"},
		PullRequests: []preview.PullRequest{{Number: 1, Branch: "feat", Commit: "c1", Title: "Feature"}},
	}}
	engine := &fakeEngine{
		pullErr: map[string]error{}, upErr: map[string]error{}, rmErr: map[string]error{},
		stopErr: map[string]error{}, imageID: "img1",
	}
	config := preview.Config{
		Hosts: preview.Hosts{Domain: "example.com", Separator: "."}, PublicScheme: "https", ComposeFile: "deploy/compose.branchverse.yml",
		Persistent: preview.Persistent{Latest: true, Edge: true}, Image: "acme/app",
		Interval: time.Hour, DeployTimeout: time.Minute,
	}
	for _, apply := range change {
		apply(&config)
	}
	ctx, shutdown := context.WithCancel(context.Background())
	service := preview.NewService(ctx, config, source, engine, store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Nothing may use the database after it is closed.
	t.Cleanup(func() { shutdown(); service.Wait() })
	return fixture{service, source, engine, store, shutdown}
}

func (f fixture) sync(t *testing.T) {
	t.Helper()
	if err := f.service.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	f.service.Wait()
}

func (f fixture) get(t *testing.T, name string) preview.Preview {
	t.Helper()
	p, err := f.store.Get(context.Background(), name)
	if err != nil {
		t.Fatalf("Get(%s): %v", name, err)
	}
	return p
}

func (f fixture) upstream(t *testing.T, name string) string {
	t.Helper()
	address, err := f.service.Upstream(context.Background(), name)
	if err != nil {
		t.Fatalf("Upstream(%s): %v", name, err)
	}
	return address
}

// start runs the service in the background; done is closed when Run returns.
func (f fixture) start() (done <-chan struct{}) {
	returned := make(chan struct{})
	go func() { defer close(returned); f.service.Run() }()
	return returned
}

func (f fixture) stop(t *testing.T, done <-chan struct{}) {
	t.Helper()
	f.shutdown()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("Run did not stop")
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// run starts the service until the test ends.
func (f fixture) run(t *testing.T) {
	t.Helper()
	done := f.start()
	t.Cleanup(func() { f.stop(t, done) })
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

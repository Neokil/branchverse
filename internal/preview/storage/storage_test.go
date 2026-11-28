package storage_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
	"github.com/Neokil/branchverse/internal/preview/storage"
)

func open(t *testing.T, path string) *storage.Store {
	t.Helper()
	store, err := storage.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func sample() preview.Preview {
	deployedAt := time.UnixMilli(1_800_000_000_123).UTC()
	return preview.Preview{
		Target: preview.Target{
			Name: "feature-login", Kind: preview.KindPullRequest, Ref: "feature/login", Tag: "feature-login",
			Commit: "abc123", PullRequest: 7, Title: "Login ünïcode 'quoted'", Waiting: "", Conflict: "",
		},
		Status: preview.StatusRunning, Message: "ok", WebPort: 8080, ImageID: "sha256:1",
		ImageRevision:  "abc1234",
		DeployedCommit: "abc123", DeployedAt: &deployedAt,
	}
}

func TestSaveGetListDelete(t *testing.T) {
	ctx := context.Background()
	store := open(t, filepath.Join(t.TempDir(), "with space #1.db"))

	if _, err := store.Get(ctx, "missing"); !errors.Is(err, preview.ErrNotFound) {
		t.Fatalf("Get(missing) = %v, want ErrNotFound", err)
	}
	want := sample()
	if err := store.Save(ctx, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Get(ctx, want.Name)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Get = %+v, %v; want %+v", got, err, want)
	}

	want.Status, want.DeployedAt = preview.StatusPending, nil
	if err := store.Save(ctx, want); err != nil {
		t.Fatalf("update: %v", err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("List = %+v, %v", list, err)
	}

	if err := store.Delete(ctx, want.Name); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if list, _ := store.List(ctx); len(list) != 0 {
		t.Errorf("List after delete = %v", list)
	}
}

func TestSaveKeepsTheRequest(t *testing.T) {
	ctx := context.Background()
	store := open(t, filepath.Join(t.TempDir(), "test.db"))
	p := sample()
	if err := store.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	requested := func() preview.Action {
		got, err := store.Get(ctx, p.Name)
		if err != nil {
			t.Fatal(err)
		}
		return got.Requested
	}
	if err := store.SetRequested(ctx, p.Name, preview.ActionStop); err != nil {
		t.Fatal(err)
	}
	// A deployment that started before the request saves its stale copy.
	if err := store.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := requested(); got != preview.ActionStop {
		t.Errorf("after Save, requested = %q", got)
	}
	// Completing a restart leaves anything else alone.
	if err := store.CompleteRestart(ctx, p.Name); err != nil || requested() != preview.ActionStop {
		t.Errorf("CompleteRestart = %v, requested = %q", err, requested())
	}
	if err := store.SetRequested(ctx, p.Name, preview.ActionRestart); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteRestart(ctx, p.Name); err != nil || requested() != preview.ActionNone {
		t.Errorf("CompleteRestart = %v, requested = %q", err, requested())
	}
	if err := store.SetRequested(ctx, "missing", preview.ActionStop); !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("SetRequested(missing) = %v, want ErrNotFound", err)
	}
}

func TestDataSurvivesReopenAndRestoreFromACopy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")

	store := open(t, path)
	want := sample()
	if err := store.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	// A backup is a copy of the data directory made while the server is stopped.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	restoredPath := filepath.Join(dir, "restored.db")
	if err := os.WriteFile(restoredPath, content, 0o600); err != nil {
		t.Fatal(err)
	}

	// Opening runs the migrations again, which must leave existing data alone.
	for _, database := range []string{path, restoredPath} {
		got, err := open(t, database).Get(ctx, want.Name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %+v, %v; want %+v", database, got, err, want)
		}
	}
}

func TestAddKeepsAnExistingPreview(t *testing.T) {
	ctx := context.Background()
	store := open(t, filepath.Join(t.TempDir(), "test.db"))
	pending := preview.Preview{Target: sample().Target, Status: preview.StatusPending}
	if err := store.Add(ctx, pending); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got, err := store.Get(ctx, pending.Name); err != nil || !reflect.DeepEqual(got, pending) {
		t.Fatalf("added = %+v, %v; want %+v", got, err, pending)
	}
	running := sample()
	if err := store.Save(ctx, running); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(ctx, pending); err != nil {
		t.Fatalf("second Add: %v", err)
	}
	if got, _ := store.Get(ctx, running.Name); !reflect.DeepEqual(got, running) {
		t.Errorf("Add replaced the preview: %+v", got)
	}
}

func TestAPIKey(t *testing.T) {
	ctx := context.Background()
	store := open(t, filepath.Join(t.TempDir(), "test.db"))
	if _, err := store.APIKey(ctx); !errors.Is(err, preview.ErrNoAPIKey) {
		t.Fatalf("APIKey = %v, want ErrNoAPIKey", err)
	}
	for _, hash := range []string{"first", "second"} {
		want := preview.APIKey{Hash: hash, CreatedAt: time.UnixMilli(1_800_000_000_123).UTC()}
		if err := store.SaveAPIKey(ctx, want); err != nil {
			t.Fatalf("SaveAPIKey: %v", err)
		}
		if got, err := store.APIKey(ctx); err != nil || got != want {
			t.Errorf("APIKey = %+v, %v; want %+v", got, err, want)
		}
	}
	if err := store.DeleteAPIKey(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.APIKey(ctx); !errors.Is(err, preview.ErrNoAPIKey) {
		t.Errorf("APIKey after delete = %v", err)
	}
}

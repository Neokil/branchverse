package storage_test

import (
	"context"
	"errors"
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

func TestSaveKeepsResetRequest(t *testing.T) {
	ctx := context.Background()
	store := open(t, filepath.Join(t.TempDir(), "test.db"))
	p := sample()
	if err := store.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := store.SetResetRequested(ctx, p.Name, true); err != nil {
		t.Fatal(err)
	}
	// A deployment that started before the request saves its stale copy.
	if err := store.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(ctx, p.Name); !got.ResetRequested {
		t.Error("Save discarded the reset request")
	}
	if err := store.SetResetRequested(ctx, "missing", true); !errors.Is(err, preview.ErrNotFound) {
		t.Errorf("SetResetRequested(missing) = %v, want ErrNotFound", err)
	}
}

func TestDataSurvivesReopenAndRestoreFromBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	backup := filepath.Join(dir, "backup.db")

	store := open(t, path)
	want := sample()
	if err := store.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	// Backup works while the database is in use.
	if err := storage.Backup(ctx, path, backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if err := storage.Backup(ctx, path, backup); err == nil {
		t.Error("Backup overwrote an existing file")
	}
	if err := store.Delete(ctx, want.Name); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Restoring is opening the backup in place of the database. Opening runs
	// the migrations again, which must leave existing data alone.
	restored := open(t, backup)
	got, err := restored.Get(ctx, want.Name)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("restored = %+v, %v; want %+v", got, err, want)
	}
}

package storage

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/Neokil/branchverse/internal/preview"
)

// A database written by the first schema keeps its data when it is opened by a
// newer version.
func TestUpgradeFromTheFirstSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")

	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, old, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := old.ExecContext(ctx, `INSERT INTO previews VALUES
		('feat', 'pull_request', 'feat', 'feat', 'abc', 7, 'Title', '', '', 'running', '', 80, 'img', 'abc', 1800000000000, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	got, err := store.Get(ctx, "feat")
	if err != nil || got.WebPort != 80 || got.ImageID != "img" || got.PullRequest != 7 || got.Requested != preview.ActionDelete ||
		got.DeployedAt == nil || got.ImageRevision != "" {
		t.Errorf("preview after the upgrade = %+v, %v", got, err)
	}
}

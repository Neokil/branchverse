// Package storage persists previews in SQLite.
package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the pure Go "sqlite" driver

	"github.com/Neokil/branchverse/internal/preview"
	"github.com/Neokil/branchverse/internal/preview/storage/db"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store implements preview.Repository.
type Store struct {
	conn    *sql.DB
	queries *db.Queries
}

var _ preview.Repository = (*Store)(nil)

// Open opens or creates the database at path and applies pending migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := url.URL{
		Scheme:   "file",
		Opaque:   (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath(),
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)",
	}
	conn, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite allows one writer; one connection avoids busy errors.
	conn.SetMaxOpenConns(1)
	if err := migrate(ctx, conn); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return &Store{conn: conn, queries: db.New(conn)}, nil
}

func migrate(ctx context.Context, conn *sql.DB) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, conn, files)
	if err != nil {
		return fmt.Errorf("prepare migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.conn.Close() }

// Ping checks that the database can be used.
func (s *Store) Ping(ctx context.Context) error { return s.conn.PingContext(ctx) }

// List implements preview.Repository.
func (s *Store) List(ctx context.Context) ([]preview.Preview, error) {
	rows, err := s.queries.ListPreviews(ctx)
	if err != nil {
		return nil, fmt.Errorf("query previews: %w", err)
	}
	result := make([]preview.Preview, 0, len(rows))
	for _, row := range rows {
		result = append(result, fromRow(row))
	}
	return result, nil
}

// Get implements preview.Repository.
func (s *Store) Get(ctx context.Context, name string) (preview.Preview, error) {
	row, err := s.queries.GetPreview(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return preview.Preview{}, preview.ErrNotFound
	}
	if err != nil {
		return preview.Preview{}, fmt.Errorf("query preview: %w", err)
	}
	return fromRow(row), nil
}

// Save implements preview.Repository.
func (s *Store) Save(ctx context.Context, p preview.Preview) error {
	deployedAt := sql.NullInt64{}
	if p.DeployedAt != nil {
		deployedAt = sql.NullInt64{Int64: p.DeployedAt.UnixMilli(), Valid: true}
	}
	err := s.queries.UpsertPreview(ctx, db.UpsertPreviewParams{
		Name: p.Name, Kind: string(p.Kind), Ref: p.Ref, Tag: p.Tag, CommitSha: p.Commit,
		PullRequest: int64(p.PullRequest), Title: p.Title, Waiting: p.Waiting, Conflict: p.Conflict,
		Status: string(p.Status), Message: p.Message, WebPort: int64(p.WebPort), ImageID: p.ImageID,
		ImageRevision: p.ImageRevision, DeployedCommit: p.DeployedCommit, DeployedAtMs: deployedAt,
	})
	if err != nil {
		return fmt.Errorf("write preview: %w", err)
	}
	return nil
}

// Add implements preview.Repository.
func (s *Store) Add(ctx context.Context, p preview.Preview) error {
	err := s.queries.AddPreview(ctx, db.AddPreviewParams{
		Name: p.Name, Kind: string(p.Kind), Ref: p.Ref, Tag: p.Tag, CommitSha: p.Commit,
		PullRequest: int64(p.PullRequest), Title: p.Title, Waiting: p.Waiting, Conflict: p.Conflict,
		Status: string(p.Status), Requested: string(p.Requested),
	})
	if err != nil {
		return fmt.Errorf("add preview: %w", err)
	}
	return nil
}

// APIKey implements preview.Repository.
func (s *Store) APIKey(ctx context.Context) (preview.APIKey, error) {
	row, err := s.queries.GetAPIKey(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return preview.APIKey{}, preview.ErrNoAPIKey
	}
	if err != nil {
		return preview.APIKey{}, fmt.Errorf("query API key: %w", err)
	}
	return preview.APIKey{Hash: row.Hash, CreatedAt: time.UnixMilli(row.CreatedAtMs).UTC()}, nil
}

// SaveAPIKey implements preview.Repository.
func (s *Store) SaveAPIKey(ctx context.Context, key preview.APIKey) error {
	err := s.queries.SaveAPIKey(ctx, db.SaveAPIKeyParams{Hash: key.Hash, CreatedAtMs: key.CreatedAt.UnixMilli()})
	if err != nil {
		return fmt.Errorf("write API key: %w", err)
	}
	return nil
}

// DeleteAPIKey implements preview.Repository.
func (s *Store) DeleteAPIKey(ctx context.Context) error {
	if err := s.queries.DeleteAPIKey(ctx); err != nil {
		return fmt.Errorf("delete API key: %w", err)
	}
	return nil
}

// SetRequested implements preview.Repository.
func (s *Store) SetRequested(ctx context.Context, name string, action preview.Action) error {
	changed, err := s.queries.SetRequested(ctx, db.SetRequestedParams{Requested: string(action), Name: name})
	if err != nil {
		return fmt.Errorf("write request: %w", err)
	}
	if changed == 0 {
		return preview.ErrNotFound
	}
	return nil
}

// CompleteRestart implements preview.Repository.
func (s *Store) CompleteRestart(ctx context.Context, name string) error {
	if err := s.queries.CompleteRestart(ctx, name); err != nil {
		return fmt.Errorf("complete restart: %w", err)
	}
	return nil
}

// Delete implements preview.Repository.
func (s *Store) Delete(ctx context.Context, name string) error {
	if err := s.queries.DeletePreview(ctx, name); err != nil {
		return fmt.Errorf("delete preview: %w", err)
	}
	return nil
}

func fromRow(row db.Preview) preview.Preview {
	p := preview.Preview{
		Target: preview.Target{
			Name: row.Name, Kind: preview.Kind(row.Kind), Ref: row.Ref, Tag: row.Tag, Commit: row.CommitSha,
			PullRequest: int(row.PullRequest), Title: row.Title, Waiting: row.Waiting, Conflict: row.Conflict,
		},
		Status: preview.Status(row.Status), Message: row.Message, WebPort: int(row.WebPort),
		ImageID: row.ImageID, ImageRevision: row.ImageRevision, DeployedCommit: row.DeployedCommit,
		Requested: preview.Action(row.Requested),
	}
	if row.DeployedAtMs.Valid {
		deployedAt := time.UnixMilli(row.DeployedAtMs.Int64).UTC()
		p.DeployedAt = &deployedAt
	}
	return p
}

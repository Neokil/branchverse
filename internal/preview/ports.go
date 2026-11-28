package preview

import (
	"context"
	"time"
)

// Source reads the repository that is being previewed.
type Source interface {
	// Snapshot reads the pull requests and what the persistent previews point
	// to. It must fail rather than return partial data, because previews
	// missing from a snapshot are deleted together with their data.
	Snapshot(ctx context.Context, persistent Persistent) (Snapshot, error)
	// File returns ErrFileNotFound if the commit does not contain the path.
	File(ctx context.Context, commit, path string) ([]byte, error)
}

// Engine runs preview stacks. A project is one isolated stack.
type Engine interface {
	// Write stores the model that later operations on the project use.
	Write(project string, config []byte) error
	// Pull returns ErrImageNotFound if an image has not been published.
	Pull(ctx context.Context, project string, services []string) error
	Up(ctx context.Context, project string) error
	// Attach connects Branchverse to a network. It is idempotent.
	Attach(ctx context.Context, network string) error
	// Remove deletes containers, networks and volumes of the project.
	Remove(ctx context.Context, project, network string) error
	// ImageIDs returns a fingerprint of the images the project runs.
	ImageIDs(ctx context.Context, project string) (string, error)
	// ImageRevision returns the revision label of a local image, or "" if it
	// has none.
	ImageRevision(ctx context.Context, image string) (string, error)
	// PruneImages deletes the images that no container uses and that were built
	// longer ago than olderThan.
	PruneImages(ctx context.Context, olderThan time.Duration) error
	Logs(ctx context.Context, project string, tail int) (string, error)
}

// Repository persists previews.
type Repository interface {
	List(ctx context.Context) ([]Preview, error)
	// Get returns ErrNotFound for an unknown name.
	Get(ctx context.Context, name string) (Preview, error)
	// Add creates a preview unless one of this name exists.
	Add(ctx context.Context, p Preview) error
	// Save creates or updates a preview. It never changes ResetRequested of an
	// existing preview, so a request made during a deployment is not lost.
	Save(ctx context.Context, p Preview) error
	SetResetRequested(ctx context.Context, name string, requested bool) error
	Delete(ctx context.Context, name string) error

	// APIKey returns ErrNoAPIKey if there is none.
	APIKey(ctx context.Context) (APIKey, error)
	// SaveAPIKey replaces the key.
	SaveAPIKey(ctx context.Context, key APIKey) error
	DeleteAPIKey(ctx context.Context) error
}

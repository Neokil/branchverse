// Package preview holds the business rules of Branchverse: which previews
// should exist and how they are brought into that state.
package preview

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Kind says where a preview comes from.
type Kind string

// The kinds of preview.
const (
	KindLatest      Kind = "latest"
	KindEdge        Kind = "edge"
	KindBranch      Kind = "branch"
	KindPullRequest Kind = "pull_request"
)

// Status is the lifecycle state of a preview.
type Status string

// The states of a preview.
const (
	StatusPending   Status = "pending"
	StatusDeploying Status = "deploying"
	StatusRunning   Status = "running"
	StatusWaiting   Status = "waiting"
	StatusFailed    Status = "failed"
	StatusRemoving  Status = "removing"
)

var (
	// ErrNotFound is returned for an unknown preview.
	ErrNotFound = errors.New("preview not found")
	// ErrRemoving is returned when an action targets a preview that is going away.
	ErrRemoving = errors.New("preview is being removed")
	// ErrFileNotFound is returned by a Source when a commit lacks a file.
	ErrFileNotFound = errors.New("file not found")
	// ErrImageNotFound is returned by an Engine when an image is not published.
	ErrImageNotFound = errors.New("image not found")
	// ErrUnknownBranch is returned when no preview belongs to a branch.
	ErrUnknownBranch = errors.New("no preview belongs to this branch")
	// ErrSourceUnavailable is returned when the repository cannot be read.
	ErrSourceUnavailable = errors.New("the repository cannot be read")
	// ErrNoAPIKey is returned by a Repository when there is no API key.
	ErrNoAPIKey = errors.New("there is no API key")
	// ErrUnauthorized is returned for a wrong or missing API key.
	ErrUnauthorized = errors.New("the API key is not valid")
	// ErrTooManyAttempts is returned after repeated attempts with wrong keys.
	ErrTooManyAttempts = errors.New("too many attempts with a wrong API key")
)

// Target is the desired state of one preview.
type Target struct {
	// Name identifies the preview and is its subdomain.
	Name string
	Kind Kind
	// Ref is the branch or git tag the Compose file is read from.
	Ref string
	// Tag is the image tag.
	Tag    string
	Commit string
	// PullRequest and Title are set while the preview belongs to an open pull
	// request.
	PullRequest int
	Title       string
	// Waiting explains why there is nothing to deploy yet.
	Waiting string
	// Conflict explains why the preview must not be deployed.
	Conflict string
}

// Preview is a target together with what has been done about it.
type Preview struct {
	Target

	Status  Status
	Message string
	// WebPort is zero until the preview has been started successfully.
	WebPort int
	ImageID string
	// ImageRevision is the commit the application image says it was built from;
	// empty if it does not say.
	ImageRevision  string
	DeployedCommit string
	DeployedAt     *time.Time
	ResetRequested bool
}

// Available reports whether the preview serves requests, which can be true
// after a failed update.
func (p Preview) Available() bool {
	return p.WebPort != 0 && p.Status != StatusRemoving
}

// ImageOutdated reports whether the application image states that it was built
// from another commit than the one the preview points to. Labels may shorten
// the commit.
func (p Preview) ImageOutdated() bool {
	if p.ImageRevision == "" || p.Commit == "" {
		return false
	}
	built, wanted := strings.ToLower(p.ImageRevision), strings.ToLower(p.Commit)
	return !strings.HasPrefix(built, wanted) && !strings.HasPrefix(wanted, built)
}

// Revision is a git ref and the commit it points to.
type Revision struct {
	Ref    string
	Commit string
}

// PullRequest is an open pull request.
type PullRequest struct {
	Number   int
	Title    string
	Branch   string
	Commit   string
	FromFork bool
}

// Persistent lists the previews that exist independently of pull requests.
type Persistent struct {
	// Latest is the preview of the newest release.
	Latest bool
	// Edge is the preview of the default branch.
	Edge bool
	// Branches are further branches that always have a preview.
	Branches []string
}

// PersistentPreviews reads a list of names: "latest" and "edge" are special,
// every other name is a branch.
func PersistentPreviews(names []string) Persistent {
	var persistent Persistent
	for _, name := range names {
		switch name {
		case string(KindLatest):
			persistent.Latest = true
		case string(KindEdge):
			persistent.Edge = true
		default:
			persistent.Branches = append(persistent.Branches, name)
		}
	}
	return persistent
}

// Snapshot is the state of the repository at one point in time.
type Snapshot struct {
	PullRequests []PullRequest
	// Release is nil when no release has been published or latest is not wanted.
	Release *Revision
	// Edge is empty if edge is not wanted.
	Edge Revision
	// Branches maps the persistent branches that exist to their commit.
	Branches map[string]string
}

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

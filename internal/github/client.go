// Package github reads the previewed repository through the GitHub REST API.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

const (
	acceptJSON = "application/vnd.github+json"
	acceptRaw  = "application/vnd.github.raw+json"
	acceptSHA  = "application/vnd.github.sha"

	maxResponseSize = 10 << 20
	maxFileSize     = 1 << 20
	maxPages        = 20
	maxCachedFiles  = 200
)

// Options configure a Client.
type Options struct {
	APIURL string
	// Repository has the form owner/name.
	Repository string
	// Token may be empty for public repositories.
	Token string
	// EdgeBranch defaults to the default branch of the repository.
	EdgeBranch string
	HTTPClient *http.Client
}

// Client implements preview.Source.
type Client struct {
	options Options
	baseURL string

	mu sync.Mutex
	// files caches file contents, which never change for a given commit.
	files map[string]cachedFile
}

type cachedFile struct {
	content []byte
	found   bool
}

var _ preview.Source = (*Client)(nil)

// New creates a client.
func New(options Options) *Client {
	if options.HTTPClient == nil {
		options.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		options: options,
		baseURL: strings.TrimRight(options.APIURL, "/"),
		files:   map[string]cachedFile{},
	}
}

var errNotFound = errors.New("GitHub resource not found")

type pullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Head   struct {
		Ref  string      `json:"ref"`
		SHA  string      `json:"sha"`
		Repo *repository `json:"repo"`
	} `json:"head"`
	Base struct {
		Repo *repository `json:"repo"`
	} `json:"base"`
}

type repository struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

// Snapshot implements preview.Source.
func (c *Client) Snapshot(ctx context.Context, persistent preview.Persistent) (preview.Snapshot, error) {
	snapshot := preview.Snapshot{Branches: map[string]string{}}

	pullRequests, err := c.pullRequests(ctx)
	if err != nil {
		return snapshot, fmt.Errorf("list pull requests: %w", err)
	}
	snapshot.PullRequests = pullRequests

	if persistent.Latest {
		if snapshot.Release, err = c.latestRelease(ctx); err != nil {
			return snapshot, err
		}
	}
	if persistent.Edge {
		if snapshot.Edge, err = c.edge(ctx); err != nil {
			return snapshot, err
		}
	}
	for _, branch := range persistent.Branches {
		commit, err := c.commit(ctx, "heads/"+branch)
		switch {
		case errors.Is(err, errNotFound):
		case err != nil:
			return snapshot, fmt.Errorf("resolve branch %s: %w", branch, err)
		default:
			snapshot.Branches[branch] = commit
		}
	}
	return snapshot, nil
}

// latestRelease returns nil if no release has been published.
func (c *Client) latestRelease(ctx context.Context) (*preview.Revision, error) {
	var release struct {
		TagName string `json:"tag_name"`
	}
	switch err := c.getJSON(ctx, c.repoURL("/releases/latest"), &release); {
	case errors.Is(err, errNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read latest release: %w", err)
	}
	commit, err := c.commit(ctx, "tags/"+release.TagName)
	if err != nil {
		return nil, fmt.Errorf("resolve release %s: %w", release.TagName, err)
	}
	return &preview.Revision{Ref: release.TagName, Commit: commit}, nil
}

func (c *Client) edge(ctx context.Context) (preview.Revision, error) {
	branch := c.options.EdgeBranch
	if branch == "" {
		var repo repository
		if err := c.getJSON(ctx, c.repoURL(""), &repo); err != nil {
			return preview.Revision{}, fmt.Errorf("read repository: %w", err)
		}
		branch = repo.DefaultBranch
	}
	commit, err := c.commit(ctx, "heads/"+branch)
	if err != nil {
		return preview.Revision{}, fmt.Errorf("resolve branch %s: %w", branch, err)
	}
	return preview.Revision{Ref: branch, Commit: commit}, nil
}

func (c *Client) pullRequests(ctx context.Context) ([]preview.PullRequest, error) {
	next := c.repoURL("/pulls?state=open&per_page=100")
	var result []preview.PullRequest
	for page := 0; next != ""; page++ {
		if page == maxPages {
			return nil, fmt.Errorf("more than %d pages of pull requests", maxPages)
		}
		body, header, err := c.get(ctx, next, acceptJSON, maxResponseSize)
		if err != nil {
			return nil, err
		}
		var items []pullRequest
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
		for _, item := range items {
			fromFork := item.Head.Repo == nil || item.Base.Repo == nil ||
				!strings.EqualFold(item.Head.Repo.FullName, item.Base.Repo.FullName)
			result = append(result, preview.PullRequest{
				Number: item.Number, Title: item.Title, Branch: item.Head.Ref,
				Commit: item.Head.SHA, FromFork: fromFork,
			})
		}
		if next, err = c.nextPage(header.Get("Link")); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// nextPage extracts the next page from a Link header. It refuses to follow a
// link to another host, which would receive the token.
func (c *Client) nextPage(link string) (string, error) {
	for part := range strings.SplitSeq(link, ",") {
		target, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.Contains(params, `rel="next"`) {
			continue
		}
		target = strings.Trim(target, "<>")
		if !strings.HasPrefix(target, c.baseURL+"/") {
			return "", fmt.Errorf("unexpected pagination link %q", target)
		}
		return target, nil
	}
	return "", nil
}

func (c *Client) commit(ctx context.Context, ref string) (string, error) {
	body, _, err := c.get(ctx, c.repoURL("/commits/"+url.PathEscape(ref)), acceptSHA, 1024)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

// File implements preview.Source.
func (c *Client) File(ctx context.Context, commit, path string) ([]byte, error) {
	key := commit + ":" + path
	c.mu.Lock()
	cached, ok := c.files[key]
	c.mu.Unlock()
	if !ok {
		segments := strings.Split(path, "/")
		for i := range segments {
			segments[i] = url.PathEscape(segments[i])
		}
		target := c.repoURL("/contents/" + strings.Join(segments, "/") + "?ref=" + url.QueryEscape(commit))
		content, _, err := c.get(ctx, target, acceptRaw, maxFileSize)
		if err != nil && !errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		cached = cachedFile{content: content, found: err == nil}
		c.mu.Lock()
		if len(c.files) >= maxCachedFiles {
			clear(c.files)
		}
		c.files[key] = cached
		c.mu.Unlock()
	}
	if !cached.found {
		return nil, preview.ErrFileNotFound
	}
	return cached.content, nil
}

func (c *Client) repoURL(suffix string) string {
	return c.baseURL + "/repos/" + c.options.Repository + suffix
}

func (c *Client) getJSON(ctx context.Context, target string, into any) error {
	body, _, err := c.get(ctx, target, acceptJSON, maxResponseSize)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func (c *Client) get(ctx context.Context, target, accept string, limit int64) (body []byte, header http.Header, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build request: %w", err)
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", "branchverse")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.options.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.options.Token)
	}
	response, err := c.options.HTTPClient.Do(request)
	if err != nil {
		return nil, nil, fmt.Errorf("call GitHub: %w", err)
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()

	// A commit that does not exist is reported as unprocessable.
	if response.StatusCode == http.StatusNotFound ||
		accept == acceptSHA && response.StatusCode == http.StatusUnprocessableEntity {
		return nil, nil, errNotFound
	}
	if response.StatusCode != http.StatusOK {
		return nil, nil, statusError(response)
	}
	body, err = io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, nil, fmt.Errorf("response is larger than %d bytes", limit)
	}
	return body, response.Header, nil
}

func statusError(response *http.Response) error {
	if response.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return fmt.Errorf("GitHub rate limit exceeded until %s", time.Unix(reset, 0).UTC().Format(time.RFC3339))
		}
	}
	var payload struct {
		Message string `json:"message"`
	}
	// The message is only extra detail; a missing one is fine.
	_ = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&payload)
	return fmt.Errorf("GitHub returned %s: %s", response.Status, payload.Message)
}

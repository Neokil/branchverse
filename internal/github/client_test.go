package github_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Neokil/branchverse/internal/github"
	"github.com/Neokil/branchverse/internal/preview"
)

func serve(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, base string)) *github.Client {
	t.Helper()
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("missing token on %s", r.URL)
		}
		handler(w, r, base)
	}))
	t.Cleanup(server.Close)
	base = server.URL
	return github.New(github.Options{APIURL: server.URL + "/", Repository: "acme/app", Token: "secret"})
}

var latestAndEdge = preview.Persistent{Latest: true, Edge: true}

func pull(number int, branch, headRepo string) string {
	return fmt.Sprintf(`{"number":%d,"title":"PR %d","head":{"ref":%q,"sha":"sha%d","repo":%s},"base":{"repo":{"full_name":"acme/app"}}}`,
		number, number, branch, number, headRepo)
}

func TestSnapshot(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, r *http.Request, base string) {
		switch r.URL.EscapedPath() {
		case "/repos/acme/app/pulls":
			if r.URL.Query().Get("page") == "2" {
				fmt.Fprintf(w, "[%s,%s]", pull(2, "forked", `{"full_name":"other/app"}`), pull(3, "deleted", "null"))
				return
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/app/pulls?page=2>; rel="next", <x>; rel="last"`, base))
			fmt.Fprintf(w, "[%s]", pull(1, "feature/a", `{"full_name":"Acme/App"}`))
		case "/repos/acme/app/releases/latest":
			fmt.Fprint(w, `{"tag_name":"v1.0.0"}`)
		case "/repos/acme/app/commits/tags%2Fv1.0.0":
			fmt.Fprint(w, "releasesha\n")
		case "/repos/acme/app":
			fmt.Fprint(w, `{"default_branch":"trunk"}`)
		case "/repos/acme/app/commits/heads%2Ftrunk":
			fmt.Fprint(w, "edgesha")
		default:
			t.Errorf("unexpected request %s", r.URL.EscapedPath())
			w.WriteHeader(http.StatusTeapot)
		}
	})

	snapshot, err := client.Snapshot(context.Background(), latestAndEdge)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snapshot.PullRequests) != 3 {
		t.Fatalf("pull requests = %+v", snapshot.PullRequests)
	}
	want := preview.PullRequest{Number: 1, Title: "PR 1", Branch: "feature/a", Commit: "sha1"}
	if snapshot.PullRequests[0] != want {
		t.Errorf("first = %+v", snapshot.PullRequests[0])
	}
	if !snapshot.PullRequests[1].FromFork || !snapshot.PullRequests[2].FromFork {
		t.Error("forks and deleted forks must be marked")
	}
	if *snapshot.Release != (preview.Revision{Ref: "v1.0.0", Commit: "releasesha"}) {
		t.Errorf("release = %+v", snapshot.Release)
	}
	if snapshot.Edge != (preview.Revision{Ref: "trunk", Commit: "edgesha"}) {
		t.Errorf("edge = %+v", snapshot.Edge)
	}
}

func TestSnapshotWithoutRelease(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/repos/acme/app/pulls":
			fmt.Fprint(w, "[]")
		case "/repos/acme/app/releases/latest":
			w.WriteHeader(http.StatusNotFound)
		case "/repos/acme/app":
			fmt.Fprint(w, `{"default_branch":"main"}`)
		default:
			fmt.Fprint(w, "sha")
		}
	})
	snapshot, err := client.Snapshot(context.Background(), latestAndEdge)
	if err != nil || snapshot.Release != nil {
		t.Errorf("Snapshot = %+v, %v", snapshot, err)
	}
}

func TestSnapshotOfPersistentBranches(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.EscapedPath() {
		case "/repos/acme/app/pulls":
			fmt.Fprint(w, "[]")
		case "/repos/acme/app/commits/heads%2Frelease%2F1":
			fmt.Fprint(w, "releasesha")
		case "/repos/acme/app/commits/heads%2Fgone":
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"No commit found for SHA: heads/gone"}`)
		default:
			// Neither the release nor the default branch is wanted.
			t.Errorf("unexpected request %s", r.URL.EscapedPath())
			w.WriteHeader(http.StatusTeapot)
		}
	})
	snapshot, err := client.Snapshot(context.Background(), preview.Persistent{Branches: []string{"release/1", "gone"}})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	want := map[string]string{"release/1": "releasesha"}
	if !maps.Equal(snapshot.Branches, want) || snapshot.Release != nil || snapshot.Edge != (preview.Revision{}) {
		t.Errorf("snapshot = %+v", snapshot)
	}
}

func TestUnreadableBranchFailsTheSnapshot(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		if r.URL.Path == "/repos/acme/app/pulls" {
			fmt.Fprint(w, "[]")
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	})
	_, err := client.Snapshot(context.Background(), preview.Persistent{Branches: []string{"develop"}})
	if err == nil || !strings.Contains(err.Error(), "develop") {
		t.Errorf("Snapshot = %v", err)
	}
}

// Partial data would delete previews, so every failure must surface.
func TestSnapshotFailures(t *testing.T) {
	cases := map[string]struct {
		handler func(w http.ResponseWriter, r *http.Request, base string)
		want    string
	}{
		"rate limit": {func(w http.ResponseWriter, _ *http.Request, _ string) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1800000000")
			w.WriteHeader(http.StatusForbidden)
		}, "rate limit exceeded until 2027"},
		"bad token": {func(w http.ResponseWriter, _ *http.Request, _ string) {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"message":"Bad credentials"}`)
		}, "Bad credentials"},
		"missing repository": {func(w http.ResponseWriter, _ *http.Request, _ string) {
			w.WriteHeader(http.StatusNotFound)
		}, "list pull requests"},
		"second page fails": {func(w http.ResponseWriter, r *http.Request, base string) {
			if r.URL.Query().Get("page") == "2" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/app/pulls?page=2>; rel="next"`, base))
			fmt.Fprint(w, "[]")
		}, "502"},
		"foreign pagination link": {func(w http.ResponseWriter, _ *http.Request, _ string) {
			w.Header().Set("Link", `<https://evil.example/pulls?page=2>; rel="next"`)
			fmt.Fprint(w, "[]")
		}, "unexpected pagination link"},
		"endless pagination": {func(w http.ResponseWriter, _ *http.Request, base string) {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/app/pulls?page=9>; rel="next"`, base))
			fmt.Fprint(w, "[]")
		}, "more than 20 pages"},
		"invalid json": {func(w http.ResponseWriter, _ *http.Request, _ string) {
			fmt.Fprint(w, "<html>")
		}, "decode response"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := serve(t, tc.handler).Snapshot(context.Background(), latestAndEdge)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFile(t *testing.T) {
	var requests atomic.Int32
	client := serve(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		requests.Add(1)
		if r.Header.Get("Accept") != "application/vnd.github.raw+json" || r.URL.Query().Get("ref") == "" {
			t.Errorf("unexpected request %s", r.URL)
		}
		switch r.URL.Query().Get("ref") {
		case "good":
			if r.URL.EscapedPath() != "/repos/acme/app/contents/deploy/my%20file.yml" {
				t.Errorf("path = %s", r.URL.EscapedPath())
			}
			fmt.Fprint(w, "content")
		case "none":
			w.WriteHeader(http.StatusNotFound)
		case "huge":
			fmt.Fprint(w, strings.Repeat("x", 2<<20))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	ctx := context.Background()

	for range 2 {
		content, err := client.File(ctx, "good", "deploy/my file.yml")
		if err != nil || string(content) != "content" {
			t.Fatalf("File = %q, %v", content, err)
		}
		if _, err := client.File(ctx, "none", "a.yml"); !errors.Is(err, preview.ErrFileNotFound) {
			t.Fatalf("missing file error = %v", err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("%d requests, results were not cached", got)
	}
	if _, err := client.File(ctx, "huge", "a.yml"); err == nil {
		t.Error("accepted an oversized file")
	}
	for range 2 {
		if _, err := client.File(ctx, "broken", "a.yml"); err == nil || errors.Is(err, preview.ErrFileNotFound) {
			t.Errorf("server error = %v", err)
		}
	}
	if got := requests.Load(); got != 5 {
		t.Errorf("%d requests, errors must not be cached", got)
	}
}

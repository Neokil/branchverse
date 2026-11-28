package preview_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Neokil/branchverse/internal/preview"
)

func TestImageTag(t *testing.T) {
	cases := map[string]string{
		"main":            "main",
		"feature/login":   "feature-login",
		"Fix_1.2":         "Fix_1.2",
		"-.weird":         "weird",
		"umlaut-ä":        "umlaut--",
		"a+b@c":           "a-b-c",
		"dependabot/go/x": "dependabot-go-x",
	}
	for branch, want := range cases {
		if got := preview.ImageTag(branch); got != want {
			t.Errorf("ImageTag(%q) = %q, want %q", branch, got, want)
		}
	}
	if got := preview.ImageTag(strings.Repeat("a", 300)); len(got) != 128 {
		t.Errorf("long tag has length %d", len(got))
	}
}

func TestName(t *testing.T) {
	label := regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

	for branch, want := range map[string]string{"main": "main", "feature/login": "feature-login", "fix-42": "fix-42"} {
		if got := preview.Name(branch); got != want {
			t.Errorf("Name(%q) = %q, want %q", branch, got, want)
		}
	}
	// These cannot be used as they are and get a hash.
	for _, branch := range []string{
		"Feature/Login", "release_1.0", "latest", "edge", "ä", "trailing-",
		strings.Repeat("long-branch-", 12),
	} {
		got := preview.Name(branch)
		if !label.MatchString(got) || !regexp.MustCompile(`-[0-9a-f]{6}$`).MatchString(got) {
			t.Errorf("Name(%q) = %q, want a valid label with a hash suffix", branch, got)
		}
		if got != preview.Name(branch) {
			t.Errorf("Name(%q) is not stable", branch)
		}
	}
	if preview.Name("Feature") == preview.Name("FEATURE") {
		t.Error("different branches got the same name")
	}
}

func TestPlan(t *testing.T) {
	targets := preview.Plan(preview.Snapshot{
		Release: &preview.Revision{Ref: "v1.2.0", Commit: "r1"},
		Edge:    preview.Revision{Ref: "main", Commit: "e1"},
		PullRequests: []preview.PullRequest{
			{Number: 5, Branch: "feature-login", Commit: "c5"},
			{Number: 3, Branch: "feature/login", Commit: "c3", Title: "Login"},
			{Number: 4, Branch: "feature/login", Commit: "c3", Title: "Login, other base"},
			{Number: 6, Branch: "from-fork", Commit: "c6", FromFork: true},
			{Number: 7, Branch: "edge", Commit: "c7"},
		},
	})

	if len(targets) != 5 {
		t.Fatalf("got %d targets: %+v", len(targets), targets)
	}
	latest, edge := targets[0], targets[1]
	if latest.Name != "latest" || latest.Tag != "latest" || latest.Ref != "v1.2.0" || latest.Commit != "r1" {
		t.Errorf("latest = %+v", latest)
	}
	if edge.Name != "edge" || edge.Tag != "edge" || edge.Ref != "main" || edge.Commit != "e1" {
		t.Errorf("edge = %+v", edge)
	}
	first := targets[2]
	if first.Name != "feature-login" || first.PullRequest != 3 || first.Title != "Login" || first.Conflict != "" {
		t.Errorf("first pull request = %+v", first)
	}
	clash := targets[3]
	if clash.PullRequest != 5 || clash.Conflict == "" || clash.Name == first.Name {
		t.Errorf("branches sharing an image tag must conflict: %+v", clash)
	}
	reserved := targets[4]
	if reserved.Conflict == "" || reserved.Name == "edge" {
		t.Errorf("branch named edge = %+v", reserved)
	}
}

func TestPlanWithoutRelease(t *testing.T) {
	targets := preview.Plan(preview.Snapshot{Edge: preview.Revision{Ref: "main", Commit: "e1"}})
	if len(targets) != 2 || targets[0].Name != "latest" || targets[0].Waiting == "" {
		t.Errorf("targets = %+v", targets)
	}
}

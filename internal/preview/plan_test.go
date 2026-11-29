package preview_test

import (
	"reflect"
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
		if got := preview.Name(branch, 63); got != want {
			t.Errorf("Name(%q) = %q, want %q", branch, got, want)
		}
	}
	// These cannot be used as they are and get a hash.
	for _, branch := range []string{
		"Feature/Login", "release_1.0", "latest", "edge", "ä", "trailing-",
		strings.Repeat("long-branch-", 12),
	} {
		got := preview.Name(branch, 63)
		if !label.MatchString(got) || !regexp.MustCompile(`-[0-9a-f]{6}$`).MatchString(got) {
			t.Errorf("Name(%q) = %q, want a valid label with a hash suffix", branch, got)
		}
		if got != preview.Name(branch, 63) {
			t.Errorf("Name(%q) is not stable", branch)
		}
	}
	if preview.Name("Feature", 63) == preview.Name("FEATURE", 63) {
		t.Error("different branches got the same name")
	}
}

var (
	latestAndEdge = preview.Persistent{Latest: true, Edge: true}
	nested        = preview.Hosts{Domain: "example.com", Separator: "."}
)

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
	}, latestAndEdge, nested)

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
	targets := preview.Plan(preview.Snapshot{Edge: preview.Revision{Ref: "main", Commit: "e1"}}, latestAndEdge, nested)
	if len(targets) != 2 || targets[0].Name != "latest" || targets[0].Waiting == "" {
		t.Errorf("targets = %+v", targets)
	}
}

func TestPersistentPreviews(t *testing.T) {
	got := preview.PersistentPreviews([]string{"develop", "edge", "release/1"})
	want := preview.Persistent{Edge: true, Branches: []string{"develop", "release/1"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PersistentPreviews = %+v, want %+v", got, want)
	}
	if got := preview.PersistentPreviews(nil); !reflect.DeepEqual(got, preview.Persistent{}) {
		t.Errorf("PersistentPreviews(nil) = %+v", got)
	}
}

func TestPlanPersistentBranches(t *testing.T) {
	targets := preview.Plan(preview.Snapshot{
		Branches: map[string]string{"develop": "d1", "release/1": "r1", "edge": "x1"},
		PullRequests: []preview.PullRequest{
			{Number: 2, Branch: "develop", Commit: "d1", Title: "Second"},
			{Number: 1, Branch: "develop", Commit: "d1", Title: "First"},
			{Number: 3, Branch: "release-1", Commit: "c3"},
			{Number: 4, Branch: "gone", Commit: "c4", FromFork: true},
		},
	}, preview.Persistent{Branches: []string{"develop", "release/1", "gone"}}, nested)

	if len(targets) != 4 {
		t.Fatalf("got %d targets: %+v", len(targets), targets)
	}
	develop := targets[0]
	want := preview.Target{
		Name: "develop", Kind: preview.KindBranch, Ref: "develop", Tag: "develop", Commit: "d1",
		PullRequest: 1, Title: "First",
	}
	if develop != want {
		t.Errorf("develop = %+v, want %+v", develop, want)
	}
	if release := targets[1]; release.Name != "release-1" || release.Tag != "release-1" || release.Conflict != "" {
		t.Errorf("release = %+v", release)
	}
	if gone := targets[2]; gone.Kind != preview.KindBranch || gone.PullRequest != 0 ||
		!strings.Contains(gone.Waiting, "does not exist") {
		t.Errorf("missing branch = %+v", gone)
	}
	// A persistent branch keeps its image tag.
	if clash := targets[3]; clash.PullRequest != 3 || clash.Conflict == "" || clash.Name == "release-1" {
		t.Errorf("pull request using the tag of a persistent branch = %+v", clash)
	}
}

// The first label of a preview host must fit into a DNS label, which leaves less
// room for the name if it also holds a part of the domain.
func TestPlanLimitsNamesToTheHostLabel(t *testing.T) {
	long := strings.Repeat("a", 63)
	snapshot := preview.Snapshot{PullRequests: []preview.PullRequest{
		{Number: 1, Branch: long, Commit: "c1"},
		// These share an image tag, so the second one is hashed once more.
		{Number: 2, Branch: long[:60] + "/b", Commit: "c2"},
		{Number: 3, Branch: long[:60] + "@b", Commit: "c3"},
	}}
	if got := preview.Plan(snapshot, preview.Persistent{}, nested)[0].Name; got != long {
		t.Errorf("name below a subdomain = %q", got)
	}
	for _, domain := range []string{"preview.example.com", strings.Repeat("d", 49) + ".example.com"} {
		hosts := preview.Hosts{Domain: domain, Separator: "-"}
		names := map[string]bool{}
		for _, target := range preview.Plan(snapshot, preview.Persistent{}, hosts) {
			label, _, _ := strings.Cut(hosts.Host(target.Name), ".")
			if len(label) > 63 {
				t.Errorf("%s: label %q has %d characters", domain, label, len(label))
			}
			names[target.Name] = true
		}
		if len(names) != 3 {
			t.Errorf("%s: names = %v", domain, names)
		}
	}
}

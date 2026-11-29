package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/config"
)

func system(inDocker bool) config.System {
	return config.System{
		Hostname: func() (string, error) { return "abc123", nil },
		InDocker: func() bool { return inDocker },
	}
}

// write creates a configuration file with the required keys and the given
// lines, which may repeat one of them to replace it.
func write(t *testing.T, lines ...string) string {
	t.Helper()
	keys := map[string]bool{}
	for _, line := range lines {
		key, _, _ := strings.Cut(line, ":")
		keys[key] = true
	}
	for _, required := range []string{"repository: acme/app", "image: acme/app", "domain: Preview.Example.com"} {
		if key, _, _ := strings.Cut(required, ":"); !keys[key] {
			lines = append(lines, required)
		}
	}
	path := filepath.Join(t.TempDir(), config.FileName)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCreateWritesDefaultsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "branchverse.yaml")
	created, err := config.Create(path)
	if err != nil || !created {
		t.Fatalf("Create = %v, %v", created, err)
	}

	// The new file lists the keys and only lacks the required values.
	_, err = config.Load(system(false), path)
	if err == nil {
		t.Fatal("an empty configuration was accepted")
	}
	problems := strings.Split(err.Error(), "\n")
	if len(problems) != 3 || !strings.Contains(err.Error(), "repository") || !strings.Contains(err.Error(), "domain") ||
		!strings.Contains(err.Error(), "image") {
		t.Errorf("problems = %q", problems)
	}

	if err := os.WriteFile(path, []byte("repository: acme/app\nimage: acme/app\ndomain: x.test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if created, err := config.Create(path); err != nil || created {
		t.Fatalf("second Create = %v, %v", created, err)
	}
	if _, err := config.Load(system(false), path); err != nil {
		t.Errorf("the existing file was replaced: %v", err)
	}
}

func TestCreateReportsAnUnusablePath(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if created, err := config.Create(filepath.Join(blocker, "config.yaml")); err == nil || created {
		t.Errorf("Create = %v, %v", created, err)
	}
}

func TestDefaults(t *testing.T) {
	cfg, err := config.Load(system(false), write(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Domain != "preview.example.com" || cfg.PreviewSeparator != "." || cfg.PollInterval != time.Minute || cfg.DeployTimeout != 10*time.Minute ||
		cfg.ComposeFile != "deploy/compose.branchverse.yml" || cfg.PublicScheme != "https" || cfg.ListenAddr != ":8080" ||
		cfg.DataDir != "/data" || cfg.DockerBinary != "docker" || cfg.Container != "" || cfg.GitHubToken != "" ||
		cfg.ImageCleanupAfter != 24*time.Hour || cfg.ManualPullRequests {
		t.Errorf("config = %+v", cfg)
	}
	if got := cfg.GitHubWebURL(); got != "https://github.com/acme/app" {
		t.Errorf("web URL = %q", got)
	}
}

func TestPersistentBranches(t *testing.T) {
	cases := map[string]struct {
		lines []string
		want  []string
	}{
		"default":  {nil, []string{"latest", "edge"}},
		"replaced": {[]string{"persistent_branches: [edge, release/1.x]"}, []string{"edge", "release/1.x"}},
		"none":     {[]string{"persistent_branches: []"}, nil},
		"no value": {[]string{"persistent_branches:"}, nil},
	}
	for name, tc := range cases {
		cfg, err := config.Load(system(false), write(t, tc.lines...))
		if err != nil || !slices.Equal(cfg.PersistentBranches, tc.want) {
			t.Errorf("%s = %q, %v; want %q", name, cfg.PersistentBranches, err, tc.want)
		}
	}
}

func TestPreviewSeparator(t *testing.T) {
	longest := strings.Repeat("d", 49) + ".example.com"
	for _, domain := range []string{"preview.example.com", longest} {
		cfg, err := config.Load(system(false), write(t, `preview_separator: "-"`, "domain: "+domain))
		if err != nil || cfg.PreviewSeparator != "-" {
			t.Errorf("%s = %q, %v", domain, cfg.PreviewSeparator, err)
		}
	}
}

func TestOnNewPullRequest(t *testing.T) {
	for value, manual := range map[string]bool{"autostart": false, "nothing": true, `"nothing"`: true} {
		cfg, err := config.Load(system(false), write(t, "on_new_pull_request: "+value))
		if err != nil || cfg.ManualPullRequests != manual {
			t.Errorf("%s = %t, %v", value, cfg.ManualPullRequests, err)
		}
	}
}

func TestImageNames(t *testing.T) {
	for _, image := range []string{
		"nginx", "neokil/my-app", "ghcr.io/acme/app", "localhost:5000/app", "Registry.Example.com:443/a/b__c.d",
	} {
		cfg, err := config.Load(system(false), write(t, "image: "+image))
		if err != nil || cfg.Image != image {
			t.Errorf("image %s = %q, %v", image, cfg.Image, err)
		}
	}
	for _, image := range []string{
		`""`, "app:latest", "ghcr.io/acme/app:v1", "app@sha256:0123", "Acme/app", "https://ghcr.io/acme/app",
		"acme/app/", "-app", `"a b"`, "'${BRANCHVERSE_TAG}'",
	} {
		_, err := config.Load(system(false), write(t, "image: "+image))
		if err == nil || !strings.Contains(err.Error(), "image must name") {
			t.Errorf("image %s: error = %v", image, err)
		}
	}
}

func TestImageCleanupCanBeDisabled(t *testing.T) {
	for _, value := range []string{"0", `"0"`, "0s"} {
		cfg, err := config.Load(system(false), write(t, "image_cleanup_after: "+value))
		if err != nil || cfg.ImageCleanupAfter != 0 {
			t.Errorf("%s = %s, %v", value, cfg.ImageCleanupAfter, err)
		}
	}
}

func TestContainerDetection(t *testing.T) {
	for value, want := range map[string]string{`""`: "abc123", "none": "", "named": "named"} {
		cfg, err := config.Load(system(true), write(t, "container: "+value))
		if err != nil || cfg.Container != want {
			t.Errorf("container %s = %q, %v; want %q", value, cfg.Container, err, want)
		}
	}
}

func TestPathsAreRelativeToTheFile(t *testing.T) {
	path := write(t, "github_token_file: token", "data_dir: data",
		"github_api_url: https://git.example.com/api/v3/")
	dir := filepath.Dir(path)
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(system(false), path)
	if err != nil || cfg.GitHubToken != "from-file" || cfg.DataDir != filepath.Join(dir, "data") {
		t.Fatalf("config = %+v, %v", cfg, err)
	}
	if got := cfg.GitHubWebURL(); got != "https://git.example.com/acme/app" {
		t.Errorf("web URL = %q", got)
	}
}

func TestInvalidValues(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenFile := "github_token_file: '" + empty + "'"
	cases := []struct {
		lines []string
		want  string
	}{
		{[]string{"repository: acme"}, "owner/name"},
		{[]string{"repository: ../app"}, "owner/name"},
		{[]string{"domain: https://example.com"}, "domain must"},
		{[]string{"domain: example.com:8080"}, "domain must"},
		{[]string{`preview_separator: "_"`}, "preview_separator must"},
		{[]string{`preview_separator: ""`}, "preview_separator must"},
		{[]string{`preview_separator: "-"`, "domain: example.com"}, "needs a domain"},
		{[]string{`preview_separator: "-"`, "domain: " + strings.Repeat("d", 50) + ".example.com"}, "needs a domain"},
		{[]string{"poll_interval: 10ms"}, "poll_interval"},
		{[]string{"deploy_timeout: soon"}, "deploy_timeout"},
		{[]string{"image_cleanup_after: 7d"}, "image_cleanup_after"},
		{[]string{"image_cleanup_after: -1h"}, "image_cleanup_after"},
		{[]string{"public_scheme: ftp"}, "public_scheme"},
		{[]string{`listen_address: "8080"`}, "listen_address"},
		{[]string{"github_api_url: api.github.com"}, "github_api_url"},
		{[]string{`compose_file: ""`}, "compose_file must not be empty"},
		{[]string{`data_dir: ""`}, "data_dir must not be empty"},
		{[]string{`docker_bin: ""`}, "docker_bin must not be empty"},
		{[]string{"github_token_file: missing"}, "github_token_file"},
		{[]string{tokenFile}, "is empty"},
		{[]string{tokenFile, "github_token: x"}, "only one"},
		{[]string{"pol_interval: 1m"}, "pol_interval"},
		{[]string{"on_new_pull_request: ignore"}, "on_new_pull_request must"},
		{[]string{"persistent_branches: [two words]"}, "invalid branch name"},
		{[]string{`persistent_branches: [""]`}, "invalid branch name"},
		{[]string{"persistent_branches: [a, a]"}, "twice"},
		{[]string{"domain: [a, b]"}, "parse configuration file"},
		{[]string{"- not a mapping"}, "parse configuration file"},
	}
	for _, tc := range cases {
		_, err := config.Load(system(false), write(t, tc.lines...))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error = %v, want %q", tc.lines, err, tc.want)
		}
	}
	if _, err := config.Load(system(false), filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Error("a missing file was accepted")
	}
}

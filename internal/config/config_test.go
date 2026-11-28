package config_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/config"
)

func system(env map[string]string, inDocker bool) config.System {
	return config.System{
		LookupEnv: func(name string) (string, bool) { value, ok := env[name]; return value, ok },
		ReadFile: func(path string) ([]byte, error) {
			switch path {
			case "/token":
				return []byte("from-file\n"), nil
			case "/empty":
				return []byte("\n"), nil
			}
			return nil, errors.New("no such file")
		},
		Hostname: func() (string, error) { return "abc123", nil },
		InDocker: func() bool { return inDocker },
	}
}

func required(extra map[string]string) map[string]string {
	env := map[string]string{"BRANCHVERSE_REPOSITORY": "acme/app", "BRANCHVERSE_DOMAIN": "Preview.Example.com"}
	for key, value := range extra {
		env[key] = value
	}
	return env
}

func TestDefaults(t *testing.T) {
	cfg, err := config.Load(system(required(nil), false))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Domain != "preview.example.com" || cfg.PollInterval != time.Minute || cfg.ComposeFile != "compose.preview.yml" ||
		cfg.PublicScheme != "https" || cfg.ListenAddr != ":8080" || cfg.Container != "" || cfg.GitHubToken != "" {
		t.Errorf("config = %+v", cfg)
	}
	if got := cfg.GitHubWebURL(); got != "https://github.com/acme/app" {
		t.Errorf("web URL = %q", got)
	}
}

func TestContainerDetection(t *testing.T) {
	for value, want := range map[string]string{"": "abc123", "none": "", "named": "named"} {
		cfg, err := config.Load(system(required(map[string]string{"BRANCHVERSE_CONTAINER": value}), true))
		if err != nil || cfg.Container != want {
			t.Errorf("container %q = %q, %v; want %q", value, cfg.Container, err, want)
		}
	}
}

func TestTokenFileAndEnterprise(t *testing.T) {
	cfg, err := config.Load(system(required(map[string]string{
		"BRANCHVERSE_GITHUB_TOKEN_FILE": "/token",
		"BRANCHVERSE_GITHUB_API_URL":    "https://git.example.com/api/v3/",
	}), false))
	if err != nil || cfg.GitHubToken != "from-file" {
		t.Fatalf("token = %q, %v", cfg.GitHubToken, err)
	}
	if got := cfg.GitHubWebURL(); got != "https://git.example.com/acme/app" {
		t.Errorf("web URL = %q", got)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"BRANCHVERSE_REPOSITORY": "acme"}, "owner/name"},
		{map[string]string{"BRANCHVERSE_REPOSITORY": "../app"}, "owner/name"},
		{map[string]string{"BRANCHVERSE_DOMAIN": "https://example.com"}, "BRANCHVERSE_DOMAIN"},
		{map[string]string{"BRANCHVERSE_DOMAIN": "example.com:8080"}, "BRANCHVERSE_DOMAIN"},
		{map[string]string{"BRANCHVERSE_POLL_INTERVAL": "10ms"}, "BRANCHVERSE_POLL_INTERVAL"},
		{map[string]string{"BRANCHVERSE_DEPLOY_TIMEOUT": "soon"}, "BRANCHVERSE_DEPLOY_TIMEOUT"},
		{map[string]string{"BRANCHVERSE_PUBLIC_SCHEME": "ftp"}, "BRANCHVERSE_PUBLIC_SCHEME"},
		{map[string]string{"BRANCHVERSE_LISTEN_ADDR": "8080"}, "BRANCHVERSE_LISTEN_ADDR"},
		{map[string]string{"BRANCHVERSE_GITHUB_API_URL": "api.github.com"}, "BRANCHVERSE_GITHUB_API_URL"},
		{map[string]string{"BRANCHVERSE_GITHUB_TOKEN_FILE": "/missing"}, "no such file"},
		{map[string]string{"BRANCHVERSE_GITHUB_TOKEN_FILE": "/empty"}, "is empty"},
		{map[string]string{"BRANCHVERSE_GITHUB_TOKEN_FILE": "/token", "BRANCHVERSE_GITHUB_TOKEN": "x"}, "only one"},
	}
	for _, tc := range cases {
		_, err := config.Load(system(required(tc.env), false))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error = %v, want %q", tc.env, err, tc.want)
		}
	}
	_, err := config.Load(system(nil, false))
	if err == nil || !strings.Contains(err.Error(), "REPOSITORY") || !strings.Contains(err.Error(), "DOMAIN") {
		t.Errorf("all problems must be reported: %v", err)
	}
}

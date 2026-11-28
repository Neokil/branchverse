// Package config loads the settings of Branchverse from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const minPollInterval = time.Second

// Config holds all settings. The documentation in docs/user/configuration.md
// lists the matching variables.
type Config struct {
	Repository    string
	Domain        string
	GitHubToken   string
	GitHubAPIURL  string
	EdgeBranch    string
	ComposeFile   string
	PollInterval  time.Duration
	DeployTimeout time.Duration
	ListenAddr    string
	DataDir       string
	PublicScheme  string
	DockerBinary  string
	// Container is the Docker container Branchverse runs in, if any.
	Container string
}

// System provides access to the surroundings of the process.
type System struct {
	LookupEnv func(string) (string, bool)
	ReadFile  func(string) ([]byte, error)
	Hostname  func() (string, error)
	// InDocker reports whether the process runs in a Docker container.
	InDocker func() bool
}

// OS is the System of the running process.
func OS() System {
	return System{
		LookupEnv: os.LookupEnv,
		ReadFile:  os.ReadFile,
		Hostname:  os.Hostname,
		InDocker: func() bool {
			_, err := os.Stat("/.dockerenv")
			return err == nil
		},
	}
}

var (
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_.-]+$`)
	domainPattern     = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Load reads and validates the configuration, reporting every problem at once.
func Load(system System) (Config, error) {
	var problems []error
	get := func(name, fallback string) string {
		if value, ok := system.LookupEnv(name); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}
	duration := func(name string, fallback, minimum time.Duration) time.Duration {
		raw := get(name, fallback.String())
		value, err := time.ParseDuration(raw)
		if err != nil || value < minimum {
			problems = append(problems, fmt.Errorf("%s must be a duration of at least %s, got %q", name, minimum, raw))
		}
		return value
	}

	cfg := Config{
		Repository:    get("BRANCHVERSE_REPOSITORY", ""),
		Domain:        strings.ToLower(get("BRANCHVERSE_DOMAIN", "")),
		GitHubAPIURL:  get("BRANCHVERSE_GITHUB_API_URL", "https://api.github.com"),
		EdgeBranch:    get("BRANCHVERSE_EDGE_BRANCH", ""),
		ComposeFile:   get("BRANCHVERSE_COMPOSE_FILE", "compose.preview.yml"),
		PollInterval:  duration("BRANCHVERSE_POLL_INTERVAL", time.Minute, minPollInterval),
		DeployTimeout: duration("BRANCHVERSE_DEPLOY_TIMEOUT", 10*time.Minute, time.Second),
		ListenAddr:    get("BRANCHVERSE_LISTEN_ADDR", ":8080"),
		DataDir:       get("BRANCHVERSE_DATA_DIR", "/data"),
		PublicScheme:  get("BRANCHVERSE_PUBLIC_SCHEME", "https"),
		DockerBinary:  get("BRANCHVERSE_DOCKER_BIN", "docker"),
	}

	if !repositoryPattern.MatchString(cfg.Repository) {
		problems = append(problems, fmt.Errorf("BRANCHVERSE_REPOSITORY must have the form owner/name, got %q", cfg.Repository))
	}
	if !domainPattern.MatchString(cfg.Domain) {
		problems = append(problems, fmt.Errorf("BRANCHVERSE_DOMAIN must be a host name without scheme or port, got %q", cfg.Domain))
	}
	if u, err := url.Parse(cfg.GitHubAPIURL); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		problems = append(problems, fmt.Errorf("BRANCHVERSE_GITHUB_API_URL must be an http(s) URL, got %q", cfg.GitHubAPIURL))
	}
	if cfg.PublicScheme != "https" && cfg.PublicScheme != "http" {
		problems = append(problems, fmt.Errorf("BRANCHVERSE_PUBLIC_SCHEME must be http or https, got %q", cfg.PublicScheme))
	}
	if _, _, err := net.SplitHostPort(cfg.ListenAddr); err != nil {
		problems = append(problems, fmt.Errorf("BRANCHVERSE_LISTEN_ADDR is invalid: %w", err))
	}

	cfg.GitHubToken = get("BRANCHVERSE_GITHUB_TOKEN", "")
	if file := get("BRANCHVERSE_GITHUB_TOKEN_FILE", ""); file != "" {
		content, err := system.ReadFile(file)
		switch {
		case cfg.GitHubToken != "":
			problems = append(problems, errors.New("set only one of BRANCHVERSE_GITHUB_TOKEN and BRANCHVERSE_GITHUB_TOKEN_FILE"))
		case err != nil:
			problems = append(problems, fmt.Errorf("BRANCHVERSE_GITHUB_TOKEN_FILE: %w", err))
		case strings.TrimSpace(string(content)) == "":
			problems = append(problems, errors.New("BRANCHVERSE_GITHUB_TOKEN_FILE is empty"))
		default:
			cfg.GitHubToken = strings.TrimSpace(string(content))
		}
	}

	switch container := get("BRANCHVERSE_CONTAINER", ""); {
	case container == "none":
	case container != "":
		cfg.Container = container
	case system.InDocker():
		// Docker uses the container ID as the default host name.
		hostname, err := system.Hostname()
		if err != nil {
			problems = append(problems, fmt.Errorf("determine container: %w", err))
		}
		cfg.Container = hostname
	}

	return cfg, errors.Join(problems...)
}

// GitHubWebURL is the base address of the repository in a browser.
func (c Config) GitHubWebURL() string {
	base := "https://github.com"
	if c.GitHubAPIURL != "https://api.github.com" {
		// GitHub Enterprise serves its API below /api/v3.
		base = strings.TrimSuffix(strings.TrimRight(c.GitHubAPIURL, "/"), "/api/v3")
	}
	return base + "/" + c.Repository
}

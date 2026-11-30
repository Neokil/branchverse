// Package config loads the settings of Branchverse from its configuration file.
package config

import (
	"bytes"
	_ "embed" // embeds the default configuration
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// FileName is the name of the configuration file next to the binary.
const FileName = "config.yaml"

const minPollInterval = time.Second

// maxJoinedLabel limits the first label of the domain if preview names are put
// into it: a DNS label has 63 characters, and a shortened name needs 13 of them
// besides the separator.
const maxJoinedLabel = 49

// defaultFile is written when there is no configuration file. It is also the
// only definition of the default values.
//
//go:embed default.yaml
var defaultFile []byte

// Config holds all settings. The documentation in docs/user/configuration.md
// lists the matching keys.
type Config struct {
	Repository string
	// Image is the application image without a tag.
	Image  string
	Domain string
	// PreviewSeparator joins a preview name and the domain: "." or "-".
	PreviewSeparator string
	GitHubToken      string
	GitHubAPIURL     string
	EdgeBranch       string
	ComposeFile      string
	// SharedVariables can be used by the Compose files of all previews. Their
	// values may be secrets.
	SharedVariables map[string]string
	PollInterval    time.Duration
	DeployTimeout   time.Duration
	// ImageCleanupAfter is zero if unused images are kept.
	ImageCleanupAfter time.Duration
	ListenAddr        string
	DataDir           string
	PublicScheme      string
	DockerBinary      string
	// PersistentBranches always have a preview. "latest" and "edge" are special.
	PersistentBranches []string
	// ManualPullRequests leaves new previews of pull requests stopped.
	ManualPullRequests bool
	// Container is the Docker container Branchverse runs in, if any.
	Container string
}

// file is the layout of the configuration file.
type file struct {
	Repository         string   `yaml:"repository"`
	Image              string   `yaml:"image"`
	Domain             string   `yaml:"domain"`
	PreviewSeparator   string   `yaml:"preview_separator"`
	PublicScheme       string   `yaml:"public_scheme"`
	PersistentBranches []string `yaml:"persistent_branches"`
	OnNewPullRequest   string   `yaml:"on_new_pull_request"`
	EdgeBranch         string   `yaml:"edge_branch"`
	ComposeFile        string   `yaml:"compose_file"`
	SharedEnvFile      string   `yaml:"shared_env_file"`
	GitHubToken        string   `yaml:"github_token"`
	GitHubTokenFile    string   `yaml:"github_token_file"`
	GitHubAPIURL       string   `yaml:"github_api_url"`
	PollInterval       string   `yaml:"poll_interval"`
	DeployTimeout      string   `yaml:"deploy_timeout"`
	ImageCleanupAfter  string   `yaml:"image_cleanup_after"`
	ListenAddress      string   `yaml:"listen_address"`
	DataDir            string   `yaml:"data_dir"`
	Container          string   `yaml:"container"`
	DockerBinary       string   `yaml:"docker_bin"`
}

// System provides access to the surroundings of the process.
type System struct {
	Hostname func() (string, error)
	// InDocker reports whether the process runs in a Docker container.
	InDocker func() bool
}

// OS is the System of the running process.
func OS() System {
	return System{
		Hostname: os.Hostname,
		InDocker: func() bool {
			_, err := os.Stat("/.dockerenv")
			return err == nil
		},
	}
}

// Create writes the default configuration to path unless a file exists there.
// It reports whether it wrote one.
func Create(path string) (created bool, err error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("check configuration file: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create configuration directory: %w", err)
	}
	// The file may receive a token, so only its owner can read it.
	target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the operator chooses the path
	if err != nil {
		return false, fmt.Errorf("create configuration file: %w", err)
	}
	defer func() { err = errors.Join(err, target.Close()) }()
	if _, err := target.Write(defaultFile); err != nil {
		return false, fmt.Errorf("write configuration file: %w", err)
	}
	return true, nil
}

var (
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_.-]+$`)
	domainPattern     = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// An image name without tag or digest. The first part names a registry only
	// if it is "localhost" or contains a dot or a port, as Docker reads it.
	imagePattern = regexp.MustCompile(`^((localhost|[a-zA-Z0-9-]+([.][a-zA-Z0-9-]+)+)(:[0-9]+)?/|[a-zA-Z0-9-]+:[0-9]+/)?` +
		`[a-z0-9]+([._-]+[a-z0-9]+)*(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)
	// Git allows none of these characters in a branch name.
	branchPattern = regexp.MustCompile(`^[^\s\x00-\x1f\x7f~^:?*\[\\]+$`)
)

// Load reads and validates the configuration file at path, reporting every
// invalid value at once. Keys that are missing keep their default value.
// Relative paths in the file are relative to its directory.
func Load(system System, path string) (Config, error) {
	var raw file
	if err := decode(defaultFile, &raw); err != nil {
		return Config{}, fmt.Errorf("default configuration: %w", err)
	}
	content, err := os.ReadFile(path) //nolint:gosec // the operator chooses the path
	if err != nil {
		return Config{}, fmt.Errorf("read configuration file: %w", err)
	}
	if err := decode(content, &raw); err != nil {
		return Config{}, err
	}
	return raw.config(system, filepath.Dir(path))
}

// decode overwrites the fields that the content mentions. Unknown keys are
// rejected, so that a typing mistake does not silently select a default.
func decode(content []byte, into *file) error {
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("parse configuration file: %w", err)
	}
	return nil
}

func (f file) config(system System, dir string) (Config, error) {
	var problems []error
	addf := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	duration := func(key, raw string, minimum time.Duration) time.Duration {
		value, err := time.ParseDuration(strings.TrimSpace(raw))
		if err != nil || value < minimum {
			addf("%s must be a duration of at least %s, got %q", key, minimum, raw)
		}
		return value
	}
	resolve := func(path string) string {
		if path == "" || filepath.IsAbs(path) || strings.HasPrefix(path, "/") {
			return path
		}
		return filepath.Join(dir, path)
	}

	cfg := Config{
		Repository:       strings.TrimSpace(f.Repository),
		Image:            strings.TrimSpace(f.Image),
		Domain:           strings.ToLower(strings.TrimSpace(f.Domain)),
		PreviewSeparator: strings.TrimSpace(f.PreviewSeparator),
		PublicScheme:     strings.TrimSpace(f.PublicScheme),
		EdgeBranch:       strings.TrimSpace(f.EdgeBranch),
		ComposeFile:      strings.TrimSpace(f.ComposeFile),
		GitHubToken:      strings.TrimSpace(f.GitHubToken),
		GitHubAPIURL:     strings.TrimSpace(f.GitHubAPIURL),
		PollInterval:     duration("poll_interval", f.PollInterval, minPollInterval),
		DeployTimeout:    duration("deploy_timeout", f.DeployTimeout, time.Second),
		ListenAddr:       strings.TrimSpace(f.ListenAddress),
		// Zero disables the cleanup.
		ImageCleanupAfter: duration("image_cleanup_after", f.ImageCleanupAfter, 0),
		DataDir:           resolve(strings.TrimSpace(f.DataDir)),
		DockerBinary:      strings.TrimSpace(f.DockerBinary),
	}

	if !repositoryPattern.MatchString(cfg.Repository) {
		addf("repository must have the form owner/name, got %q", cfg.Repository)
	}
	if !imagePattern.MatchString(cfg.Image) {
		addf("image must name the application image without a tag, such as registry.example.com/team/app, got %q", cfg.Image)
	}
	if !domainPattern.MatchString(cfg.Domain) {
		addf("domain must be a host name without scheme or port, got %q", cfg.Domain)
	}
	switch cfg.PreviewSeparator {
	case ".":
	case "-":
		// <name>-<domain> must stay below a domain of the operator.
		labels := strings.Split(cfg.Domain, ".")
		if domainPattern.MatchString(cfg.Domain) && (len(labels) < 3 || len(labels[0]) > maxJoinedLabel) {
			addf(`preview_separator "-" needs a domain such as preview.example.com, `+
				"whose first part has at most %d characters, got %q", maxJoinedLabel, cfg.Domain)
		}
	default:
		addf(`preview_separator must be "." or "-", got %q`, cfg.PreviewSeparator)
	}
	switch value := strings.TrimSpace(f.OnNewPullRequest); value {
	case "autostart":
	case "nothing":
		cfg.ManualPullRequests = true
	default:
		addf(`on_new_pull_request must be "autostart" or "nothing", got %q`, value)
	}
	if u, err := url.Parse(cfg.GitHubAPIURL); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		addf("github_api_url must be an http(s) URL, got %q", cfg.GitHubAPIURL)
	}
	if cfg.PublicScheme != "https" && cfg.PublicScheme != "http" {
		addf("public_scheme must be http or https, got %q", cfg.PublicScheme)
	}
	if _, _, err := net.SplitHostPort(cfg.ListenAddr); err != nil {
		addf("listen_address is invalid: %w", err)
	}
	listed := map[string]bool{}
	for _, entry := range f.PersistentBranches {
		switch {
		case !branchPattern.MatchString(entry):
			addf("persistent_branches contains an invalid branch name: %q", entry)
		case listed[entry]:
			addf("persistent_branches lists %q twice", entry)
		default:
			listed[entry] = true
			cfg.PersistentBranches = append(cfg.PersistentBranches, entry)
		}
	}
	for key, value := range map[string]string{
		"compose_file": cfg.ComposeFile, "data_dir": cfg.DataDir, "docker_bin": cfg.DockerBinary,
	} {
		if value == "" {
			addf("%s must not be empty", key)
		}
	}

	if tokenFile := resolve(strings.TrimSpace(f.GitHubTokenFile)); tokenFile != "" {
		content, err := os.ReadFile(tokenFile) //nolint:gosec // the operator chooses the path
		switch {
		case cfg.GitHubToken != "":
			addf("set only one of github_token and github_token_file")
		case err != nil:
			addf("github_token_file: %w", err)
		case strings.TrimSpace(string(content)) == "":
			addf("github_token_file is empty")
		default:
			cfg.GitHubToken = strings.TrimSpace(string(content))
		}
	}

	if envFile := resolve(strings.TrimSpace(f.SharedEnvFile)); envFile != "" {
		variables, err := readVariables(envFile)
		if err != nil {
			addf("shared_env_file: %w", err)
		}
		cfg.SharedVariables = variables
	}

	switch container := strings.TrimSpace(f.Container); {
	case container == "none":
	case container != "":
		cfg.Container = container
	case system.InDocker():
		// Docker uses the container ID as the default host name.
		hostname, err := system.Hostname()
		if err != nil {
			addf("determine container: %w", err)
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

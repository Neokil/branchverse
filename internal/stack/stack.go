// Package stack turns an untrusted preview Compose file into the Compose model
// that Branchverse actually executes.
//
// The input is checked against an allow-list and then re-serialised, so Docker
// Compose only ever sees content that passed validation.
package stack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// MaxFileSize is the largest Compose file that is accepted.
	MaxFileSize = 256 * 1024

	// PortLabel marks the service that receives HTTP traffic.
	PortLabel = "branchverse.port"

	// TagVariable is replaced with the image tag of the preview.
	TagVariable = "BRANCHVERSE_TAG"

	// AppImageVariable is replaced with the configured application image,
	// including the tag of the preview.
	AppImageVariable = "BRANCHVERSE_APP_IMAGE"

	// edgeNetwork connects the web service of a preview with Branchverse.
	edgeNetwork = "branchverse-edge"

	defaultNetwork = "default"
)

// Options describe the preview a Compose file is rendered for.
type Options struct {
	// Variables are the only values the file may interpolate.
	Variables map[string]string
	// Alias is the host name under which the web service is reachable.
	Alias string
	// EdgeNetwork is the Docker network name shared with Branchverse.
	EdgeNetwork string
}

// Stack is a validated, executable Compose model.
type Stack struct {
	// Config is the Compose model as JSON.
	Config []byte
	// AppServices use images that depend on the preview and are pulled on every
	// sync.
	AppServices []string
	// WebPort is the container port of the web service.
	WebPort int
}

var (
	serviceKeys = set("cap_drop", "command", "cpus", "depends_on", "entrypoint", "environment",
		"expose", "healthcheck", "hostname", "image", "init", "labels", "mem_limit", "networks",
		"platform", "read_only", "restart", "security_opt", "shm_size", "stop_grace_period",
		"stop_signal", "tmpfs", "ulimits", "user", "volumes", "working_dir")
	topLevelKeys = set("name", "networks", "services", "version", "volumes")

	// Dots are excluded so a service name can never shadow a public host name.
	namePattern     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
	variablePattern = regexp.MustCompile(`\$(\$|\{[^}]*\}|[A-Za-z_][A-Za-z0-9_]*)?`)
)

// Render validates raw and returns the model to execute. All problems that are
// found are reported together.
func Render(raw []byte, opts Options) (Stack, error) {
	doc, err := parse(raw)
	if err != nil {
		return Stack{}, err
	}

	// Services that use the preview images must be found before interpolation.
	appServices, usesAppImage := previewServices(doc)

	v := &validator{}
	interpolated, ok := v.interpolate(doc, "", opts.Variables).(map[string]any)
	if !ok || len(v.problems) > 0 {
		return Stack{}, v.err()
	}
	doc = interpolated

	for _, key := range sortedKeys(doc) {
		if !topLevelKeys[key] && !strings.HasPrefix(key, "x-") {
			v.addf("top-level key %q is not allowed", key)
		}
	}
	delete(doc, "name")
	delete(doc, "version")
	maps.DeleteFunc(doc, func(key string, _ any) bool { return strings.HasPrefix(key, "x-") })

	volumes := v.volumes(doc["volumes"])
	networks := v.networks(doc["networks"])

	services, ok := doc["services"].(map[string]any)
	if !ok || len(services) == 0 {
		v.addf("the file must define at least one service")
		return Stack{}, v.err()
	}

	var webServices []string
	webPort := 0
	for _, name := range sortedKeys(services) {
		port, isWeb := v.service(name, services[name], volumes, networks)
		if isWeb {
			webServices = append(webServices, name)
			webPort = port
		}
	}
	switch len(webServices) {
	case 0:
		v.addf("exactly one service needs the label %q, none has it", PortLabel)
	case 1:
	default:
		v.addf("only one service may have the label %q, found %s", PortLabel, strings.Join(webServices, ", "))
	}
	if !usesAppImage {
		v.addf("at least one service needs \"image: ${%s}\"", AppImageVariable)
	}
	if err := v.err(); err != nil {
		return Stack{}, err
	}

	attachEdge(doc, services[webServices[0]].(map[string]any), opts)

	config, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Stack{}, fmt.Errorf("encode compose model: %w", err)
	}
	return Stack{Config: config, AppServices: appServices, WebPort: webPort}, nil
}

func parse(raw []byte) (map[string]any, error) {
	if len(raw) > MaxFileSize {
		return nil, fmt.Errorf("the file is larger than %d KiB", MaxFileSize/1024)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, fmt.Errorf("not a valid YAML mapping: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file must contain exactly one YAML document")
	}
	return doc, nil
}

// previewServices returns the services whose image depends on the preview, and
// whether one of them runs exactly the application image.
func previewServices(doc map[string]any) (names []string, usesAppImage bool) {
	services, _ := doc["services"].(map[string]any)
	for _, name := range sortedKeys(services) {
		service, _ := services[name].(map[string]any)
		image, _ := service["image"].(string)
		matches := variablePattern.FindAllString(image, -1)
		if slices.ContainsFunc(matches, func(match string) bool {
			variable := variableName(match)
			return variable == TagVariable || variable == AppImageVariable
		}) {
			names = append(names, name)
		}
		if len(matches) == 1 && matches[0] == image && variableName(image) == AppImageVariable {
			usesAppImage = true
		}
	}
	return names, usesAppImage
}

func variableName(match string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(match, "$"), "{"), "}")
}

type validator struct {
	problems []string
}

func (v *validator) addf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

func (v *validator) err() error {
	if len(v.problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(v.problems, "; "))
}

// interpolate replaces the allowed variables. "$$" is kept, because Compose
// turns it into a literal dollar sign when it reads the rendered model.
func (v *validator) interpolate(value any, path string, variables map[string]string) any {
	switch typed := value.(type) {
	case string:
		return variablePattern.ReplaceAllStringFunc(typed, func(match string) string {
			if match == "$$" {
				return match
			}
			if replacement, ok := variables[variableName(match)]; ok {
				return strings.ReplaceAll(replacement, "$", "$$")
			}
			v.addf("%s: %q is not allowed, only %s can be used (write $$ for a literal $)",
				path, match, strings.Join(sortedKeys(variables), ", "))
			return match
		})
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			if strings.Contains(key, "$") {
				v.addf("%s: keys must not contain $", join(path, key))
			}
			result[key] = v.interpolate(child, join(path, key), variables)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, child := range typed {
			result[i] = v.interpolate(child, fmt.Sprintf("%s[%d]", path, i), variables)
		}
		return result
	case map[any]any:
		v.addf("%s: all keys must be strings", path)
		return typed
	default:
		return typed
	}
}

// volumes accepts plain project-scoped volumes only. Driver options, external
// volumes and fixed names could all reach data outside the preview.
func (v *validator) volumes(value any) map[string]bool {
	return v.definitions("volumes", value, func(key string, option any) bool {
		return key == "driver" && option == "local" || key == "labels"
	})
}

func (v *validator) networks(value any) map[string]bool {
	declared := v.definitions("networks", value, func(key string, option any) bool {
		return key == "driver" && option == "bridge" || key == "internal" || key == "labels"
	})
	if declared[edgeNetwork] {
		v.addf("networks.%s is reserved", edgeNetwork)
	}
	declared[defaultNetwork] = true
	return declared
}

func (v *validator) definitions(kind string, value any, allowed func(key string, option any) bool) map[string]bool {
	declared := map[string]bool{}
	if value == nil {
		return declared
	}
	entries, ok := value.(map[string]any)
	if !ok {
		v.addf("%s must be a mapping", kind)
		return declared
	}
	for _, name := range sortedKeys(entries) {
		declared[name] = true
		if !namePattern.MatchString(name) {
			v.addf("%s.%s: invalid name", kind, name)
		}
		if entries[name] == nil {
			continue
		}
		options, ok := entries[name].(map[string]any)
		if !ok {
			v.addf("%s.%s must be a mapping", kind, name)
			continue
		}
		for _, key := range sortedKeys(options) {
			if !allowed(key, options[key]) {
				v.addf("%s.%s.%s is not allowed", kind, name, key)
			}
		}
	}
	return declared
}

func (v *validator) service(name string, value any, volumes, networks map[string]bool) (int, bool) {
	path := "services." + name
	if !validHostName(name) {
		v.addf("%s: invalid or reserved service name", path)
	}
	service, ok := value.(map[string]any)
	if !ok {
		v.addf("%s must be a mapping", path)
		return 0, false
	}
	for _, key := range sortedKeys(service) {
		if !serviceKeys[key] {
			v.addf("%s.%s is not allowed", path, key)
		}
	}
	if image, ok := service["image"].(string); !ok || image == "" {
		v.addf("%s.image is required", path)
	}
	if hostname, set := service["hostname"]; set {
		if text, ok := hostname.(string); !ok || !validHostName(text) {
			v.addf("%s.hostname is invalid or reserved", path)
		}
	}
	v.environment(path, service["environment"])
	v.serviceVolumes(path, service["volumes"], volumes)
	v.serviceNetworks(path, service["networks"], networks)
	v.securityOptions(path, service["security_opt"])
	return v.webPort(path, service["labels"])
}

// validHostName reports whether a preview may use a name that is resolvable on
// a network Branchverse joins. It must not shadow the names Branchverse uses.
func validHostName(name string) bool {
	return namePattern.MatchString(name) &&
		!strings.HasPrefix(name, "branchverse") && !strings.HasPrefix(name, "bv-")
}

// environment rejects entries without a value, which Compose would copy from
// the environment of the Branchverse process.
func (v *validator) environment(path string, value any) {
	switch typed := value.(type) {
	case nil:
	case map[string]any:
		for _, key := range sortedKeys(typed) {
			if typed[key] == nil {
				v.addf("%s.environment.%s needs a value", path, key)
			}
		}
	case []any:
		for _, entry := range typed {
			if text, ok := entry.(string); !ok || !strings.Contains(text, "=") {
				v.addf("%s.environment entry %v must have the form NAME=value", path, entry)
			}
		}
	default:
		v.addf("%s.environment must be a mapping or a list", path)
	}
}

func (v *validator) serviceVolumes(path string, value any, declared map[string]bool) {
	if value == nil {
		return
	}
	entries, ok := value.([]any)
	if !ok {
		v.addf("%s.volumes must be a list", path)
		return
	}
	for _, entry := range entries {
		switch typed := entry.(type) {
		case string:
			source, _, hasTarget := strings.Cut(typed, ":")
			// A single path without a colon is an anonymous volume.
			if hasTarget && !declared[source] {
				v.addf("%s.volumes: %q must use a volume declared under the top-level volumes key; host paths are not allowed", path, typed)
			}
		case map[string]any:
			source, _ := typed["source"].(string)
			switch typed["type"] {
			case "tmpfs":
			case "volume":
				if source != "" && !declared[source] {
					v.addf("%s.volumes: volume %q is not declared", path, source)
				}
			default:
				v.addf("%s.volumes: only the types volume and tmpfs are allowed", path)
			}
		default:
			v.addf("%s.volumes: unsupported entry", path)
		}
	}
}

func (v *validator) serviceNetworks(path string, value any, declared map[string]bool) {
	var names []string
	switch typed := value.(type) {
	case nil:
	case []any:
		for _, entry := range typed {
			name, ok := entry.(string)
			if !ok {
				v.addf("%s.networks: entries must be names", path)
				continue
			}
			names = append(names, name)
		}
	case map[string]any:
		names = sortedKeys(typed)
	default:
		v.addf("%s.networks must be a mapping or a list", path)
	}
	for _, name := range names {
		if name == edgeNetwork || !declared[name] {
			v.addf("%s.networks: network %q is not declared or is reserved", path, name)
		}
	}
}

func (v *validator) securityOptions(path string, value any) {
	if value == nil {
		return
	}
	entries, ok := value.([]any)
	if !ok {
		v.addf("%s.security_opt must be a list", path)
		return
	}
	for _, entry := range entries {
		if entry != "no-new-privileges:true" && entry != "no-new-privileges" {
			v.addf("%s.security_opt: only no-new-privileges is allowed", path)
		}
	}
}

func (v *validator) webPort(path string, value any) (int, bool) {
	labels := map[string]string{}
	switch typed := value.(type) {
	case nil:
	case map[string]any:
		for key, label := range typed {
			labels[key] = fmt.Sprint(label)
		}
	case []any:
		for _, entry := range typed {
			key, label, _ := strings.Cut(fmt.Sprint(entry), "=")
			labels[key] = label
		}
	default:
		v.addf("%s.labels must be a mapping or a list", path)
	}
	for _, key := range sortedKeys(labels) {
		if strings.HasPrefix(key, "com.docker.") {
			v.addf("%s.labels: %q is reserved", path, key)
		}
	}
	raw, ok := labels[PortLabel]
	if !ok {
		return 0, false
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		v.addf("%s.labels.%s must be a port number, got %q", path, PortLabel, raw)
	}
	return port, true
}

// attachEdge connects the web service to the network that Branchverse joins.
func attachEdge(doc, web map[string]any, opts Options) {
	joined := map[string]any{}
	switch typed := web["networks"].(type) {
	case []any:
		for _, name := range typed {
			joined[fmt.Sprint(name)] = map[string]any{}
		}
	case map[string]any:
		maps.Copy(joined, typed)
	}
	if len(joined) == 0 {
		joined[defaultNetwork] = map[string]any{}
	}
	joined[edgeNetwork] = map[string]any{"aliases": []string{opts.Alias}}
	web["networks"] = joined

	networks, _ := doc["networks"].(map[string]any)
	if networks == nil {
		networks = map[string]any{}
	}
	networks[edgeNetwork] = map[string]any{"name": opts.EdgeNetwork, "driver": "bridge"}
	doc["networks"] = networks
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func set(values ...string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

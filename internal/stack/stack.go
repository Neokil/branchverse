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
	"slices"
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

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

package stack

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var variablePattern = regexp.MustCompile(`\$(\$|\{[^}]*\}|[A-Za-z_][A-Za-z0-9_]*)?`)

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

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

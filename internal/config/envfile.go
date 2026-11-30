package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// reservedPrefix starts the names of the variables that Branchverse sets.
const reservedPrefix = "BRANCHVERSE_"

var variableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// readVariables reads one NAME=value per line. Empty lines and lines starting
// with "#" are ignored. Values are taken literally: quotes and "$" are part of
// them. Problems are reported by line number only, because any part of a line
// may be a secret.
func readVariables(path string) (map[string]string, error) {
	content, err := os.ReadFile(path) //nolint:gosec // the operator chooses the path
	if err != nil {
		return nil, err
	}
	var problems []error
	addf := func(line int, format string, args ...any) {
		problems = append(problems, fmt.Errorf("line %d: "+format, append([]any{line}, args...)...))
	}
	variables := map[string]string{}
	// Some editors start a file with a byte order mark.
	text := strings.TrimPrefix(string(content), "\ufeff")
	for index, line := range strings.Split(text, "\n") {
		number := index + 1
		line = strings.TrimSuffix(line, "\r")
		if trimmed := strings.TrimSpace(line); trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, value, found := strings.Cut(line, "=")
		_, defined := variables[name]
		switch {
		case !found || !variableNamePattern.MatchString(name):
			addf(number, "must have the form NAME=value, where NAME consists of letters, digits and _")
		case strings.HasPrefix(name, reservedPrefix):
			addf(number, "names starting with %s are reserved", reservedPrefix)
		case defined:
			addf(number, "the name is already defined above")
		case !utf8.ValidString(value) || strings.ContainsRune(value, 0):
			addf(number, "the value must be UTF-8 text")
		default:
			variables[name] = value
		}
	}
	return variables, errors.Join(problems...)
}

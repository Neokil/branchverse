package preview

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

const (
	// minHiddenLength keeps short values such as "1" or "yes", which are no
	// secrets, from making messages unreadable.
	minHiddenLength = 4

	hidden = "***"
)

// newRedactor hides the values of the shared variables in a text, which may
// quote a Compose file or the output of Docker.
func newRedactor(variables map[string]string) *strings.Replacer {
	var forms []string
	for _, value := range variables {
		if len(value) < minHiddenLength {
			continue
		}
		// The rendered model writes "$" as "$$", and messages may quote it.
		for _, form := range []string{value, strings.ReplaceAll(value, "$", "$$")} {
			quoted := strconv.Quote(form)
			forms = append(forms, form, quoted[1:len(quoted)-1])
		}
	}
	// A value that contains another one must be replaced as a whole.
	slices.SortFunc(forms, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	pairs := make([]string, 0, 2*len(forms))
	for _, form := range forms {
		pairs = append(pairs, form, hidden)
	}
	return strings.NewReplacer(pairs...)
}

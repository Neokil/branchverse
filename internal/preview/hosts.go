package preview

import "strings"

// Hosts names the public hosts: a preview is served at its name, the separator
// and the domain.
type Hosts struct {
	// Domain serves the overview page.
	Domain string
	// Separator is "." for <name>.<domain> or "-" for <name>-<domain>.
	Separator string
}

// Host returns the host name of a preview.
func (h Hosts) Host(name string) string { return name + h.Separator + h.Domain }

// Name returns the preview a lower-case host name belongs to, if it is the host
// of one.
func (h Hosts) Name(host string) (string, bool) {
	name, found := strings.CutSuffix(host, h.Separator+h.Domain)
	return name, found && name != "" && !strings.Contains(name, ".")
}

// maxNameLength keeps the first label of a preview host within the limit of DNS.
// With "-", that label also holds the first label of the domain.
func (h Hosts) maxNameLength() int {
	if h.Separator == "." {
		return maxLabelLength
	}
	label, _, _ := strings.Cut(h.Domain, ".")
	return maxLabelLength - len(h.Separator) - len(label)
}

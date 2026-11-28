package preview

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	maxTagLength   = 128
	maxLabelLength = 63
	hashLength     = 6
)

var (
	invalidTagChars   = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
	invalidLabelChars = regexp.MustCompile(`[^a-z0-9-]`)
)

// ImageTag returns the image tag CI is expected to publish for a branch. It
// follows docker/metadata-action: "feature/login" becomes "feature-login".
func ImageTag(branch string) string {
	tag := invalidTagChars.ReplaceAllString(branch, "-")
	tag = strings.TrimLeft(tag, ".-")
	return tag[:min(len(tag), maxTagLength)]
}

// Name returns the subdomain of a branch preview. It equals the image tag
// whenever that is a valid, unreserved DNS label. Otherwise a hash of the
// branch is appended, so that different branches keep different names.
func Name(branch string) string {
	tag := ImageTag(branch)
	label := strings.Trim(invalidLabelChars.ReplaceAllString(strings.ToLower(tag), "-"), "-")
	if label == tag && label != "" && len(label) <= maxLabelLength && !reserved(label) {
		return label
	}
	return withHash(label, branch)
}

func withHash(label, branch string) string {
	sum := sha256.Sum256([]byte(branch))
	suffix := hex.EncodeToString(sum[:])[:hashLength]
	label = strings.Trim(label[:min(len(label), maxLabelLength-hashLength-1)], "-")
	if label == "" {
		label = "branch"
	}
	return label + "-" + suffix
}

func reserved(name string) bool {
	return name == string(KindLatest) || name == string(KindEdge)
}

// Plan returns the previews that should exist for a snapshot: latest, edge and
// one per branch with an open pull request. Pull requests from forks are
// ignored, because they are not trusted to define what runs on the server.
func Plan(snapshot Snapshot) []Target {
	latest := Target{Name: string(KindLatest), Kind: KindLatest, Tag: string(KindLatest)}
	if snapshot.Release != nil {
		latest.Ref, latest.Commit = snapshot.Release.Ref, snapshot.Release.Commit
	} else {
		latest.Waiting = "No release has been published yet."
	}
	edge := Target{
		Name: string(KindEdge), Kind: KindEdge, Tag: string(KindEdge),
		Ref: snapshot.Edge.Ref, Commit: snapshot.Edge.Commit,
	}
	targets := []Target{latest, edge}

	pullRequests := slices.Clone(snapshot.PullRequests)
	slices.SortFunc(pullRequests, func(a, b PullRequest) int { return cmp.Compare(a.Number, b.Number) })

	branches := map[string]bool{}
	tags := map[string]string{}
	for _, pr := range pullRequests {
		// Several pull requests can share one branch; they share its preview.
		if pr.FromFork || branches[pr.Branch] {
			continue
		}
		branches[pr.Branch] = true
		target := Target{
			Name: Name(pr.Branch), Kind: KindPullRequest, Ref: pr.Branch, Tag: ImageTag(pr.Branch),
			Commit: pr.Commit, PullRequest: pr.Number, Title: pr.Title,
		}
		switch other, taken := tags[target.Tag]; {
		case reserved(target.Tag):
			target.Conflict = fmt.Sprintf("The branch uses the reserved image tag %q. Rename the branch.", target.Tag)
		case target.Tag == "":
			target.Conflict = "The branch name cannot be turned into an image tag. Rename the branch."
		case taken:
			target.Name = withHash(target.Name, pr.Branch)
			target.Conflict = fmt.Sprintf("Branch %q produces the same image tag %q. Rename one of the branches.", other, target.Tag)
		default:
			tags[target.Tag] = pr.Branch
		}
		targets = append(targets, target)
	}
	return targets
}

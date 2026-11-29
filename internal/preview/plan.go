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

// Name returns the name of a branch preview, which starts its host name. It
// equals the image tag whenever that is a valid, unreserved DNS label of at most
// maxLength characters. Otherwise a hash of the branch is appended, so that
// different branches keep different names.
func Name(branch string, maxLength int) string {
	tag := ImageTag(branch)
	label := strings.Trim(invalidLabelChars.ReplaceAllString(strings.ToLower(tag), "-"), "-")
	if label == tag && label != "" && len(label) <= maxLength && !reserved(label) {
		return label
	}
	return withHash(label, branch, maxLength)
}

func withHash(label, branch string, maxLength int) string {
	sum := sha256.Sum256([]byte(branch))
	suffix := hex.EncodeToString(sum[:])[:hashLength]
	label = strings.Trim(label[:min(len(label), maxLength-hashLength-1)], "-")
	if label == "" {
		label = "branch"
	}
	return label + "-" + suffix
}

func reserved(name string) bool {
	return name == string(KindLatest) || name == string(KindEdge)
}

// Plan returns the previews that should exist for a snapshot: the persistent
// ones and one per branch with an open pull request. Pull requests from forks
// are ignored, because they are not trusted to define what runs on the server.
// The hosts limit how long names may be.
func Plan(snapshot Snapshot, persistent Persistent, hosts Hosts) []Target {
	p := planner{maxName: hosts.maxNameLength(), tags: map[string]string{}, branches: map[string]int{}}
	if persistent.Latest {
		latest := Target{Name: string(KindLatest), Kind: KindLatest, Tag: string(KindLatest)}
		if snapshot.Release != nil {
			latest.Ref, latest.Commit = snapshot.Release.Ref, snapshot.Release.Commit
		} else {
			latest.Waiting = "No release has been published yet."
		}
		p.targets = append(p.targets, latest)
	}
	if persistent.Edge {
		p.targets = append(p.targets, Target{
			Name: string(KindEdge), Kind: KindEdge, Tag: string(KindEdge),
			Ref: snapshot.Edge.Ref, Commit: snapshot.Edge.Commit,
		})
	}
	for _, branch := range persistent.Branches {
		target := Target{
			Name: Name(branch, p.maxName), Kind: KindBranch, Ref: branch, Tag: ImageTag(branch),
			Commit: snapshot.Branches[branch],
		}
		if target.Commit == "" {
			target.Waiting = fmt.Sprintf("The branch %q does not exist.", branch)
		}
		p.addBranch(target)
	}

	pullRequests := slices.Clone(snapshot.PullRequests)
	slices.SortFunc(pullRequests, func(a, b PullRequest) int { return cmp.Compare(a.Number, b.Number) })
	for _, pr := range pullRequests {
		if pr.FromFork {
			continue
		}
		// A branch has one preview, shared by its pull requests. The oldest one
		// is shown, also on a persistent preview.
		if i, planned := p.branches[pr.Branch]; planned {
			if p.targets[i].PullRequest == 0 {
				p.targets[i].PullRequest, p.targets[i].Title = pr.Number, pr.Title
			}
			continue
		}
		p.addBranch(Target{
			Name: Name(pr.Branch, p.maxName), Kind: KindPullRequest, Ref: pr.Branch, Tag: ImageTag(pr.Branch),
			Commit: pr.Commit, PullRequest: pr.Number, Title: pr.Title,
		})
	}
	return p.targets
}

type planner struct {
	// maxName limits the length of preview names.
	maxName int
	targets []Target
	// tags maps image tags to the branch that uses them.
	tags map[string]string
	// branches maps branches to their position in targets.
	branches map[string]int
}

// addBranch adds the preview of a branch. The first branch to use an image tag
// keeps it; later ones are listed as conflicting.
func (p *planner) addBranch(target Target) {
	switch other, taken := p.tags[target.Tag]; {
	case reserved(target.Tag):
		target.Conflict = fmt.Sprintf("The branch uses the reserved image tag %q. Rename the branch.", target.Tag)
	case target.Tag == "":
		target.Conflict = "The branch name cannot be turned into an image tag. Rename the branch."
	case taken:
		target.Name = withHash(target.Name, target.Ref, p.maxName)
		target.Conflict = fmt.Sprintf("Branch %q produces the same image tag %q. Rename one of the branches.", other, target.Tag)
	default:
		p.tags[target.Tag] = target.Ref
	}
	p.branches[target.Ref] = len(p.targets)
	p.targets = append(p.targets, target)
}

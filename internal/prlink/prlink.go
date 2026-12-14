// Package prlink joins kubernetes/kubernetes pull requests to the KEPs they
// implement, using the KEP reference authors put in the PR description.
package prlink

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Kind says how a PR came to be linked to a KEP.
type Kind string

const (
	// Declared is the "KEP:" line the k/k PR template asks for.
	Declared Kind = "declared"
	// Inferred is any other mention of the enhancement in the PR body.
	Inferred Kind = "inferred"
)

// PR is one merged pull request.
type PR struct {
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	MergeCommit string    `json:"merge_commit"`
	MergedAt    time.Time `json:"merged_at"`
	Files       []string  `json:"files"`
}

// Ref is one KEP a PR body points at.
type Ref struct {
	KEP  int
	Kind Kind
}

// Source lists the merged PRs that reference a KEP.
type Source interface {
	PRs(ctx context.Context, kep int) ([]PR, error)
}

var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	// The current template says "KEP: <url>". The older one said "- [KEP]: <url>".
	declaredLine = regexp.MustCompile(`(?im)^[ \t]*(?:[-*][ \t]*)?\[?KEP\]?[ \t]*:(.*)$`)
	kepRef       = regexp.MustCompile(`(?i)(?:kubernetes/enhancements/(?:issues|pull)/|kubernetes/enhancements#|kep\.k8s\.io/)(\d+)`)
)

func refsIn(text string) []int {
	var out []int
	for _, m := range kepRef.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ParseKEPRefs extracts KEP references from a PR body, sorted by number.
// HTML comments go first because the template's own example lives in one.
func ParseKEPRefs(body string) []Ref {
	body = htmlComment.ReplaceAllString(body, "")
	kinds := map[int]Kind{}
	for _, n := range refsIn(body) {
		kinds[n] = Inferred
	}
	for _, line := range declaredLine.FindAllStringSubmatch(body, -1) {
		for _, n := range refsIn(line[1]) {
			kinds[n] = Declared
		}
	}
	out := make([]Ref, 0, len(kinds))
	for n, k := range kinds {
		out = append(out, Ref{KEP: n, Kind: k})
	}
	slices.SortFunc(out, func(a, b Ref) int { return cmp.Compare(a.KEP, b.KEP) })
	return out
}

// kindFor reports how a PR references kep, or "" when it does not.
func kindFor(pr PR, kep int) Kind {
	for _, r := range ParseKEPRefs(pr.Body) {
		if r.KEP == kep {
			return r.Kind
		}
	}
	return ""
}

// SurfaceFile is one file a KEP's PRs changed.
type SurfaceFile struct {
	Path   string
	Source Kind
	PRs    []int
}

// Surface is the union of files changed by the PRs that reference kep. A file
// reached through any declared PR counts as declared.
func Surface(prs []PR, kep int) []SurfaceFile {
	byPath := map[string]*SurfaceFile{}
	for _, pr := range prs {
		kind := kindFor(pr, kep)
		if kind == "" {
			continue
		}
		for _, path := range pr.Files {
			f, ok := byPath[path]
			if !ok {
				f = &SurfaceFile{Path: path, Source: kind}
				byPath[path] = f
			}
			if kind == Declared {
				f.Source = Declared
			}
			f.PRs = append(f.PRs, pr.Number)
		}
	}
	out := make([]SurfaceFile, 0, len(byPath))
	for _, f := range byPath {
		slices.Sort(f.PRs)
		f.PRs = slices.Compact(f.PRs)
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b SurfaceFile) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

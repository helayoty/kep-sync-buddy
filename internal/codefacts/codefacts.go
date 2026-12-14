// Package codefacts reads the code and docs files a run sends to the model,
// and answers structural questions about Go files without a model.
package codefacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Limits bound what one KEP may send. Zero means no limit.
type Limits struct {
	PerFile int
	Total   int
}

// DefaultLimits keep a typical KEP well inside a 1M token context.
var DefaultLimits = Limits{PerFile: 200 << 10, Total: 1200 << 10}

// File is one input with its lines kept for citation checks.
type File struct {
	Path  string
	Lines []string
}

// Numbered renders the file as "<line>\t<text>" rows, the form the model cites.
func (f File) Numbered() string {
	var b strings.Builder
	for i, line := range f.Lines {
		fmt.Fprintf(&b, "%d\t%s\n", i+1, line)
	}
	return b.String()
}

// Bytes is the size of the file's text.
func (f File) Bytes() int {
	n := 0
	for _, line := range f.Lines {
		n += len(line) + 1
	}
	return n
}

// Skipped records an input that was left out or cut, and why. Nothing is
// dropped without one of these, so a report can say what the model never saw.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// generated lists path fragments of files no person wrote. They carry no
// design intent and are large, so they are left out.
var generated = []string{"zz_generated.", "generated.pb.go", "generated.proto", "/vendor/", "api/openapi-spec/", "api/api-rules/", "/testdata/"}

func isGenerated(path string) bool {
	p := "/" + path
	return slices.ContainsFunc(generated, func(frag string) bool { return strings.Contains(p, frag) })
}

// Read loads paths relative to root, in the given order, within lim.
func Read(root string, paths []string, lim Limits) ([]File, []Skipped) {
	var (
		files   []File
		skipped []Skipped
		total   int
	)
	for _, path := range paths {
		if isGenerated(path) {
			skipped = append(skipped, Skipped{path, "generated or vendored file"})
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			skipped = append(skipped, Skipped{path, "not present at this commit"})
			continue
		case err != nil:
			skipped = append(skipped, Skipped{path, err.Error()})
			continue
		case bytes.IndexByte(raw, 0) >= 0:
			skipped = append(skipped, Skipped{path, "binary file"})
			continue
		}
		if lim.Total > 0 && total >= lim.Total {
			skipped = append(skipped, Skipped{path, fmt.Sprintf("total input limit of %d bytes reached", lim.Total)})
			continue
		}
		budget := len(raw)
		if lim.PerFile > 0 {
			budget = min(budget, lim.PerFile)
		}
		if lim.Total > 0 {
			budget = min(budget, lim.Total-total)
		}
		if budget < len(raw) {
			// Cut at a line boundary so every line the model sees is whole.
			cut := bytes.LastIndexByte(raw[:budget], '\n')
			raw = raw[:max(cut, 0)]
			if len(raw) == 0 {
				skipped = append(skipped, Skipped{path, "no whole line fits the remaining input limit"})
				continue
			}
			skipped = append(skipped, Skipped{path, fmt.Sprintf("truncated to the first %d bytes", len(raw))})
		}
		f := File{Path: path, Lines: strings.Split(strings.TrimRight(string(raw), "\n"), "\n")}
		total += len(raw)
		files = append(files, f)
	}
	return files, skipped
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// Diff returns the changes to paths between two refs. It returns "" unless
// both refs are given.
func Diff(ctx context.Context, root, base, head string, paths []string) (string, error) {
	if base == "" || head == "" || len(paths) == 0 {
		return "", nil
	}
	return git(ctx, root, append([]string{"diff", base + ".." + head, "--"}, paths...)...)
}

// HeadCommit returns the checked-out commit, or "" when root is not a git checkout.
func HeadCommit(ctx context.Context, root string) string {
	out, err := git(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

const (
	docsRoot = "content/en/docs"
	// gateRefDir holds one generated page per feature gate. Those pages are
	// metadata, which the deterministic checks cover.
	gateRefDir = docsRoot + "/reference/command-line-tools-reference/feature-gates/"
)

// generatedPage reports whether the front matter marks a page as generated.
// The API and metrics references carry this, and prose review of them would
// only restate the code they were generated from.
func generatedPage(raw []byte) bool {
	rest, ok := bytes.CutPrefix(raw, []byte("---\n"))
	if !ok {
		return false
	}
	front, _, ok := bytes.Cut(rest, []byte("\n---"))
	if !ok {
		return false
	}
	for line := range bytes.Lines(front) {
		if string(bytes.TrimSpace(line)) == "auto_generated: true" {
			return true
		}
	}
	return false
}

// DocsPages lists the English docs pages that mention any term, relative to
// the website root and sorted. Pages past max are returned as skipped.
func DocsPages(websiteRoot string, terms []string, max int) ([]string, []Skipped, error) {
	if len(terms) == 0 {
		return nil, nil, nil
	}
	var pages []string
	var skipped []Skipped
	base := filepath.Join(websiteRoot, filepath.FromSlash(docsRoot))
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}
		rel, err := filepath.Rel(websiteRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, gateRefDir) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(terms, func(t string) bool { return bytes.Contains(raw, []byte(t)) }) {
			return nil
		}
		if generatedPage(raw) {
			skipped = append(skipped, Skipped{rel, "generated reference page, which is checked by regenerating it"})
			return nil
		}
		pages = append(pages, rel)
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("scan docs: %w", err)
	}
	slices.Sort(pages)
	if max > 0 && len(pages) > max {
		for _, p := range pages[max:] {
			skipped = append(skipped, Skipped{p, fmt.Sprintf("more than %d docs pages matched", max)})
		}
		pages = pages[:max]
	}
	return pages, skipped, nil
}

// Package kep loads one KEP from a kubernetes/enhancements checkout.
package kep

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	metaFile   = "kep.yaml"
	readmeFile = "README.md"
)

// number accepts kep-number written as an integer or as a quoted string.
type number int

func (n *number) UnmarshalYAML(node *yaml.Node) error {
	v, err := strconv.Atoi(strings.TrimSpace(node.Value))
	if err != nil {
		return fmt.Errorf("kep-number %q is not a number", node.Value)
	}
	*n = number(v)
	return nil
}

// Milestone holds the release each stage was, or is, targeted at.
type Milestone struct {
	Alpha  string `yaml:"alpha"`
	Beta   string `yaml:"beta"`
	Stable string `yaml:"stable"`
}

// Meta is the subset of kep.yaml the tool reads.
type Meta struct {
	Number          int
	Title           string
	OwningSIG       string
	Stage           string
	Status          string
	LatestMilestone string
	Milestone       Milestone
	FeatureGates    []string
	Metrics         []string
}

type rawMeta struct {
	Number          number    `yaml:"kep-number"`
	Title           string    `yaml:"title"`
	OwningSIG       string    `yaml:"owning-sig"`
	Stage           string    `yaml:"stage"`
	Status          string    `yaml:"status"`
	LatestMilestone string    `yaml:"latest-milestone"`
	Milestone       Milestone `yaml:"milestone"`
	FeatureGates    []struct {
		Name string `yaml:"name"`
	} `yaml:"feature-gates"`
	Metrics []string `yaml:"metrics"`
}

// ReadMeta parses the kep.yaml in dir.
func ReadMeta(dir string) (Meta, error) {
	path := filepath.Join(dir, metaFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, err
	}
	var r rawMeta
	if err := yaml.Unmarshal(raw, &r); err != nil {
		return Meta{}, fmt.Errorf("parse %s: %w", path, err)
	}
	m := Meta{
		Number:          int(r.Number),
		Title:           r.Title,
		OwningSIG:       r.OwningSIG,
		Stage:           r.Stage,
		Status:          r.Status,
		LatestMilestone: r.LatestMilestone,
		Milestone:       r.Milestone,
		Metrics:         r.Metrics,
	}
	for _, g := range r.FeatureGates {
		if g.Name != "" {
			m.FeatureGates = append(m.FeatureGates, g.Name)
		}
	}
	return m, nil
}

// Section is one heading's span in the README. Lines are 1-based and End is
// the last line before the next heading of the same or a higher level.
type Section struct {
	Path  []string
	Level int
	Start int
	End   int
}

// KEP is a loaded proposal. ReadmePath is relative to the enhancements root
// and is the name citations use.
type KEP struct {
	Meta
	Dir        string
	ReadmePath string
	Lines      []string
	Sections   []Section
}

// Find returns the directory of KEP n, relative to the enhancements root.
func Find(enhRoot string, n int) (string, error) {
	matches, err := filepath.Glob(filepath.Join(enhRoot, "keps", "*", fmt.Sprintf("%d-*", n)))
	if err != nil {
		return "", err
	}
	var dirs []string
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && st.IsDir() {
			dirs = append(dirs, m)
		}
	}
	switch len(dirs) {
	case 0:
		return "", fmt.Errorf("KEP-%d: no directory under %s", n, filepath.Join(enhRoot, "keps"))
	case 1:
		rel, err := filepath.Rel(enhRoot, dirs[0])
		return filepath.ToSlash(rel), err
	}
	return "", fmt.Errorf("KEP-%d: %d directories match, want one", n, len(dirs))
}

// Load reads kep.yaml and README.md for KEP n.
func Load(enhRoot string, n int) (*KEP, error) {
	dir, err := Find(enhRoot, n)
	if err != nil {
		return nil, err
	}
	abs := filepath.Join(enhRoot, filepath.FromSlash(dir))
	meta, err := ReadMeta(abs)
	if err != nil {
		return nil, fmt.Errorf("KEP-%d: %w", n, err)
	}
	if meta.Number == 0 {
		meta.Number = n
	}
	raw, err := os.ReadFile(filepath.Join(abs, readmeFile))
	if err != nil {
		return nil, fmt.Errorf("KEP-%d: %w", n, err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	return &KEP{
		Meta:       meta,
		Dir:        dir,
		ReadmePath: dir + "/" + readmeFile,
		Lines:      lines,
		Sections:   SplitSections(lines),
	}, nil
}

// SplitSections finds ATX headings and their spans. Headings inside fenced
// code blocks are shell comments or sample markdown, so they are skipped.
func SplitSections(lines []string) []Section {
	var (
		out   []Section
		stack []int // indexes into out of the open ancestors
		fence string
	)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if marker := fenceMarker(trimmed); marker != "" {
			switch {
			case fence == "":
				fence = marker
			case strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		level, title := heading(line)
		if level == 0 {
			continue
		}
		for len(stack) > 0 && out[stack[len(stack)-1]].Level >= level {
			out[stack[len(stack)-1]].End = i
			stack = stack[:len(stack)-1]
		}
		path := make([]string, 0, len(stack)+1)
		for _, idx := range stack {
			path = append(path, out[idx].Path[len(out[idx].Path)-1])
		}
		out = append(out, Section{Path: append(path, title), Level: level, Start: i + 1})
		stack = append(stack, len(out)-1)
	}
	for _, idx := range stack {
		out[idx].End = len(lines)
	}
	return out
}

func fenceMarker(trimmed string) string {
	for _, ch := range []string{"`", "~"} {
		if strings.HasPrefix(trimmed, strings.Repeat(ch, 3)) {
			n := len(trimmed) - len(strings.TrimLeft(trimmed, ch))
			return strings.Repeat(ch, n)
		}
	}
	return ""
}

func heading(line string) (int, string) {
	level := len(line) - len(strings.TrimLeft(line, "#"))
	if level == 0 || level > 6 || len(line) == level || line[level] != ' ' {
		return 0, ""
	}
	return level, strings.TrimSpace(strings.TrimRight(strings.TrimSpace(line[level:]), "#"))
}

// SectionAt names the innermost section holding a line, as "A > B".
func (k *KEP) SectionAt(line int) string {
	best := -1
	for i, s := range k.Sections {
		if s.Start <= line && line <= s.End && (best < 0 || s.Level >= k.Sections[best].Level) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	return strings.Join(k.Sections[best].Path, " > ")
}

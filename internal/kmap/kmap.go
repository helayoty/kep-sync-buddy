// Package kmap is the knowledge map, one reviewed YAML file per KEP. It holds
// what earlier runs learned, so a later run starts from it and reports only
// what is new.
package kmap

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/helayoty/kep-sync-buddy/internal/codefacts"
	"github.com/helayoty/kep-sync-buddy/internal/prlink"
)

// SurfaceEntry is one code file that belongs to the KEP.
type SurfaceEntry struct {
	Path    string   `yaml:"path"`
	Symbols []string `yaml:"symbols,omitempty"`
	Source  string   `yaml:"source"`
	PRs     []int    `yaml:"prs,omitempty,flow"`
}

// DocPage is one docs page that describes the feature.
type DocPage struct {
	Path   string `yaml:"path"`
	Source string `yaml:"source"`
}

// Evidence is a verified code citation.
type Evidence struct {
	Path  string `yaml:"path"`
	Line  int    `yaml:"line"`
	Quote string `yaml:"quote"`
}

// Claim is a statement from a written source with its last verdict, or, in
// Map.Findings, behavior that no statement covers.
type Claim struct {
	ID              string     `yaml:"id"`
	Source          string     `yaml:"source,omitempty"`
	Doc             string     `yaml:"doc,omitempty"`
	Section         string     `yaml:"section,omitempty"`
	Line            int        `yaml:"line,omitempty"`
	Quote           string     `yaml:"quote,omitempty"`
	Kind            string     `yaml:"kind"`
	Text            string     `yaml:"text"`
	Verdict         string     `yaml:"verdict"`
	Evidence        []Evidence `yaml:"evidence,omitempty"`
	FirstSeen       string     `yaml:"first_seen"`
	Dismissed       bool       `yaml:"dismissed,omitempty"`
	DismissedReason string     `yaml:"dismissed_reason,omitempty"`
}

// Map is the stored knowledge for one KEP.
type Map struct {
	KEP         int            `yaml:"kep"`
	UpdatedAt   string         `yaml:"updated_at,omitempty"`
	CodeSurface []SurfaceEntry `yaml:"code_surface,omitempty"`
	DocsPages   []DocPage      `yaml:"docs_pages,omitempty"`
	Claims      []Claim        `yaml:"claims,omitempty"`
	Findings    []Claim        `yaml:"findings,omitempty"`
}

// ID derives a stable identity from what a claim says, so the same claim
// found by a later run lands on the same entry.
func ID(source, kind, text string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(text), " "))
	sum := sha256.Sum256([]byte(source + "\x00" + kind + "\x00" + norm))
	return hex.EncodeToString(sum[:6])
}

// BesideKEP is the map's file name when it lives in the KEP's own directory
// in kubernetes/enhancements, where the KEP's approvers review it.
const BesideKEP = "drift.yaml"

// File is the map's path when maps are collected in one directory.
func File(dir string, kep int) string {
	return filepath.Join(dir, fmt.Sprintf("kep-%d.yaml", kep))
}

// Load reads a KEP's map from path. A missing file is an empty map, which is
// the state before the first run.
func Load(path string, kep int) (*Map, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Map{KEP: kep}, nil
	}
	if err != nil {
		return nil, err
	}
	m := &Map{}
	if err := yaml.Unmarshal(raw, m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if m.KEP != kep {
		return nil, fmt.Errorf("%s holds KEP-%d, want KEP-%d", path, m.KEP, kep)
	}
	return m, nil
}

func (m *Map) sort() {
	slices.SortFunc(m.CodeSurface, func(a, b SurfaceEntry) int { return cmp.Compare(a.Path, b.Path) })
	slices.SortFunc(m.DocsPages, func(a, b DocPage) int { return cmp.Compare(a.Path, b.Path) })
	byID := func(a, b Claim) int { return cmp.Compare(a.ID, b.ID) }
	slices.SortFunc(m.Claims, byID)
	slices.SortFunc(m.Findings, byID)
}

// Save writes the map with a stable order, so a review diff shows only real
// changes. The write goes through a temp file to keep a crash from leaving
// half a map.
func (m *Map) Save(path string) error {
	m.sort()
	raw, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".drift-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Recheck drops surface entries the code no longer backs, and returns a line
// for each thing dropped. It needs no model, which keeps stored knowledge
// from outliving the code it describes.
func (m *Map) Recheck(kkRoot string) []string {
	var stale []string
	kept := m.CodeSurface[:0]
	for _, e := range m.CodeSurface {
		if _, err := os.Stat(filepath.Join(kkRoot, filepath.FromSlash(e.Path))); err != nil {
			stale = append(stale, e.Path+" (file removed)")
			continue
		}
		symbols := e.Symbols[:0]
		for _, s := range e.Symbols {
			if codefacts.SymbolPresent(kkRoot, e.Path, s) {
				symbols = append(symbols, s)
			} else {
				stale = append(stale, e.Path+"#"+s+" (symbol removed)")
			}
		}
		e.Symbols = symbols
		kept = append(kept, e)
	}
	m.CodeSurface = kept
	return stale
}

func (m *Map) surface(path string) *SurfaceEntry {
	for i := range m.CodeSurface {
		if m.CodeSurface[i].Path == path {
			return &m.CodeSurface[i]
		}
	}
	m.CodeSurface = append(m.CodeSurface, SurfaceEntry{Path: path, Source: string(prlink.Inferred)})
	return &m.CodeSurface[len(m.CodeSurface)-1]
}

// AddSurface folds the files of newly seen PRs into the map.
func (m *Map) AddSurface(files []prlink.SurfaceFile) {
	for _, f := range files {
		e := m.surface(f.Path)
		if f.Source == prlink.Declared {
			e.Source = string(prlink.Declared)
		}
		e.PRs = append(e.PRs, f.PRs...)
		slices.Sort(e.PRs)
		e.PRs = slices.Compact(e.PRs)
	}
}

// AddSymbol records a symbol that verified evidence points at.
func (m *Map) AddSymbol(path, symbol string) {
	if symbol == "" {
		return
	}
	e := m.surface(path)
	if !slices.Contains(e.Symbols, symbol) {
		e.Symbols = append(e.Symbols, symbol)
		slices.Sort(e.Symbols)
	}
}

// SurfacePaths lists the code files of the KEP, sorted.
func (m *Map) SurfacePaths() []string {
	out := make([]string, 0, len(m.CodeSurface))
	for _, e := range m.CodeSurface {
		out = append(out, e.Path)
	}
	slices.Sort(out)
	return out
}

// SetDocsPages replaces the docs pages found by this run's scan.
func (m *Map) SetDocsPages(paths []string, source string) {
	m.DocsPages = m.DocsPages[:0]
	for _, p := range paths {
		m.DocsPages = append(m.DocsPages, DocPage{Path: p, Source: source})
	}
}

// KnownTexts lists stored claim texts for one written source, so the model
// can reuse them and keep claim identities stable.
func (m *Map) KnownTexts(source string) []string {
	var out []string
	for _, c := range m.Claims {
		if c.Source == source {
			out = append(out, c.Text)
		}
	}
	slices.Sort(out)
	return out
}

// Lookup finds a stored claim or finding by id.
func (m *Map) Lookup(id string) (Claim, bool) {
	for _, list := range [][]Claim{m.Claims, m.Findings} {
		for _, c := range list {
			if c.ID == id {
				return c, true
			}
		}
	}
	return Claim{}, false
}

func merge(stored, incoming []Claim, runID string, changed *[]string) []Claim {
	index := make(map[string]int, len(stored))
	for i, c := range stored {
		index[c.ID] = i
	}
	for _, c := range incoming {
		i, ok := index[c.ID]
		if !ok {
			c.FirstSeen = runID
			index[c.ID] = len(stored)
			stored = append(stored, c)
			*changed = append(*changed, c.ID)
			continue
		}
		old := stored[i]
		if old.Verdict != c.Verdict {
			*changed = append(*changed, c.ID)
		}
		// A person's dismissal and the first sighting outlive every later run.
		c.FirstSeen, c.Dismissed, c.DismissedReason = old.FirstSeen, old.Dismissed, old.DismissedReason
		stored[i] = c
	}
	return stored
}

// Merge stores this run's claims and findings. It returns the ids that are
// new or whose verdict changed, sorted. Entries a run did not mention stay,
// since a model that skips a claim has not refuted it.
func (m *Map) Merge(claims, findings []Claim, runID string) []string {
	var changed []string
	m.Claims = merge(m.Claims, claims, runID, &changed)
	m.Findings = merge(m.Findings, findings, runID, &changed)
	m.sort()
	slices.Sort(changed)
	return slices.Compact(changed)
}

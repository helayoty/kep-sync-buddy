package kmap

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/helayoty/kep-sync-buddy/internal/prlink"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	empty, err := Load(File(dir, 6276), 6276)
	if err != nil || empty.KEP != 6276 || len(empty.Claims) != 0 {
		t.Fatalf("Load of a missing file = %+v, %v", empty, err)
	}

	m := &Map{
		KEP:       6276,
		UpdatedAt: "abc123",
		CodeSurface: []SurfaceEntry{
			{Path: "pkg/b.go", Source: "inferred", PRs: []int{2}},
			{Path: "pkg/a.go", Symbols: []string{"f"}, Source: "declared", PRs: []int{1, 2}},
		},
		DocsPages: []DocPage{{Path: "content/en/docs/x.md", Source: "inferred"}},
		Claims: []Claim{{
			ID: "bbb", Source: "kep", Doc: "keps/x/README.md", Section: "Design", Line: 4, Quote: "q",
			Kind: "behavior", Text: "t", Verdict: "contradicted",
			Evidence:  []Evidence{{Path: "pkg/a.go", Line: 9, Quote: "func f()"}},
			FirstSeen: "run1", Dismissed: true, DismissedReason: "intended",
		}, {ID: "aaa", Kind: "api", Text: "u", Verdict: "in-sync", FirstSeen: "run1"}},
		Findings: []Claim{{ID: "ccc", Kind: "validation", Text: "v", Verdict: "code-ahead", FirstSeen: "run1"}},
	}
	if err := m.Save(File(dir, 6276)); err != nil {
		t.Fatal(err)
	}
	got, err := Load(File(dir, 6276), 6276)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, m) {
		t.Errorf("round trip changed the map\n got %+v\nwant %+v", got, m)
	}
	if got.CodeSurface[0].Path != "pkg/a.go" || got.Claims[0].ID != "aaa" {
		t.Error("Save did not sort entries")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("Save left %d files, want only the map", len(entries))
	}
	if _, err := Load(File(dir, 6276), 6276); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(File(dir, 6276), File(dir, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(File(dir, 1), 1); err == nil {
		t.Error("a map filed under the wrong KEP loaded without error")
	}
}

func TestRecheck(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package a\n\nfunc kept() {}\n\ntype T struct{}\n\nfunc (t *T) Method() {}\n")
	write("notes.md", "the retry budget is ten\n")

	m := &Map{KEP: 1, CodeSurface: []SurfaceEntry{
		{Path: "a.go", Symbols: []string{"T.Method", "kept", "removed"}},
		{Path: "gone.go", Symbols: []string{"x"}},
		{Path: "notes.md", Symbols: []string{"retry budget", "absent phrase"}},
	}}
	stale := m.Recheck(root)

	wantStale := []string{"a.go#removed (symbol removed)", "gone.go (file removed)", "notes.md#absent phrase (symbol removed)"}
	if !reflect.DeepEqual(stale, wantStale) {
		t.Errorf("stale = %q, want %q", stale, wantStale)
	}
	want := []SurfaceEntry{
		{Path: "a.go", Symbols: []string{"T.Method", "kept"}},
		{Path: "notes.md", Symbols: []string{"retry budget"}},
	}
	if !reflect.DeepEqual(m.CodeSurface, want) {
		t.Errorf("surface = %+v, want %+v", m.CodeSurface, want)
	}
}

func TestMerge(t *testing.T) {
	id := ID("kep", "behavior", "Alpha only uses objects it owns")
	if id != ID("kep", "behavior", "  alpha only uses   objects it OWNS ") {
		t.Error("ID is not stable under case and spacing")
	}
	if id == ID("docs", "behavior", "Alpha only uses objects it owns") {
		t.Error("ID does not separate written sources")
	}

	m := &Map{KEP: 1}
	claim := Claim{ID: id, Kind: "behavior", Text: "x", Verdict: "contradicted"}
	if got := m.Merge([]Claim{claim}, []Claim{{ID: "f1", Verdict: "code-ahead"}}, "run1"); !reflect.DeepEqual(got, []string{id, "f1"}) && !reflect.DeepEqual(got, []string{"f1", id}) {
		t.Fatalf("first merge changed = %v", got)
	}
	m.Claims[0].Dismissed, m.Claims[0].DismissedReason = true, "intended"

	if got := m.Merge([]Claim{claim}, nil, "run2"); len(got) != 0 {
		t.Errorf("an unchanged claim was reported again: %v", got)
	}
	c, _ := m.Lookup(id)
	if c.FirstSeen != "run1" || !c.Dismissed || c.DismissedReason != "intended" {
		t.Errorf("merge lost stored state: %+v", c)
	}
	if _, ok := m.Lookup("f1"); !ok {
		t.Error("a finding the second run did not mention was dropped")
	}

	claim.Verdict = "in-sync"
	if got := m.Merge([]Claim{claim}, nil, "run3"); !reflect.DeepEqual(got, []string{id}) {
		t.Errorf("a verdict change was not flagged: %v", got)
	}
}

func TestSurfaceHelpers(t *testing.T) {
	m := &Map{KEP: 1}
	m.AddSurface([]prlink.SurfaceFile{{Path: "b.go", Source: prlink.Inferred, PRs: []int{2}}})
	m.AddSurface([]prlink.SurfaceFile{{Path: "b.go", Source: prlink.Declared, PRs: []int{1, 2}}, {Path: "a.go", Source: prlink.Inferred, PRs: []int{3}}})
	m.AddSymbol("b.go", "f")
	m.AddSymbol("b.go", "f")
	m.AddSymbol("b.go", "")

	if got := m.SurfacePaths(); !reflect.DeepEqual(got, []string{"a.go", "b.go"}) {
		t.Errorf("SurfacePaths = %v", got)
	}
	want := SurfaceEntry{Path: "b.go", Symbols: []string{"f"}, Source: "declared", PRs: []int{1, 2}}
	if !reflect.DeepEqual(m.CodeSurface[0], want) {
		t.Errorf("entry = %+v, want %+v", m.CodeSurface[0], want)
	}
}

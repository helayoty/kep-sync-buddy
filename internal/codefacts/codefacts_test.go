package codefacts

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	kk      = "../../testdata/kk"
	website = "../../testdata/website"
	manager = "pkg/controller/deployment/deployment_scheduling_manager.go"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadReportsEverythingLeftOut(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.go", "line one\nline two\nline three\n")
	write(t, dir, "b.go", "bbbb\n")
	write(t, dir, "c.go", "cccc\n")
	write(t, dir, "bin.dat", "a\x00b")
	write(t, dir, "zz_generated.deepcopy.go", "package x\n")

	paths := []string{"a.go", "missing.go", "bin.dat", "zz_generated.deepcopy.go", "b.go", "c.go"}
	files, skipped := Read(dir, paths, Limits{PerFile: 20, Total: 22})

	if len(files) != 2 || files[0].Path != "a.go" || files[1].Path != "b.go" {
		t.Fatalf("files = %+v", files)
	}
	if want := []string{"line one", "line two"}; !reflect.DeepEqual(files[0].Lines, want) {
		t.Errorf("a.go lines = %q, want %q (cut at a line boundary)", files[0].Lines, want)
	}
	if got, want := files[0].Numbered(), "1\tline one\n2\tline two\n"; got != want {
		t.Errorf("Numbered() = %q, want %q", got, want)
	}
	reasons := map[string]string{}
	for _, s := range skipped {
		reasons[s.Path] = s.Reason
	}
	for path, frag := range map[string]string{
		"a.go":                     "truncated",
		"missing.go":               "not present",
		"bin.dat":                  "binary",
		"zz_generated.deepcopy.go": "generated",
		"c.go":                     "total input limit",
	} {
		if !strings.Contains(reasons[path], frag) {
			t.Errorf("skipped[%s] = %q, want it to mention %q", path, reasons[path], frag)
		}
	}
	if len(skipped) != 5 {
		t.Errorf("skipped = %+v, want 5 entries", skipped)
	}
}

func TestDocsPages(t *testing.T) {
	pages, skipped, err := DocsPages(website, []string{"WorkloadWithDeployment"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	// The per-gate page and the generated API reference also name the gate.
	// The first stays out, and the second is reported as skipped.
	want := []string{"content/en/docs/concepts/workloads/controllers/deployment.md"}
	if !reflect.DeepEqual(pages, want) {
		t.Errorf("DocsPages = %v, want %v", pages, want)
	}
	const generated = "content/en/docs/reference/kubernetes-api/apps/deployment-v1.md"
	if len(skipped) != 1 || skipped[0].Path != generated {
		t.Errorf("skipped = %+v, want only %s", skipped, generated)
	}
	if pages, _, _ := DocsPages(website, nil, 5); pages != nil {
		t.Errorf("no terms gave %v", pages)
	}
}

func TestDocsPagesCap(t *testing.T) {
	dir := t.TempDir()
	docs := filepath.Join(dir, "content", "en", "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"c.md", "a.md", "b.md"} {
		write(t, docs, name, "uses MyGate")
	}
	pages, skipped, err := DocsPages(dir, []string{"MyGate"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"content/en/docs/a.md", "content/en/docs/b.md"}; !reflect.DeepEqual(pages, want) {
		t.Errorf("pages = %v, want %v", pages, want)
	}
	if len(skipped) != 1 || skipped[0].Path != "content/en/docs/c.md" {
		t.Errorf("skipped = %+v", skipped)
	}
}

func TestGoSymbols(t *testing.T) {
	decls, err := GoDecls(filepath.Join(kk, manager))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range decls {
		names = append(names, d.Name)
	}
	want := []string{"workloadNameAnnotation", "groupTemplateAnnotation", "schedulingManager", "hasDelegatedPodGroup", "schedulingManager.syncWorkload", "schedulingManager.createWorkload"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("decl names = %v, want %v", names, want)
	}
	for _, d := range decls {
		if d.Name == "hasDelegatedPodGroup" {
			if got := EnclosingSymbol(kk, manager, d.Start+1); got != d.Name {
				t.Errorf("EnclosingSymbol = %q", got)
			}
		}
	}
	if !SymbolPresent(kk, manager, "schedulingManager.syncWorkload") || SymbolPresent(kk, manager, "gone") {
		t.Error("SymbolPresent gave a wrong answer for a Go file")
	}
	if EnclosingSymbol(website, "content/en/docs/tasks/unrelated.md", 1) != "" {
		t.Error("a markdown file has no enclosing symbol")
	}
	if !SymbolPresent(website, "content/en/docs/tasks/unrelated.md", "gang scheduling") {
		t.Error("text fallback did not find a present string")
	}
}

func TestGitHelpersOutsideACheckout(t *testing.T) {
	dir := t.TempDir()
	if got := HeadCommit(context.Background(), dir); got != "" {
		t.Errorf("HeadCommit = %q, want empty outside a checkout", got)
	}
	if diff, err := Diff(context.Background(), dir, "", "", []string{"a.go"}); diff != "" || err != nil {
		t.Errorf("Diff without refs = %q, %v", diff, err)
	}
}

func TestMetricFiles(t *testing.T) {
	const want = "pkg/controller/deployment/metrics/metrics.go"
	tests := []struct {
		name  string
		names []string
		want  []string
	}{
		{name: "name without its subsystem", names: []string{"deployment_workload_sync_total"}, want: []string{want}},
		{name: "exact literal", names: []string{"workload_sync_total"}, want: []string{want}},
		{name: "a bare word tail does not match", names: []string{"something_deployment"}},
		{name: "unknown metric", names: []string{"scheduler_pending_pods"}},
		{name: "no metrics"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MetricFiles(kk, tt.names)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MetricFiles(%v) = %v, want %v", tt.names, got, tt.want)
			}
		})
	}
}

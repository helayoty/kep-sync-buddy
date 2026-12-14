package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/helayoty/kep-sync-buddy/internal/llm"
)

const (
	enh = "../../testdata/enhancements"
	kk  = "../../testdata/kk"
	prs = "../../testdata/prs.json"
)

func exec(t *testing.T, newClient clientFactory, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(context.Background(), args, &out, &errOut, newClient)
	return code, out.String(), errOut.String()
}

func noClient(t *testing.T) clientFactory {
	return func(string) llm.Client {
		t.Error("the model client was built")
		return nil
	}
}

func TestDryRun(t *testing.T) {
	maps, out := t.TempDir(), t.TempDir()
	code, stdout, stderr := exec(t, noClient(t), "align",
		"--enhancements", enh, "--kk", kk, "--kep", "6276", "--phase", "code-freeze",
		"--prs", prs, "--map-dir", maps, "--out", out, "--dry-run")
	if code != exitOK {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	for _, want := range []string{"KEP-6276 would send 1 call(s)", "deployment_scheduling_manager.go", "README.md", "not sent in full: pkg/controller/deployment/zz_generated.deepcopy.go"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if entries, _ := os.ReadDir(maps); len(entries) != 0 {
		t.Error("a dry run wrote a knowledge map")
	}
	if _, err := os.Stat(filepath.Join(out, "findings.json")); err != nil {
		t.Error(err)
	}
}

func TestMilestoneDryRun(t *testing.T) {
	code, stdout, stderr := exec(t, noClient(t), "align",
		"--enhancements", enh, "--kk", kk, "--milestone", "v1.37", "--phase", "kep-freeze",
		"--map-dir", t.TempDir(), "--out", t.TempDir(), "--dry-run")
	if code != exitOK || !strings.Contains(stdout, "KEP-5547 would send") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRealRunUsesTheFactory(t *testing.T) {
	fake := &llm.Fake{Results: map[int]map[string]llm.Result{5547: {llm.SourceKEP: {}}}}
	var model string
	out := t.TempDir()
	code, stdout, stderr := exec(t, func(m string) llm.Client { model = m; return fake }, "align",
		"--enhancements", enh, "--kk", kk, "--kep", "5547", "--phase", "code-freeze",
		"--map-dir", t.TempDir(), "--out", out, "--model", "claude-sonnet-5-5")
	if code != exitOK {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	if model != "claude-sonnet-5-5" || len(fake.Requests) != 1 {
		t.Errorf("model %q, %d requests", model, len(fake.Requests))
	}
	if !strings.Contains(stdout, "KEP-5547 0 new finding(s)") {
		t.Errorf("stdout = %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(out, "kep-5547.md")); err != nil {
		t.Error(err)
	}
}

func TestExitCodes(t *testing.T) {
	base := []string{"align", "--enhancements", enh, "--kk", kk, "--map-dir", "m", "--out", "o", "--dry-run"}
	with := func(extra ...string) []string { return append(append([]string{}, base...), extra...) }
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"no command", nil, exitUsage},
		{"unknown command", []string{"check"}, exitUsage},
		{"help", []string{"help"}, exitOK},
		{"align help", []string{"align", "-h"}, exitOK},
		{"unknown flag", with("--nope"), exitUsage},
		{"neither kep nor milestone", with("--phase", "code-freeze"), exitUsage},
		{"both kep and milestone", with("--phase", "code-freeze", "--kep", "6276", "--milestone", "v1.38"), exitUsage},
		{"missing phase", with("--kep", "6276"), exitUsage},
		{"bad phase", with("--kep", "6276", "--phase", "post-release"), exitUsage},
		{"bad kep list", with("--kep", "abc", "--phase", "code-freeze"), exitUsage},
		{"prs and github", with("--kep", "6276", "--phase", "code-freeze", "--prs", prs, "--github"), exitUsage},
		{"base without head", with("--kep", "6276", "--phase", "code-freeze", "--base", "v1.37.0"), exitUsage},
		{"stray argument", with("--kep", "6276", "--phase", "code-freeze", "extra"), exitUsage},
		{"missing required dir flag", []string{"align", "--kep", "6276", "--phase", "code-freeze"}, exitUsage},
		{"unknown KEP is a runtime error", with("--kep", "1", "--phase", "code-freeze"), exitRuntime},
		{"missing PR file is a runtime error", with("--kep", "6276", "--phase", "code-freeze", "--prs", "nope.json"), exitRuntime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if code, _, stderr := exec(t, noClient(t), tt.args...); code != tt.want {
				t.Errorf("exit %d, want %d (stderr %q)", code, tt.want, stderr)
			}
		})
	}
}

package align

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/helayoty/kep-sync-buddy/internal/codefacts"
	"github.com/helayoty/kep-sync-buddy/internal/kmap"
	"github.com/helayoty/kep-sync-buddy/internal/llm"
	"github.com/helayoty/kep-sync-buddy/internal/prlink"
)

const (
	enh     = "../../testdata/enhancements"
	kk      = "../../testdata/kk"
	website = "../../testdata/website"
	prsFile = "../../testdata/prs.json"

	readme    = "keps/sig-apps/6276-integrate-workload-with-deployment/README.md"
	manager   = "pkg/controller/deployment/deployment_scheduling_manager.go"
	syncGo    = "pkg/controller/deployment/sync.go"
	metricsGo = "pkg/controller/deployment/metrics/metrics.go"
	docPage   = "content/en/docs/concepts/workloads/controllers/deployment.md"
)

// cite builds a citation for the fixture line holding quote. off shifts the
// cited line, the way a model that miscounts would.
func cite(t *testing.T, root, doc, quote string, off int) llm.Citation {
	t.Helper()
	raw, err := os.ReadFile(root + "/" + doc)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, quote) {
			return llm.Citation{Doc: doc, Line: i + 1 + off, Quote: quote}
		}
	}
	t.Fatalf("%q not found in %s", quote, doc)
	return llm.Citation{}
}

const (
	ownsText       = "Alpha only uses objects the Deployment controller creates and owns."
	propagatesText = "Both delegation annotations are copied to the new ReplicaSet."
)

func kepResult(t *testing.T) llm.Result {
	owns := cite(t, enh, readme, "Alpha only uses objects it creates and owns.", 2)
	return llm.Result{
		Claims: []llm.Claim{
			{Kind: "scope", Text: ownsText, Verdict: llm.Contradicted,
				Written: owns, Code: cite(t, kk, manager, "if hasDelegatedPodGroup(annotations) {", -3)},
			{Kind: "scope", Text: "Bring-your-own PodGroup is not part of Alpha.", Verdict: llm.InSync,
				Written: cite(t, enh, readme, "schedulingGroup.podGroupName is not part of Alpha", 0)},
			{Kind: "behavior", Text: "A claim whose KEP quote does not exist.", Verdict: llm.KEPAhead,
				Written: llm.Citation{Doc: readme, Line: 9, Quote: "The controller retries forever."}},
			{Kind: "behavior", Text: "A contradiction with no code shown.", Verdict: llm.Contradicted, Written: owns},
		},
		CodeAhead: []llm.Finding{
			{Kind: "behavior", Text: propagatesText,
				Code: cite(t, kk, syncGo, "func copyDelegationAnnotations(from, to map[string]string) {", 0)},
			{Kind: "validation", Text: "Both annotations are validated as immutable.",
				Code: llm.Citation{Doc: syncGo, Line: 4, Quote: "func validateDelegationAnnotations(old, new) {"}},
		},
	}
}

func config(t *testing.T, client llm.Client) Config {
	return Config{
		EnhRoot: enh, KKRoot: kk, MapDir: t.TempDir(), Phase: llm.CodeFreeze,
		PRs: prlink.JSONFile{Path: prsFile}, Client: client,
		Limits: codefacts.DefaultLimits, RunID: "run1",
	}
}

func runOne(t *testing.T, cfg Config) KEPResult {
	t.Helper()
	res, err := Run(context.Background(), cfg, []int{6276})
	if err != nil {
		t.Fatal(err)
	}
	return res[0]
}

func TestCodeFreeze(t *testing.T) {
	fake := &llm.Fake{Results: map[int]map[string]llm.Result{6276: {llm.SourceKEP: kepResult(t)}}}
	cfg := config(t, fake)
	res := runOne(t, cfg)

	// Two fabricated citations and one contradiction without code are dropped.
	if res.RejectedCitations != 3 {
		t.Errorf("RejectedCitations = %d, want 3", res.RejectedCitations)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("Findings = %+v, want 2", res.Findings)
	}
	byVerdict := map[llm.Verdict]Finding{}
	for _, f := range res.Findings {
		byVerdict[f.Verdict] = f
	}
	c := byVerdict[llm.Contradicted]
	if c.Text != ownsText || c.Written == nil || c.Code == nil {
		t.Fatalf("contradicted finding = %+v", c)
	}
	// Citations are snapped from the model's off-by-a-few lines to the real ones.
	if want := cite(t, enh, readme, c.Written.Quote, 0); *c.Written != want {
		t.Errorf("written citation = %+v, want %+v", *c.Written, want)
	}
	if want := cite(t, kk, manager, c.Code.Quote, 0); *c.Code != want {
		t.Errorf("code citation = %+v, want %+v", *c.Code, want)
	}
	if !strings.HasSuffix(c.Section, "Design Details") {
		t.Errorf("Section = %q", c.Section)
	}
	if a := byVerdict[llm.CodeAhead]; a.Text != propagatesText || a.Written != nil || a.Code.Doc != syncGo {
		t.Errorf("code-ahead finding = %+v", a)
	}
	wantVerdicts := map[llm.Verdict]int{llm.Contradicted: 1, llm.InSync: 1, llm.CodeAhead: 1}
	if !reflect.DeepEqual(res.Verdicts, wantVerdicts) {
		t.Errorf("Verdicts = %v, want %v", res.Verdicts, wantVerdicts)
	}

	// The model saw the two PR files and the metric definition, and the report names what it did not see.
	var sent []string
	for _, d := range fake.Requests[0].Code {
		sent = append(sent, d.Name)
	}
	if want := []string{manager, metricsGo, syncGo}; !reflect.DeepEqual(sent, want) {
		t.Errorf("code sent = %v, want %v", sent, want)
	}
	if len(res.Skipped) != 2 {
		t.Errorf("Skipped = %+v, want the generated file and the removed file", res.Skipped)
	}

	m, err := kmap.Load(kmap.File(cfg.MapDir, 6276), 6276)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Claims) != 2 || len(m.Findings) != 1 {
		t.Errorf("map holds %d claims and %d findings, want 2 and 1", len(m.Claims), len(m.Findings))
	}
	symbols := map[string][]string{}
	for _, e := range m.CodeSurface {
		symbols[e.Path] = e.Symbols
		if e.Path == manager && e.Source != string(prlink.Declared) {
			t.Errorf("%s source = %q, want declared", e.Path, e.Source)
		}
	}
	if !reflect.DeepEqual(symbols[manager], []string{"schedulingManager.syncWorkload"}) || !reflect.DeepEqual(symbols[syncGo], []string{"copyDelegationAnnotations"}) {
		t.Errorf("symbols = %v", symbols)
	}

	// A second run with the same answer has nothing new to say, and it hands
	// the stored claim texts back to the model.
	cfg.RunID = "run2"
	if res := runOne(t, cfg); len(res.Findings) != 0 {
		t.Errorf("second run reported %+v", res.Findings)
	}
	if got := fake.Requests[1].KnownClaims; len(got) != 2 {
		t.Errorf("KnownClaims = %q, want the 2 stored claims", got)
	}

	// A person dismisses the contradiction. Even a changed verdict must not
	// bring it back.
	m, _ = kmap.Load(kmap.File(cfg.MapDir, 6276), 6276)
	id := kmap.ID(llm.SourceKEP, "scope", ownsText)
	for i := range m.Claims {
		if m.Claims[i].ID == id {
			m.Claims[i].Dismissed, m.Claims[i].DismissedReason = true, "delegation is intended"
		}
	}
	if err := m.Save(kmap.File(cfg.MapDir, 6276)); err != nil {
		t.Fatal(err)
	}
	changed := kepResult(t)
	changed.Claims[0].Verdict, changed.Claims[0].Code = llm.KEPAhead, llm.Citation{}
	fake.Results[6276][llm.SourceKEP] = changed
	cfg.RunID = "run3"
	if res := runOne(t, cfg); len(res.Findings) != 0 {
		t.Errorf("a dismissed claim was reported again: %+v", res.Findings)
	}
	m, _ = kmap.Load(kmap.File(cfg.MapDir, 6276), 6276)
	if c, _ := m.Lookup(id); !c.Dismissed || c.FirstSeen != "run1" || c.Verdict != string(llm.KEPAhead) {
		t.Errorf("stored claim after run3 = %+v", c)
	}
}

func TestDocsFreeze(t *testing.T) {
	docs := llm.Result{Claims: []llm.Claim{{
		Kind: "behavior", Text: "A Deployment always creates its own Workload.", Verdict: llm.Contradicted,
		Written: cite(t, website, docPage, "a Deployment always creates its own Workload", 0),
		Code:    cite(t, kk, manager, "if hasDelegatedPodGroup(annotations) {", 0),
	}}}
	fake := &llm.Fake{Results: map[int]map[string]llm.Result{6276: {llm.SourceDocs: docs, llm.SourceKEP: {}}}}
	cfg := config(t, fake)
	cfg.Phase, cfg.WebsiteRoot = llm.DocsFreeze, website
	res := runOne(t, cfg)

	if len(fake.Requests) != 2 || fake.Requests[0].Source != llm.SourceDocs || fake.Requests[1].Source != llm.SourceKEP {
		t.Fatalf("requests = %d, want docs then kep", len(fake.Requests))
	}
	if got := fake.Requests[0].Written; len(got) != 1 || got[0].Name != docPage {
		t.Errorf("docs sent = %+v", got)
	}
	if len(res.Findings) != 1 || res.Findings[0].Source != llm.SourceDocs || res.Findings[0].Written.Doc != docPage {
		t.Errorf("Findings = %+v", res.Findings)
	}
	if res.Usage.Calls != 2 {
		t.Errorf("Usage.Calls = %d, want 2", res.Usage.Calls)
	}
	m, _ := kmap.Load(kmap.File(cfg.MapDir, 6276), 6276)
	if len(m.DocsPages) != 1 || m.DocsPages[0].Path != docPage {
		t.Errorf("DocsPages = %+v", m.DocsPages)
	}

	// Without a website checkout the KEP half still runs, and the gap is reported.
	fake.Requests = nil
	cfg.WebsiteRoot, cfg.MapDir = "", t.TempDir()
	res = runOne(t, cfg)
	if len(fake.Requests) != 1 {
		t.Errorf("requests = %d, want 1", len(fake.Requests))
	}
	if !slicesContain(res.Skipped, "docs were not compared") {
		t.Errorf("Skipped = %+v, want a note that docs were not compared", res.Skipped)
	}
}

func slicesContain(skipped []codefacts.Skipped, frag string) bool {
	for _, s := range skipped {
		if strings.Contains(s.Reason, frag) {
			return true
		}
	}
	return false
}

func TestKEPFreezeBaseline(t *testing.T) {
	baseline := llm.Result{Claims: []llm.Claim{{
		Kind: "validation", Text: "spec.scheduling is immutable after creation.", Verdict: llm.Unverified,
		Written: cite(t, enh, readme, "The spec.scheduling field is immutable after creation.", 0),
	}}}
	fake := &llm.Fake{Results: map[int]map[string]llm.Result{6276: {llm.SourceKEP: baseline}}}
	cfg := config(t, fake)
	// An empty tree has neither PR files nor the definition of a promised metric.
	cfg.Phase, cfg.PRs, cfg.KKRoot = llm.KEPFreeze, nil, t.TempDir()
	res := runOne(t, cfg)

	if len(fake.Requests[0].Code) != 0 || !strings.Contains(fake.Requests[0].Prompt(), "<code/>") {
		t.Error("a KEP with no surface should send no code and say so")
	}
	if len(res.Findings) != 0 || res.Verdicts[llm.Unverified] != 1 {
		t.Errorf("result = %+v", res)
	}
	if m, _ := kmap.Load(kmap.File(cfg.MapDir, 6276), 6276); len(m.Claims) != 1 {
		t.Errorf("baseline claim was not stored: %+v", m.Claims)
	}
}

func TestDryRun(t *testing.T) {
	cfg := config(t, nil)
	cfg.DryRun = true
	res := runOne(t, cfg)
	if res.Plan == nil || res.Plan.Calls != 1 || res.Plan.EstInputTokens == 0 {
		t.Fatalf("Plan = %+v", res.Plan)
	}
	if want := []string{readme, manager, metricsGo, syncGo}; !reflect.DeepEqual(res.Plan.Files, want) {
		t.Errorf("Plan.Files = %v, want %v", res.Plan.Files, want)
	}
	if _, err := os.Stat(kmap.File(cfg.MapDir, 6276)); !os.IsNotExist(err) {
		t.Error("a dry run wrote the knowledge map")
	}
}

func TestRunStopsOnError(t *testing.T) {
	fake := &llm.Fake{}
	if _, err := Run(context.Background(), config(t, fake), []int{6276}); err == nil || !strings.Contains(err.Error(), "KEP-6276") {
		t.Errorf("err = %v, want one naming the KEP", err)
	}
	if _, err := Run(context.Background(), config(t, fake), []int{1}); err == nil {
		t.Error("an unknown KEP returned no error")
	}
}

func TestLocate(t *testing.T) {
	files := []codefacts.File{{Path: "a.go", Lines: []string{
		"func  f()   error {", "\treturn nil", "}", "", "", "", "func f() error {",
	}}}
	tests := []struct {
		name string
		c    llm.Citation
		want int
	}{
		{"exact", llm.Citation{Doc: "a.go", Line: 1, Quote: "func f() error {"}, 1},
		{"whitespace differs", llm.Citation{Doc: "a.go", Line: 1, Quote: "func f()  error {"}, 1},
		{"off by three resolves to the nearest", llm.Citation{Doc: "a.go", Line: 5, Quote: "func f() error {"}, 7},
		{"outside the window", llm.Citation{Doc: "a.go", Line: 1, Quote: "no such text here"}, 0},
		{"too short to be evidence", llm.Citation{Doc: "a.go", Line: 2, Quote: "return nil"}, 0},
		{"wrong file", llm.Citation{Doc: "b.go", Line: 1, Quote: "func f() error {"}, 0},
		{"spans two lines", llm.Citation{Doc: "a.go", Line: 1, Quote: "func f() error { return nil"}, 0},
		{"line out of range", llm.Citation{Doc: "a.go", Line: 99, Quote: "func f() error {"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := locate(files, tt.c); got != tt.want {
				t.Errorf("locate() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMapBesideKEP(t *testing.T) {
	// The default writes into the enhancements checkout, so the run gets its
	// own copy of the fixture.
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(enh)); err != nil {
		t.Fatal(err)
	}
	fake := &llm.Fake{Results: map[int]map[string]llm.Result{6276: {llm.SourceKEP: kepResult(t)}}}
	cfg := config(t, fake)
	cfg.EnhRoot, cfg.MapDir = root, ""
	runOne(t, cfg)

	path := filepath.Join(root, "keps", "sig-apps", "6276-integrate-workload-with-deployment", kmap.BesideKEP)
	m, err := kmap.Load(path, 6276)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Claims) == 0 {
		t.Errorf("no map was written beside the KEP at %s", path)
	}
}

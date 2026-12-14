// Package align runs the comparison for each KEP. It gathers the written
// source and the code, asks the model to align them, verifies every citation
// without a model, and folds the result into the knowledge map.
package align

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/helayoty/kep-sync-buddy/internal/codefacts"
	"github.com/helayoty/kep-sync-buddy/internal/kep"
	"github.com/helayoty/kep-sync-buddy/internal/kmap"
	"github.com/helayoty/kep-sync-buddy/internal/llm"
	"github.com/helayoty/kep-sync-buddy/internal/prlink"
)

// maxDocsPages bounds the docs-freeze call. Pages past it are reported.
const maxDocsPages = 12

// Config is one run's inputs.
type Config struct {
	EnhRoot     string
	KKRoot      string
	WebsiteRoot string
	MapDir      string
	Phase       llm.Phase
	Base, Head  string
	// PRs may be nil, in which case the surface comes from the map alone.
	PRs    prlink.Source
	Client llm.Client
	// DryRun stops before the model call and leaves the map untouched.
	DryRun bool
	Limits codefacts.Limits
	RunID  string
}

// Finding is one item of drift to show a person.
type Finding struct {
	ID      string        `json:"id"`
	Source  string        `json:"source"`
	Verdict llm.Verdict   `json:"verdict"`
	Kind    string        `json:"kind"`
	Text    string        `json:"text"`
	Section string        `json:"section,omitempty"`
	Written *llm.Citation `json:"written,omitempty"`
	Code    *llm.Citation `json:"code,omitempty"`
}

// Plan is what a dry run would send.
type Plan struct {
	Files           []string `json:"files"`
	EstInputTokens  int      `json:"est_input_tokens"`
	Calls           int      `json:"calls"`
	InputBytesTotal int      `json:"input_bytes"`
}

// KEPResult is the outcome for one KEP.
type KEPResult struct {
	KEP               int                 `json:"kep"`
	Title             string              `json:"title"`
	Phase             llm.Phase           `json:"phase"`
	Findings          []Finding           `json:"findings"`
	Verdicts          map[llm.Verdict]int `json:"verdicts"`
	RejectedCitations int                 `json:"rejected_citations"`
	Skipped           []codefacts.Skipped `json:"skipped_inputs,omitempty"`
	Stale             []string            `json:"stale_map_entries,omitempty"`
	Usage             llm.Usage           `json:"usage"`
	Plan              *Plan               `json:"plan,omitempty"`
}

// Run processes KEPs in order. One KEP's failure ends the run, because a
// partial release report reads as a clean one.
func Run(ctx context.Context, cfg Config, keps []int) ([]KEPResult, error) {
	out := make([]KEPResult, 0, len(keps))
	for _, n := range keps {
		res, err := one(ctx, cfg, n)
		if err != nil {
			return out, fmt.Errorf("KEP-%d: %w", n, err)
		}
		out = append(out, res)
	}
	return out, nil
}

// call is one model request plus the files its citations are checked against.
type call struct {
	req     llm.Request
	written []codefacts.File
}

func docs(files []codefacts.File) []llm.Doc {
	out := make([]llm.Doc, len(files))
	for i, f := range files {
		out[i] = llm.Doc{Name: f.Path, Text: f.Numbered()}
	}
	return out
}

// MapPath is where a KEP's knowledge map lives. The default is beside the KEP
// in the enhancements checkout. MapDir collects every map in one directory
// instead, for runs that must not write into that checkout.
func (cfg Config) MapPath(k *kep.KEP) string {
	if cfg.MapDir != "" {
		return kmap.File(cfg.MapDir, k.Number)
	}
	return filepath.Join(cfg.EnhRoot, filepath.FromSlash(k.Dir), kmap.BesideKEP)
}

func one(ctx context.Context, cfg Config, n int) (KEPResult, error) {
	k, err := kep.Load(cfg.EnhRoot, n)
	if err != nil {
		return KEPResult{}, err
	}
	mapPath := cfg.MapPath(k)
	m, err := kmap.Load(mapPath, n)
	if err != nil {
		return KEPResult{}, err
	}
	res := KEPResult{KEP: n, Title: k.Title, Phase: cfg.Phase, Findings: []Finding{}, Verdicts: map[llm.Verdict]int{}}
	res.Stale = m.Recheck(cfg.KKRoot)

	if cfg.PRs != nil {
		prs, err := cfg.PRs.PRs(ctx, n)
		if err != nil {
			return KEPResult{}, fmt.Errorf("list PRs: %w", err)
		}
		m.AddSurface(prlink.Surface(prs, n))
	}
	// A promised metric is defined beside the code that records it, often in
	// a file no implementing PR touched, so the definitions join the surface.
	metricFiles, err := codefacts.MetricFiles(cfg.KKRoot, k.Metrics)
	if err != nil {
		return KEPResult{}, err
	}
	inferred := make([]prlink.SurfaceFile, len(metricFiles))
	for i, path := range metricFiles {
		inferred[i] = prlink.SurfaceFile{Path: path, Source: prlink.Inferred}
	}
	m.AddSurface(inferred)

	paths := m.SurfacePaths()
	code, skipped := codefacts.Read(cfg.KKRoot, paths, cfg.Limits)
	res.Skipped = skipped
	diff, err := codefacts.Diff(ctx, cfg.KKRoot, cfg.Base, cfg.Head, paths)
	if err != nil {
		return KEPResult{}, err
	}

	readme := codefacts.File{Path: k.ReadmePath, Lines: k.Lines}
	request := func(source string, written []codefacts.File) call {
		return call{written: written, req: llm.Request{
			Phase: cfg.Phase, Source: source, KEPNumber: n,
			Written: docs(written), Code: docs(code), Diff: diff,
			KnownClaims: m.KnownTexts(source),
		}}
	}
	var calls []call
	if cfg.Phase == llm.DocsFreeze {
		pages, err := docsPages(cfg, k, m, &res)
		if err != nil {
			return KEPResult{}, err
		}
		if len(pages) > 0 {
			calls = append(calls, request(llm.SourceDocs, pages))
		}
	}
	calls = append(calls, request(llm.SourceKEP, []codefacts.File{readme}))

	if cfg.DryRun {
		res.Plan = plan(calls)
		return res, nil
	}

	var claims, findings []kmap.Claim
	for _, c := range calls {
		out, usage, err := cfg.Client.Align(ctx, c.req)
		res.Usage.Add(usage)
		if err != nil {
			return KEPResult{}, fmt.Errorf("align %s source: %w", c.req.Source, err)
		}
		v := verifier{written: c.written, code: code}
		cs, fs := v.convert(c.req.Source, k, out)
		res.RejectedCitations += v.rejected
		claims, findings = append(claims, cs...), append(findings, fs...)
	}

	for _, c := range slices.Concat(claims, findings) {
		res.Verdicts[llm.Verdict(c.Verdict)]++
		for _, e := range c.Evidence {
			m.AddSymbol(e.Path, codefacts.EnclosingSymbol(cfg.KKRoot, e.Path, e.Line))
		}
	}
	changed := m.Merge(claims, findings, cfg.RunID)
	m.UpdatedAt = codefacts.HeadCommit(ctx, cfg.KKRoot)
	if err := m.Save(mapPath); err != nil {
		return KEPResult{}, fmt.Errorf("save map: %w", err)
	}

	for _, id := range changed {
		c, _ := m.Lookup(id)
		if c.Dismissed || !llm.Verdict(c.Verdict).Reportable() {
			continue
		}
		res.Findings = append(res.Findings, finding(c))
	}
	slices.SortFunc(res.Findings, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Verdict, b.Verdict), cmp.Compare(a.ID, b.ID))
	})
	return res, nil
}

// docsPages finds and reads the docs pages for a KEP. A missing website
// checkout is reported as a skipped input instead of failing the KEP half.
func docsPages(cfg Config, k *kep.KEP, m *kmap.Map, res *KEPResult) ([]codefacts.File, error) {
	if cfg.WebsiteRoot == "" {
		res.Skipped = append(res.Skipped, codefacts.Skipped{Path: "kubernetes/website", Reason: "no website checkout given, docs were not compared"})
		return nil, nil
	}
	terms := slices.Concat(k.FeatureGates, k.Metrics)
	paths, skipped, err := codefacts.DocsPages(cfg.WebsiteRoot, terms, maxDocsPages)
	if err != nil {
		return nil, err
	}
	res.Skipped = append(res.Skipped, skipped...)
	if len(paths) == 0 {
		res.Skipped = append(res.Skipped, codefacts.Skipped{Path: "kubernetes/website", Reason: "no docs page names this KEP's feature gates or metrics"})
		return nil, nil
	}
	m.SetDocsPages(paths, string(prlink.Inferred))
	files, skipped := codefacts.Read(cfg.WebsiteRoot, paths, cfg.Limits)
	res.Skipped = append(res.Skipped, skipped...)
	return files, nil
}

func plan(calls []call) *Plan {
	p := &Plan{Calls: len(calls)}
	seen := map[string]bool{}
	for _, c := range calls {
		p.InputBytesTotal += len(c.req.Prompt())
		for _, d := range slices.Concat(c.req.Written, c.req.Code) {
			if !seen[d.Name] {
				seen[d.Name] = true
				p.Files = append(p.Files, d.Name)
			}
		}
	}
	slices.Sort(p.Files)
	// Four bytes per token is a rough figure for English and Go.
	p.EstInputTokens = p.InputBytesTotal / 4
	return p
}

func finding(c kmap.Claim) Finding {
	f := Finding{ID: c.ID, Source: c.Source, Verdict: llm.Verdict(c.Verdict), Kind: c.Kind, Text: c.Text, Section: c.Section}
	if c.Doc != "" {
		f.Written = &llm.Citation{Doc: c.Doc, Line: c.Line, Quote: c.Quote}
	}
	if len(c.Evidence) > 0 {
		e := c.Evidence[0]
		f.Code = &llm.Citation{Doc: e.Path, Line: e.Line, Quote: e.Quote}
	}
	return f
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/helayoty/kep-sync-buddy/internal/align"
	"github.com/helayoty/kep-sync-buddy/internal/codefacts"
	"github.com/helayoty/kep-sync-buddy/internal/llm"
	"github.com/helayoty/kep-sync-buddy/internal/prlink"
	"github.com/helayoty/kep-sync-buddy/internal/report"
	"github.com/helayoty/kep-sync-buddy/internal/scope"
)

const (
	exitOK = iota
	exitRuntime
	exitUsage
)

// clientFactory builds the model client. A dry run never calls it, so a dry
// run needs no credentials.
type clientFactory func(model string) llm.Client

type alignFlags struct {
	enh, kk, website string
	keps, milestone  string
	phase            string
	prs              string
	github           bool
	githubURL        string
	trackedLabel     string
	base, head       string
	mapDir, out      string
	model            string
	dryRun           bool
	limits           codefacts.Limits
}

func (f *alignFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.enh, "enhancements", "", "path to a kubernetes/enhancements checkout (required)")
	fs.StringVar(&f.kk, "kk", "", "path to a kubernetes/kubernetes checkout at the commit to compare (required)")
	fs.StringVar(&f.website, "website", "", "path to a kubernetes/website checkout, used by --phase docs-freeze")
	fs.StringVar(&f.keps, "kep", "", "comma-separated KEP numbers, for example 6276,5547")
	fs.StringVar(&f.milestone, "milestone", "", "release whose tracked KEPs to cover, for example v1.38")
	fs.StringVar(&f.phase, "phase", "", "kep-freeze, code-freeze or docs-freeze (required)")
	fs.StringVar(&f.prs, "prs", "", "JSON file of merged k/k PRs")
	fs.BoolVar(&f.github, "github", false, "use the GitHub API for PRs and for the tracked KEPs of a milestone, with GITHUB_TOKEN if set")
	fs.StringVar(&f.githubURL, "github-url", "", "GitHub API base URL, for a proxy or a test server")
	fs.StringVar(&f.trackedLabel, "tracked-label", prlink.DefaultTrackedLabel, "label that marks an enhancement issue as tracked for --milestone")
	fs.StringVar(&f.base, "base", "", "git ref to diff from, used together with --head")
	fs.StringVar(&f.head, "head", "", "git ref to diff to, used together with --base")
	fs.StringVar(&f.mapDir, "map-dir", "", "collect knowledge maps in this directory, instead of drift.yaml beside each KEP in the enhancements checkout")
	fs.StringVar(&f.out, "out", "", "directory for the comments and findings.json (required)")
	fs.StringVar(&f.model, "model", llm.DefaultModel, "model id")
	fs.BoolVar(&f.dryRun, "dry-run", false, "list what would be sent and estimate tokens, without calling the model")
	fs.IntVar(&f.limits.PerFile, "max-file-bytes", codefacts.DefaultLimits.PerFile, "largest slice of one file to send")
	fs.IntVar(&f.limits.Total, "max-total-bytes", codefacts.DefaultLimits.Total, "most code bytes to send for one KEP")
}

func (f *alignFlags) validate() error {
	for _, req := range []struct{ name, value string }{
		{"--enhancements", f.enh}, {"--kk", f.kk}, {"--phase", f.phase}, {"--out", f.out},
	} {
		if req.value == "" {
			return fmt.Errorf("%s is required", req.name)
		}
	}
	switch {
	case (f.keps == "") == (f.milestone == ""):
		return errors.New("give exactly one of --kep and --milestone")
	case f.prs != "" && f.github:
		return errors.New("give at most one of --prs and --github")
	case (f.base == "") != (f.head == ""):
		return errors.New("--base and --head go together")
	}
	return nil
}

func (f *alignFlags) source() prlink.Source {
	switch {
	case f.prs != "":
		return prlink.JSONFile{Path: f.prs}
	case f.github:
		return f.gh()
	}
	return nil
}

func (f *alignFlags) gh() prlink.GitHub {
	return prlink.GitHub{BaseURL: f.githubURL, Token: os.Getenv("GITHUB_TOKEN")}
}

func runAlign(ctx context.Context, args []string, stdout, stderr io.Writer, newClient clientFactory) int {
	fs := flag.NewFlagSet("align", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f alignFlags
	f.register(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	usageErr := func(err error) int {
		fmt.Fprintf(stderr, "kep-sync-buddy align: %v\n", err)
		return exitUsage
	}
	if fs.NArg() > 0 {
		return usageErr(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if err := f.validate(); err != nil {
		return usageErr(err)
	}
	phase, err := llm.ParsePhase(f.phase)
	if err != nil {
		return usageErr(err)
	}
	var keps []int
	if f.keps != "" {
		if keps, err = scope.ParseKEPs(f.keps); err != nil {
			return usageErr(err)
		}
	}

	fail := func(err error) int {
		fmt.Fprintf(stderr, "kep-sync-buddy align: %v\n", err)
		return exitRuntime
	}
	switch {
	case f.milestone != "" && f.github:
		var missing []int
		keps, missing, err = scope.ResolveTracked(ctx, f.enh, f.milestone, prlink.Tracking{GitHub: f.gh(), Label: f.trackedLabel})
		if len(missing) > 0 {
			fmt.Fprintf(stderr, "kep-sync-buddy align: tracked for %s but not in the enhancements checkout, skipped: %v\n", f.milestone, missing)
		}
	default:
		if f.milestone != "" {
			fmt.Fprintln(stderr, "kep-sync-buddy align: without --github the milestone is read from latest-milestone in kep.yaml, which can lag the release team's tracking")
		}
		keps, err = scope.Resolve(f.enh, keps, f.milestone)
	}
	if err != nil {
		return fail(err)
	}

	now := time.Now().UTC()
	cfg := align.Config{
		EnhRoot: f.enh, KKRoot: f.kk, WebsiteRoot: f.website, MapDir: f.mapDir,
		Phase: phase, Base: f.base, Head: f.head,
		PRs: f.source(), DryRun: f.dryRun, Limits: f.limits,
		RunID: fmt.Sprintf("%s@%s", phase, now.Format(time.RFC3339)),
	}
	if !f.dryRun {
		cfg.Client = newClient(f.model)
	}
	results, err := align.Run(ctx, cfg, keps)
	if err != nil {
		return fail(err)
	}

	run := report.Run{Tool: "kep-sync-buddy", RunID: cfg.RunID, Phase: phase, Model: f.model, DryRun: f.dryRun, GeneratedAt: now, KEPs: results}
	if err := report.Write(f.out, run); err != nil {
		return fail(err)
	}
	for _, r := range results {
		if r.Plan != nil {
			fmt.Fprintf(stdout, "KEP-%d would send %d call(s), about %d input tokens (%d bytes)\n", r.KEP, r.Plan.Calls, r.Plan.EstInputTokens, r.Plan.InputBytesTotal)
			for _, file := range r.Plan.Files {
				fmt.Fprintf(stdout, "  %s\n", file)
			}
			for _, s := range r.Skipped {
				fmt.Fprintf(stdout, "  not sent in full: %s (%s)\n", s.Path, s.Reason)
			}
			continue
		}
		fmt.Fprintf(stdout, "KEP-%d %d new finding(s), %d citation(s) rejected, %d input and %d output tokens\n",
			r.KEP, len(r.Findings), r.RejectedCitations, r.Usage.InputTokens, r.Usage.OutputTokens)
	}
	return exitOK
}

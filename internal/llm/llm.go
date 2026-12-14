// Package llm defines the alignment request and result, and the clients that
// produce a result from a request.
package llm

import (
	"context"
	"fmt"
	"strings"
)

// Phase is the release-cycle point a run belongs to.
type Phase string

const (
	KEPFreeze  Phase = "kep-freeze"
	CodeFreeze Phase = "code-freeze"
	DocsFreeze Phase = "docs-freeze"
)

// ParsePhase validates a phase name from the command line.
func ParsePhase(s string) (Phase, error) {
	switch p := Phase(s); p {
	case KEPFreeze, CodeFreeze, DocsFreeze:
		return p, nil
	}
	return "", fmt.Errorf("unknown phase %q (want %s, %s or %s)", s, KEPFreeze, CodeFreeze, DocsFreeze)
}

// Verdict is the outcome of aligning one claim or one behavior with the other side.
type Verdict string

const (
	InSync       Verdict = "in-sync"
	Contradicted Verdict = "contradicted"
	CodeAhead    Verdict = "code-ahead"
	KEPAhead     Verdict = "kep-ahead"
	Unverified   Verdict = "unverified"
)

// Reportable says whether a verdict is drift that a person should see.
func (v Verdict) Reportable() bool {
	return v == Contradicted || v == CodeAhead || v == KEPAhead
}

// Written-source kinds for Request.Source.
const (
	SourceKEP  = "kep"
	SourceDocs = "docs"
)

// Kinds lists the claim categories the model may assign.
var Kinds = []string{"api", "validation", "behavior", "scope", "metrics", "test"}

// Doc is one numbered text input, named by its repo-relative path.
type Doc struct {
	Name string
	Text string
}

// Citation points at one line of an input. Quote is a verbatim substring of
// that line, which lets the caller verify the citation without a model.
type Citation struct {
	Doc   string `json:"doc"`
	Line  int    `json:"line"`
	Quote string `json:"quote"`
}

// Claim is one statement the written source makes about behavior.
type Claim struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Verdict Verdict  `json:"verdict"`
	Written Citation `json:"written"`
	Code    Citation `json:"code"`
}

// Finding is behavior in the code that no claim covers.
type Finding struct {
	Kind string   `json:"kind"`
	Text string   `json:"text"`
	Code Citation `json:"code"`
}

// Result is the model's structured answer.
type Result struct {
	Claims    []Claim   `json:"claims"`
	CodeAhead []Finding `json:"code_ahead"`
}

// Usage is the token spend of one or more calls.
type Usage struct {
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
	Calls               int   `json:"calls"`
}

// Add accumulates another call's usage.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheCreationTokens += o.CacheCreationTokens
	u.Calls += o.Calls
}

// Request is everything one alignment call needs.
type Request struct {
	Phase       Phase
	Source      string
	KEPNumber   int
	Written     []Doc
	Code        []Doc
	Diff        string
	KnownClaims []string
}

// Prompt renders the request as the user message. Dry runs size this same
// text, so the estimate and the real call cannot drift apart.
func (r Request) Prompt() string {
	var b strings.Builder
	fmt.Fprintf(&b, "KEP-%d, phase %s, written source %s.\n\n", r.KEPNumber, r.Phase, r.Source)
	for _, d := range r.Written {
		fmt.Fprintf(&b, "<written name=%q>\n%s</written>\n\n", d.Name, d.Text)
	}
	if len(r.Code) == 0 {
		b.WriteString("<code/>\nNo code is available for this KEP yet. Extract the claims and mark each one unverified.\n\n")
	}
	for _, d := range r.Code {
		fmt.Fprintf(&b, "<code path=%q>\n%s</code>\n\n", d.Name, d.Text)
	}
	if r.Diff != "" {
		fmt.Fprintf(&b, "<diff>\n%s\n</diff>\n\n", r.Diff)
	}
	if len(r.KnownClaims) > 0 {
		b.WriteString("<known_claims>\n")
		for _, c := range r.KnownClaims {
			fmt.Fprintf(&b, "- %s\n", c)
		}
		b.WriteString("</known_claims>\n")
	}
	return b.String()
}

// Client aligns one written source with code.
type Client interface {
	Align(ctx context.Context, req Request) (Result, Usage, error)
}

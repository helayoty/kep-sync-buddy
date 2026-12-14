package align

import (
	"slices"
	"strings"

	"github.com/helayoty/kep-sync-buddy/internal/codefacts"
	"github.com/helayoty/kep-sync-buddy/internal/kep"
	"github.com/helayoty/kep-sync-buddy/internal/kmap"
	"github.com/helayoty/kep-sync-buddy/internal/llm"
)

const (
	// lineWindow tolerates a model that is off by a few lines.
	lineWindow = 3
	// minQuote rejects quotes such as "}" that match almost anywhere.
	minQuote = 12
)

// claimVerdicts are the verdicts a claim may carry. code-ahead belongs to
// findings, which have no written side.
var claimVerdicts = []llm.Verdict{llm.InSync, llm.Contradicted, llm.KEPAhead, llm.Unverified}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// locate returns the line that really holds the quote, or 0. The quote must
// sit on one line near the cited one, compared with whitespace collapsed.
func locate(files []codefacts.File, c llm.Citation) int {
	quote := squash(c.Quote)
	if len(quote) < minQuote {
		return 0
	}
	for _, f := range files {
		if f.Path != c.Doc {
			continue
		}
		// Nearest line first, so a quote that repeats resolves to the cited spot.
		for d := 0; d <= lineWindow; d++ {
			for _, line := range []int{c.Line - d, c.Line + d} {
				if line >= 1 && line <= len(f.Lines) && strings.Contains(squash(f.Lines[line-1]), quote) {
					return line
				}
			}
		}
	}
	return 0
}

// verifier checks model citations against the inputs the model was given.
type verifier struct {
	written  []codefacts.File
	code     []codefacts.File
	rejected int
}

// evidence verifies a code citation and snaps it to the real line.
func (v *verifier) evidence(c llm.Citation) ([]kmap.Evidence, bool) {
	line := locate(v.code, c)
	if line == 0 {
		return nil, false
	}
	return []kmap.Evidence{{Path: c.Doc, Line: line, Quote: c.Quote}}, true
}

// convert keeps the claims and findings whose citations hold, in the map's
// form. Anything else is counted and dropped, so a fabricated citation can
// never reach a person.
func (v *verifier) convert(source string, k *kep.KEP, res llm.Result) (claims, findings []kmap.Claim) {
	for _, c := range res.Claims {
		line := locate(v.written, c.Written)
		if line == 0 {
			v.rejected++
			continue
		}
		out := kmap.Claim{
			ID: kmap.ID(source, c.Kind, c.Text), Source: source,
			Doc: c.Written.Doc, Line: line, Quote: c.Written.Quote,
			Kind: c.Kind, Text: c.Text, Verdict: string(c.Verdict),
		}
		if source == llm.SourceKEP {
			out.Section = k.SectionAt(line)
		}
		if !slices.Contains(claimVerdicts, c.Verdict) {
			v.rejected++
			continue
		}
		// Absence of code cannot be quoted. Only a contradiction must always
		// show the code, and any citation that is given must hold.
		if c.Verdict == llm.Contradicted || c.Code.Doc != "" {
			ev, ok := v.evidence(c.Code)
			if !ok {
				v.rejected++
				continue
			}
			out.Evidence = ev
		}
		claims = append(claims, out)
	}
	for _, f := range res.CodeAhead {
		ev, ok := v.evidence(f.Code)
		if !ok {
			v.rejected++
			continue
		}
		findings = append(findings, kmap.Claim{
			ID: kmap.ID(source, f.Kind, f.Text), Source: source,
			Kind: f.Kind, Text: f.Text, Verdict: string(llm.CodeAhead), Evidence: ev,
		})
	}
	return claims, findings
}

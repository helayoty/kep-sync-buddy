package llm

import (
	"context"
	"fmt"
)

// Fake returns canned results and records what it was asked. Results are
// keyed by KEP number, then by written-source kind.
type Fake struct {
	Results  map[int]map[string]Result
	Requests []Request
}

// Align implements Client.
func (f *Fake) Align(_ context.Context, req Request) (Result, Usage, error) {
	f.Requests = append(f.Requests, req)
	res, ok := f.Results[req.KEPNumber][req.Source]
	if !ok {
		return Result{}, Usage{}, fmt.Errorf("fake has no result for KEP-%d source %q", req.KEPNumber, req.Source)
	}
	return res, Usage{InputTokens: int64(len(req.Prompt()) / 4), OutputTokens: 100, Calls: 1}, nil
}

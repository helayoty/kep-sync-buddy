package prlink

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
)

// JSONFile reads PRs from a file holding a JSON array. It keeps runs
// reproducible and lets the tool work without network access.
type JSONFile struct {
	Path string
}

// PRs implements Source.
func (j JSONFile) PRs(_ context.Context, kep int) ([]PR, error) {
	raw, err := os.ReadFile(j.Path)
	if err != nil {
		return nil, err
	}
	var all []PR
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("parse %s: %w", j.Path, err)
	}
	var out []PR
	for _, pr := range all {
		if kindFor(pr, kep) != "" {
			out = append(out, pr)
		}
	}
	return out, nil
}

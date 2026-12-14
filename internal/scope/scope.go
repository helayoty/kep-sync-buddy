// Package scope turns the command-line selection into a list of KEP numbers.
package scope

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/helayoty/kep-sync-buddy/internal/kep"
)

// ParseKEPs reads a comma-separated list such as "6276,5547".
func ParseKEPs(s string) ([]int, error) {
	var out []int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(part), "KEP-"))
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("%q is not a KEP number", part)
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, errors.New("no KEP numbers given")
	}
	return out, nil
}

// Resolve returns the KEPs a run covers, sorted and without duplicates.
// Exactly one of keps and milestone must be set.
func Resolve(enhRoot string, keps []int, milestone string) ([]int, error) {
	switch {
	case len(keps) > 0 && milestone != "":
		return nil, errors.New("give a KEP list or a milestone, not both")
	case len(keps) > 0:
		for _, n := range keps {
			if _, err := kep.Find(enhRoot, n); err != nil {
				return nil, err
			}
		}
	case milestone != "":
		var err error
		if keps, err = byMilestone(enhRoot, milestone); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("give a KEP list or a milestone")
	}
	keps = slices.Clone(keps)
	slices.Sort(keps)
	return slices.Compact(keps), nil
}

func normalize(milestone string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(milestone)), "v")
}

// Tracker lists the enhancements the release team tracks for a milestone.
type Tracker interface {
	Tracked(ctx context.Context, milestone string) ([]int, error)
}

// ResolveTracked returns the KEPs the release team tracks for a milestone.
// Tracked issues with no KEP directory in the checkout come back in missing,
// since a stale checkout should not fail a whole release run.
func ResolveTracked(ctx context.Context, enhRoot, milestone string, t Tracker) (keps, missing []int, err error) {
	tracked, err := t.Tracked(ctx, "v"+normalize(milestone))
	if err != nil {
		return nil, nil, err
	}
	for _, n := range tracked {
		if _, err := kep.Find(enhRoot, n); err != nil {
			missing = append(missing, n)
			continue
		}
		keps = append(keps, n)
	}
	if len(keps) == 0 {
		return nil, missing, fmt.Errorf("no tracked KEP for %s has a directory under %s", milestone, enhRoot)
	}
	return keps, missing, nil
}

// byMilestone reads latest-milestone from kep.yaml. It is the offline
// stand-in for the release team's tracking, and it lags because the field is
// edited by hand.
func byMilestone(enhRoot, milestone string) ([]int, error) {
	dirs, err := filepath.Glob(filepath.Join(enhRoot, "keps", "*", "*", "kep.yaml"))
	if err != nil {
		return nil, err
	}
	want := normalize(milestone)
	var out []int
	for _, path := range dirs {
		meta, err := kep.ReadMeta(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		if meta.Number != 0 && normalize(meta.LatestMilestone) == want {
			out = append(out, meta.Number)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no KEP has latest-milestone %s", milestone)
	}
	return out, nil
}

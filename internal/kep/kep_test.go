package kep

import (
	"reflect"
	"strings"
	"testing"
)

const enh = "../../testdata/enhancements"

func TestLoad(t *testing.T) {
	tests := []struct {
		kep       int
		milestone string
		gates     []string
	}{
		{6276, "v1.38", []string{"WorkloadWithDeployment"}}, // kep-number written as an integer
		{5547, "1.37", []string{"WorkloadWithJob"}},         // kep-number written as a quoted string
	}
	for _, tt := range tests {
		k, err := Load(enh, tt.kep)
		if err != nil {
			t.Fatalf("Load(%d): %v", tt.kep, err)
		}
		if k.Number != tt.kep || k.LatestMilestone != tt.milestone || !reflect.DeepEqual(k.FeatureGates, tt.gates) {
			t.Errorf("Load(%d) meta = %+v", tt.kep, k.Meta)
		}
		if !strings.HasPrefix(k.ReadmePath, "keps/sig-apps/") || !strings.HasSuffix(k.ReadmePath, "/README.md") {
			t.Errorf("ReadmePath = %q", k.ReadmePath)
		}
	}
	if _, err := Load(enh, 1); err == nil {
		t.Error("Load of a missing KEP returned no error")
	}
}

func TestSplitSections(t *testing.T) {
	lines := strings.Split(strings.Join([]string{
		"# Title",            // 1
		"## A",               // 2
		"text",               // 3
		"```sh",              // 4
		"# not a heading",    // 5
		"```",                // 6
		"### A1 ##",          // 7
		"~~~~",               // 8
		"## also not",        // 9
		"```",                // 10 a shorter fence of another kind does not close
		"~~~~",               // 11
		"## B",               // 12
		"#hashtag, no space", // 13
	}, "\n"), "\n")
	want := []Section{
		{Path: []string{"Title"}, Level: 1, Start: 1, End: 13},
		{Path: []string{"Title", "A"}, Level: 2, Start: 2, End: 11},
		{Path: []string{"Title", "A", "A1"}, Level: 3, Start: 7, End: 11},
		{Path: []string{"Title", "B"}, Level: 2, Start: 12, End: 13},
	}
	if got := SplitSections(lines); !reflect.DeepEqual(got, want) {
		t.Errorf("SplitSections() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestSectionAt(t *testing.T) {
	k, err := Load(enh, 6276)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range k.Lines {
		if strings.Contains(line, "Bring-your-own Workload support") {
			want := "KEP-6276: Integrate Workload with Deployment > Future Work > BYO Workload and PodGroup"
			if got := k.SectionAt(i + 1); got != want {
				t.Errorf("SectionAt = %q, want %q", got, want)
			}
			return
		}
	}
	t.Fatal("fixture line not found")
}

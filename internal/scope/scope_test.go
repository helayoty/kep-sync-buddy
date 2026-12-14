package scope

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

const enh = "../../testdata/enhancements"

func TestResolve(t *testing.T) {
	tests := []struct {
		name      string
		keps      []int
		milestone string
		want      []int
		wantErr   bool
	}{
		{name: "list is sorted and deduped", keps: []int{6276, 5547, 6276}, want: []int{5547, 6276}},
		{name: "milestone with v", milestone: "v1.38", want: []int{6276}},
		{name: "milestone without v matches a v value", milestone: "1.38", want: []int{6276}},
		{name: "milestone with v matches a bare value", milestone: "v1.37", want: []int{5547}},
		{name: "unknown KEP", keps: []int{1}, wantErr: true},
		{name: "milestone with no KEPs", milestone: "v1.20", wantErr: true},
		{name: "both", keps: []int{6276}, milestone: "v1.38", wantErr: true},
		{name: "neither", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(enh, tt.keps, tt.milestone)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Resolve() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseKEPs(t *testing.T) {
	got, err := ParseKEPs("6276, KEP-5547,")
	if err != nil || !reflect.DeepEqual(got, []int{6276, 5547}) {
		t.Errorf("ParseKEPs = %v, %v", got, err)
	}
	for _, bad := range []string{"", "abc", "0", "12,x"} {
		if _, err := ParseKEPs(bad); err == nil {
			t.Errorf("ParseKEPs(%q) returned no error", bad)
		}
	}
}

type fakeTracker struct {
	got  string
	keps []int
	err  error
}

func (f *fakeTracker) Tracked(_ context.Context, milestone string) ([]int, error) {
	f.got = milestone
	return f.keps, f.err
}

func TestResolveTracked(t *testing.T) {
	tr := &fakeTracker{keps: []int{5547, 6276, 9999}}
	keps, missing, err := ResolveTracked(context.Background(), enh, "1.38", tr)
	if err != nil {
		t.Fatal(err)
	}
	if tr.got != "v1.38" {
		t.Errorf("milestone sent = %q, want v1.38", tr.got)
	}
	if !reflect.DeepEqual(keps, []int{5547, 6276}) || !reflect.DeepEqual(missing, []int{9999}) {
		t.Errorf("keps = %v, missing = %v", keps, missing)
	}

	if _, _, err := ResolveTracked(context.Background(), enh, "v1.38", &fakeTracker{keps: []int{9999}}); err == nil {
		t.Error("no error when no tracked KEP has a directory")
	}
	boom := errors.New("boom")
	if _, _, err := ResolveTracked(context.Background(), enh, "v1.38", &fakeTracker{err: boom}); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
}

package prlink

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseKEPRefs(t *testing.T) {
	const template = "<!--\nReference KEPs when applicable.\nKEP: https://github.com/kubernetes/enhancements/issues/<kep-issue-number>\nKEP: https://github.com/kubernetes/enhancements/issues/1\n-->\n"
	tests := []struct {
		name string
		body string
		want []Ref
	}{
		{"empty", "", []Ref{}},
		{"template example is ignored", template, []Ref{}},
		{"declared line", template + "KEP: https://github.com/kubernetes/enhancements/issues/6276\n", []Ref{{6276, Declared}}},
		{"declared with list marker and case", "- kep: https://github.com/kubernetes/enhancements/issues/6276", []Ref{{6276, Declared}}},
		{"older bracket form", "- [KEP]: https://kep.k8s.io/5547", []Ref{{5547, Declared}}},
		{"several on one line", "KEP: kubernetes/enhancements#6276, https://kep.k8s.io/5547", []Ref{{5547, Declared}, {6276, Declared}}},
		{"inferred mention", "See https://github.com/kubernetes/enhancements/issues/6089 for context.", []Ref{{6089, Inferred}}},
		{"declared wins over inferred", "Part of kep.k8s.io/6276.\nKEP: https://kep.k8s.io/6276\nAlso kubernetes/enhancements#6089", []Ref{{6089, Inferred}, {6276, Declared}}},
		{"k/k issue is not a KEP", "Fixes https://github.com/kubernetes/kubernetes/issues/6276", []Ref{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseKEPRefs(tt.body); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseKEPRefs() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSurface(t *testing.T) {
	prs := []PR{
		{Number: 2, Body: "mentions kep.k8s.io/7", Files: []string{"b.go", "a.go"}},
		{Number: 1, Body: "KEP: https://kep.k8s.io/7", Files: []string{"a.go"}},
		{Number: 3, Body: "KEP: https://kep.k8s.io/8", Files: []string{"c.go"}},
	}
	want := []SurfaceFile{
		{Path: "a.go", Source: Declared, PRs: []int{1, 2}},
		{Path: "b.go", Source: Inferred, PRs: []int{2}},
	}
	if got := Surface(prs, 7); !reflect.DeepEqual(got, want) {
		t.Errorf("Surface() = %+v, want %+v", got, want)
	}
}

func TestJSONFile(t *testing.T) {
	prs, err := JSONFile{Path: "../../testdata/prs.json"}.PRs(context.Background(), 6276)
	if err != nil {
		t.Fatal(err)
	}
	var numbers []int
	for _, pr := range prs {
		numbers = append(numbers, pr.Number)
	}
	if want := []int{143235, 143300}; !reflect.DeepEqual(numbers, want) {
		t.Errorf("PR numbers = %v, want %v", numbers, want)
	}
}

func TestGitHub(t *testing.T) {
	bodies := map[string]string{
		"10": "KEP: https://github.com/kubernetes/enhancements/issues/42",
		"11": "unrelated text that the search matched loosely",
	}
	var searches []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search/issues", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		searches = append(searches, r.URL.Query().Get("q"))
		json.NewEncoder(w).Encode(map[string]any{"items": []map[string]int{{"number": 10}, {"number": 11}}})
	})
	mux.HandleFunc("GET /repos/kubernetes/kubernetes/pulls/{n}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"title": "PR " + r.PathValue("n"), "body": bodies[r.PathValue("n")],
			"merge_commit_sha": "abc", "merged_at": "2026-11-02T10:00:00Z",
		})
	})
	mux.HandleFunc("GET /repos/kubernetes/kubernetes/pulls/{n}/files", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]string{{"filename": "pkg/a.go"}, {"filename": "pkg/b.go"}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	prs, err := GitHub{BaseURL: srv.URL, Token: "tok", Client: srv.Client()}.PRs(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 || prs[0].Number != 10 {
		t.Fatalf("PRs = %+v, want only PR 10", prs)
	}
	if want := []string{"pkg/a.go", "pkg/b.go"}; !reflect.DeepEqual(prs[0].Files, want) {
		t.Errorf("Files = %v, want %v", prs[0].Files, want)
	}
	if prs[0].MergeCommit != "abc" || prs[0].MergedAt.IsZero() {
		t.Errorf("merge fields not filled: %+v", prs[0])
	}
	if len(searches) != 2 || !strings.Contains(searches[0], "is:merged") || !strings.Contains(searches[0], "enhancements/issues/42") {
		t.Errorf("searches = %q", searches)
	}
}

func TestGitHubError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := GitHub{BaseURL: srv.URL, Client: srv.Client()}.PRs(context.Background(), 42)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("err = %v, want a 403", err)
	}
}

func TestTracked(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("q")
		w.Write([]byte(`{"items":[{"number":6276},{"number":5547},{"number":6276}]}`))
	}))
	defer srv.Close()

	got, err := Tracking{GitHub: GitHub{BaseURL: srv.URL}}.Tracked(context.Background(), "v1.38")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int{5547, 6276}) {
		t.Errorf("Tracked = %v", got)
	}
	want := `repo:kubernetes/enhancements is:issue milestone:"v1.38" label:"lead-opted-in"`
	if gotQuery != want {
		t.Errorf("query = %q, want %q", gotQuery, want)
	}
}

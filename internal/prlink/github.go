package prlink

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	githubAPI = "https://api.github.com"
	kkRepo    = "kubernetes/kubernetes"
	enhRepo   = "kubernetes/enhancements"
	pageSize  = 100
)

// GitHub finds PRs through the REST API.
type GitHub struct {
	// BaseURL defaults to the public API. Tests point it at httptest.
	BaseURL string
	Token   string
	Client  *http.Client
}

func (g GitHub) get(ctx context.Context, path string, query url.Values, into any) error {
	base := cmp.Or(g.BaseURL, githubAPI)
	u := strings.TrimRight(base, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "kep-sync-buddy")
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	client := cmp.Or(g.Client, http.DefaultClient)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

// paged calls fetch for page 1, 2, ... until a short page comes back.
func paged(fetch func(page int) (int, error)) error {
	for page := 1; ; page++ {
		n, err := fetch(page)
		if err != nil {
			return err
		}
		if n < pageSize {
			return nil
		}
	}
}

func pageQuery(page int) url.Values {
	return url.Values{"per_page": {strconv.Itoa(pageSize)}, "page": {strconv.Itoa(page)}}
}

// searchIssues returns the numbers of the issues and PRs that match q.
func (g GitHub) searchIssues(ctx context.Context, q string) ([]int, error) {
	var out []int
	err := paged(func(page int) (int, error) {
		query := pageQuery(page)
		query.Set("q", q)
		var res struct {
			Items []struct {
				Number int `json:"number"`
			} `json:"items"`
		}
		if err := g.get(ctx, "/search/issues", query, &res); err != nil {
			return 0, err
		}
		for _, it := range res.Items {
			out = append(out, it.Number)
		}
		return len(res.Items), nil
	})
	return out, err
}

// search returns the numbers of merged k/k PRs whose text matches term.
func (g GitHub) search(ctx context.Context, term string) ([]int, error) {
	return g.searchIssues(ctx, fmt.Sprintf("repo:%s is:pr is:merged %q", kkRepo, term))
}

// DefaultTrackedLabel is the label a SIG lead sets to opt an enhancement in
// to a release.
const DefaultTrackedLabel = "lead-opted-in"

// Tracking lists the enhancements the release team tracks. An enhancement
// issue number is the KEP number.
type Tracking struct {
	GitHub
	Label string
}

// Tracked returns the enhancement issues that carry the milestone and the
// opt-in label, open or closed.
func (t Tracking) Tracked(ctx context.Context, milestone string) ([]int, error) {
	q := fmt.Sprintf("repo:%s is:issue milestone:%q label:%q",
		enhRepo, milestone, cmp.Or(t.Label, DefaultTrackedLabel))
	keps, err := t.searchIssues(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list enhancements tracked for %s: %w", milestone, err)
	}
	slices.Sort(keps)
	return slices.Compact(keps), nil
}

func (g GitHub) pull(ctx context.Context, number int) (PR, error) {
	prPath := fmt.Sprintf("/repos/%s/pulls/%d", kkRepo, number)
	var p struct {
		Title          string    `json:"title"`
		Body           string    `json:"body"`
		MergeCommitSHA string    `json:"merge_commit_sha"`
		MergedAt       time.Time `json:"merged_at"`
	}
	if err := g.get(ctx, prPath, nil, &p); err != nil {
		return PR{}, err
	}
	pr := PR{Number: number, Title: p.Title, Body: p.Body, MergeCommit: p.MergeCommitSHA, MergedAt: p.MergedAt}
	err := paged(func(page int) (int, error) {
		var files []struct {
			Filename string `json:"filename"`
		}
		if err := g.get(ctx, prPath+"/files", pageQuery(page), &files); err != nil {
			return 0, err
		}
		for _, f := range files {
			pr.Files = append(pr.Files, f.Filename)
		}
		return len(files), nil
	})
	return pr, err
}

// PRs implements Source. Search is a text match, so every hit is checked
// again with ParseKEPRefs before it counts.
func (g GitHub) PRs(ctx context.Context, kep int) ([]PR, error) {
	var numbers []int
	for _, term := range []string{
		fmt.Sprintf("enhancements/issues/%d", kep),
		fmt.Sprintf("kep.k8s.io/%d", kep),
	} {
		found, err := g.search(ctx, term)
		if err != nil {
			return nil, fmt.Errorf("search PRs for KEP-%d: %w", kep, err)
		}
		numbers = append(numbers, found...)
	}
	slices.Sort(numbers)
	numbers = slices.Compact(numbers)

	var out []PR
	for _, n := range numbers {
		pr, err := g.pull(ctx, n)
		if err != nil {
			return nil, fmt.Errorf("load PR %d: %w", n, err)
		}
		if kindFor(pr, kep) != "" {
			out = append(out, pr)
		}
	}
	return out, nil
}

package llm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePhase(t *testing.T) {
	for _, ok := range []string{"kep-freeze", "code-freeze", "docs-freeze"} {
		if p, err := ParsePhase(ok); err != nil || string(p) != ok {
			t.Errorf("ParsePhase(%q) = %q, %v", ok, p, err)
		}
	}
	if _, err := ParsePhase("post-release"); err == nil {
		t.Error("an unknown phase was accepted")
	}
}

func TestPrompt(t *testing.T) {
	req := Request{
		Phase: CodeFreeze, Source: SourceKEP, KEPNumber: 6276,
		Written:     []Doc{{Name: "keps/x/README.md", Text: "1\tAlpha only\n"}},
		Code:        []Doc{{Name: "pkg/a.go", Text: "1\tpackage a\n"}},
		Diff:        "+added",
		KnownClaims: []string{"a stored claim"},
	}
	got := req.Prompt()
	for _, want := range []string{"KEP-6276", `<written name="keps/x/README.md">`, `<code path="pkg/a.go">`, "<diff>\n+added", "- a stored claim"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "<code/>") {
		t.Error("prompt says no code although code was given")
	}
}

// The API rejects a structured-output schema with optional or extra
// properties, and the schema must decode into Result.
func TestResultSchema(t *testing.T) {
	var walk func(path string, node map[string]any)
	walk = func(path string, node map[string]any) {
		switch node["type"] {
		case "object":
			props := node["properties"].(map[string]any)
			if node["additionalProperties"] != false {
				t.Errorf("%s allows additional properties", path)
			}
			if len(node["required"].([]string)) != len(props) {
				t.Errorf("%s does not require every property", path)
			}
			for name, child := range props {
				walk(path+"."+name, child.(map[string]any))
			}
		case "array":
			walk(path+"[]", node["items"].(map[string]any))
		}
	}
	walk("result", resultSchema())

	const sample = `{"claims":[{"kind":"api","text":"t","verdict":"in-sync","written":{"doc":"d","line":3,"quote":"q"},"code":{"doc":"","line":0,"quote":""}}],"code_ahead":[{"kind":"behavior","text":"u","code":{"doc":"p","line":7,"quote":"r"}}]}`
	var res Result
	dec := json.NewDecoder(strings.NewReader(sample))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Claims[0].Written.Line != 3 || res.CodeAhead[0].Code.Doc != "p" {
		t.Errorf("decoded %+v", res)
	}
}

func TestUsageAdd(t *testing.T) {
	u := Usage{InputTokens: 1, Calls: 1}
	u.Add(Usage{InputTokens: 2, OutputTokens: 3, CacheReadTokens: 4, CacheCreationTokens: 5, Calls: 1})
	if want := (Usage{InputTokens: 3, OutputTokens: 3, CacheReadTokens: 4, CacheCreationTokens: 5, Calls: 2}); u != want {
		t.Errorf("Usage = %+v, want %+v", u, want)
	}
}

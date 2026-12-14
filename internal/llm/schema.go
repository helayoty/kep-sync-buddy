package llm

func object(props map[string]any, required ...string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             required,
		"additionalProperties": false,
	}
}

func enum(values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

// resultSchema mirrors Result. Structured outputs need every property
// required and no extra properties, so optional citations are sent empty.
func resultSchema() map[string]any {
	str := map[string]any{"type": "string"}
	citation := object(map[string]any{
		"doc":   str,
		"line":  map[string]any{"type": "integer"},
		"quote": str,
	}, "doc", "line", "quote")
	kind := enum(Kinds...)
	claim := object(map[string]any{
		"kind":    kind,
		"text":    str,
		"verdict": enum(string(InSync), string(Contradicted), string(KEPAhead), string(Unverified)),
		"written": citation,
		"code":    citation,
	}, "kind", "text", "verdict", "written", "code")
	finding := object(map[string]any{
		"kind": kind,
		"text": str,
		"code": citation,
	}, "kind", "text", "code")
	return object(map[string]any{
		"claims":     map[string]any{"type": "array", "items": claim},
		"code_ahead": map[string]any{"type": "array", "items": finding},
	}, "claims", "code_ahead")
}

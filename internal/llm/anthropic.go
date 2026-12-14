package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// DefaultModel is used when no model is given on the command line.
const DefaultModel = "claude-opus-5-5"

// maxOutputTokens leaves room for reasoning plus a long claim list. The call
// streams, so a large ceiling does not hit HTTP timeouts.
const maxOutputTokens = 64000

// Anthropic calls the Claude API.
type Anthropic struct {
	client anthropic.Client
	model  string
}

// NewAnthropic builds a client. Credentials come from the environment unless
// opts override them.
func NewAnthropic(model string, opts ...option.RequestOption) *Anthropic {
	if model == "" {
		model = DefaultModel
	}
	return &Anthropic{client: anthropic.NewClient(opts...), model: model}
}

// Align sends one request and decodes the structured result.
func (a *Anthropic) Align(ctx context.Context, req Request) (Result, Usage, error) {
	adaptive := anthropic.BetaThinkingConfigAdaptiveParam{}
	params := anthropic.BetaMessageNewParams{
		Model:     a.model,
		MaxTokens: maxOutputTokens,
		System: []anthropic.BetaTextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(req.Prompt())),
		},
		Thinking: anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &adaptive},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortHigh,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: resultSchema()},
		},
		// A safety decline is re-served by a fallback model inside the same call.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
	}

	stream := a.client.Beta.Messages.NewStreaming(ctx, params)
	var msg anthropic.BetaMessage
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return Result{}, Usage{}, fmt.Errorf("accumulate stream: %w", err)
		}
	}
	if err := stream.Err(); err != nil {
		return Result{}, Usage{}, fmt.Errorf("claude api: %w", err)
	}
	usage := Usage{
		InputTokens:         msg.Usage.InputTokens,
		OutputTokens:        msg.Usage.OutputTokens,
		CacheReadTokens:     msg.Usage.CacheReadInputTokens,
		CacheCreationTokens: msg.Usage.CacheCreationInputTokens,
		Calls:               1,
	}

	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return Result{}, usage, fmt.Errorf("model declined the request (category %q): %s",
			msg.StopDetails.Category, msg.StopDetails.Explanation)
	case anthropic.BetaStopReasonMaxTokens:
		return Result{}, usage, fmt.Errorf("output hit the %d token limit, so the result is incomplete", maxOutputTokens)
	}

	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var res Result
	if err := json.Unmarshal([]byte(text.String()), &res); err != nil {
		return Result{}, usage, fmt.Errorf("decode model result: %w", err)
	}
	return res, usage, nil
}

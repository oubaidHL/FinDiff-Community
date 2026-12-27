// SPDX-License-Identifier: AGPL-3.0-only

// Package ai is deliberately provider-agnostic: FinDiff talks to whatever
// LLM the operator configures — a cloud API (OpenAI, Anthropic, Google) or
// something running entirely on their own network (Ollama, LM Studio, or any
// other server that speaks the OpenAI chat-completions protocol). Nothing
// downstream (auto-labeling, root-cause chat) knows or cares which one is
// active; it only depends on the LLMClient interface.
package ai

import "context"

// LLMClient sends one system+user prompt pair and returns the model's text
// response. Every provider implementation is a thin adapter to this shape.
type LLMClient interface {
	Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// StreamingClient is optionally implemented by providers that can deliver the
// answer incrementally. onDelta is called with each new piece of text as it
// arrives; the complete answer is also returned. Providers without it are
// served by Complete and the answer is delivered as a single piece (see
// Service.RootCauseChatStream).
type StreamingClient interface {
	Stream(ctx context.Context, systemPrompt, userPrompt string, onDelta func(string)) (string, error)
}

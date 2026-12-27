// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// OpenAICompatibleClient talks to any server implementing the OpenAI
// "/v1/chat/completions" protocol. That covers OpenAI itself, LM Studio,
// Ollama (in OpenAI-compat mode), vLLM, and most other local or self-hosted
// inference servers — one implementation for all of them, distinguished only
// by BaseURL/APIKey/Model.
type OpenAICompatibleClient struct {
	BaseURL string
	APIKey  string
	Model   string
	client  *http.Client
}

// requestTimeout is generous on purpose: this client also serves local
// models (LM Studio, Ollama), and a reasoning model answering a root-cause
// question against a real context dump can genuinely take minutes on
// consumer hardware — a short timeout here would make local providers look
// broken when they're just slow.
const requestTimeout = 5 * time.Minute

func NewOpenAICompatibleClient(baseURL, apiKey, model string) *OpenAICompatibleClient {
	return &OpenAICompatibleClient{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		client:  &http.Client{Timeout: requestTimeout},
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (c *OpenAICompatibleClient) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	reqBody := chatRequest{
		Model: c.Model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("encoding request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("calling %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("reading response: %w", err)
	}

	var parsed chatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parsing response (status %d): %w", resp.StatusCode, err)
	}
	if parsed.Error != nil {
		return "", fmt.Errorf("provider error: %s", parsed.Error.Message)
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("provider returned status %d: %s", resp.StatusCode, string(respBody))
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("provider returned no choices")
	}

	return parsed.Choices[0].Message.Content, nil
}

// streamChunk is one "data:" event of an OpenAI-style streamed completion.
// Only choices[0].delta.content is surfaced: some reasoning models also emit
// "reasoning_content" deltas (their private chain of thought), which are
// deliberately not shown to the user or stored.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Stream requests a streamed completion and calls onDelta for each piece of
// answer text. It returns the full text. A failure after some text has
// arrived is returned as an error together with what was received so far;
// callers must not treat that partial text as a complete answer.
func (c *OpenAICompatibleClient) Stream(ctx context.Context, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	body, err := json.Marshal(chatRequest{
		Model:  c.Model,
		Stream: true,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	})
	if err != nil {
		return "", fmt.Errorf("encoding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("calling %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("provider returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	// ReadString, not bufio.Scanner: a single SSE line can exceed Scanner's
	// 64KB token limit, which would abort a long answer mid-stream.
	reader := bufio.NewReader(resp.Body)
	var full strings.Builder
	for {
		line, readErr := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				return full.String(), nil
			}
			var chunk streamChunk
			if err := json.Unmarshal([]byte(payload), &chunk); err == nil {
				if chunk.Error != nil {
					return full.String(), fmt.Errorf("provider error: %s", chunk.Error.Message)
				}
				if len(chunk.Choices) > 0 {
					if piece := chunk.Choices[0].Delta.Content; piece != "" {
						full.WriteString(piece)
						onDelta(piece)
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				// Some servers close the stream without a [DONE] marker.
				return full.String(), nil
			}
			return full.String(), fmt.Errorf("reading stream: %w", readErr)
		}
	}
}

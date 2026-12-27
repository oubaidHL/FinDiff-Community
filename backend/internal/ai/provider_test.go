// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"fmt"
	"testing"
)

func TestBuildLLMClientSelectsCorrectImplementation(t *testing.T) {
	cases := []struct {
		provider string
		wantType string
	}{
		{"openai", "*ai.OpenAICompatibleClient"},
		{"lmstudio", "*ai.OpenAICompatibleClient"},
		{"ollama", "*ai.OpenAICompatibleClient"},
		{"custom", "*ai.OpenAICompatibleClient"},
		{"anthropic", "*ai.AnthropicClient"},
		{"gemini", "*ai.GeminiClient"},
	}

	for _, tc := range cases {
		client, err := BuildLLMClient(ProviderConfig{Provider: tc.provider, Model: "test-model"}, "test-key")
		if err != nil {
			t.Fatalf("provider %q: unexpected error: %v", tc.provider, err)
		}
		if got := fmt.Sprintf("%T", client); got != tc.wantType {
			t.Errorf("provider %q: expected client type %s, got %s", tc.provider, tc.wantType, got)
		}
	}
}

func TestBuildLLMClientRejectsUnknownProvider(t *testing.T) {
	if _, err := BuildLLMClient(ProviderConfig{Provider: "carrier-pigeon"}, ""); err == nil {
		t.Fatal("expected an error for an unknown provider")
	}
}

func TestLMStudioAndOllamaGetLocalDefaultBaseURL(t *testing.T) {
	lmstudio, err := BuildLLMClient(ProviderConfig{Provider: "lmstudio", Model: "qwen"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := lmstudio.(*OpenAICompatibleClient); !ok || c.BaseURL != "http://localhost:1234" {
		t.Errorf("expected lmstudio to default to localhost:1234, got %+v", lmstudio)
	}

	ollama, err := BuildLLMClient(ProviderConfig{Provider: "ollama", Model: "qwen"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := ollama.(*OpenAICompatibleClient); !ok || c.BaseURL != "http://localhost:11434" {
		t.Errorf("expected ollama to default to localhost:11434, got %+v", ollama)
	}
}

func TestCustomProviderUsesGivenBaseURL(t *testing.T) {
	client, err := BuildLLMClient(ProviderConfig{Provider: "custom", BaseURL: "http://my-server:9999", Model: "m"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := client.(*OpenAICompatibleClient); !ok || c.BaseURL != "http://my-server:9999" {
		t.Errorf("expected custom base URL to be used as-is, got %+v", client)
	}
}

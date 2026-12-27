// SPDX-License-Identifier: AGPL-3.0-only

package ai

import "fmt"

const SettingsKeyProvider = "ai_provider"

// ProviderConfig is persisted (as JSON, under SettingsKeyProvider in
// app_settings) so the choice of LLM survives restarts. APIKeyEncrypted is
// encrypted the same way monitored-database connection strings are.
type ProviderConfig struct {
	Provider        string `json:"provider"` // openai, anthropic, gemini, ollama, lmstudio, custom
	BaseURL         string `json:"base_url,omitempty"`
	APIKeyEncrypted string `json:"api_key_encrypted,omitempty"`
	Model           string `json:"model"`
	Enabled         bool   `json:"enabled"`
}

// defaultBaseURL fills in the well-known endpoint for providers that have
// one, so the operator only has to type a URL for "custom".
func defaultBaseURL(provider string) string {
	switch provider {
	case "ollama":
		return "http://localhost:11434"
	case "lmstudio":
		return "http://localhost:1234"
	default:
		return ""
	}
}

// BuildLLMClient constructs the right client for a provider config. apiKey
// is the already-decrypted key (empty is fine for local providers that don't
// require one).
func BuildLLMClient(cfg ProviderConfig, apiKey string) (LLMClient, error) {
	switch cfg.Provider {
	case "anthropic":
		return NewAnthropicClient(apiKey, cfg.Model), nil
	case "gemini":
		return NewGeminiClient(apiKey, cfg.Model), nil
	case "openai", "ollama", "lmstudio", "custom":
		baseURL := cfg.BaseURL
		if baseURL == "" {
			baseURL = defaultBaseURL(cfg.Provider)
		}
		if baseURL == "" {
			baseURL = "https://api.openai.com"
		}
		return NewOpenAICompatibleClient(baseURL, apiKey, cfg.Model), nil
	default:
		return nil, fmt.Errorf("unknown AI provider: %q", cfg.Provider)
	}
}

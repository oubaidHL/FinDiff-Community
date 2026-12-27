// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

var ErrKeyNeeded = errors.New("the AI provider or its address changed: enter the API key again")

type Service struct {
	store      *store.Store
	box        *crypto.Box
	uploadsDir string
}

// NewService's uploadsDir is where AI chat attachments are written to disk
// (never in SQLite — a 100MB blob would bloat FinDiff's own database);
// callers should point it at a subdirectory of the app's data directory
// and ensure it exists.
func NewService(s *store.Store, box *crypto.Box, uploadsDir string) *Service {
	return &Service{store: s, box: box, uploadsDir: uploadsDir}
}

func (svc *Service) LoadProviderConfig(ctx context.Context) (ProviderConfig, error) {
	raw, ok, err := svc.store.GetSetting(ctx, SettingsKeyProvider)
	if err != nil {
		return ProviderConfig{}, err
	}
	if !ok || raw == "" {
		return ProviderConfig{}, nil
	}
	var cfg ProviderConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return ProviderConfig{}, fmt.Errorf("parsing ai_provider setting: %w", err)
	}
	return cfg, nil
}

// usesKey reports whether saving a provider without a key is a mistake. Local servers
// need none, and a custom one may work without.
func usesKey(provider, before string) bool {
	switch provider {
	case "", "lmstudio", "ollama":
		return false
	case "custom":
		return before == "custom"
	}
	return true
}

// SaveProviderConfig persists the config. apiKeyPlaintext is optional — pass
// "" to leave the previously-stored key untouched (so the settings form
// doesn't need to round-trip a decrypted secret back to the client). A stored
// key belongs to one provider and address and is never sent to another company or
// server: when either changes, a provider that needs a key gets ErrKeyNeeded.
func (svc *Service) SaveProviderConfig(ctx context.Context, cfg ProviderConfig, apiKeyPlaintext string) error {
	if apiKeyPlaintext != "" {
		encrypted, err := svc.box.Encrypt(apiKeyPlaintext)
		if err != nil {
			return fmt.Errorf("encrypting API key: %w", err)
		}
		cfg.APIKeyEncrypted = encrypted
	} else {
		existing, err := svc.LoadProviderConfig(ctx)
		if err != nil {
			return err
		}
		if existing.Provider == cfg.Provider && existing.BaseURL == cfg.BaseURL {
			cfg.APIKeyEncrypted = existing.APIKeyEncrypted
		} else if existing.APIKeyEncrypted != "" && usesKey(cfg.Provider, existing.Provider) {
			return ErrKeyNeeded
		}
	}

	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encoding ai_provider setting: %w", err)
	}
	return svc.store.SetSetting(ctx, SettingsKeyProvider, string(raw))
}

// BuildClient loads the configured provider and returns a ready-to-use
// LLMClient, or an error if AI isn't configured/enabled — callers should
// treat that as "feature not available" rather than a hard failure.
func (svc *Service) BuildClient(ctx context.Context) (LLMClient, error) {
	cfg, err := svc.LoadProviderConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || cfg.Provider == "" {
		return nil, fmt.Errorf("AI Copilot is not configured")
	}

	apiKey := ""
	if cfg.APIKeyEncrypted != "" {
		decrypted, err := svc.box.Decrypt(cfg.APIKeyEncrypted)
		if err != nil {
			return nil, fmt.Errorf("decrypting AI provider API key: %w", err)
		}
		apiKey = decrypted
	}

	return BuildLLMClient(cfg, apiKey)
}

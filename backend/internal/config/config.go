// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"fmt"
	"os"
)

type Config struct {
	Port         string
	DataDir      string
	MasterKeyB64 string
}

func Load() (*Config, error) {
	cfg := &Config{
		Port:         envOr("FINDIFF_PORT", "8080"),
		DataDir:      envOr("FINDIFF_DATA_DIR", "./data"),
		MasterKeyB64: os.Getenv("FINDIFF_MASTER_KEY"),
	}

	if cfg.MasterKeyB64 == "" {
		return nil, fmt.Errorf("FINDIFF_MASTER_KEY is not set: refusing to start without a key to encrypt monitored database credentials")
	}

	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

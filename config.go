package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const configFile = ".vtop-sniper.json"

func configPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return configFile
	}
	return filepath.Join(home, configFile)
}

func loadConfig() Config {
	cfg := Config{PollMs: 500}
	data, err := os.ReadFile(configPath())
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(data, &cfg)
	if cfg.PollMs < 100 {
		cfg.PollMs = 100
	}
	return cfg
}

func saveConfig(cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath(), data, 0600)
}

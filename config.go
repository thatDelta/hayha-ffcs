package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const configFile = ".vtop-sniper.json"

func configPath() string {
	if p := os.Getenv("VTOP_CONFIG"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return configFile
	}
	return filepath.Join(home, configFile)
}

func defaultConfig() Config {
	return Config{
		PollMs:       500,
		AutoCaptcha:  true,
		AutoRelogin:  true,
		KeepAliveSec: 60,
		Endpoints:    defaultEndpoints(),
	}
}

func loadConfig() (Config, error) {
	cfg := defaultConfig()
	data, err := os.ReadFile(configPath())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaultConfig(), err
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	d := defaultEndpoints()
	e := &c.Endpoints
	fill := func(dst *string, def string) {
		if *dst == "" {
			*dst = def
		}
	}
	fill(&e.Base, d.Base)
	fill(&e.CaptchaRefresh, d.CaptchaRefresh)
	fill(&e.Registered, d.Registered)
	fill(&e.Sections, d.Sections)
	fill(&e.LabSections, d.LabSections)
	fill(&e.Register, d.Register)
	fill(&e.DropConfirm, d.DropConfirm)
	fill(&e.DropInit, d.DropInit)
	fill(&e.RegOption, d.RegOption)
	fill(&e.Modify, d.Modify)
	fill(&e.Update, d.Update)
	fill(&e.BackgroundProcess, d.BackgroundProcess)
	fill(&e.StartRegistration, d.StartRegistration)
	// migrate guesses written by earlier versions
	if e.Registered == "viewRegisteredCourses" {
		e.Registered = d.Registered
	}
	// Floor protects your account: the portal serialises requests per session
	// and its docs report soft-locks under heavy polling.
	if c.PollMs < 250 {
		c.PollMs = 250
	}
	if c.KeepAliveSec <= 0 {
		c.KeepAliveSec = 60
	}
}

func saveConfig(cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	// 0600: the file may hold your password.
	return os.WriteFile(configPath(), data, 0600)
}

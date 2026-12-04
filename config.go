package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
		AllowDrop:    true,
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
	// 0.5 s between checks by default (±25% jitter, pace.go); with the
	// request itself that's a check every ~0.8-1.1 s. Floor 250 ms.
	if c.PollMs < 250 {
		c.PollMs = 250
	}
	// Drops are on unless turned off in Settings (drops_off). The old
	// allow_drop:false default is ignored.
	c.AllowDrop = !c.DropsOff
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

// Saved login ("remember login" on the login screen). The password is stored
// in the config file, which is written 0600 (readable only by you). It is
// not encrypted: anyone with access to your user account can read it.
func rememberLogin(user, pass string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	cfg.Username, cfg.Password = strings.ToUpper(strings.TrimSpace(user)), pass
	return saveConfig(cfg)
}

func forgetLogin() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if cfg.Password == "" {
		return nil
	}
	cfg.Password = ""
	return saveConfig(cfg)
}

// savedPassword reports whether the password came from the config file
// (rather than VTOP_PASS), so the checkbox starts ticked only for a saved one.
func savedPassword() bool {
	cfg, err := loadConfig()
	return err == nil && cfg.Password != ""
}

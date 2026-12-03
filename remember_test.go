package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRememberAndForgetLogin(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cfg.json")
	t.Setenv("VTOP_CONFIG", p)
	if savedPassword() {
		t.Fatal("no config yet")
	}
	if err := rememberLogin(" user1 ", "pw"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := loadConfig()
	if cfg.Username != "USER1" || cfg.Password != "pw" || !savedPassword() {
		t.Fatalf("not saved: %+v", cfg)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0600 {
		t.Fatalf("perm %v", st.Mode().Perm())
	}
	if err := forgetLogin(); err != nil {
		t.Fatal(err)
	}
	cfg, _ = loadConfig()
	if cfg.Password != "" || cfg.Username != "USER1" || savedPassword() {
		t.Fatalf("not forgotten: %+v", cfg)
	}
}

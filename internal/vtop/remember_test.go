package vtop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRememberAndForgetLogin(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cfg.json")
	t.Setenv("VTOP_CONFIG", p)
	if SavedPassword() {
		t.Fatal("no config yet")
	}
	if err := RememberLogin(" user1 ", "pw"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := LoadConfig()
	if cfg.Username != "USER1" || cfg.Password != "pw" || !SavedPassword() {
		t.Fatalf("not saved: %+v", cfg)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0600 {
		t.Fatalf("perm %v", st.Mode().Perm())
	}
	if err := ForgetLogin(); err != nil {
		t.Fatal(err)
	}
	cfg, _ = LoadConfig()
	if cfg.Password != "" || cfg.Username != "USER1" || SavedPassword() {
		t.Fatalf("not forgotten: %+v", cfg)
	}
}

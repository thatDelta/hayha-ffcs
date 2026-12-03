package main

import (
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDropsToggleKey(t *testing.T) {
	t.Setenv("VTOP_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	m := initialModel(defaultConfig(), newClient(defaultEndpoints(), nil), newLogBuf(10, nil), false)
	m.busy = ""
	for _, s := range []screen{screenHome, screenCourses, screenTimetable} {
		m.screen = s
		before := m.cfg.AllowDrop
		tm, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
		m = tm.(model)
		if m.cfg.AllowDrop == before {
			t.Fatalf("D didn't toggle on screen %d", s)
		}
		if saved, _ := loadConfig(); saved.AllowDrop != m.cfg.AllowDrop {
			t.Fatalf("not saved on screen %d", s)
		}
	}
}

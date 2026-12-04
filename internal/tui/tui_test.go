package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	. "github.com/thatDelta/hayha-ffcs/internal/vtop"
)

func press(t *testing.T, m model, keys ...string) model {
	t.Helper()
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		tm, cmd := m.Update(msg)
		m = tm.(model)
		// run the command once (demo data, no network) and feed its message back
		for i := 0; cmd != nil && i < 3; i++ {
			out := cmd()
			if out == nil {
				break
			}
			if _, ok := out.(tea.BatchMsg); ok {
				break
			}
			tm, cmd = m.Update(out)
			m = tm.(model)
		}
	}
	return m
}

func demoModel(t *testing.T) model {
	t.Setenv("VTOP_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	m := initialModel(DefaultConfig(), NewClient(DefaultEndpoints(), nil), NewLogBuf(10, nil), true)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 48})
	return tm.(model)
}

// Walk the "get a seat" flow by keys: home → category → course → tick →
// confirm. Every screen renders.
func TestWizardSeatFlow(t *testing.T) {
	m := demoModel(t)
	var out strings.Builder
	out.WriteString(m.View())
	if m.step != stHome || !strings.Contains(m.View(), "What do you want to do?") {
		t.Fatalf("home: step %d", m.step)
	}
	m = press(t, m, "enter") // Get a seat
	out.WriteString(m.View())
	if m.step != stCats {
		t.Fatalf("want categories, step %d", m.step)
	}
	m = press(t, m, "enter") // first category
	out.WriteString(m.View())
	if m.step != stCourses || len(m.list) == 0 {
		t.Fatalf("want course list, step %d list %d", m.step, len(m.list))
	}
	m = press(t, m, "enter") // BCSE417L (not held)
	out.WriteString(m.View())
	if m.step != stSections || m.mode != modeAdd || len(m.rows) == 0 {
		t.Fatalf("want sections, step %d mode %q rows %d", m.step, m.mode, len(m.rows))
	}
	// enter = simulated preview: labs are read (read-only) and shown with
	// the timetable; nothing is registered
	m = press(t, m, "enter")
	out.WriteString(m.View())
	if m.step != stPreview || !strings.Contains(m.View(), "nothing is sent") || !strings.Contains(m.View(), "L31+L32") {
		t.Fatalf("want preview with labs, step %d", m.step)
	}
	m = press(t, m, "esc")
	if m.step != stSections || len(m.ticked) != 0 {
		t.Fatalf("esc from preview keeps everything, step %d ticked %d", m.step, len(m.ticked))
	}
	m = press(t, m, "enter", "down", "y")
	out.WriteString(m.View())
	tg := m.pickedTargets()
	if m.step != stConfirm || len(tg) != 1 || tg[0].LabSlotPref != "L45+L46" {
		t.Fatalf("want confirm with the picked lab, step %d targets %+v", m.step, tg)
	}
	if v := m.View(); !strings.Contains(v, " y ") || !strings.Contains(v, "start") {
		t.Fatal("confirm must offer y")
	}
	m = press(t, m, "n")
	if m.step != stSections {
		t.Fatalf("n goes back to the list, step %d", m.step)
	}
	// a full row (no class id) is a valid target by slot+faculty
	for i, r := range m.rows {
		if r.Sec.Full {
			m.cur = i
		}
	}
	m.ticked = map[int]bool{}
	m = press(t, m, " ")
	tg = m.pickedTargets()
	if len(tg) != 1 || tg[0].ClassID != "" || tg[0].SlotPref == "" || tg[0].FacultyPref == "" {
		t.Fatalf("full-row target %+v", tg)
	}
	m = press(t, m, "esc", "esc", "esc")
	if m.step != stHome {
		t.Fatalf("esc chain should reach home, step %d", m.step)
	}
	// a held course from the course list goes to its own sections (modify)
	m = press(t, m, "enter", "enter")
	for i, l := range m.visibleList() {
		if l.Code == "BMGT102L" {
			m.cur = i
		}
	}
	m = press(t, m, "enter")
	if !m.held || m.mode != modeModify {
		t.Fatalf("held course should open Modify, held=%v mode=%q", m.held, m.mode)
	}
	out.WriteString(m.View())
	if p := os.Getenv("HAYHA_DUMP"); p != "" {
		_ = os.WriteFile(p, []byte(out.String()), 0600)
	}
}

func TestWizardOtherScreens(t *testing.T) {
	m := demoModel(t)
	for _, item := range []string{"change", "reset", "mine", "settings"} {
		m.home()
		for i, it := range m.menu() {
			if it.key == item {
				m.cur = i
			}
		}
		m = press(t, m, "enter")
		if v := m.View(); v == "" {
			t.Fatalf("%s: empty view", item)
		}
	}
	// reset: tick, enter asks y/n
	m.home()
	for i, it := range m.menu() {
		if it.key == "reset" {
			m.cur = i
		}
	}
	m = press(t, m, "enter", " ", "enter")
	if m.ask != "reset" || !strings.Contains(m.View(), "Reset 1 course") {
		t.Fatalf("reset confirm missing: ask=%q", m.ask)
	}
}

// Drops are on from the start; Settings turns them off and it's saved.
func TestDropsDefaultOnAndSetting(t *testing.T) {
	t.Setenv("VTOP_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	os.WriteFile(os.Getenv("VTOP_CONFIG"), []byte(`{"allow_drop": false, "poll_ms": 500}`), 0600)
	cfg, _ := LoadConfig()
	if !cfg.AllowDrop {
		t.Fatal("drops must be on unless turned off in Settings")
	}
	m := initialModel(cfg, NewClient(DefaultEndpoints(), nil), NewLogBuf(10, nil), false)
	m.busy, m.step = "", stSettings
	for i, it := range m.settingsItems() {
		if it.key == "drops" {
			m.cur = i
		}
	}
	m = press(t, m, "enter")
	saved, _ := LoadConfig()
	if m.cfg.AllowDrop || saved.AllowDrop || !saved.DropsOff {
		t.Fatalf("drops off not saved: model=%v saved=%+v", m.cfg.AllowDrop, saved.DropsOff)
	}
}

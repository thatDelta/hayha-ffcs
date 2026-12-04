package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Sections of a held course the portal won't Modify (theory/lab pairs):
// p reads them through a drop (ReseatOp without a target, your class goes
// straight back); enter on a section with a seat switches to it the same way
// (you are put back in your class if the seat is gone); ctrl+w watches one.

type reseatMsg struct {
	steps []string
	got   *Section
	page  *CoursePage
	err   string
}

func reseatCmd(c *Client, op ReseatOp) tea.Cmd {
	return func() tea.Msg {
		var steps []string
		got, page, err := op.Run(c, func(s OpStep) { steps = append(steps, fmtStep(s)) })
		return reseatMsg{steps: steps, got: got, page: page, err: errString(err)}
	}
}

// reseatable: a held course whose Modify the portal refused.
func (m model) reseatable() bool { return m.secHeld && m.secMod == nil && !m.demo }

func (m model) ownClass() string {
	if len(m.secCourse.ClassIDs) > 0 {
		return bareClassID(m.secCourse.ClassIDs[0])
	}
	return ""
}

// keyReseat handles p / enter / Y for reseatable courses; ok=false passes the key on.
func (m model) keyReseat(key string, opts []ModOption) (tea.Model, tea.Cmd, bool) {
	if !m.reseatable() {
		return m, nil, false
	}
	if m.secAsk != "" {
		ask := m.secAsk
		m.secAsk = ""
		if key != "Y" {
			m.secMsg = dimStyle.Render("cancelled")
			return m, nil, true
		}
		op := ReseatOp{Held: m.secCourse, Registered: m.courses, AllowDrop: m.cfg.AllowDrop}
		if ask == "reseat" && m.secCur < len(opts) {
			want := bareClassID(opts[m.secCur].ClassID)
			op.Want = func(s Section) bool { return bareClassID(s.ClassID) == want }
			m.busy = "switching (drop → take it or put yours back)…"
		} else {
			m.busy = "reading sections (drop → read → re-add yours)…"
		}
		m.secSteps = nil
		return m, reseatCmd(m.client, op), true
	}
	switch key {
	case "p":
		if !m.cfg.AllowDrop {
			m.secMsg = warnStyle.Render("reading these needs a drop: press D on the menu to turn drops on")
			return m, nil, true
		}
		m.secAsk = "peek"
		return m, nil, true
	case "enter":
		if m.secPage == nil || m.secCur >= len(opts) {
			return m, nil, true
		}
		o := opts[m.secCur]
		switch {
		case bareClassID(o.ClassID) == m.ownClass():
			m.secMsg = dimStyle.Render("that's your current section")
		case o.Full || o.ClassID == "" || o.Seats <= 0:
			m.secMsg = warnStyle.Render("no seat when read — ctrl+w watches it (each check drops yours briefly)")
		case !m.cfg.AllowDrop:
			m.secMsg = warnStyle.Render("switching needs a drop: press D on the menu to turn drops on")
		default:
			m.secAsk = "reseat"
		}
		return m, nil, true
	}
	return m, nil, false
}

func (m model) reseatHelp() string {
	var b strings.Builder
	if m.secAsk == "peek" {
		b.WriteString(errStyle.Render(fmt.Sprintf("Read %s's sections? This DROPS your class, reads the page and re-registers the same class (seat open ~0.5–1 s). Y confirms.", m.secCourse.CourseCode)) + "\n")
	}
	if m.secAsk == "reseat" {
		opts := m.visibleOptions()
		if m.secCur < len(opts) {
			o := opts[m.secCur]
			b.WriteString(errStyle.Render(fmt.Sprintf("Switch %s to %s %s (%s)? This DROPS your class and takes it if the seat is still there; otherwise your class is re-registered. Y confirms.", m.secCourse.CourseCode, o.Slot, o.Venue, o.Faculty)) + "\n")
		}
	}
	for _, s := range m.secSteps {
		b.WriteString(s + "\n")
	}
	return b.String()
}

func (m model) onReseat(msg reseatMsg) (tea.Model, tea.Cmd) {
	m.busy = ""
	m.secSteps = msg.steps
	if msg.page != nil {
		m.secPage, m.secErr, m.secCur = msg.page, "", 0
	}
	switch {
	case msg.got != nil:
		m.secMsg = successStyle.Render(fmt.Sprintf("✓ switched to %s %s (%s) — verified on View/Modify", msg.got.Slot, msg.got.Venue, msg.got.Faculty))
		m.secCourse.Slot = msg.got.Slot
		m.secCourse.ClassIDs = []string{msg.got.ClassID}
	case msg.err == "" || msg.err == errReseatNoSeat.Error():
		m.secMsg = successStyle.Render("✓ your class is back (verified). Sections above are as read just now")
	default:
		m.secMsg = errStyle.Render("✗ " + msg.err + " — check View/Modify")
	}
	if !m.demo {
		return m, coursesCmd(m.client)
	}
	return m, nil
}

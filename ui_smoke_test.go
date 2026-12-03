package main

import (
	"os"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Renders every screen of a demo model (no network) so layout panics or
// broken views show up in tests. HAYHA_DUMP=file writes the frames out.
func TestUISmoke(t *testing.T) {
	m := initialModel(defaultConfig(), newClient(defaultEndpoints(), nil), newLogBuf(10, nil), true)
	var tm tea.Model = m
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 130, Height: 45})
	m = tm.(model)
	m.cart = []cartItem{{Course: Course{CourseCode: "BCSE417L", Slot: "C2+TC2+L19+L20", Venue: "AB3-604", Faculty: "SK AYESHA"}, Replaces: []string{"BCSE419L", "BCSE419P"}}}
	m.ttPreview = true
	m.cats = builtinCategories()
	m.queue = []SnipeTarget{{CourseCode: "BCSE417L", ClassID: "CH1", SlotPref: "C2+TC2", Label: "C2+TC2 · AB3-604 · SK AYESHA + lab L19+L20", SwapOut: "BCSE419L"}, {CourseCode: "BCSE417L", ClassID: "CH3", SlotPref: "C1+TC1", Label: "C1+TC1 · AB3-603 · RAJARAJESWARI S"}}
	m.list = []ListedCourse{{CourseID: "CH_BCSE417L_00110", Code: "BCSE417L", Title: "Machine Vision", Type: "TH", Credits: "3.0", Coreq: "BCSE417P"}}
	m.listCat = m.cats[0]
	m.secCourse = Course{CourseCode: "BCSE417L", CourseTitle: "Machine Vision"}
	m.secPage = &CoursePage{CourseTypes: []string{"TH", "LO"}, Hidden: map[string]string{"crCourseStatus": "1"},
		Theory: []Section{{ClassID: "GEN/CH1", Slot: "C2+TC2", Venue: "AB3-604", Faculty: "SK AYESHA", Seats: 1}}}
	var out string
	for _, s := range []screen{screenLogin, screenHome, screenTimetable, screenCourses, screenSniper, screenBrowseCats, screenBrowseList, screenSections, screenLog} {
		m.screen = s
		out += m.View() + "\n\n"
	}
	m.screen, m.secTheory = screenSections, "GEN/CH1"
	m.secSel = &CoursePage{Labs: []Section{{ClassID: "GEN/CH2", Slot: "L19+L20", Venue: "AB1-313", Faculty: "SK AYESHA", Seats: 1}}}
	out += m.View()
	m.secTheory, m.secSel = "", nil
	m.sel = map[string]bool{}
	for _, c := range coursesOnDay(m.courses, 1) {
		m.toggleSel(c.CourseCode, true)
	}
	m.screen = screenCourses
	out += "\n\n" + m.View()
	m.resetList = resetTargets(m.courses, m.sel)
	m.screen, m.resetStage = screenReset, 1
	out += "\n\n" + m.View()
	m.resetStage, m.resetStart, m.resetEnd = 4, time.Now().Add(-1500*time.Millisecond), time.Now()
	m.steps = []OpStep{{Step: "course", Status: "ok", Detail: "[1/2] BCSE307L B2+TB2"}, {Step: "drop", Status: "ok", Detail: "Selected course successfully deleted.", Took: 300 * time.Millisecond}, {Step: "re-add", Status: "ok", Detail: "registered (prebuilt)", Took: 250 * time.Millisecond}, {Step: "seat free", Status: "ok", Took: 250 * time.Millisecond}, {Step: "total", Status: "ok", Detail: "2 done", Took: 1500 * time.Millisecond}}
	out += "\n\n" + m.View()
	if p := os.Getenv("HAYHA_DUMP"); p != "" {
		_ = os.WriteFile(p, []byte(out), 0600)
	}
}
